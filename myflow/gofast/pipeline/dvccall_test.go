package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestDvcCallSiteOrder tests whether the nested checks run in the order their enclosing functions are
// CALLED, rather than the order those functions are defined.
//
// cont.130 reproduces dvc byte-for-byte but leaves several orderings that satisfy the arithmetic
// identically (commuting operations). Definition order is not the tie-break: ranking each correct
// ordering's nested source positions gives 4,5,1,2,6,3 on two deliveries but 4,1,2,5,3 on another.
//
// The nested checks sit in functions that close over the accumulator and are invoked afterwards, so the
// call site is the thing that actually sequences them. For each check this finds the enclosing
// `var NAME = function` and then where NAME is invoked.
func TestDvcCallSiteOrder(t *testing.T) {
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
		orders := solvedOrdersDetailed(t, cap.Script, 400)
		if len(orders) == 0 {
			continue
		}
		src, _ := deobfuscate(t, cap.Script)

		// Enclosing function name for a source position: the nearest preceding `var NAME = function`
		// or `function NAME(`.
		declRe := regexp.MustCompile(`(?:var\s+([A-Za-z_$][A-Za-z0-9_$]{1,6})\s*=\s*function|function\s+([A-Za-z_$][A-Za-z0-9_$]{1,6})\s*\()`)
		decls := declRe.FindAllStringSubmatchIndex(src, -1)
		enclosing := func(pos int) (string, int) {
			name, at := "", -1
			for _, d := range decls {
				if d[0] > pos {
					break
				}
				n := ""
				if d[2] >= 0 {
					n = src[d[2]:d[3]]
				} else if d[4] >= 0 {
					n = src[d[4]:d[5]]
				}
				if n != "" {
					name, at = n, d[0]
				}
			}
			return name, at
		}
		// First invocation of NAME that is not its own definition.
		callAt := func(name string, defAt int) int {
			if name == "" {
				return -1
			}
			re := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\s*\(\s*\)`)
			for _, m := range re.FindAllStringIndex(src, -1) {
				if m[0] != defAt {
					return m[0]
				}
			}
			return -1
		}

		t.Logf("=== %s  want %s", p, cap.Dvc)
		for i, ord := range orders {
			var sb strings.Builder
			ok := true
			var calls []int
			for _, s := range ord {
				l, have := dvcLetterOf[strconv.FormatFloat(s.Arm, 'g', -1, 64)]
				if !have {
					ok = false
					break
				}
				sb.WriteString(l)
				sb.WriteString("+")
				if s.Nested {
					n, at := enclosing(s.Pos)
					calls = append(calls, callAt(n, at))
				}
			}
			if !ok {
				continue
			}
			asc := true
			for k := 1; k < len(calls); k++ {
				if calls[k] < 0 || calls[k-1] < 0 || calls[k] < calls[k-1] {
					asc = false
				}
			}
			mark := "   "
			if sb.String() == cap.Dvc {
				mark = ">>>"
			}
			t.Logf(" %s [%d] %-28s callAscending=%-5v calls=%v", mark, i, sb.String(), asc, calls)
			if i >= 7 {
				break
			}
		}
	}
}
