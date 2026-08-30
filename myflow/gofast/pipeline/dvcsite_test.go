package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestFindDvcConstruction looks for where dvc is BUILT, rather than searching for it as a baked table.
//
// Eight negatives now say dvc is not a baked permutation — including a retry with DelimitPermTable, the
// fix that solved din's candidate extraction. Two further facts narrow it:
//
//   - dvc is IDENTICAL across repeat captures of the same delivery, so it is deterministic and derivable,
//     not random or session-dependent;
//   - the LETTER SET varies, not just the order (one capture omits 'i', another 'b', two use all twelve),
//     so it is a selection as well as a permutation.
//
// Its runtime form is letters joined by '+' with a trailing separator ("b+a+i+..."), so the construction
// should be a join or an accumulating concatenation in a loop.
func TestFindDvcConstruction(t *testing.T) {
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
	t.Logf("dvc = %q, simplified source %d bytes", cap.Dvc, len(src))

	// The `"+"` literal turned up inside one function; print its whole body — that is the dvc builder.
	if m := regexp.MustCompile(`=\s*"\+"\s*;`).FindStringIndex(src); m != nil {
		// Walk back to the enclosing `function` keyword, then forward a generous window.
		lo := m[0]
		for k := m[0]; k > m[0]-4000 && k > 0; k-- {
			if strings.HasPrefix(src[k:], "function ") {
				lo = k
				break
			}
		}
		hi := lo + 2600
		if hi > len(src) {
			hi = len(src)
		}
		t.Logf("=== enclosing function @%d ===\n%s", lo, src[lo:hi])
	}

	// Any join on "+" — the most direct way such a string is produced.
	for _, pat := range []struct{ name, re string }{
		{`join("+")`, `\[\s*"join"\s*\]\s*\(\s*"\+"\s*\)|\.join\(\s*"\+"\s*\)`},
		{`concat "+"`, `\+=\s*[A-Za-z0-9_$\[\]().]{1,30}\s*\+\s*"\+"`},
		{`literal "+"`, `=\s*"\+"\s*;`},
		{`push then join`, `\[\s*"push"\s*\]\s*\([^)]{0,40}\)[^;]{0,80}"join"`},
	} {
		re := regexp.MustCompile(pat.re)
		ms := re.FindAllStringIndex(src, -1)
		t.Logf("%-16s %d match(es)", pat.name, len(ms))
		for i, m := range ms {
			if i >= 4 {
				t.Logf("     (%d more)", len(ms)-4)
				break
			}
			lo, hi := m[0]-140, m[1]+140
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
