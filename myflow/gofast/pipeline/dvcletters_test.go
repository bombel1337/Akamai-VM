package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestFindDvcLetters looks for the source of dvc's letters.
//
// dvc is a selection AND an ordering: one capture uses all twelve letters a..l, another omits 'i', another
// omits 'b'. It is deterministic per delivery (identical across repeat captures) but is not a baked
// permutation (nine negatives, including a retry with the DelimitPermTable fix) and not the transpose LCG.
//
// So the letters are produced somewhere. Candidates: an array of single-character strings, or generation
// from char codes (97 + i). Either would anchor the search the way finding `s9[K] = function(){...}`
// anchored the getter work.
func TestFindDvcLetters(t *testing.T) {
	raw, err := os.ReadFile("../sandbox_dump.json")
	if err != nil {
		t.Skip("no capture")
	}
	var cap struct {
		Script string `json:"script"`
		Dvc    string `json:"dvc"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("unusable")
	}
	src, _ := deobfuscate(t, cap.Script)
	if s, err := SimplifyMembers(src); err == nil {
		src = s
	}
	t.Logf("dvc = %q, source %d bytes", cap.Dvc, len(src))

	checks := []struct{ name, re string }{
		{"charCode 97 base", `97\s*\+|\+\s*97\b`},
		{"fromCharCode", `"fromCharCode"|\.fromCharCode`},
		{"array of letters", `\[\s*"[a-l]"\s*,\s*"[a-l]"\s*,\s*"[a-l]"`},
		{"letter run in string", `"[a-l]{6,14}"`},
		{"charAt on letters", `"charAt"`},
	}
	for _, c := range checks {
		ms := regexp.MustCompile(c.re).FindAllStringIndex(src, -1)
		t.Logf("%-22s %d match(es)", c.name, len(ms))
		for i, m := range ms {
			if i >= 3 {
				t.Logf("     (%d more)", len(ms)-3)
				break
			}
			lo, hi := m[0]-120, m[1]+120
			if lo < 0 {
				lo = 0
			}
			if hi > len(src) {
				hi = len(src)
			}
			t.Logf("     @%d  …%s…", m[0], strings.Join(strings.Fields(src[lo:hi]), " "))
		}
	}
}
