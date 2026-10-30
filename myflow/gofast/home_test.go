package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestServeHomeFromEnvFile: a relative GOFAST_HOME in a .env is taken from the .env's own folder, so the hosted
// folder works whatever pm2's working folder is.
func TestServeHomeFromEnvFile(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	if err := os.MkdirAll(filepath.Join(data, "jsrun"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(root, ".env")
	t.Setenv("GOFAST_HOME", "data")
	got, err := serveHome(env)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.Abs(data); got != want {
		t.Errorf("home = %s, want %s", got, want)
	}
	t.Setenv("GOFAST_HOME", "missing")
	if _, err := serveHome(env); err == nil {
		t.Error("a GOFAST_HOME that is not a folder must stop serve")
	}
}

// TestServeHomeDefaultsToTheWorkingFolderUnderGoRun keeps `go run . serve` from the repo folder working as before.
func TestServeHomeDefaultsToTheWorkingFolderUnderGoRun(t *testing.T) {
	t.Setenv("GOFAST_HOME", "")
	got, err := serveHome("")
	if err != nil {
		t.Fatal(err)
	}
	if wd, _ := os.Getwd(); got != wd {
		t.Errorf("home = %s, want the working folder %s", got, wd)
	}
}
