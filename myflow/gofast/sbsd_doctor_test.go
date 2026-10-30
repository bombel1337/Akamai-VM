package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The server zips a learned build's folder; `sbsd pull` unpacks it into the same place on this machine.
func TestSbsdBundlePullRoundTrip(t *testing.T) {
	server, local := t.TempDir(), t.TempDir()
	const id = "0123456789ab"
	src := filepath.Join(server, "learned", id)
	os.MkdirAll(filepath.Join(src, "doctor"), 0o755) // a scratch folder: not part of the bundle
	os.WriteFile(filepath.Join(src, "script.js"), []byte("(function x(){}())"), 0o644)
	os.WriteFile(filepath.Join(src, "meta.json"), []byte(`{"scriptUrl":"https://www.zalando.pl/a?v=1"}`), 0o644)

	srv := httptest.NewServer(sbsdBundleHandler(func(id string) string { return filepath.Join(server, "learned", id) }))
	defer srv.Close()
	if r, _ := http.Get(srv.URL + "/debug/sbsd/../../x.zip"); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("a path that is no build id: HTTP %d", r.StatusCode)
	}
	if r, _ := http.Get(srv.URL + "/debug/sbsd/ffffffffffff.zip"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown build: HTTP %d", r.StatusCode)
	}

	t.Setenv("GOFAST_SBSD_STATIC_DIR", local)
	if err := sbsdPull(srv.URL, id); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"script.js", "meta.json"} {
		want, _ := os.ReadFile(filepath.Join(src, f))
		got, err := os.ReadFile(filepath.Join(local, "learned", id, f))
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s: %q, %v", f, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(local, "learned", id, "doctor")); err == nil {
		t.Fatal("the doctor's scratch folder was bundled")
	}
}
