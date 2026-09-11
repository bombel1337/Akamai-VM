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

// TestCountersAccumulateAtAHumanRate is the mc/mevl half of the same fix. Both are cumulative session
// totals, so what has to look right is the RATE against the session's own clock, not the magnitude: the
// cleared fixture's mevl spans 6.2x across its posts while mevl/ssts stays inside 22-36, and its mc spans
// 2.6x while mc/ssts holds 4.1-6.5 per second.
//
// Modelling them from postIdx claimed the same totals whether the session was 3 seconds or 3 minutes old,
// which at a slow pace reads as a hand that stopped moving while the clock kept running.
func TestCountersAccumulateAtAHumanRate(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const anchor = int64(1787155178871)
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"

	byPace := map[string]float64{}
	for _, tc := range []struct {
		name string
		gap  int64
	}{
		{"fast client, ~3s apart", 3000},
		{"slow client, ~40s apart", 40000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var prevMevl, prevMc float64
			for post := 2; post < 5; post++ {
				sendMs := anchor + int64(post)*tc.gap
				rng := rand.New(rand.NewSource(anchor + int64(post)))
				wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
					"https://accounts.zalando.com/authenticate", fx.Endpoint, ua, "pl-PL,pl;q=0.9",
					sendMs, anchor, post, rng)
				r := DecodeV3(wire)
				if !r.OK {
					t.Fatalf("post%d: DecodeV3: %s", post, r.Reason)
				}
				f, err := FlattenGrid(InvTransposeGrid(r.Plain, sd.Key))
				if err != nil {
					t.Fatalf("post%d: flatten: %v", post, err)
				}
				num := func(k string) float64 {
					v, _ := strconv.ParseFloat(f["mst."+k], 64)
					return v
				}
				ssts, mevl, mc := num("ssts"), num("mevl"), num("mc")
				if ssts <= 0 {
					t.Fatalf("post%d: ssts=%.0f, nothing to rate against", post, ssts)
				}
				rate, mcRate := mevl/ssts, mc/ssts*1000
				t.Logf("post%d ssts=%-7.0f mevl=%-10.0f mc=%-5.0f  mevl/ssts=%5.2f  mc/s=%4.2f",
					post, ssts, mevl, mc, rate, mcRate)

				// the fixture's measured bands, with a little slack for the mc floor at the sample count
				if rate < 20 || rate > 38 {
					t.Errorf("post%d mevl/ssts=%.2f, outside the cleared session's 22-36", post, rate)
				}
				if mcRate > 8 {
					t.Errorf("post%d mc=%.0f over %.0fms is %.2f events/sec, above human", post, mc, ssts, mcRate)
				}
				// cumulative totals must never go backwards
				if mevl < prevMevl {
					t.Errorf("post%d mevl went backwards: %.0f -> %.0f", post, prevMevl, mevl)
				}
				if mc < prevMc {
					t.Errorf("post%d mc went backwards: %.0f -> %.0f", post, prevMc, mc)
				}
				prevMevl, prevMc = mevl, mc
				if post == 2 {
					byPace[tc.name] = mevl
				}
			}
		})
	}

	// the point of the change: a session that ran 13x longer reports proportionally more movement.
	fast, slow := byPace["fast client, ~3s apart"], byPace["slow client, ~40s apart"]
	if fast > 0 && slow > 0 {
		t.Logf("post2 mevl: fast=%.0f slow=%.0f (%.1fx)", fast, slow, slow/fast)
		if slow < fast*5 {
			t.Errorf("a 13x longer session reported only %.1fx the movement — mevl is still pace-blind", slow/fast)
		}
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
