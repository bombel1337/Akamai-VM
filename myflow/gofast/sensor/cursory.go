package sensor

// cursory.go is a Go port of Vinyzu/cursory (https://github.com/Vinyzu/cursory) — a human mouse-trajectory
// generator backed by a database of ~2357 REAL recorded human trajectories. It selects the nearest recorded
// trajectory (by direction + length), then jitters, knots, morphs (affine-fits) and resamples it at a fixed
// frequency. We use it to synthesize the `mev` mouse stream: real human motion carries the velocity burstiness,
// micro-tremor and rAF-regular timing that Akamai's behavioral ML scores — signatures a synthetic Bézier lacks
// (RE_STATE Session 11 cont.9). Faithful port of cursory.py + trajectory_selection.py (v1.1.0).

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strings"
)

//go:embed trajectories.json.gz
var trajectoriesGz []byte

type cursoryTraj struct {
	Points [][2]float64
	Dx     float64
	Dy     float64
	Length float64
	Timing []int
}

// cursoryDB is the recorded-human trajectory database, loaded + decompressed once at init.
var cursoryDB = func() []cursoryTraj {
	gz, err := gzip.NewReader(bytes.NewReader(trajectoriesGz))
	if err != nil {
		panic("cursory: gzip: " + err.Error())
	}
	var raw []struct {
		Points [][2]float64    `json:"points"`
		Dx     json.RawMessage `json:"dx"`
		Dy     json.RawMessage `json:"dy"`
		Length float64         `json:"length"`
		Timing []float64       `json:"timing"` // stored as floats (e.g. 1.1) in the DB
	}
	if err := json.NewDecoder(gz).Decode(&raw); err != nil {
		panic("cursory: json: " + err.Error())
	}
	out := make([]cursoryTraj, len(raw))
	for i, r := range raw {
		tm := make([]int, len(r.Timing))
		for j, t := range r.Timing {
			tm[j] = int(t + 0.5)
		}
		out[i] = cursoryTraj{Points: r.Points, Length: r.Length, Timing: tm, Dx: scalarOrMag(r.Dx), Dy: scalarOrMag(r.Dy)}
	}
	return out
}()

// scalarOrMag mirrors cursory's `sqrt(v[0]^2+v[1]^2) if isinstance(v,list) else v`: a scalar passes through,
// a 2-element list becomes its magnitude.
func scalarOrMag(m json.RawMessage) float64 {
	var f float64
	if json.Unmarshal(m, &f) == nil {
		return f
	}
	var v []float64
	if json.Unmarshal(m, &v) == nil && len(v) == 2 {
		return math.Hypot(v[0], v[1])
	}
	return 0
}

type cpt = [2]float64

// argsortTopN returns the indices of the N smallest values in scores (ascending), mirroring np.argsort(...)[:N].
//
// N is tiny (5) and len(scores) is the whole trajectory DB (~2357), and findClosestTrajectory calls the
// caller 21x per mouse segment — so a full O(len·log len) sort of every index (plus a len-sized alloc) was
// the generator's hot path (TestAjrShapeAcrossSeeds, 600 builds, ran minutes). A partial selection is
// O(len·N) with an N-sized result and no len-sized alloc. It is also DETERMINISTIC on ties (lowest index
// wins, via the strict `<`), where the old sort.Slice was unstable — so the output no longer depends on the
// Go runtime's sort internals. For the distinct scores this DB produces the two are identical (pinned by the
// golden/vendor-mev tests); the tie rule only fixes the previously-undefined case.
func argsortTopN(scores []float64, n int) []int {
	if n > len(scores) {
		n = len(scores)
	}
	if n <= 0 {
		return nil
	}
	out := make([]int, 0, n)
	used := make([]bool, len(scores))
	for k := 0; k < n; k++ {
		best := -1
		for i := range scores {
			if used[i] {
				continue
			}
			if best == -1 || scores[i] < scores[best] { // strict < => lowest index wins on a tie
				best = i
			}
		}
		used[best] = true
		out = append(out, best)
	}
	return out
}

// findNearestTrajectory returns the indices of the top-N DB trajectories most similar to the target start->end
// vector, scored by direction (cosine) distance and normalized length difference.
func findNearestTrajectory(start, end cpt, dirW, lenW float64, topN int) []int {
	dxTar, dyTar := end[0]-start[0], end[1]-start[1]
	lenTar := math.Hypot(dxTar, dyTar)
	scores := make([]float64, len(cursoryDB))
	if lenTar == 0 {
		for i := range cursoryDB {
			scores[i] = cursoryDB[i].Length
		}
		return argsortTopN(scores, topN)
	}
	nx, ny := dxTar/lenTar, dyTar/lenTar
	for i := range cursoryDB {
		t := &cursoryDB[i]
		var ndx, ndy float64
		if t.Length != 0 {
			ndx, ndy = t.Dx/t.Length, t.Dy/t.Length
		}
		dirDist := 1 - (ndx*nx + ndy*ny)
		lenDiff := math.Abs(t.Length-lenTar) / math.Max(lenTar, 1)
		scores[i] = dirW*dirDist + lenW*lenDiff
	}
	return argsortTopN(scores, topN)
}

// findClosestTrajectory selects a base trajectory: it gathers nearest candidates (plus 20 perturbed-endpoint
// re-queries), then weighted-random-picks one biased strongly toward SHORTER trajectories (inverse-length^2).
func findClosestTrajectory(start, end cpt, rng *rand.Rand) (idx int, dxTar, dyTar, lenTar float64) {
	dxTar, dyTar = end[0]-start[0], end[1]-start[1]
	lenTar = math.Hypot(dxTar, dyTar)
	cand := findNearestTrajectory(start, end, 0.8, 0.2, 5)
	for i := 0; i < 20; i++ {
		pe := cpt{
			end[0] + (rng.Float64()*2-1)*lenTar*0.1,
			end[1] + (rng.Float64()*2-1)*lenTar*0.1,
		}
		cand = append(cand, findNearestTrajectory(start, pe, 0.8, 0.2, 5)...)
	}
	// weights ∝ 1/(length+eps)^2, normalized; weighted random choice.
	const eps = 1e-10
	weights := make([]float64, len(cand))
	var sum float64
	for i, c := range cand {
		w := 1.0 / math.Pow(cursoryDB[c].Length+eps, 2)
		weights[i] = w
		sum += w
	}
	r := rng.Float64() * sum
	var acc float64
	pick := cand[len(cand)-1]
	for i, c := range cand {
		acc += weights[i]
		if r <= acc {
			pick = c
			break
		}
	}
	return pick, dxTar, dyTar, lenTar
}

// morphTrajectory affine-transforms points (scale + rotate + translate) so the path runs exactly start->end.
func morphTrajectory(points []cpt, targetStart, targetEnd cpt, dxTar, dyTar, lenTar float64) []cpt {
	if len(points) < 2 {
		return []cpt{targetStart, targetEnd}
	}
	start, end := points[0], points[len(points)-1]
	dxO, dyO := end[0]-start[0], end[1]-start[1]
	lenO := math.Hypot(dxO, dyO)
	scale := 1.0
	if lenO != 0 {
		scale = lenTar / lenO
	}
	rot := math.Atan2(dyTar, dxTar) - math.Atan2(dyO, dxO)
	cosA, sinA := math.Cos(rot), math.Sin(rot)
	out := make([]cpt, len(points))
	for i, p := range points {
		x := (p[0] - start[0]) * scale
		y := (p[1] - start[1]) * scale
		rx := x*cosA - y*sinA
		ry := x*sinA + y*cosA
		out[i] = cpt{rx + targetStart[0], ry + targetStart[1]}
	}
	out[0] = targetStart
	out[len(out)-1] = targetEnd
	return out
}

// jitterTrajectory adds tiny adaptive, alternating-direction noise (cursory scale 0.01) — breaks exact
// fingerprinting without changing the visible path.
func jitterTrajectory(points []cpt, trajLen float64, rng *rand.Rand) []cpt {
	n := len(points)
	if n == 0 {
		return points
	}
	const scale = 0.01
	lengthScale := math.Min(1.0, trajLen/400)
	dist := make([]float64, n)
	for i := 1; i < n; i++ {
		dist[i] = math.Hypot(points[i][0]-points[i-1][0], points[i][1]-points[i-1][1])
	}
	out := make([]cpt, n)
	dir := 1.0
	for i := 0; i < n; i++ {
		var prev, next float64
		if i >= 1 {
			prev = dist[i]
		}
		if i < n-1 {
			next = dist[i+1]
		}
		avg := (prev + next) / 2
		adaptive := scale * (avg / math.Max(avg, 1)) * lengthScale
		d := dir
		if i%2 != 0 {
			d = -dir
		}
		jx := (0.5 + rng.Float64()*0.5) * adaptive * d
		jy := (0.5 + rng.Float64()*0.5) * adaptive * d
		out[i] = cpt{points[i][0] + jx, points[i][1] + jy}
	}
	return out
}

// generateMiddleBiasedPoint returns a random point in the start/end bounding box, Gaussian-biased to the center.
func generateMiddleBiasedPoint(x1, y1, x2, y2 float64, rng *rand.Rand) cpt {
	minX, maxX := math.Min(x1, x2), math.Max(x1, x2)
	minY, maxY := math.Min(y1, y2), math.Max(y1, y2)
	cx, cy := (minX+maxX)/2, (minY+maxY)/2
	w, h := maxX-minX, maxY-minY
	x := cx + rng.NormFloat64()*(w/4) // bias_factor=2 -> width/(2*2)
	y := cy + rng.NormFloat64()*(h/4)
	return cpt{math.Max(minX, math.Min(maxX, x)), math.Max(minY, math.Min(maxY, y))}
}

// knotTrajectory displaces points toward `numKnots` center-biased knots (sqrt-scaled) to vary the arc shape.
func knotTrajectory(points []cpt, targetStart, targetEnd cpt, numKnots int, knotStrength float64, rng *rand.Rand) []cpt {
	n := len(points)
	if n == 0 {
		return points
	}
	knotAcc := make([]cpt, n)
	for k := 0; k < numKnots; k++ {
		knot := generateMiddleBiasedPoint(targetStart[0], targetStart[1], targetEnd[0], targetEnd[1], rng)
		var maxDist float64
		diffs := make([]cpt, n)
		for i, p := range points {
			dx, dy := knot[0]-p[0], knot[1]-p[1]
			diffs[i] = cpt{dx, dy}
			if d := math.Hypot(dx, dy); d > maxDist {
				maxDist = d
			}
		}
		if maxDist < 1e-6 {
			continue
		}
		for i := range points {
			dist := math.Hypot(diffs[i][0], diffs[i][1])
			sf := (1.0 - dist/maxDist) * knotStrength
			knotAcc[i][0] += diffs[i][0] * sf
			knotAcc[i][1] += diffs[i][1] * sf
		}
	}
	out := make([]cpt, n)
	for i, p := range points {
		out[i] = cpt{p[0] + sqrtSign(knotAcc[i][0]), p[1] + sqrtSign(knotAcc[i][1])}
	}
	return out
}

func sqrtSign(x float64) float64 { return math.Copysign(math.Sqrt(math.Abs(x)), x) }

// findTrajectory selects+jitters+knots+morphs a base trajectory to fit start->end, returning it plus its timing.
func findTrajectory(start, end cpt, rng *rand.Rand) ([]cpt, []int) {
	idx, dxTar, dyTar, lenTar := findClosestTrajectory(start, end, rng)
	sel := cursoryDB[idx]
	jit := jitterTrajectory(sel.Points, lenTar, rng)
	kn := knotTrajectory(jit, start, end, 5, 0.15, rng)
	morphed := morphTrajectory(kn, start, end, dxTar, dyTar, lenTar)
	return morphed, sel.Timing
}

// generateCursoryTrajectory is the Go port of cursory.generate_trajectory: it builds a human path start->end,
// resampled at `frequency` hz (60 -> ~16ms rAF cadence) with small timing jitter, re-knotted/jittered/morphed.
// Returns the sampled points and their (session-relative, from 0) millisecond timings.
func generateCursoryTrajectory(start, end cpt, frequency, freqRand int, rng *rand.Rand) ([]cpt, []int) {
	pts, timing := findTrajectory(start, end, rng)
	if len(timing) == 0 {
		return []cpt{start, end}, []int{0, 16}
	}
	t0 := timing[0]
	tm := make([]int, len(timing))
	for i, t := range timing {
		tm[i] = t - t0
	}
	total := tm[len(tm)-1]
	baseStep := 1000 / frequency
	if baseStep < 1 {
		baseStep = 1
	}
	var sPts []cpt
	var sTim []int
	last := 0
	for cur := 0; cur <= total; cur += baseStep {
		jitterScale := math.Max(1.5, float64(freqRand))
		j := int(rng.NormFloat64() * (float64(freqRand) / jitterScale))
		if j > freqRand {
			j = freqRand
		} else if j < -freqRand {
			j = -freqRand
		}
		st := cur + j
		if st < 0 {
			st = 0
		}
		if st > total {
			st = total
		}
		if st < last {
			st = last
		}
		// prevIdx = last keyframe with timing <= st
		prevIdx := 0
		for i, t := range tm {
			if t <= st {
				prevIdx = i
			} else {
				break
			}
		}
		nextIdx := prevIdx + 1
		if nextIdx > len(tm)-1 {
			nextIdx = len(tm) - 1
		}
		pt, ptT := pts[prevIdx], tm[prevIdx]
		nt, ntT := pts[nextIdx], tm[nextIdx]
		alpha := 0.0
		if ntT != ptT {
			alpha = float64(st-ptT) / float64(ntT-ptT)
		}
		sPts = append(sPts, cpt{pt[0] + alpha*(nt[0]-pt[0]), pt[1] + alpha*(nt[1]-pt[1])})
		sTim = append(sTim, st)
		last = st
	}
	trajLen := math.Hypot(end[0]-start[0], end[1]-start[1])
	kn := knotTrajectory(sPts, start, end, 5, 0.15, rng)
	jit := jitterTrajectory(kn, trajLen, rng)
	dxTar, dyTar := end[0]-start[0], end[1]-start[1]
	lenTar := math.Hypot(dxTar, dyTar)
	morphed := morphTrajectory(jit, start, end, dxTar, dyTar, lenTar)
	return morphed, sTim
}

// synthMevCursory synthesizes the `mev` mouse-move stream using the cursory human-trajectory port. It picks a
// login-plausible start point and an end point a moderate distance away, generates a real-human-derived path
// resampled at 60hz (rAF), and formats it as ";"-joined `idx,1,t,x,y` entries whose timestamps END at endT
// (session-relative ms). Returns the mev string, the sample count (feeds mc/M), and the last timestamp.
func synthMevCursory(rng *rand.Rand, endT int) (mev string, count, lastT int) {
	// Concatenate continuous human movements (moving between form fields), with the arrive/leave
	// slow-downs between segments adding the velocity burstiness akamai's ML expects.
	//
	// The segment COUNT is driven by the target sample count, not fixed: a fixed 2-3 segments made the
	// stream length drift with whatever trajectories got picked (measured 66-124).
	//
	// The target is ~22, not ~100. The 100 came from hyper's sensors; the VENDOR session that actually
	// cleared (sensor/vendor/) carried only 21-24 mev samples with mc 21-54. A cleared sensor therefore
	// does not need a long mouse stream, and emitting 100 samples forces mc far above anything observed.
	const targetSamples = 22
	const maxSegments = 10
	cur := cpt{float64(200 + rng.Intn(1200)), float64(150 + rng.Intn(650))}
	var allPts []cpt
	var allT []int
	tOff := 0
	for seg := 0; seg < maxSegments && len(allPts) < targetSamples; seg++ {
		ang := rng.Float64() * 2 * math.Pi
		reach := 250.0 + rng.Float64()*550.0 // 250-800px per movement
		end := cpt{
			math.Max(60, math.Min(1860, cur[0]+math.Cos(ang)*reach)),
			math.Max(60, math.Min(900, cur[1]+math.Sin(ang)*reach)),
		}
		pts, tim := generateCursoryTrajectory(cur, end, 60, 2, rng) // freqRand=2 -> dt std ~1.0 (hyper)
		for i := range pts {
			if seg > 0 && i == 0 {
				continue // skip duplicate join point
			}
			allPts = append(allPts, pts[i])
			allT = append(allT, tOff+tim[i])
		}
		tOff = allT[len(allT)-1]
		cur = end
	}
	if len(allPts) < 2 {
		return "", 0, endT
	}
	total := allT[len(allT)-1]
	t0 := endT - total
	if t0 < 200 {
		t0 = 200
	}
	var b strings.Builder
	for i, p := range allPts {
		if i > 0 {
			b.WriteByte(';')
		}
		x := clampI(int(p[0]+0.5), 0, 1900)
		y := clampI(int(p[1]+0.5), 0, 940)
		t := t0 + allT[i]
		lastT = t
		fmt.Fprintf(&b, "%d,1,%d,%d,%d", i, t, x, y)
	}
	b.WriteByte(';')
	return b.String(), len(allPts), lastT
}

func clampI(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
