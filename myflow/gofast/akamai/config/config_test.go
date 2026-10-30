package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	directRead = regexp.MustCompile(`os\.(?:Getenv|LookupEnv)\("((?:GOFAST_|AKM_|BYPASS_|ROOLINK_)[A-Z0-9_]*)"\)`)
	configRead = regexp.MustCompile(`config\.Get\("([A-Z0-9_]+)"\)`)
)

// TestEveryKnobGoesThroughConfig walks the module's non-test Go files: a knob read straight from os.Getenv, or a
// config.Get of a name this package does not register, fails here instead of at run time.
func TestEveryKnobGoesThroughConfig(t *testing.T) {
	root := filepath.Join("..", "..") // myflow/gofast
	used := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "third_party", "testdata", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range directRead.FindAllStringSubmatch(string(src), -1) {
			t.Errorf("%s reads %s with os.Getenv; use config.Get", path, m[1])
		}
		for _, m := range configRead.FindAllStringSubmatch(string(src), -1) {
			used[m[1]] = true
			if !Known(m[1]) {
				t.Errorf("%s reads unregistered knob %s; add it to config.go", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range All() {
		if !used[k.Name] {
			t.Errorf("knob %s is registered but read by nothing; remove it", k.Name)
		}
	}
}

// TestRedactHidesSecrets: the startup log and the logs table must never carry a password or a key.
func TestRedactHidesSecrets(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"AKM_DB_URL", "postgres://postgres:!pola3@localhost:5432/akm?sslmode=disable", "postgres://postgres:****@localhost:5432/akm?sslmode=disable"},
		{"AKM_DB_URL", "postgres://localhost/akm", "postgres://localhost/akm"},
		{"AKM_ADMIN_TOKEN", "local-admin-token-123", "loca…"},
		{"GOFAST_ADDR", "127.0.0.1:18080", "127.0.0.1:18080"},
	} {
		if got := redact(c.name, c.in); got != c.want {
			t.Errorf("redact(%s, %q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestLoadDotEnvKeepsTheRealEnvironment(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("# comment\nGOFAST_TEST_A=from-file\nexport GOFAST_TEST_B=\"quoted\"\n"), 0o644)
	t.Setenv("GOFAST_TEST_A", "from-env")
	t.Setenv("GOFAST_TEST_B", "")
	os.Unsetenv("GOFAST_TEST_B")
	defer os.Unsetenv("GOFAST_TEST_B")
	if err := LoadDotEnv(p); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("GOFAST_TEST_A"); got != "from-env" {
		t.Errorf("A = %q, the real environment must win", got)
	}
	if got := os.Getenv("GOFAST_TEST_B"); got != "quoted" {
		t.Errorf("B = %q, want quoted", got)
	}
}
