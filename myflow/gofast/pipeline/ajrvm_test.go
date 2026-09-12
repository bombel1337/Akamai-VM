package pipeline

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestFindAjrProgram locates the VM program that builds `ajr`.
//
// cont.27 established that the digest cannot come from the outer JS: sha256 there has exactly three call
// sites, two hash stable property names and the third hashes performance entries the sandbox realm does
// not have, yet the digest changes every post. So the value is assembled in the VM.
//
// This extracts every VM program in the delivery and reports which ones carry the strings involved in the
// ajr assembly, so the search narrows to a program before any decompilation is attempted.
//
//	GOFAST_SCRIPT=<script.js> go test ./pipeline -run TestFindAjrProgram -v -count=1 -timeout 20m
func TestFindAjrProgram(t *testing.T) {
	path := os.Getenv("GOFAST_SCRIPT")
	if path == "" {
		t.Skip("set GOFAST_SCRIPT to a delivery script")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%v", err)
	}
	progs, perr := VMProgramsFromScript(string(raw))
	if perr != nil {
		t.Fatalf("extract programs: %v", perr)
	}
	t.Logf("delivery carries %d VM program(s)", len(progs))

	// Strings that would sit near the ajr assembly. The field name itself is the strongest signal; the
	// separator and the idle sentinel are corroboration.
	needles := []string{"ajr", "ajt", "|", "-1"}
	for i, p := range progs {
		printable := printableOf(p)
		var hits []string
		for _, n := range needles {
			if strings.Contains(printable, n) {
				hits = append(hits, n)
			}
		}
		if len(hits) > 0 {
			t.Logf("  prog %d: %d bytes, contains %v", i, len(p), hits)
		}
	}

	// Dump each program so the decompiler can be pointed at a specific one.
	if dir := os.Getenv("GOFAST_PROG_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		for i, p := range progs {
			name := fmt.Sprintf("%s/prog%d.bin", dir, i)
			if werr := os.WriteFile(name, p, 0o644); werr != nil {
				t.Errorf("write prog %d: %v", i, werr)
			}
		}
		t.Logf("  wrote %d programs to %s", len(progs), dir)
	}
}

// printableOf returns the ASCII runs in a program, so string constants embedded in it can be searched.
func printableOf(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x20 && c < 0x7f {
			sb.WriteByte(c)
		} else {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}
