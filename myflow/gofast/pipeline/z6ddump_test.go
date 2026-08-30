package pipeline

import (
	"regexp"
	"testing"
)

// TestDumpPlainAssignments prints the accumulator's NON-compound assignment sites from deobfuscated
// source, with context.
//
// The compound sites (`ACC *= 123`) extract cleanly, but the division checks assign through a rounding
// call and are being missed. Rather than keep guessing at a regex, look at the actual text.
func TestDumpPlainAssignments(t *testing.T) {
	src, acc, _ := loadDeobfuscated(t)
	// A plain `=` that is NOT part of ==, ===, >=, <=, !=, or a compound op.
	plain := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=[^=]`)
	locs := plain.FindAllStringIndex(src, -1)
	t.Logf("plain assignment sites: %d", len(locs))
	for i, l := range locs {
		end := l[0] + 260
		if end > len(src) {
			end = len(src)
		}
		t.Logf("[%2d] off=%7d\n     %s", i, l[0], src[l[0]:end])
	}
}
