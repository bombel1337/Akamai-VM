package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestCheckCountSeparatesSolvable reports check count against outcome for every capture, to see whether the
// twelve-check shape the model was validated on is distinguishable from the ten-check shape it does not fit.
func TestCheckCountSeparatesSolvable(t *testing.T) {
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
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		s, serr := SolveChecks(cap.Script)
		if serr != nil {
			t.Logf("%-42s SolveChecks failed: %v", filepath.Base(f), serr)
			continue
		}
		got, _, _, derr := s.Din()
		status := "refused"
		if derr == nil {
			status = "resolved"
			if len(cap.Din) == 23 {
				a, _ := json.Marshal(got)
				b, _ := json.Marshal(cap.Din)
				if string(a) == string(b) {
					status = "resolved OK"
				} else {
					status = "resolved WRONG"
				}
			}
		}
		t.Logf("%-42s inline=%-3d nested=%-3d total=%-3d initAssumed=%-5v  %s",
			filepath.Base(f), len(s.Inline), len(s.Nested), len(s.Inline)+len(s.Nested), s.InitAssumed, status)
	}
}
