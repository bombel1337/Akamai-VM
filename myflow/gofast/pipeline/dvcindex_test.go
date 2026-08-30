package pipeline

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

// dvcPermutation turns a dvc string like "l+k+g+j+b+e+a+f+h+c+d+" into a permutation.
//
// The letters used are not a..k: the observed set is a,b,c,d,e,f,g,h,j,k,l — 'i' is absent, presumably
// because it reads as a 1. So the rank is taken within the SORTED SET ACTUALLY USED, not within the
// alphabet, which is what makes it come out as a clean 0..n-1 permutation.
func dvcPermutation(dvc string) []int {
	var letters []string
	for _, part := range strings.Split(dvc, "+") {
		if part != "" {
			letters = append(letters, part)
		}
	}
	uniq := append([]string(nil), letters...)
	sort.Strings(uniq)
	rank := map[string]int{}
	for i, u := range uniq {
		rank[u] = i
	}
	out := make([]int, len(letters))
	for i, l := range letters {
		out[i] = rank[l]
	}
	return out
}

func inversePerm(p []int) []int {
	out := make([]int, len(p))
	for i, v := range p {
		if v < 0 || v >= len(p) {
			return nil
		}
		out[v] = i
	}
	return out
}

// TestDvcUsesTheSameSelector asks whether dvc is chosen by the SAME Aq.indexOf(Z6d) index as din.
//
// din = Ht[Aq.indexOf(Z6d)] is confirmed end to end (cont.104). If the dvc tables are baked the same way
// and picked with the same index, then one integer yields BOTH per-delivery constants and cold start needs
// exactly one unknown, not two. cap2 is the test case because it carries a script, a din AND a dvc.
//
// Five earlier attempts at dvc failed (cont.66: not a baked permutation at n=11/12, not a string constant,
// not the transpose LCG, not letter codes in the VM programs). Those searched the WRONG WIDTH and the wrong
// programs; this asks the narrower question the din result now makes answerable.
func TestDvcUsesTheSameSelector(t *testing.T) {
	path := os.Getenv("CAP")
	if path == "" {
		// The wred-sandbox capture: it CLEARS, so its dvc is the clean-path value. cap2's dvc was 11
		// letters with 'i' absent; this one is a full 12 (a..l), so the width is not fixed either.
		path = "../sandbox_dump.json"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no capture at %s", path)
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
		Dvc    string `json:"dvc"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cap.Script == "" || len(cap.Din) != dinPermLen || cap.Dvc == "" {
		t.Skip("capture lacks script/din/dvc")
	}
	dvc := dvcPermutation(cap.Dvc)
	t.Logf("din = %v", cap.Din)
	t.Logf("dvc = %q -> %v (n=%d)", cap.Dvc, dvc, len(dvc))

	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatalf("recover VM programs: %v", err)
	}
	t.Logf("VM programs recovered: %d", len(progs))

	dinIdx, dinProg := -1, -1
	for pi, code := range progs {
		for i, c := range ExtractDinCandidates(code) {
			if equalInts(c, cap.Din) {
				dinIdx, dinProg = i, pi
			}
		}
	}
	if dinIdx < 0 {
		t.Fatalf("din not among any program's candidates — cannot compare selectors")
	}
	t.Logf(">>> din is candidate[%d] in program %d", dinIdx, dinProg)

	// Two readings of the letters are plausible and they disagree, so try both:
	//   rank-in-used-set  l,k,g,j,b,e,a,f,h,c,d -> [10 9 6 8 1 4 0 5 7 2 3]  (clean 0..10)
	//   absolute alphabet a=0..l=11             -> [11 10 6 9 1 4 0 5 7 2 3]  (0..11 with 8 absent)
	// The second is not a permutation of its own length, so it can only match at a wider width where the
	// missing slot is legitimate. Sweep widths rather than assume.
	abs := make([]int, 0, len(dvc))
	for _, part := range strings.Split(cap.Dvc, "+") {
		if part != "" {
			abs = append(abs, int(part[0]-'a'))
		}
	}
	forms := []struct {
		name string
		p    []int
	}{
		{"rank-in-set", dvc},
		{"rank-in-set inverted", inversePerm(dvc)},
		{"absolute-alphabet", abs},
	}

	hit := false
	for _, code := range progs {
		for w := 8; w <= 16; w++ {
			cands := ExtractDinCandidates2(code, w)
			if len(cands) == 0 {
				continue
			}
			for i, c := range cands {
				for _, f := range forms {
					if f.p != nil && equalInts(c, f.p) {
						hit = true
						t.Logf(">>> dvc found: width %d, candidate[%d], form %q", w, i, f.name)
						if i == dinIdx {
							t.Logf("    SAME INDEX as din (%d) — one Z6d yields BOTH constants", dinIdx)
						} else {
							t.Logf("    different index from din (%d vs %d)", i, dinIdx)
						}
					}
				}
			}
		}
	}
	if !hit {
		t.Log("dvc is NOT among the candidates at ANY width 8..16, in any form")
		t.Log("    -> dvc is not a baked permutation table like din; it is built some other way.")
		t.Log("       This is the sixth clean negative for dvc and narrows it further: whatever produces")
		t.Log("       dvc does not use din's Ht/Aq machinery, so solving Z6d does NOT hand us dvc.")
	}
}
