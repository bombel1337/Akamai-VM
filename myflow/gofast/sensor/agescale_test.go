package sensor

import (
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// TestSessionAgeIsControllableAndCoherent checks, offline, whether session age is a value the CALLER
// sets and whether a payload built at a realistic age stays internally consistent.
//
// Why this matters. Both references that record WHICH post cleared assert a third post tens of seconds
// old, while ours asserts 4.2s:
//
//	wred vendor, cleared at post2:  ssts = 26, 3178, 67624, 67960
//	Windows capture, cleared:       ssts = 8, 1096, 172717, 177767
//	ours, failing:                  ssts = 19, 2143, 4243
//
// and the Mac fixture cleared somewhere at or below ssts 12943. The same wred run logged
// solve-wall-ms=14821 while claiming ssts 67960, so the sandbox ran a VIRTUAL clock and the edge cleared
// anyway — which suggests ssts is trusted rather than checked against real elapsed time.
//
// This does NOT test whether a larger age clears; only the live edge can say that. It tests the two
// things that must be true before anyone changes a flow: that age follows sendMs-anchorMs, and that
// nothing else breaks when it does.
func TestSessionAgeIsControllableAndCoherent(t *testing.T) {
	const (
		callerUA   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		callerLang = "pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7"
		section0   = "iL7YX+y8v9sGZMigRsG8RNrBcI/jDErfLETF3+4zgzs="
		tseed      = 5427464
		cipherSeed = 3356996
		pageURL    = "https://accounts.zalando.com/authenticate?client_id=fashion-store-web"
		scriptURL  = "https://accounts.zalando.com/pGSHcS/dF/2y/iy8a/MPNlyahaGCmYg/7c3bNSb51Gb1LNE9/DVUXRgE/RBUEKkY/BXEwB"
		anchor     = int64(1789222400000)
	)
	delivery := ScriptData{
		Din: []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8},
		Dvc: "d+j+g+i+b+k+e+l+f+h+c+a+",
		Key: tseed,
		Ver: section0,
	}

	// offsets from the anchor, per post: what we send today, and what the two clearing references assert
	shapes := []struct {
		name    string
		elapsed []int64
	}{
		{"ours today", []int64{19, 2143, 4243}},
		{"wred vendor (cleared at post2)", []int64{26, 3178, 67624}},
		{"windows capture (cleared)", []int64{8, 1096, 172717}},
	}

	for _, sh := range shapes {
		t.Run(sh.name, func(t *testing.T) {
			rng := rand.New(rand.NewSource(20260913))
			for post, off := range sh.elapsed {
				wire := GenerateLoginSensor(cipherSeed, tseed, delivery, section0, pageURL, scriptURL,
					callerUA, callerLang, anchor+off, anchor, post, rng)
				d := DecodeV3(wire)
				if !d.OK {
					t.Fatalf("post%d: decode failed: %s", post, d.Reason)
				}
				grid := InvTransposeGrid(d.Plain, tseed)

				num := func(k string) int {
					v, ok := GetGridField(grid, k)
					if !ok {
						return -1
					}
					n, err := strconv.Atoi(strings.Trim(v, `"`))
					if err != nil {
						return -1
					}
					return n
				}
				ssts, delt := num("ssts"), num("delt")
				kevl, mevl := num("kevl"), num("mevl")
				devl, dmvl, tovl := num("devl"), num("dmvl"), num("tovl")
				rows := 0
				if mev, ok := GetGridField(grid, "mev"); ok {
					rows = len(strings.Split(strings.Trim(strings.Trim(mev, `"`), ";"), ";"))
					if strings.Trim(mev, `"`) == "" {
						rows = 0
					}
				}

				// 1. age must FOLLOW the caller's sendMs-anchorMs, or it is not controllable. It is a FLOOR
				//    rather than an equality: a caller that outpaces the modelled session is given the
				//    modelled age instead (login.go), and both halves of that are held by
				//    TestClaimedAgeFloorKeepsAFastSessionCoherent and TestSlowCallerKeepsItsRealAge. What
				//    must never happen here is a grid claiming a session YOUNGER than the caller's clock.
				if post > 0 && ssts < int(off) {
					t.Errorf("post%d: ssts = %d, younger than the caller's %d (sendMs-anchorMs)", post, ssts, off)
				}
				// 2. the tovl invariant must still hold at this age
				if want := (kevl - 1) + (mevl - 32) + devl + dmvl; tovl != want {
					t.Errorf("post%d: tovl = %d, want %d = (kevl-1)+(mevl-32)+devl+dmvl", post, tovl, want)
				}
				// 3. ajr must still commit to its own tail
				if v, ok := GetGridField(grid, "ajr"); ok {
					emitted, recomputed, shaped := ajrRecompute(strings.Trim(v, `"`))
					if !shaped || emitted != recomputed {
						t.Errorf("post%d: ajr no longer commits at this age", post)
					}
				}
				// 4. the grid must stay valid JSON
				var obj map[string]json.RawMessage
				if err := json.Unmarshal([]byte(grid), &obj); err != nil {
					t.Errorf("post%d: grid not valid JSON: %v", post, err)
				}
				t.Logf("post%d: elapsed=%-7d ssts=%-7d delt=%-7d mevl=%-9d tovl=%-9d rows=%-3d keys=%d bytes=%d",
					post, off, ssts, delt, mevl, tovl, rows, len(obj), len(wire))
			}
		})
	}
}
