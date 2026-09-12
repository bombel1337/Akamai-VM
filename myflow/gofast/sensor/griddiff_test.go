package sensor

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestDiffOursAgainstGenuine prints, field by field, how our offline grid differs from one akamai's own
// script built for the SAME delivery — the diagnostic for finishing the generator.
//
// Offline and free: it reads a genuine session saved by `vendor accept --dump` and generates ours
// against that delivery's constants, so it can be run as often as wanted without touching the channel.
// The live A/B with controls (TestOfflineVsGenuine) is what confirms a candidate fix afterwards.
//
// Session-specific fields are expected to differ and are listed separately rather than hidden, because
// "expected to differ" is a judgement that has been wrong here before.
//
//	GOFAST_AB_DUMP=<accept-dump.json> go test ./sensor -run TestDiffOursAgainstGenuine -v -count=1
func TestDiffOursAgainstGenuine(t *testing.T) {
	path := os.Getenv("GOFAST_AB_DUMP")
	if path == "" {
		t.Skip("set GOFAST_AB_DUMP to a `vendor accept --dump` file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%v", err)
	}
	var dump struct {
		TransposeSeed int      `json:"transposeSeed"`
		Section0      string   `json:"section0"`
		Endpoint      string   `json:"endpoint"`
		Page          string   `json:"page"`
		Vendor        []string `json:"vendor"`
	}
	if json.Unmarshal(raw, &dump) != nil || len(dump.Vendor) < 3 {
		t.Skip("dump has no vendor payloads")
	}
	sd, _, derr := DeliveryFromPayloads(dump.Vendor)
	if derr != nil {
		t.Fatalf("recover delivery: %v", derr)
	}
	page := dump.Page
	if page == "" {
		page = "https://accounts.zalando.com/authenticate"
	}

	// the genuine grids, and the session values ours must adopt to be comparable
	genuine := make([]string, 0, 3)
	var anchor int64
	seed := 0
	for i := 0; i < 3 && i < len(dump.Vendor); i++ {
		d := DecodeV3(dump.Vendor[i])
		if !d.OK {
			t.Fatalf("genuine post%d does not decode", i)
		}
		if seed == 0 {
			seed = d.Seed
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		genuine = append(genuine, g)
		if anchor == 0 {
			if v, ok := GetGridField(g, "sts"); ok {
				var n int64
				if _, e := fmtSscan64(strings.Trim(v, `"`), &n); e == nil {
					anchor = n
				}
			}
		}
	}

	const winUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
	// sessionScoped fields legitimately differ between two different sessions/machines.
	sessionScoped := map[string]bool{
		"sts": true, "hal": true, "tid": true, "ran": true, "ver": true, "pur": true, "ffl": true,
		"s025": true, "s026": true, "dvc": true, "din": true, "sww": true,
	}

	for post := 0; post < 3; post++ {
		rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
		wire := GenerateLoginSensor(seed, sd.Key, sd, sd.Ver, page, dump.Endpoint, winUA,
			"pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7", anchor+int64(post)*2200+1200, anchor, post, rng)
		d := DecodeV3(wire)
		if !d.OK {
			t.Fatalf("our post%d does not decode", post)
		}
		ours := InvTransposeGrid(d.Plain, sd.Key)

		var a, b map[string]json.RawMessage
		if json.Unmarshal([]byte(genuine[post]), &a) != nil || json.Unmarshal([]byte(ours), &b) != nil {
			t.Fatalf("post%d: unmarshal", post)
		}
		t.Logf("\n=== post%d — genuine %d fields / %d B   ours %d fields / %d B ===",
			post, len(a), len(genuine[post]), len(b), len(ours))

		var onlyGenuine, onlyOurs, differ, scoped []string
		for k, av := range a {
			bv, ok := b[k]
			switch {
			case !ok:
				onlyGenuine = append(onlyGenuine, k)
			case string(bv) != string(av):
				if sessionScoped[k] {
					scoped = append(scoped, k)
				} else {
					differ = append(differ, fmt.Sprintf("%s\n      genuine=%s\n      ours   =%s",
						k, clip(string(av), 96), clip(string(bv), 96)))
				}
			}
		}
		for k := range b {
			if _, ok := a[k]; !ok {
				onlyOurs = append(onlyOurs, k)
			}
		}
		sort.Strings(onlyGenuine)
		sort.Strings(onlyOurs)
		sort.Strings(differ)
		sort.Strings(scoped)
		if len(onlyGenuine) > 0 {
			t.Logf("  MISSING from ours (%d): %s", len(onlyGenuine), strings.Join(onlyGenuine, " "))
		}
		if len(onlyOurs) > 0 {
			t.Logf("  EXTRA in ours   (%d): %s", len(onlyOurs), strings.Join(onlyOurs, " "))
		}
		t.Logf("  session-scoped, expected to differ (%d): %s", len(scoped), strings.Join(scoped, " "))
		t.Logf("  DIFFERING VALUES (%d):", len(differ))
		for _, d := range differ {
			t.Logf("    %s", d)
		}
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
