package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// deploy-akm.ps1's Get-JsrunHash and jsrunHash must agree, or every deploy warns that its own jsrun\ is stale.
func TestJsrunHashMatchesDeployScript(t *testing.T) {
	ps, err := exec.LookPath("powershell")
	if err != nil {
		t.Skip("no powershell")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "b.js"), []byte("console.log(1)\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.py"), []byte("print(1)\r\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "B.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, "_scratch.js"), []byte("x"), 0o644) // skipped
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)   // skipped
	os.Mkdir(filepath.Join(dir, "node_modules"), 0o755)
	src, err := os.ReadFile("deploy-akm.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(src), "\r", "") // a CRLF checkout (core.autocrlf) is the same script
	i := strings.Index(s, "function Get-JsrunHash")
	j := strings.Index(s[i:], "\n}\n")
	if i < 0 || j < 0 {
		t.Fatal("Get-JsrunHash not found in deploy-akm.ps1")
	}
	fn := strings.ReplaceAll(s[i:i+j+3], "\r", "")
	out, err := exec.Command(ps, "-NoProfile", "-Command", fn+"\nGet-JsrunHash '"+dir+"'").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), jsrunHash(dir); got != want || want == "" {
		t.Fatalf("deploy script %q, Go %q", got, want)
	}
}
