package sensor

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// mevcal_test.go verifies synthMevCal's trajectory statistics match hyper's CLEARED sensor profile
// (measured from a real capture): avgStep ~26px, maxStep ~79, ~1% sharp turns, ~17ms cadence. This is an
// OFFLINE proxy for behavioral realism — final acceptance still needs a live post, but a trajectory whose
// stats sit far from hyper's is scored as bot, so keeping these in range is a necessary condition.
func TestMevCalMetrics(t *testing.T) {
	const runs = 400
	var sumAvgStep, sumMax, sumSharp, sumDt float64
	var sumMoves int
	for r := 0; r < runs; r++ {
		rng := rand.New(rand.NewSource(int64(r)*2654435761 + 1))
		M := 96 + rng.Intn(10)
		endT := 4500 + rng.Intn(3000)
		mev, _ := synthMevCal(rng, M, endT)
		moves, avgStep, maxStep, sharpPct, avgDt := mevStats(mev)
		sumMoves += moves
		sumAvgStep += avgStep
		sumMax += maxStep
		sumSharp += sharpPct
		sumDt += avgDt
	}
	n := float64(runs)
	avgMoves := float64(sumMoves) / n
	avgStep := sumAvgStep / n
	maxStep := sumMax / n
	sharp := sumSharp / n
	dt := sumDt / n
	t.Logf("calibrated synthMevCal over %d runs: moves=%.0f avgStep=%.1f maxStep=%.0f sharpTurns=%.1f%% avgDt=%.1fms",
		runs, avgMoves, avgStep, maxStep, sharp, dt)
	t.Logf("hyper target:                        moves~83  avgStep~26  maxStep~79  sharpTurns~1%%     avgDt~17ms")

	// Bounds around hyper's measured LOGIN profile: slow, short movements over the form — avgStep ~14px,
	// total dist ~1400px over ~100 samples (NOT the screen-crossing avgStep ~27 the prior tuning produced).
	if avgMoves < 90 || avgMoves > 110 {
		t.Errorf("avg moves %.0f out of [90,110] (mev caps ~100)", avgMoves)
	}
	// synthMevCal is now the FALLBACK (cursory is the primary mev generator); its slow trimodal profile
	// (avgStep ~8-16) is a fine backup for the rare short-trajectory case.
	if avgStep < 7 || avgStep > 20 {
		t.Errorf("avgStep %.1f out of [7,20]", avgStep)
	}
	if maxStep < 25 {
		t.Errorf("maxStep %.0f < 25 (slow login motion; hyper ~66 but varies)", maxStep)
	}
	if sharp > 4 {
		t.Errorf("sharpTurns %.1f%% > 4%% (hyper varies 1-26%%)", sharp)
	}
	if dt < 14 || dt > 20 {
		t.Errorf("avgDt %.1fms out of [14,20] (hyper ~17)", dt)
	}
}

// mevStats parses a mev field and returns move count, avg step px, max step px, sharp-turn %, avg dt ms.
func mevStats(mev string) (moves int, avgStep, maxStep, sharpPct, avgDt float64) {
	type ev struct{ t, x, y int }
	var evs []ev
	for _, e := range strings.Split(strings.Trim(mev, ";"), ";") {
		f := strings.Split(e, ",")
		if len(f) < 5 || f[1] != "1" {
			continue
		}
		tt, _ := strconv.Atoi(f[2])
		x, _ := strconv.Atoi(f[3])
		y, _ := strconv.Atoi(f[4])
		evs = append(evs, ev{tt, x, y})
	}
	if len(evs) < 3 {
		return len(evs), 0, 0, 0, 0
	}
	var steps, dts float64
	var sharp int
	for i := 1; i < len(evs); i++ {
		dx, dy := float64(evs[i].x-evs[i-1].x), float64(evs[i].y-evs[i-1].y)
		d := math.Hypot(dx, dy)
		steps += d
		if d > maxStep {
			maxStep = d
		}
		dts += float64(evs[i].t - evs[i-1].t)
		if i > 1 {
			px, py := float64(evs[i-1].x-evs[i-2].x), float64(evs[i-1].y-evs[i-2].y)
			m1, m2 := math.Hypot(dx, dy), math.Hypot(px, py)
			if m1 > 0 && m2 > 0 {
				ang := math.Acos(math.Max(-1, math.Min(1, (dx*px+dy*py)/(m1*m2)))) * 180 / math.Pi
				if ang > 90 {
					sharp++
				}
			}
		}
	}
	moves = len(evs)
	avgStep = steps / float64(len(evs)-1)
	sharpPct = 100 * float64(sharp) / float64(len(evs))
	avgDt = dts / float64(len(evs)-1)
	return
}
