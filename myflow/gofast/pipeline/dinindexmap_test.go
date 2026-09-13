package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDinIndexMapAcrossCorpus prints, for every capture carrying a recorded din, which Ht candidate is the
// truth and which one the Aq-position mapping selects. If correct deliveries and the failing one disagree
// about the relationship, the mapping is class-specific rather than a constant off-by-one.
func TestDinIndexMapAcrossCorpus(t *testing.T) {
	var files []string
	for _, pat := range []string{"../*.json", "../captures/*.json"} {
		h, _ := filepath.Glob(pat)
		files = append(files, h...)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || len(cap.Din) != 23 {
			continue
		}
		s, serr := SolveChecks(cap.Script)
		if serr != nil {
			continue
		}
		truth, _ := json.Marshal(cap.Din)
		got, _, _, derr := s.Din()
		gotS := "(refused)"
		if derr == nil {
			b, _ := json.Marshal(got)
			gotS = string(b)
		}
		for _, pt := range s.ProgramTables() {
			truthIdx := -1
			for i, c := range pt.Cands {
				b, _ := json.Marshal(c)
				if string(b) == string(truth) {
					truthIdx = i
				}
			}
			chosen := -1
			for i, c := range pt.Cands {
				b, _ := json.Marshal(c)
				if gotS == string(b) {
					chosen = i
				}
			}
			if truthIdx < 0 && chosen < 0 {
				continue
			}
			t.Logf("%-42s cands=%d  truthIdx=%-3d chosenIdx=%-3d  %s",
				filepath.Base(f), len(pt.Cands), truthIdx, chosen,
				map[bool]string{true: "OK", false: "MISMATCH"}[truthIdx == chosen])
		}
	}
}
