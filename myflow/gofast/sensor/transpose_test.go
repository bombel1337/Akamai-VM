package sensor

import "testing"

// TestTransposeAlgorithm locks in the ground-truth from the live-browser capture (_transpose_capture.md):
// the grid shuffle is Fisher–Yates over ":"-split tokens, PRNG = the cipher LCG — i.e. exactly transpose.go.
// We reproduce the forward permutation for a captured (seed -> wire order) sample and require a near-perfect
// match (the few misses are duplicate-value tokens the capture's value-alignment labels ambiguously).
//
// Sample: session P4 (bm_sz num1 3486515), transpose seed 4901746, n=219. perm[i] = canon index now at wire i.
func TestTransposeAlgorithm(t *testing.T) {
	const seed = 4901746
	perm := []int{53, 110, 52, 66, 26, 42, 88, 7, 123, 11, 160, 207, 12, 147, 93, 80, 17, 154, 18, 19, 87, 21, 174, 214, 163, 89, 101, 201, 28, 30, 75, 176, 0, 45, 142, 56, 145, 83, 143, 107, 134, 51, 97, 103, 149, 148, 46, 9, 85, 94, 68, 3, 55, 204, 165, 96, 39, 8, 172, 65, 60, 72, 100, 48, 127, 2, 5, 36, 206, 69, 139, 192, 116, 6, 150, 34, 76, 77, 178, 92, 15, 121, 196, 203, 22, 124, 86, 32, 47, 111, 90, 138, 50, 210, 129, 74, 10, 91, 64, 79, 62, 194, 102, 191, 104, 155, 106, 195, 99, 41, 73, 112, 135, 1, 71, 115, 37, 117, 33, 109, 120, 125, 49, 63, 188, 23, 126, 114, 128, 98, 130, 146, 132, 217, 153, 137, 136, 131, 43, 190, 140, 169, 122, 113, 185, 118, 38, 82, 25, 167, 108, 181, 141, 29, 67, 211, 44, 156, 205, 35, 173, 78, 162, 24, 152, 54, 166, 59, 16, 144, 170, 171, 27, 186, 84, 40, 159, 157, 158, 175, 13, 164, 193, 4, 95, 151, 212, 209, 81, 189, 31, 180, 168, 208, 199, 198, 177, 197, 61, 20, 200, 183, 202, 58, 14, 161, 213, 133, 187, 179, 70, 57, 182, 184, 119, 215, 216, 105, 218}

	n := len(perm)
	// forward FY-LCG (transpose.go variant): idx[i] = original index now at position i.
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	em := seed
	for k := 0; k < n; k++ {
		rw := ((em >> 8) & 65535) % n
		em = advance(em)
		b9 := ((em >> 8) & 65535) % n
		em = advance(em)
		idx[rw], idx[b9] = idx[b9], idx[rw]
	}
	match := 0
	for i := 0; i < n; i++ {
		if idx[i] == perm[i] {
			match++
		}
	}
	// >=200/219 confirms the algorithm; the gap is duplicate-value token labeling in the capture, not error.
	if match < 200 {
		t.Fatalf("transpose algorithm mismatch: %d/%d (expected >=200) — algorithm/PRNG/sep regressed", match, n)
	}
	t.Logf("transpose FY-LCG reproduces captured wire order: %d/%d (sep=\":\", PRNG=cipher LCG)", match, n)
}

// TestBruteSeedFromPairAboveOldBound pins the fix for the bug that made `/sensor` 422 on a live delivery.
//
// bruteSeedFromPair used to stop at 2^23 while bruteTransposeSeedFor had already been widened to 2^24, so
// any delivery whose seed landed in between was unfindable — seed 8551473 was observed live, and 8771719
// sits in sensor/scriptdata_cache.json. The seed is NOT reducible mod 2^23 (transpose consumes the raw
// seed before its first mask), so a too-small bound is a miss, not a slower hit.
func TestBruteSeedFromPairAboveOldBound(t *testing.T) {
	const grid = `{"ver":"x"}:a:bb:ccc:dddd:e:ff:ggg:h:i:jj:kkk:l:mm:n:oo:p:qq:r:ss:t:uu:v`
	for _, want := range []int{8551473, 8771719} {
		if want < 1<<23 {
			t.Fatalf("test seed %d is below the old bound — it would pass without the fix", want)
		}
		post := transpose(grid, ":", want)
		got, ok := bruteSeedFromPair(grid, post)
		if !ok {
			t.Errorf("seed %d: not recovered", want)
			continue
		}
		// A different seed is acceptable only if it produces the identical permutation of this grid;
		// what must never happen is failing to find one at all.
		if got != want && transpose(grid, ":", got) != post {
			t.Errorf("seed %d: recovered %d, which does not reproduce the transposition", want, got)
		}
	}
}
