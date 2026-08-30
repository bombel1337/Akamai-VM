package pipeline

import (
	"os"
	"testing"
	"time"

	"github.com/t14raptor/go-fast/parser"
)

// TestParseRealDeliveryScript is the feasibility gate for doing the constant/scope work in Go rather
// than in throwaway Node tooling: can the vendored parser handle a real 537 KB akamai delivery script,
// and how long does it take? Everything downstream (scope-aware binding resolution, constant folding)
// depends on this answering yes.
func TestParseRealDeliveryScript(t *testing.T) {
	src, err := os.ReadFile("../jsrun/_failed_seed_script.js")
	if err != nil {
		t.Skipf("no delivery script to parse: %v", err)
	}
	t.Logf("script: %d bytes", len(src))
	start := time.Now()
	prog, err := parser.ParseFile(string(src))
	took := time.Since(start)
	if err != nil {
		t.Fatalf("parse failed after %v: %v", took, err)
	}
	if prog == nil || prog.Body == nil {
		t.Fatal("parsed to an empty program")
	}
	t.Logf("parsed OK in %v, %d top-level statements", took, len(prog.Body))
}
