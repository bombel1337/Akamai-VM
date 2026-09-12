package sensor

import (
	"math"
	"math/rand"
	"strconv"
)

// jsrf.go computes the `jsrf1` / `jsrf2` pair.
//
// They are NOT two independent numbers. jsrf1 is a random factor; jsrf2 is DERIVED from it and the
// session epoch, so emitting two unrelated draws is a relation the edge can check and we were failing.
//
//	factor = floor(100000*random + 10000)
//	digits = decimal of (sts * factor), read as six 2-digit numbers, stride 3 when it is >= 18 long
//	jsrf2  = trunc(sqrt((d0-d1)^2 + (d2-d3)^2 + (d4-d5)^2))
//
// VERIFIED on all six posts of a genuine session (canon_post0..5 of a wred harvest): taking each post's
// own jsrf1 and that session's sts reproduces its jsrf2 exactly, 6/6. No other candidate input matched —
// sts+ssts and sts/1000 both missed on every post.
//
// The shape comes from fxnatic/abck-tools (`Jrs`, `CalcDis`), which the repo owner found; the check
// against our captures is what promoted it from plausible to used.
//
// Note the factor's range: 10000..110000. Our previous band was 50000-100000, which cannot produce the
// 19208 and 103793 the genuine session carries.

// jsrfPair returns the factor and its derived distance for one post.
func jsrfPair(rng *rand.Rand, stsMs int64) (factor, dis int) {
	factor = int(math.Floor(100000*rng.Float64())) + 10000
	return factor, jsrfDistance(stsMs, factor)
}

// jsrfDistance is the derived half: the 3-D distance between three pairs of 2-digit numbers read out of
// sts*factor. Returns 0 when the product is too short to yield six of them, which no real session hits.
func jsrfDistance(stsMs int64, factor int) int {
	mult := strconv.FormatInt(stsMs*int64(factor), 10)
	step := 2
	if len(mult) >= 18 {
		step = 3
	}
	var d [6]float64
	idx := 0
	for i := 0; i < 6; i++ {
		if idx+2 > len(mult) {
			return 0
		}
		n, err := strconv.Atoi(mult[idx : idx+2])
		if err != nil {
			return 0
		}
		d[i] = float64(n)
		idx += step
	}
	a, e, n := d[0]-d[1], d[2]-d[3], d[4]-d[5]
	return int(math.Sqrt(a*a + e*e + n*n))
}
