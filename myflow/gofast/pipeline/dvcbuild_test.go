package pipeline

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDumpDvcBuilder prints every append to the dvc string accumulator, with the guard around it.
//
// cont.127 found the builder: dvc is not a table or a permutation function but a STRING accumulated by a
// long run of appends —
//
//	YU3 = YU3 + "<letter>";
//	YU3 = YU3 + "+";
//
// which explains every property that made dvc hard to place. The letter SET varies because appends are
// conditional; the ORDER varies because the statement order is randomised per delivery; it is not a baked
// permutation because it is built by straight-line code; and it is deterministic per delivery because that
// code is fixed once the delivery is served.
//
// Structurally this is the same shape as the Z6d integrity checks — guarded mutations of an accumulator —
// so the AST machinery built for those should transfer.
func TestDumpDvcBuilder(t *testing.T) {
	path := os.Getenv("DVC_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/dvc.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	src, _ := deobfuscate(t, string(raw))
	// Deliberately WITHOUT SimplifyMembers: it resolves some of these letter appends to the wrong string
	// ("sort", "Boolean", "Math"), so the raw table lookups are what need inspecting.
	if os.Getenv("DVC_SIMPLIFY") != "" {
		if s, err := SimplifyMembers(src); err == nil {
			src = s
		}
	}

	// Identify the accumulator: the variable appearing most often in `X = X + …` string appends.
	// RE2 has no backreferences, so match two identifiers and compare them here.
	appendRe := regexp.MustCompile(`\b([A-Za-z_$][A-Za-z0-9_$]{1,6})\s*=\s*([A-Za-z_$][A-Za-z0-9_$]{1,6})\s*\+\s*`)
	counts := map[string]int{}
	for _, m := range appendRe.FindAllStringSubmatch(src, -1) {
		if m[1] == m[2] {
			counts[m[1]]++
		}
	}
	best, bestN := "", 0
	for k, v := range counts {
		if v > bestN {
			best, bestN = k, v
		}
	}
	if best == "" {
		t.Skip("no string accumulator found")
	}
	t.Logf("dvc accumulator: %q with %d appends", best, bestN)

	// Every append, in source order, with a little context so the guard is visible.
	one := regexp.MustCompile(`\b` + regexp.QuoteMeta(best) + `\s*=\s*` + regexp.QuoteMeta(best) + `\s*\+\s*[^;]{1,120};`)
	locs := one.FindAllStringIndex(src, -1)
	t.Logf("appends: %d", len(locs))
	for i, l := range locs {
		if i >= 24 {
			t.Logf("  (%d more)", len(locs)-24)
			break
		}
		lo := l[0] - 150
		if lo < 0 {
			lo = 0
		}
		t.Logf("[%2d] @%d  …%s", i, l[0], strings.Join(strings.Fields(src[lo:l[1]]), " "))
	}
}
