package pipeline

import (
	"os"
	"regexp"
	"testing"
)

// TestAccumulatorMutationSites lists the RAW-source byte offsets of every accumulator mutation, so a
// debugger can read the accumulator's value trajectory instead of the arithmetic being guessed.
//
// Factoring the observed Z6d (cont.104) shows additive terms applied after multiplications — only 111
// divides 1946357489427 — so the value cannot be reconstructed from the operand multiset alone: the ORDER
// is load-bearing, which is precisely what eight blind searches could never pin down.
//
// Reading the trajectory settles it directly. Break at each site, watch the accumulator, and each op's
// operand and position fall out of consecutive values. Offsets are into the RAW script (the one the
// browser parses), so they can be passed straight to gw_vm as a column on line 1.
func TestAccumulatorMutationSites(t *testing.T) {
	scriptPath := os.Getenv("DIN_SCRIPT")
	if scriptPath == "" {
		scriptPath = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	acc, ok := ExtractIntegrityOps(string(src))
	if !ok {
		t.Fatal("no accumulator identified")
	}
	t.Logf("script %d bytes | accumulator %q", len(src), acc.Name)

	// A mutation site is the accumulator on the LEFT of an assignment. In this delivery family the
	// compound forms are written out as `X = f(X, v)` after obfuscation, so match both shapes.
	name := regexp.QuoteMeta(acc.Name)
	assign := regexp.MustCompile(`\b` + name + `\s*(=|\+=|-=|\*=|/=)`)
	locs := assign.FindAllStringIndex(string(src), -1)
	t.Logf("mutation sites: %d", len(locs))

	for i, l := range locs {
		// Walk back to the enclosing statement start — what a breakpoint must be aimed at.
		st := l[0]
		for st > 0 && src[st-1] != ';' && src[st-1] != '{' && src[st-1] != '}' {
			st--
		}
		end := st + 100
		if end > len(src) {
			end = len(src)
		}
		t.Logf("[%2d] col=%d  %s", i, st, string(src[st:end]))
	}
}
