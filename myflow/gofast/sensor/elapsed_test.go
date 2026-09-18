package sensor

import (
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// ssts is the session's age at the moment a post goes out, and the server knows that age independently
// from the cookies it issued. It therefore has to be DERIVED from `sendMs - anchorMs`, not modelled from
// postIdx — a modelled ramp can only ever be right for one posting pace.
//
// A live run made the failure concrete: three posts landed at 18:01:03 / :06 / :09 (a real 0 / 3s / 6s)
// while the grid claimed 6 / 1307 / 2616, disagreeing both with the observable timeline and with `sts`,
// the session-start epoch baked from the same anchor.
func TestSstsTracksRealElapsed(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const anchor = int64(1787155178871)
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"

	// two very different posting paces; both must be reported honestly
	for _, tc := range []struct {
		name string
		gap  int64
	}{
		{"fast client, ~3s apart", 3000},
		{"slow client, ~40s apart", 40000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for post := 0; post < 3; post++ {
				sendMs := anchor + int64(post)*tc.gap
				rng := rand.New(rand.NewSource(anchor + int64(post)))
				wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
					"https://accounts.zalando.com/authenticate", fx.Endpoint, ua, "pl-PL,pl;q=0.9",
					sendMs, anchor, post, rng)
				r := DecodeV3(wire)
				if !r.OK {
					t.Fatalf("post%d: DecodeV3: %s", post, r.Reason)
				}
				canon := InvTransposeGrid(r.Plain, sd.Key)
				var g struct {
					Mst []map[string]interface{} `json:"mst"`
				}
				if err := json.Unmarshal([]byte(canon), &g); err != nil {
					t.Fatalf("post%d: unmarshal: %v", post, err)
				}
				m := map[string]float64{}
				for _, e := range g.Mst {
					for k, v := range e {
						if f, ok := v.(float64); ok {
							m[k] = f
						}
					}
				}
				want := float64(sendMs - anchor)
				ssts, delt := m["ssts"], m["delt"]
				t.Logf("post%d elapsed=%.0f  ssts=%.0f delt=%.0f mevl=%.0f tovl=%.0f",
					post, want, ssts, delt, m["mevl"], m["tovl"])

				// post 0 is allowed a small floor: it fires on load and a zero-age session is not real.
				if post == 0 {
					if ssts > 40 {
						t.Errorf("post0 ssts=%.0f, want a small on-load value", ssts)
					}
					continue
				}
				if ssts != want {
					t.Errorf("post%d ssts=%.0f, want the real elapsed %.0f", post, ssts, want)
				}
				if delt != ssts {
					t.Errorf("post%d delt=%.0f, want it to track ssts %.0f", post, delt, ssts)
				}
			}
		})
	}
}

// TestMouseRelationshipsHoldAcrossTheSession pins the three relationships read off requests the vendor's
// own script built (mouse.go), at two posting paces:
//
//  1. every post's mev starts with the previous post's rows, byte-identical (the stream is cumulative);
//  2. mevl == 32 + Σ(idx+type+t+x+y) over the rows, and mc == the row count;
//  3. an active ajr's tail is the verbatim row whose index it names.
//
// It REPLACES a test that asserted mevl/ssts sat in a "human rate" band. That model was wrong: the
// band was ~20 row timestamps summed, and it let mevl fall below the sum of its own visible rows.
func TestMouseRelationshipsHoldAcrossTheSession(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const anchor = int64(1787155178871)
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"

	for _, tc := range []struct {
		name string
		gap  int64
	}{
		{"api pace, ~2s apart", 2000},
		{"slow client, ~40s apart", 40000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prevMev := ""
			active := 0
			activity := &LoginActivity{}
			for post := 0; post < 6; post++ {
				sendMs := anchor + int64(post)*tc.gap + 300
				rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
				wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
					"https://accounts.zalando.com/authenticate", fx.Endpoint, ua, "pl-PL,pl;q=0.9",
					sendMs, anchor, post, rng, activity)
				r := DecodeV3(wire)
				if !r.OK {
					t.Fatalf("post%d: DecodeV3: %s", post, r.Reason)
				}
				f, err := FlattenGrid(InvTransposeGrid(r.Plain, sd.Key))
				if err != nil {
					t.Fatalf("post%d: flatten: %v", post, err)
				}
				mev := strings.Trim(f["mev"], `"`)
				var rows []string
				for _, row := range strings.Split(mev, ";") {
					if row != "" {
						rows = append(rows, row)
					}
				}
				sum := 32
				for _, row := range rows {
					for _, c := range strings.Split(row, ",")[:5] {
						v, _ := strconv.Atoi(c)
						sum += v
					}
				}
				mevl, _ := strconv.Atoi(f["mst.mevl"])
				mc, _ := strconv.Atoi(f["mst.mc"])
				ajr := strings.Trim(f["ajr"], `"`)
				t.Logf("post%d ssts=%s rows=%d mc=%d mevl=%d  ajr=…|%s", post, f["mst.ssts"], len(rows), mc, mevl,
					strings.Join(strings.Split(ajr, "|")[1:], "|"))

				if post <= 1 && len(rows) != 0 {
					t.Errorf("post%d: opening posts must be idle, got %d rows", post, len(rows))
				}
				if !strings.HasPrefix(mev, prevMev) {
					t.Errorf("post%d: mev does not extend the previous post's rows — the history changed", post)
				}
				if mevl != sum {
					t.Errorf("post%d: mevl=%d, want 32+Σrows=%d", post, mevl, sum)
				}
				// CORRECTED 2026-09-13: this asserted mc == len(rows), which a real-human session that
				// CLEARED refutes — captures/human_win153_short.json goes 92 rows/mc 92, then 101/116,
				// 107/317, 122/442. The equality holds only on wred sandbox captures (21/21, 24/24),
				// whose input driver moves the pointer briefly, and it contradicted this package's own
				// mcinvariant_test, which states that mev is a SAMPLE and mc the TOTAL, so mc >= samples.
				// Two tests could not both be right; the capture settles which.
				if mc < len(rows) {
					t.Errorf("post%d: mc=%d is below the row count %d — mev is a sample of the stream, "+
						"so the total can never be smaller", post, mc, len(rows))
				}
				parts := strings.Split(ajr, "|")
				if len(parts) == 3 && parts[1] != "-1" {
					active++
					n, _ := strconv.Atoi(parts[1])
					if n >= len(rows) || rows[n] != parts[2] {
						t.Errorf("post%d: ajr tail %q does not match mev row %d", post, parts[2], n)
					}
				} else if len(rows) > 0 && post >= 2 {
					t.Errorf("post%d: has %d mouse rows but an idle ajr", post, len(rows))
				}
				prevMev = mev
			}
			if active == 0 {
				t.Errorf("no active post in the session — the relationship checks ran vacuously")
			}
		})
	}
}

// TestMevFitsInsideTheSession pins the direction of the fix: an overshooting mouse stream is TRIMMED to
// the session rather than the session being stretched to cover it. Inflating ssts would put back the very
// contradiction the derivation removes.
func TestMevFitsInsideTheSession(t *testing.T) {
	for _, tc := range []struct {
		mev  string
		tMax int
		want int
	}{
		{"0,1,100,5,5;1,1,200,6,6;2,1,300,7,7;", 250, 2},
		{"0,1,100,5,5;1,1,200,6,6;", 1000, 2},
		{"0,1,5000,5,5;", 100, 0},
		{"", 100, 0},
	} {
		got, n := truncateMevAt(tc.mev, tc.tMax)
		if n != tc.want {
			t.Errorf("truncateMevAt(%q, %d) kept %d, want %d (got %q)", tc.mev, tc.tMax, n, tc.want, got)
		}
		if n > 0 && lastMevT(got) > tc.tMax {
			t.Errorf("truncateMevAt(%q, %d) left an entry past the session: %q", tc.mev, tc.tMax, got)
		}
		if n > 0 && !strings.HasSuffix(got, ";") {
			t.Errorf("truncateMevAt lost the trailing delimiter: %q", got)
		}
	}
}
