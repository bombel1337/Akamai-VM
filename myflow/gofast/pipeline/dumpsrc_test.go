package pipeline

import (
	"os"
	"testing"
)

// TestDumpDeobfuscated writes the deobfuscated delivery to disk so it can be searched directly. The
// numeric-table extractor only reports tables it recognises; a constant sitting in the source as a
// literal would not appear there.
//
//	GOFAST_SCRIPT=<script.js> GOFAST_DUMP_OUT=<out.js> go test ./pipeline -run TestDumpDeobfuscated -v
func TestDumpDeobfuscated(t *testing.T) {
	path, out := os.Getenv("GOFAST_SCRIPT"), os.Getenv("GOFAST_DUMP_OUT")
	if path == "" || out == "" {
		t.Skip("set GOFAST_SCRIPT and GOFAST_DUMP_OUT")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%v", err)
	}
	src, _, derr := Deobfuscate(string(raw))
	if derr != nil {
		t.Fatalf("deobfuscate: %v", derr)
	}
	if werr := os.WriteFile(out, []byte(src), 0o644); werr != nil {
		t.Fatalf("write: %v", werr)
	}
	t.Logf("wrote %d bytes -> %s", len(src), out)
}
