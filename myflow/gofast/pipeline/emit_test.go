package pipeline

import (
	"os"
	"testing"
	"time"
)

// TestEmitDeobfuscated runs step03 (inline operators) then step04 (fold constants) over a script and
// writes the result, so the decoder can be read as ordinary code.
func TestEmitDeobfuscated(t *testing.T) {
	in, out := os.Getenv("IN"), os.Getenv("OUT")
	if in == "" || out == "" {
		t.Skip("set IN and OUT")
	}
	src, err := os.ReadFile(in)
	if err != nil {
		t.Skip(err)
	}
	start := time.Now()
	s1, rewrites, err := inlineOperatorsCounted(string(src))
	if err != nil {
		t.Fatalf("step03: %v", err)
	}
	s2, known, changed, err := foldConstantsCounted(s1)
	if err != nil {
		t.Fatalf("step04: %v", err)
	}
	if err := os.WriteFile(out, []byte(s2), 0644); err != nil {
		t.Fatal(err)
	}
	t.Logf("step03: %d operator calls inlined", rewrites)
	t.Logf("step04: %d constants known, %d nodes folded", known, changed)
	t.Logf("%d -> %d bytes in %v", len(src), len(s2), time.Since(start))
}
