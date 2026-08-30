package pipeline

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

// dvcPerm turns "b+a+i+e+j+l+f+k+d+c+h+g+" into a permutation, ranking each letter within the SET ACTUALLY
// USED. Width varies per delivery: 12 letters (a..l) in one capture, 11 in another with 'i' absent.
func dvcPerm(dvc string) []int {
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

// TestDvcAgainstDelimitedTables retries dvc with the delimitation fix that solved din.
//
// Every previous dvc search (seven negatives) used ExtractDinCandidates2, which scans all 256 bytes as the
// push opcode with sliding windows — the exact defect that made Ht's candidate count vary 5/6/7 and shifted
// every index (cont.116). DelimitPermTable keeps only tables read under a single opcode, non-overlapping.
// If dvc is a baked permutation table after all, the old scan could have been reporting it as absent.
//
// Both VM programs are searched at every plausible width: the din tables live in one program, and the other
// carries no 23-permutations, so dvc — if baked — would be there.
func TestDvcAgainstDelimitedTables(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Dvc    string `json:"dvc"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || cap.Dvc == "" {
			continue
		}
		want := dvcPerm(cap.Dvc)
		inv := inversePerm(want)
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil {
			continue
		}
		t.Logf("%-24s dvc=%q -> %v (n=%d), programs=%d", p, cap.Dvc, want, len(want), len(progs))

		found := false
		for pi, code := range progs {
			for w := 8; w <= 16; w++ {
				hits := DelimitPermTable(code, w)
				if len(hits) == 0 {
					continue
				}
				// Same two reversals as Ht: each table is built LIFO and the outer MKARRAY reverses.
				cands := make([][]int, 0, len(hits))
				for i := len(hits) - 1; i >= 0; i-- {
					pv := hits[i].Vals
					r := make([]int, len(pv))
					for j, v := range pv {
						r[len(pv)-1-j] = v
					}
					cands = append(cands, r)
				}
				for i, cd := range cands {
					switch {
					case equalInts(cd, want):
						t.Logf("  >>> dvc FOUND: program %d, width %d, candidate[%d] of %d (forward)", pi, w, i, len(cands))
						found = true
					case inv != nil && equalInts(cd, inv):
						t.Logf("  >>> dvc FOUND: program %d, width %d, candidate[%d] of %d (INVERTED)", pi, w, i, len(cands))
						found = true
					}
				}
				if w == len(want) {
					t.Logf("     program %d width %d: %d delimited tables (dvc's own width)", pi, w, len(cands))
				}
			}
		}
		if !found {
			t.Logf("  dvc not among the delimited tables of either program at any width 8..16")
		}
	}
}
