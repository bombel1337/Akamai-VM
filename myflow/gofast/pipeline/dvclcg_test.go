package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDvcFromLCG tests whether dvc is the transpose LCG's permutation at dvc's own width, seeded by one of
// the delivery's known constants.
//
// An earlier attempt recorded "not the transpose LCG under any seed < 2^24" (cont.66), but that predates
// several things now established: the width varies per delivery (11 or 12, and the LETTER SET varies too),
// the correct letter ranking is within the set actually used, and the delivery's seeds are now extracted
// reliably. So the negative is worth re-testing rather than inherited.
//
// Seeds tried are the ones a delivery actually carries: the transpose seed, the cipher seed, and simple
// derivations of each.
func TestDvcFromLCG(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Dvc           string `json:"dvc"`
			TransposeSeed int    `json:"transposeSeed"`
			CipherSeed    int    `json:"cipherSeed"`
			Din           []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Dvc == "" {
			continue
		}
		want := dvcPerm(cap.Dvc)
		inv := inversePerm(want)
		n := len(want)
		t.Logf("%-24s n=%d tSeed=%d cSeed=%d  dvc=%v", p, n, cap.TransposeSeed, cap.CipherSeed, want)

		seeds := map[string]int{
			"transpose":     cap.TransposeSeed,
			"cipher":        cap.CipherSeed,
			"transpose>>8":  cap.TransposeSeed >> 8,
			"cipher>>8":     cap.CipherSeed >> 8,
			"transpose+1":   cap.TransposeSeed + 1,
			"transpose^cip": cap.TransposeSeed ^ cap.CipherSeed,
		}
		hit := false
		for name, s := range seeds {
			if s == 0 {
				continue
			}
			for _, w := range []int{n, n + 1, n - 1} {
				if w < 2 {
					continue
				}
				for _, gen := range []struct {
					label string
					p     []int
				}{
					{"fwd", lcgPermForward(s, w)},
					{"rev", lcgPermReverse(s, w)},
				} {
					if len(gen.p) != n {
						continue
					}
					if equalInts(gen.p, want) {
						t.Logf("  >>> MATCH seed=%s(%d) width=%d %s FORWARD", name, s, w, gen.label)
						hit = true
					}
					if inv != nil && equalInts(gen.p, inv) {
						t.Logf("  >>> MATCH seed=%s(%d) width=%d %s INVERTED", name, s, w, gen.label)
						hit = true
					}
				}
			}
		}
		if !hit {
			t.Logf("  no LCG seed/width combination reproduces dvc")
		}
	}
}
