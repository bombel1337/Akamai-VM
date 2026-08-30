package pipeline

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestFindDvcJoin looks for where a short array becomes a separator-joined string.
//
// dvc's runtime form is letters joined by '+' with a trailing separator. The separator is NOT a source
// literal (cont.126 — the only `"+"` in the script belongs to the regenerator runtime), so it is decoded
// from the string cipher. The JOIN itself, however, has to be there.
//
// This runs on the script the live page was actually executing, deobfuscated and member-simplified.
func TestFindDvcJoin(t *testing.T) {
	path := os.Getenv("DVC_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/dvc.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	src, acc := deobfuscate(t, string(raw))
	if s, err := SimplifyMembers(src); err == nil {
		src = s
	}
	t.Logf("script %d bytes, accumulator %q, simplified %d bytes", len(raw), acc, len(src))

	// The field-registration list pairs a sensor field name with its value expression. Print the dvc entry
	// with a wide window: that expression is what produces the string.
	if m := regexp.MustCompile(`\[\s*"dvc"\s*,`).FindStringIndex(src); m != nil {
		lo, hi := m[0]-900, m[0]+900
		if lo < 0 {
			lo = 0
		}
		if hi > len(src) {
			hi = len(src)
		}
		t.Logf("=== dvc registration @%d ===\n%s", m[0], strings.Join(strings.Fields(src[lo:hi]), " "))
	}

	// dvc = "" .concat(A, sep) .concat(B, sep) .concat(C) — three parts. Find how each is built.
	if m := regexp.MustCompile(`(?s)\[\s*"dvc"\s*,.{0,400}`).FindString(src); m != "" {
		ids := regexp.MustCompile(`\]\s*\(\s*([A-Za-z_$][A-Za-z0-9_$]{1,6})\s*[,)]`).FindAllStringSubmatch(m, -1)
		seen := map[string]bool{}
		for _, id := range ids {
			name := id[1]
			if seen[name] || name == "null" {
				continue
			}
			seen[name] = true
			t.Logf("--- dvc part %q ---", name)
			// Assignments to it, anywhere in the script.
			asg := regexp.MustCompile(`(?:var\s+)?\b` + regexp.QuoteMeta(name) + `\s*(?:=|\+=)\s*[^;]{1,180};`)
			hits := asg.FindAllString(src, -1)
			for i, h := range hits {
				if i >= 6 {
					t.Logf("      (%d more assignments)", len(hits)-6)
					break
				}
				t.Logf("      %s", strings.Join(strings.Fields(h), " "))
			}
			if len(hits) == 0 {
				t.Logf("      (no direct assignment found)")
			}
		}
	}

	for _, c := range []struct{ name, re string }{
		{`["join"](x)`, `\[\s*"join"\s*\]\s*\(`},
		{`.join(`, `\.join\s*\(`},
		{`sort()`, `\[\s*"sort"\s*\]\s*\(|\.sort\s*\(`},
		{`"dvc" literal`, `"dvc"`},
	} {
		ms := regexp.MustCompile(c.re).FindAllStringIndex(src, -1)
		t.Logf("%-16s %d match(es)", c.name, len(ms))
		for i, m := range ms {
			if i >= 5 {
				t.Logf("     (%d more)", len(ms)-5)
				break
			}
			lo, hi := m[0]-170, m[1]+170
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
