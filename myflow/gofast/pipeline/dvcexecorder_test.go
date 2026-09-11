package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// dvcexecorder_test.go pins the nested-check execution order against every capture that recorded a real dvc.
//
// The recorded dvc IS the answer: it is the checks' letters in execution order, so inverting it through
// the letter map recovers the true permutation exactly, with no browser, no breakpoints and no fitting.
// That makes this a genuine oracle rather than a snapshot of what the code currently does — which is
// what caught the count-based table: it was consistent with the three deliveries it was measured on and
// wrong on two of the three it was not.
//
// A delivery that stops classifying should be REPORTED here, not accommodated. The next obfuscation
// change will most likely alter a call-site shape, and the fix is to add or adjust a checkRole with the
// new shape's literal text quoted, not to weaken the distinctness requirement in nestedExecOrder.

type dvcOrderCapture struct {
	Script string `json:"script"`
	Dvc    string `json:"dvc"`
}

// loadDvcCaptures finds every capture carrying both a script and a recorded dvc, de-duplicated by dvc
// (several dumps are repeat sessions against one delivery).
func loadDvcCaptures(t *testing.T) map[string]dvcOrderCapture {
	t.Helper()
	out := map[string]dvcOrderCapture{}
	seen := map[string]bool{}
	var files []string
	for _, pat := range []string{"../*.json", "../captures/*.json"} {
		hits, _ := filepath.Glob(pat)
		files = append(files, hits...)
	}
	sort.Strings(files)
	for _, p := range files {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c dvcOrderCapture
		if json.Unmarshal(raw, &c) != nil || c.Script == "" || c.Dvc == "" || seen[c.Dvc] {
			continue
		}
		seen[c.Dvc] = true
		out[filepath.Base(p)] = c
	}
	return out
}

// dvcLetters splits a dvc token into its letters in execution order.
func dvcLetters(dvc string) []string {
	var out []string
	for _, part := range strings.Split(dvc, "+") {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// TestNestedExecOrderMatchesRecordedDvc inverts each capture's recorded dvc into the true nested order
// and requires nestedExecOrder to reproduce it.
func TestNestedExecOrderMatchesRecordedDvc(t *testing.T) {
	if testing.Short() {
		t.Skip("deobfuscating each delivery is seconds of AST work")
	}
	caps := loadDvcCaptures(t)
	if len(caps) == 0 {
		t.Skip("no captures with a recorded dvc")
	}

	names := make([]string, 0, len(caps))
	for n := range caps {
		names = append(names, n)
	}
	sort.Strings(names)

	resolved := 0
	for _, name := range names {
		c := caps[name]
		s, err := SolveChecks(c.Script)
		if err != nil {
			t.Logf("%-20s SolveChecks refused: %v", name, err)
			continue
		}

		// The truth: which nested check each dvc letter belongs to, in the order the letters appear.
		letterOf := map[string]int{}
		for i, ck := range s.Nested {
			for _, a := range ck.Arms {
				if l, ok := dvcLetterOf[formatOperand(a)]; ok {
					letterOf[l] = i
				}
			}
		}
		var want []int
		for _, l := range dvcLetters(c.Dvc) {
			if i, ok := letterOf[l]; ok {
				want = append(want, i)
			}
		}
		if len(want) != len(s.Nested) {
			t.Logf("%-20s recorded dvc covers %d of %d nested checks; no oracle here",
				name, len(want), len(s.Nested))
			continue
		}

		got, ok := nestedExecOrder(s)
		if !ok {
			t.Errorf("%-20s nestedExecOrder refused; true order is %v. A delivery whose call-site shapes "+
				"changed needs a checkRole added, not the rule relaxed", name, want)
			continue
		}
		if !equalInts(got, want) {
			t.Errorf("%-20s nestedExecOrder = %v, true order from the recorded dvc = %v", name, got, want)
			for index, check := range s.Nested {
				role, evidence, classified := classifyCheckRole(s.Src, check.Pos)
				t.Logf("  nested%d arms=%v role=%d classified=%t: %s", index, check.Arms, role, classified, evidence)
				if evidence.Owner == "" {
					continue
				}
				for at := 0; at < len(s.Src); {
					pos := indexFrom(s.Src, evidence.Owner, at)
					if pos < 0 {
						break
					}
					at = pos + len(evidence.Owner)
					if pos > 0 && isIdentByte(s.Src[pos-1]) || at < len(s.Src) && isIdentByte(s.Src[at]) {
						continue
					}
					t.Logf("    at %d: %s", pos, strings.Join(strings.Fields(s.Src[max(0, pos-80):min(len(s.Src), at+100)]), " "))
				}
			}
			continue
		}
		resolved++
		t.Logf("%-20s order %v  (%d nested, %d inline)", name, got, len(s.Nested), len(s.Inline))
	}
	t.Logf("nested order reproduced on %d of %d deliveries", resolved, len(caps))
}

// TestPredictDvcMatchesRecorded is the end-to-end statement: the whole static path reproduces each
// delivery's dvc byte for byte, or refuses. A MISMATCH fails; a refusal is reported and tolerated,
// because refusing costs a 422 while a wrong dvc burns the session silently.
func TestPredictDvcMatchesRecorded(t *testing.T) {
	if testing.Short() {
		t.Skip("deobfuscating each delivery is seconds of AST work")
	}
	caps := loadDvcCaptures(t)
	if len(caps) == 0 {
		t.Skip("no captures with a recorded dvc")
	}
	names := make([]string, 0, len(caps))
	for n := range caps {
		names = append(names, n)
	}
	sort.Strings(names)

	ok := 0
	for _, name := range names {
		c := caps[name]
		got, cands, err := PredictDvc(c.Script)
		switch {
		case err != nil:
			t.Logf("%-20s refused: %v", name, err)
		case got == "":
			t.Logf("%-20s ambiguous, %d candidates (want %q)", name, len(cands), c.Dvc)
		case got != c.Dvc:
			t.Errorf("%-20s dvc = %q, want %q", name, got, c.Dvc)
		default:
			ok++
			t.Logf("%-20s dvc %q", name, got)
		}
	}
	t.Logf("dvc reproduced on %d of %d deliveries", ok, len(caps))
}
