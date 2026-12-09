package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gofast/sbsd"
)

// TestSbsdLearnStatic3ee9 learns stored build 3ee9 from its script alone, with its own template excluded as a donor,
// and checks what does not depend on the device: the constants, the 120 names in the template's order, the ver signal
// and the 3 rotating VM tests on both pages. Then a level-1 body is made from it and decodes back. Needs node and python
// with numpy/scipy/@babel (jsrun/); ~10 s.
func TestSbsdLearnStatic3ee9(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node and python")
	}
	for _, tool := range []string{"node", sbsdPython()} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not found")
		}
	}
	const id = "3ee9ac728d6f"
	script, err := os.ReadFile(filepath.Join("captures", "sbsd", "builds", id+".js"))
	if err != nil {
		t.Skip("no script: " + err.Error())
	}
	st, err := sbsd.OpenStore("sbsd_builds.json")
	if err != nil {
		t.Fatal(err)
	}
	real, ok := st.Get(id)
	if !ok {
		t.Skip("build not in the store")
	}
	// a private copy of the donor cache, so the learned read does not land in the repo's
	dir := t.TempDir()
	copyDir(t, sbsdStaticDir(), dir)
	t.Setenv("GOFAST_SBSD_STATIC_DIR", dir)
	t.Setenv("GOFAST_SBSD_STATIC_EXCLUDE", id)

	const scriptURL = "https://www.zalando.pl/x/y?v=00000000-0000-0000-0000-000000000000"
	b, err := sbsdLearnStatic(script, scriptURL)
	if err != nil {
		t.Fatal(err)
	}
	if b.Constants != real.Constants {
		t.Fatalf("constants %+v, stored %+v", b.Constants, real.Constants)
	}
	rotating := map[string]bool{"XD821": true, "XD897": true, "XD943": true}
	for host, rp := range real.Bases {
		gp, ok := b.Bases[host]
		if !ok {
			t.Fatalf("no template for %s (have %d)", host, len(b.Bases))
		}
		rk, rv := orderedSignals(t, rp)
		gk, gv := orderedSignals(t, gp)
		if len(gk) != 120 || len(gk) != len(rk) {
			t.Fatalf("%s: %d signals, real %d", host, len(gk), len(rk))
		}
		for i := range rk {
			if gk[i] != rk[i] {
				t.Fatalf("%s: signal %d is %s, real %s", host, i, gk[i], rk[i])
			}
		}
		for k := range rotating {
			if string(gv[k]) != string(rv[k]) {
				t.Errorf("%s: rotating %s = %s, real %s", host, k, gv[k], rv[k])
			}
		}
		if string(gv["XD685"]) != string(rv["XD685"]) {
			t.Errorf("%s: ver signal %s, real %s", host, gv["XD685"], rv["XD685"])
		}
	}
	body, err := sbsd.BuildBodyFor(b, scriptURL, "https://www.zalando.pl/", "", "", sbsd.LevelFresh, time.Now(), rand.New(rand.NewSource(1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := sbsd.CipherSeed(scriptURL)
	if _, err := sbsd.Decode(body, cs, b.Constants.TransposeSeed); err != nil {
		t.Fatalf("the body does not decode: %v", err)
	}
}

// TestSbsdTemplateStaticRequest is the S5 A/B path: `template: "static"` on a build the main store knows (3ee9,
// bypass-learned) must answer from a statically learned template kept in the static store, made without 3ee9's own
// template, and a second request must reuse it.
func TestSbsdTemplateStaticRequest(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node and python")
	}
	for _, tool := range []string{"node", sbsdPython()} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not found")
		}
	}
	const id = "3ee9ac728d6f"
	script, err := os.ReadFile(filepath.Join("captures", "sbsd", "builds", id+".js"))
	if err != nil {
		t.Skip("no script: " + err.Error())
	}
	dir := t.TempDir()
	copyDir(t, sbsdStaticDir(), dir)
	t.Setenv("GOFAST_SBSD_STATIC_DIR", dir)
	t.Setenv("GOFAST_SBSD_STATIC_BUILDS", filepath.Join(dir, "static_builds.json"))
	t.Setenv("GOFAST_SBSD_DELAY_MS", "0")
	const scriptURL = "https://www.zalando.pl/x/y?v=00000000-0000-0000-0000-000000000000"
	no := false
	req := sbsdExperimentRequest{Script: base64.StdEncoding.EncodeToString(script), ScriptURL: scriptURL,
		URL: "https://www.zalando.pl/", Template: "static", Cfi: &no}
	for i := 0; i < 2; i++ {
		start := time.Now()
		reply, status, err := solveSbsd(req, 1, nil, false, "", time.Now())
		if err != nil {
			t.Fatalf("request %d: %d %v", i, status, err)
		}
		if i == 1 && time.Since(start) > 3*time.Second {
			t.Errorf("second request took %s: the static template was learned again", time.Since(start))
		}
		cs, _ := sbsd.CipherSeed(scriptURL)
		if _, err := sbsd.Decode(reply.Body, cs, reply.TransposeSeed); err != nil {
			t.Fatalf("request %d: the body does not decode: %v", i, err)
		}
	}
	// the live path: the checksum pair recomputed by node on the static template, with a real session's bm_so
	if raw, err := os.ReadFile(filepath.Join("captures", "sbsd", "cfi_20261017_3ee9ac728d6f_www.json")); err == nil {
		var c struct {
			SbsdO     string `json:"sbsd_o"`
			ScriptURL string `json:"script_url"`
			URL       string `json:"url"`
			UA        string `json:"ua"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		yes := true
		live := sbsdExperimentRequest{Script: req.Script, ScriptURL: c.ScriptURL, URL: c.URL, UA: c.UA, SbsdO: c.SbsdO,
			Template: "static", Cfi: &yes}
		if _, status, err := solveSbsd(live, 1, nil, false, "", time.Now()); err != nil {
			t.Fatalf("with checksums: %d %v", status, err)
		}
	}
	sst, err := openSbsdStaticStore()
	if err != nil {
		t.Fatal(err)
	}
	b, ok := sst.Get(id)
	if !ok || !strings.HasPrefix(b.From, "static") || strings.Contains(b.From, id) {
		t.Fatalf("static store entry: ok=%v from=%q", ok, b.From)
	}
}

// TestSbsdUnknownBuildLearnedByDefault is the app's request: no `template`, no autolearn, no key, a build the main
// store does not hold. Static learning is the default, so it answers 200, not 409.
func TestSbsdUnknownBuildLearnedByDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node and python")
	}
	for _, tool := range []string{"node", sbsdPython()} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not found")
		}
	}
	const id = "3ee9ac728d6f"
	script, err := os.ReadFile(filepath.Join("captures", "sbsd", "builds", id+".js"))
	if err != nil {
		t.Skip("no script: " + err.Error())
	}
	dir := t.TempDir()
	copyDir(t, sbsdStaticDir(), dir)
	t.Setenv("GOFAST_SBSD_STATIC_DIR", dir)
	t.Setenv("GOFAST_SBSD_STATIC_BUILDS", filepath.Join(dir, "static_builds.json"))
	t.Setenv("GOFAST_SBSD_STATIC", "")
	t.Setenv("GOFAST_SBSD_AUTOLEARN", "")
	t.Setenv("GOFAST_SBSD_DELAY_MS", "0")
	// a main store without 3ee9, but with the donors (python reads them from the main store's file)
	raw, err := os.ReadFile("sbsd_builds.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, id)
	mb, _ := json.Marshal(m)
	main := filepath.Join(dir, "builds.json")
	if err := os.WriteFile(main, mb, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOFAST_SBSD_BUILDS", main)
	no := false
	req := sbsdExperimentRequest{Script: base64.StdEncoding.EncodeToString(script),
		ScriptURL: "https://www.zalando.pl/x/y?v=00000000-0000-0000-0000-000000000000", URL: "https://www.zalando.pl/", Cfi: &no}
	if _, status, err := solveSbsd(req, 1, nil, false, "", time.Now()); err != nil {
		t.Fatalf("%d %v", status, err)
	}
	st, _ := openSbsdStore("")
	if b, ok := st.Get(id); !ok || !strings.HasPrefix(b.From, "static") {
		t.Fatalf("main store after the request: ok=%v from=%q", ok, b.From)
	}
}

func orderedSignals(t *testing.T, plain string) ([]string, map[string]json.RawMessage) {
	t.Helper()
	fp, err := sbsd.ParseFirstPost(plain)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	vals := map[string]json.RawMessage{}
	for _, kv := range fp.Signals {
		keys = append(keys, kv.Key)
		vals[kv.Key] = kv.Raw
	}
	return keys, vals
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if info.IsDir() {
			if rel == "learned" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(filepath.Join(dst, rel))
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
