package sensor

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// TestGeneratedMatchesClearedStructure is the end-to-end check for the per-delivery fix: generate a
// 3-post login session using the CLEARED delivery's ScriptData, then verify each generated sensor
// carries the same structural fingerprint as the RooLink sensor that actually cleared —
//
//	the din block in the delivery's order, the delivery's dvc permutation,
//	f3=2048 on post 0 (0 after), and the meta counter progression.
//
// Field VALUES are gofast's own synthesis and are expected to differ; only the delivery-bound
// structure is compared.
func TestGeneratedMatchesClearedStructure(t *testing.T) {
	d := loadDebugCapture(t)
	sd := d.ScriptData

	const (
		cipherSeed = 4471110
		pageURL    = "https://accounts.zalando.com/authenticate?client_id=fashion-store-web"
		scriptURL  = "https://accounts.zalando.com/irsQOE-1JtgZiuHy9acrJIEBjNU/XiYhr0LEJ3Ea4VOQ/IBRT/aHV/bIiA9YR4B"
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
		anchor     = int64(1783500000000)
	)

	clearedCanon := decodeToCanonical(t, d.P3.Sensor, sd.Key)
	wantDin := strings.Join(dinNames(t, clearedCanon), ",")

	for post := 0; post < 3; post++ {
		rng := rand.New(rand.NewSource(int64(4242 + post)))
		out := GenerateLoginSensor(cipherSeed, sd.Key, sd, sd.Ver, pageURL, scriptURL, ua,
			"pl-PL,pl;q=0.9", anchor+int64(post)*2000+8000, anchor, post, rng)

		// prefix: 3;0;1;<f3>;<seed>;
		parts := strings.SplitN(out, ";", 8)
		if len(parts) < 7 {
			t.Fatalf("post%d: malformed sensor prefix", post)
		}
		wantF3 := "0"
		if post == 0 {
			wantF3 = "2048"
		}
		if parts[3] != wantF3 {
			t.Errorf("post%d: f3=%s, want %s", post, parts[3], wantF3)
		}
		// meta STRUCTURE (see loginMeta): six fields, field[2] always 0, field[3] only ever 0 or 1, and
		// on the reduced first post everything after field[0] is 0. Asserting the structure rather than
		// calling loginMeta keeps this a real check instead of restating the implementation.
		mf := strings.Split(parts[6], ",")
		if len(mf) != 6 {
			t.Errorf("post%d: meta %q has %d fields, want 6", post, parts[6], len(mf))
		} else {
			if mf[2] != "0" {
				t.Errorf("post%d: meta field[2]=%s, want 0", post, mf[2])
			}
			if mf[3] != "0" && mf[3] != "1" {
				t.Errorf("post%d: meta field[3]=%s, want 0 or 1", post, mf[3])
			}
			if post == 0 && strings.Join(mf[1:], ",") != "0,0,0,0,0" {
				t.Errorf("post0: meta=%s, want zeros after field[0] on the reduced first post", parts[6])
			}
		}

		// the generated body must invert with the delivery's key and carry the delivery's ordering
		r := DecodeV3(out)
		if !r.OK {
			t.Fatalf("post%d: DecodeV3: %s", post, r.Reason)
		}
		if r.Section0 != sd.Ver {
			t.Errorf("post%d: section0=%q, want %q", post, r.Section0, sd.Ver)
		}
		canon := invTranspose(r.Plain, ":", sd.Key)
		if !json.Valid([]byte(canon)) {
			t.Fatalf("post%d: generated grid does not invert to valid JSON with key %d", post, sd.Key)
		}
		if got := strings.Join(dinNames(t, canon), ","); got != wantDin {
			t.Errorf("post%d: din order\n got %s\nwant %s", post, got, wantDin)
		}
		if got := dvcValue(t, canon); !strings.HasSuffix(got, sd.Dvc) {
			t.Errorf("post%d: dvc=%q does not carry the delivery permutation %q", post, got, sd.Dvc)
		}

		// The device/perf block appears only from post 1: the vendor's opening sensor is a reduced
		// 39-key grid that has not collected it yet (sensor/vendor/). Post 0 must NOT carry these.
		for _, k := range []string{"s157", "s158", "s173"} {
			has := strings.Contains(canon, `"`+k+`":`)
			if post == 0 && has {
				t.Errorf("post0: carries %s, but the vendor's reduced first post omits it", k)
			}
			if post > 0 && !has {
				t.Errorf("post%d: generated grid is missing %s", post, k)
			}
		}
	}
}

// TestGeneratedGridKeysMatchCleared: the generated grid should carry the same top-level key SET as
// the sensor that cleared — a missing or extra key is a structural difference akamai can see.
func TestGeneratedGridKeysMatchCleared(t *testing.T) {
	t.Setenv("GOFAST_GEN1030", "off") // the reference predates the 2026-10-30 fields (scriptgen.go addCurrentGenFields)
	t.Setenv("GOFAST_GEN1205", "off") // and the 2026-12-05 s219..s240 + perf block (scriptgen.go addScriptGenV2Fields)
	d := loadDebugCapture(t)
	sd := d.ScriptData

	cleared := decodeToCanonical(t, d.P3.Sensor, sd.Key)
	var clearedObj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(cleared), &clearedObj); err != nil {
		t.Fatalf("cleared grid: %v", err)
	}

	// Compare a FULL post (index 1), not the opening one: the vendor's first sensor is a reduced 39-key
	// grid, so only later posts carry the same key set as a mid-session reference.
	rng := rand.New(rand.NewSource(7))
	out := GenerateLoginSensor(4471110, sd.Key, sd, sd.Ver,
		"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/AA/bIiA9YR4B",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
		"pl-PL,pl;q=0.9", 1783500008000, 1783500000000, 1, rng)
	r := DecodeV3(out)
	if !r.OK {
		t.Fatalf("DecodeV3: %s", r.Reason)
	}
	var gotObj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(invTranspose(r.Plain, ":", sd.Key)), &gotObj); err != nil {
		t.Fatalf("generated grid: %v", err)
	}

	var missing, extra []string
	for k := range clearedObj {
		if _, ok := gotObj[k]; !ok {
			missing = append(missing, k)
		}
	}
	// The cleared reference was captured in August; the script has since ADDED nine top-level fields
	// (scriptgen.go), measured on a live vendor payload from the same session as one of ours. Those are
	// expected to be "extra" against an older capture and are not a defect. Every OTHER unexpected key
	// still fails, so this keeps its teeth.
	knownNew := map[string]bool{}
	for _, f := range currentGenFields {
		knownNew[f.name] = true
	}
	for k := range gotObj {
		if _, ok := clearedObj[k]; !ok && !knownNew[k] {
			extra = append(extra, k)
		}
	}
	if len(missing) > 0 {
		t.Errorf("generated grid is MISSING keys the cleared sensor has: %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("generated grid has EXTRA keys the cleared sensor lacks: %v", extra)
	}
}
