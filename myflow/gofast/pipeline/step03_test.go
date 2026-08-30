package pipeline

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestInlineOperatorsSynthetic pins the transform on the exact idiom the decoder uses: akamai writes its
// XOR as nested calls to operator aliases, and turning that back into arithmetic is what makes the
// decode loop readable (and what re-exposes constants for step 04).
func TestInlineOperatorsSynthetic(t *testing.T) {
	src := `var B4=function(W2,nD){return W2&nD;};` +
		`var Sb=function(YM){return ~YM;};` +
		`var nJ=function(K9,W1){return K9|W1;};` +
		`var out=B4(Sb(B4(a,b)),nJ(a,b));`
	got, n, err := inlineOperatorsCounted(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rewrites=%d\n%s", n, got)
	if n != 4 {
		t.Errorf("rewrote %d calls, want 4 (three B4/Sb/nJ in the XOR plus the inner B4)", n)
	}
	// The XOR identity should now be visible as operators rather than calls.
	for _, want := range []string{"~", "&", "|"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing operator %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "B4(") || strings.Contains(got, "nJ(") || strings.Contains(got, "Sb(") {
		t.Errorf("alias calls survived:\n%s", got)
	}
}

// TestInlineOperatorsConflictingNamesAreLeftAlone guards the safety rule. These scripts reuse identifiers
// across scopes constantly, so a name whose definitions disagree must not be inlined on a guess.
func TestInlineOperatorsConflictingNamesAreLeftAlone(t *testing.T) {
	src := `var F=function(a,b){return a&b;};var F=function(a,b){return a|b;};var z=F(p,q);`
	got, n, err := inlineOperatorsCounted(src)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("rewrote %d calls for a conflicting alias, want 0:\n%s", n, got)
	}
}

// TestInlineOperatorsOnRealScript runs it over a real delivery script — the point being that it finds a
// meaningful number of aliases and rewrites, and does so fast enough to sit on the request path.
func TestInlineOperatorsOnRealScript(t *testing.T) {
	src, err := os.ReadFile("../jsrun/_failed_seed_script.js")
	if err != nil {
		t.Skipf("no delivery script: %v", err)
	}
	start := time.Now()
	out, n, err := inlineOperatorsCounted(string(src))
	took := time.Since(start)
	if err != nil {
		t.Fatalf("inline on real script: %v", err)
	}
	t.Logf("script %d bytes -> %d bytes, %d call sites rewritten, %v", len(src), len(out), n, took)
	if n == 0 {
		t.Error("no operator-alias calls rewritten on a real script — the detector is not matching")
	}
}
