package pipeline

import (
	"encoding/json"
	"os"
	"sort"
	"testing"
)

// TestDvcFromDin tests whether dvc is derived from din.
//
// The sizes invite it: din permutes 23 fields, dvc has 11 or 12 letters, and 11 + 12 = 23. If dvc were a
// projection of din — a half of it, or the rank order of a half — that would explain both the varying width
// AND the varying letter set, which no other model has.
//
// Relations tried, each forward and inverted:
//   - din's first n entries, ranked among themselves
//   - din's last n entries, ranked among themselves
//   - the positions in din of values < n
//   - din restricted to even/odd positions
func TestDvcFromDin(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Din []int  `json:"din"`
			Dvc string `json:"dvc"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Dvc == "" || len(cap.Din) != dinPermLen {
			continue
		}
		want := dvcPerm(cap.Dvc)
		n := len(want)
		inv := inversePerm(want)
		t.Logf("%-24s n=%2d dvc=%v", p, n, want)

		// rank ranks a slice's values among themselves, giving a 0..len-1 permutation.
		rank := func(in []int) []int {
			idx := make([]int, len(in))
			for i := range idx {
				idx[i] = i
			}
			sort.Slice(idx, func(a, b int) bool { return in[idx[a]] < in[idx[b]] })
			out := make([]int, len(in))
			for r, i := range idx {
				out[i] = r
			}
			return out
		}
		var evens, odds []int
		for i, v := range cap.Din {
			if i%2 == 0 {
				evens = append(evens, v)
			} else {
				odds = append(odds, v)
			}
		}
		var lowPos []int
		for i, v := range cap.Din {
			if v < n {
				lowPos = append(lowPos, i)
			}
		}
		cands := map[string][]int{
			"first-n ranked": rank(cap.Din[:n]),
			"last-n ranked":  rank(cap.Din[len(cap.Din)-n:]),
			"evens ranked":   rank(evens),
			"odds ranked":    rank(odds),
			"pos of v<n":     rank(lowPos),
		}
		hit := false
		for name, c := range cands {
			if len(c) != n {
				continue
			}
			if equalInts(c, want) {
				t.Logf("  >>> MATCH %s (forward)", name)
				hit = true
			}
			if inv != nil && equalInts(c, inv) {
				t.Logf("  >>> MATCH %s (inverted)", name)
				hit = true
			}
		}
		if !hit {
			t.Logf("  no din-derived relation reproduces dvc")
		}
	}
}
