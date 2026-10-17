package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// moveRowStats reads a grid's mev and mc: the move rows (type 1), whether their indices run 0..n-1,
// and the mst mc counter.
func moveRowStats(t *testing.T, grid string) (moves int, contiguous bool, mc int) {
	t.Helper()
	flat, err := FlattenGrid(grid)
	if err != nil {
		t.Fatal(err)
	}
	mev := strings.Trim(flat["mev"], `"`)
	contiguous = true
	for _, r := range strings.Split(mev, ";") {
		c := strings.Split(r, ",")
		if len(c) < 5 || c[1] != "1" {
			continue
		}
		if idx, _ := strconv.Atoi(c[0]); idx != moves {
			contiguous = false
		}
		moves++
	}
	mc, _ = strconv.Atoi(strings.Trim(flat["mst.mc"], `"`))
	return moves, contiguous, mc
}

// TestMoveRowsRespectCollectorCap pins the collector rule on a session that CLEARED: at most 100 move
// rows, and while under that cap (with no clicks) every move is recorded, so mc equals the row count.
func TestMoveRowsRespectCollectorCap(t *testing.T) {
	raw, err := os.ReadFile("../captures/human_win153_short.json")
	if err != nil {
		t.Skip(err)
	}
	var capture struct{ Payloads []string }
	if err := json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	capped := 0
	for i, w := range capture.Payloads {
		sd, _, err := DeliveryFromPayload(w)
		if err != nil {
			continue
		}
		moves, _, mc := moveRowStats(t, InvTransposeGrid(DecodeV3(w).Plain, sd.Key))
		if moves > maxMouseRows {
			t.Errorf("capture p%d: %d move rows, above the %d cap", i, moves, maxMouseRows)
		}
		if moves == maxMouseRows {
			capped++
		}
		if mc < moves {
			t.Errorf("capture p%d: mc %d below %d move rows", i, mc, moves)
		}
	}
	if capped == 0 {
		t.Error("no capture post reaches the cap; the fixture no longer demonstrates it")
	}
}

// TestGeneratedMovesRespectCollectorCap applies the same rule to generated posts across session ages.
func TestGeneratedMovesRespectCollectorCap(t *testing.T) {
	const (
		cipherSeed = 4342068
		tseed      = 5198923
		section0   = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		pageURL    = "https://accounts.zalando.com/authenticate"
		scriptURL  = "https://accounts.zalando.com/irsQOE-1JtgZiuHy9acrJIEBjNU/XiYhr0LEJ3Ea4VOQ/IBRT/aHV/bIiA9YR4B"
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
		anchor     = int64(1787150869513)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+",
		Key: tseed,
		Ver: section0,
	}
	// The sweep needs the caller's age to reach the generator unchanged: the claimed-age floor (login.go)
	// puts every post-2 grid past 3.9s, by which time the stream has always reached the cap, and the
	// under-cap half of the invariant would never be exercised. The floor has its own tests
	// (TestClaimedAgeFloorKeepsAFastSessionCoherent, TestSlowCallerKeepsItsRealAge); this one is about the
	// collector's 100-row ceiling at whatever age the grid claims.
	t.Setenv("GOFAST_AGE_FLOOR", "0")
	sawCap, sawUnder := false, false
	for seed := int64(0); seed < 12; seed++ {
		for _, ageMs := range []int64{700, 1000, 3000, 9000, 70000} {
			rng := rand.New(rand.NewSource(seed*7919 + ageMs))
			out := GenerateLoginSensor(cipherSeed, tseed, sd, section0, pageURL, scriptURL, ua,
				"pl-PL,pl;q=0.9", anchor+ageMs, anchor, 2, rng)
			r := DecodeV3(out)
			if !r.OK {
				t.Fatalf("seed %d age %d: %s", seed, ageMs, r.Reason)
			}
			moves, contiguous, mc := moveRowStats(t, InvTransposeGrid(r.Plain, tseed))
			switch {
			case moves > maxMouseRows:
				t.Fatalf("seed %d age %d: %d move rows, above the collector's %d", seed, ageMs, moves, maxMouseRows)
			case !contiguous:
				t.Fatalf("seed %d age %d: move indices are not 0..%d", seed, ageMs, moves-1)
			case moves < maxMouseRows && mc != moves:
				t.Fatalf("seed %d age %d: %d moves under the cap but mc %d", seed, ageMs, moves, mc)
			case mc < moves:
				t.Fatalf("seed %d age %d: mc %d below %d moves", seed, ageMs, mc, moves)
			}
			if moves == maxMouseRows {
				sawCap = true
			} else if moves > 0 {
				sawUnder = true
			}
		}
	}
	if !sawCap || !sawUnder {
		t.Errorf("sweep did not exercise both regimes (capped %v, under %v)", sawCap, sawUnder)
	}
}
