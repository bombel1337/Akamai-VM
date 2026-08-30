package pipeline

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestDumpDivisionSites prints the accumulator's division checks from SIMPLIFIED source, to settle two
// things that the measured trajectory constrains but does not name:
//
//  1. The ROUNDING function. 333 -> 193 implies 333/1.73 = 192.485 rounded UP; Math.round gives 192, so it
//     is probably Math.ceil. Every reconstruction so far assumed round.
//  2. The RZ DIVISOR. The divisor is a function-call result, not a table entry, which is why the branch
//     enumeration (cont.113) had two divisions with no operand and could not land on any Aq value.
//
// SimplifyMembers resolves the string-cipher lookups, so both the method name and the divisor's source
// should be readable without a debugger.
func TestDumpDivisionSites(t *testing.T) {
	path := os.Getenv("DIN_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	src, acc := deobfuscate(t, string(raw))
	if s, err := SimplifyMembers(src); err == nil {
		src = s
	} else {
		t.Logf("SimplifyMembers failed: %v", err)
	}
	t.Logf("accumulator %q, simplified source %d bytes", acc, len(src))

	// Any assignment to the accumulator whose right-hand side divides the accumulator.
	div := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*[^;]{0,400}?` + regexp.QuoteMeta(acc) + `\s*/\s*[^;]{1,160}?;`)
	locs := div.FindAllStringIndex(src, -1)
	t.Logf("division sites: %d", len(locs))
	for i, l := range locs {
		stmt := strings.Join(strings.Fields(src[l[0]:l[1]]), " ")
		if len(stmt) > 260 {
			stmt = stmt[:260] + "…"
		}
		t.Logf("[%2d] off=%7d  %s", i, l[0], stmt)
	}

	// Resolve every table-indexed divisor. The measured trajectory (cont.108) needs ~1.7254 and ~1.6638,
	// so the fractional entries are the ones to look for.
	// Search EVERY numeric table for the referenced indices — the divisor's table is not necessarily the
	// best-scoring one, and reading the wrong table is indistinguishable from the value not existing.
	if tables, _, ok := ExtractNumberTablesFloat(string(src)); ok {
		t.Logf("numeric tables: %d (lengths %v)", len(tables), tableLens(tables))
		for _, want := range []int{49, 55, 56, 60} {
			for ti, tab := range tables {
				if want < len(tab) && !isNaN(tab[want]) {
					t.Logf("  table[%d][%d] = %v", ti, want, tab[want])
				}
			}
		}
		var frac []string
		for ti, tab := range tables {
			for i, v := range tab {
				if !isNaN(v) && v != float64(int64(v)) {
					frac = append(frac, "t"+itoa(ti)+"["+itoa(i)+"]="+ftoa(v))
				}
			}
		}
		t.Logf("ALL fractional entries across tables: %s", strings.Join(frac, "  "))
	}

	if table, _, ok := ExtractNumberTableFloat(string(src)); ok {
		idxRe := regexp.MustCompile(`/\s*[A-Za-z0-9_$]+\[(\d+)\]`)
		seenIdx := map[string]bool{}
		for _, l := range locs {
			for _, m := range idxRe.FindAllStringSubmatch(src[l[0]:l[1]], -1) {
				if seenIdx[m[1]] {
					continue
				}
				seenIdx[m[1]] = true
				i := 0
				for _, c := range m[1] {
					i = i*10 + int(c-'0')
				}
				if i >= 0 && i < len(table) {
					t.Logf("divisor table[%d] = %v", i, table[i])
				}
			}
		}
		// All fractional entries, since the RZ calls likely return one of these too.
		var frac []string
		for i, v := range table {
			if v != float64(int64(v)) {
				frac = append(frac, strings.TrimSpace(strings.Join([]string{"[", itoa(i), "]=", ftoa(v)}, "")))
			}
		}
		t.Logf("fractional table entries: %s", strings.Join(frac, "  "))
	}

	// Which Math method is used anywhere near the accumulator? Report the distinct names seen.
	meth := regexp.MustCompile(`\["(round|ceil|floor|trunc|abs|max|min)"\]`)
	seen := map[string]int{}
	for _, l := range locs {
		lo := l[0] - 200
		if lo < 0 {
			lo = 0
		}
		for _, m := range meth.FindAllStringSubmatch(src[lo:l[1]], -1) {
			seen[m[1]]++
		}
	}
	if len(seen) == 0 {
		t.Log("no rounding method name resolved near the division sites")
	}
	for k, v := range seen {
		t.Logf("rounding method %q seen %d time(s) at division sites", k, v)
	}
}

func itoa(i int) string     { return strconv.Itoa(i) }
func ftoa(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
func isNaN(f float64) bool  { return math.IsNaN(f) }

func tableLens(ts [][]float64) []int {
	out := make([]int, len(ts))
	for i, t := range ts {
		out[i] = len(t)
	}
	return out
}
