package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gofast/sbsd"
)

// sampleFirstPost builds a minimally valid SBSD first post carrying one GPU device, so it passes CheckShape and
// DeviceOf. renderer/vendor are plain (not encoded), nSig signals in total.
func sampleFirstPost(renderer, vendor string, nSig int) *sbsd.FirstPost {
	fp := &sbsd.FirstPost{
		Ver:  "AAAAAAAAAAAAAAAAAAAAAA==", // 16-byte base64 token
		Perf: json.RawMessage("250"),
		S:    "f",
		Tid:  "mumqdk4typg2rg7fsvd", // 19-char base36
	}
	// a plain Mozilla UA so EncodesValues() is deterministically false
	fp.Signals = append(fp.Signals, sbsd.KV{Key: "ua000", Raw: sbsd.JSString(
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36")})
	fp.Signals = append(fp.Signals, sbsd.KV{Key: "gp001", Raw: sbsd.JSString(renderer)})
	fp.Signals = append(fp.Signals, sbsd.KV{Key: "gp002", Raw: sbsd.JSString(vendor)})
	for i := len(fp.Signals); i < nSig; i++ {
		fp.Signals = append(fp.Signals, sbsd.KV{Key: "sg" + pad3(i), Raw: sbsd.JSString("v" + pad3(i))})
	}
	return fp
}

func pad3(n int) string {
	s := []byte("000")
	for i := 2; i >= 0 && n > 0; i-- {
		s[i] = byte('0' + n%10)
		n /= 10
	}
	return string(s)
}

func writeSbsdHar(t *testing.T, path, scriptURL, postURL, script, body string) {
	t.Helper()
	var get, post harEntryOut
	get.StartedDateTime = time.Now().UTC().Format(time.RFC3339Nano)
	get.Request.Method, get.Request.URL = "GET", scriptURL
	get.Response.Content.Text = script
	post.StartedDateTime = time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	post.Request.Method, post.Request.URL = "POST", postURL
	post.Request.PostData.Text, _ = jsonStr(map[string]string{"body": body})
	raw, _ := json.Marshal(map[string]any{"log": map[string]any{"entries": []harEntryOut{get, post}}})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func jsonStr(v any) (string, error) { b, err := json.Marshal(v); return string(b), err }

const (
	testRenderer = "ANGLE (NVIDIA, NVIDIA GeForce RTX 4070 (0x00002786) Direct3D11 vs_5_0 ps_5_0, D3D11)"
	testVendor   = "Google Inc. (NVIDIA)"
)

// TestWredPoolEndToEnd: a wred sbsd.har with a known build in the store is harvested into a device pool that
// merges onto an existing pool without dropping its devices, and a missing page is added to the stored build.
func TestWredPoolEndToEnd(t *testing.T) {
	dir := t.TempDir()
	const seed = 7
	scriptURL := "https://accounts.zalando.com/sbsd/x?v=abcd1234"
	postURL := "https://accounts.zalando.com/sbsd/x"
	script := "/* build-under-test */ var a=1;"
	id := sbsd.BuildID(script)

	fp := sampleFirstPost(testRenderer, testVendor, 70)
	cs, err := sbsd.CipherSeed(scriptURL)
	if err != nil {
		t.Fatal(err)
	}
	body := sbsd.Encode(fp.Marshal(), cs, seed)

	// a pre-learned build in the store (no Bases yet, so the harvest adds the page)
	storePath := filepath.Join(dir, "builds.json")
	st, err := sbsd.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(sbsd.Build{
		ID: id, Constants: sbsd.Constants{TransposeSeed: seed, Ver: "v", SignalsPrefix: "ua"},
		Base: fp.Marshal(), LearnedAt: time.Now().UTC().Format(time.RFC3339), From: "test",
	}); err != nil {
		t.Fatal(err)
	}

	writeSbsdHar(t, filepath.Join(dir, "flow01_ours", "sbsd.har"), scriptURL, postURL, script, body)

	// a bypass-marked flow that MUST be skipped
	bypassFlow := filepath.Join(dir, "flow02_bypass")
	writeSbsdHar(t, filepath.Join(bypassFlow, "sbsd.har"), scriptURL, postURL, script, body)
	p0, _ := json.Marshal(savedPost{Sbsd: "bypass"})
	_ = os.WriteFile(filepath.Join(bypassFlow, "p0.json"), p0, 0o644)

	// an existing pool with one unrelated device that must survive the merge
	out := filepath.Join(dir, "device_pool.json")
	keep := sbsd.Device{Renderer: "ANGLE (Intel, keep)", Vendor: "Google Inc. (Intel)", From: "old"}
	existing, _ := json.MarshalIndent(sbsd.DonorPool{Devices: []sbsd.Device{keep}}, "", " ")
	_ = os.WriteFile(out, existing, 0o644)

	if err := runSbsdWredPool([]string{"--out", out, "--store", storePath, dir}); err != nil {
		t.Fatalf("wred-pool: %v", err)
	}

	pool, err := readDonorPool(out)
	if err != nil {
		t.Fatal(err)
	}
	var haveKeep, haveNew bool
	for _, d := range pool.Devices {
		if d.Renderer == keep.Renderer {
			haveKeep = true
		}
		if d.Renderer == testRenderer {
			haveNew = true
		}
	}
	if !haveKeep {
		t.Error("merge dropped the pre-existing device")
	}
	if !haveNew {
		t.Errorf("harvested device not in pool; got %d device(s)", len(pool.Devices))
	}

	// the stored build should now carry the harvested page as a template
	_ = st.Reload()
	if b, ok := st.Get(id); !ok || b.Bases["accounts.zalando.com"] == "" {
		t.Errorf("harvested template not added to the store (bases=%v)", func() any { b, _ := st.Get(id); return b.Bases }())
	}
}

// TestWredPoolFromChrome: a capturelive JSON carrying an SBSD script + {"body":...} posts is ingested by the
// --from-chrome path into a device pool, learning the build's seed from the bodies and merging non-destructively.
func TestWredPoolFromChrome(t *testing.T) {
	dir := t.TempDir()
	const seed = 11
	scriptURL := "https://accounts.zalando.com/sbsd/x?v=6a0596dd-202f"
	script := "/* chrome-build-under-test */ var z=2;"

	fp := sampleFirstPost(testRenderer, testVendor, 70)
	cs, err := sbsd.CipherSeed(scriptURL)
	if err != nil {
		t.Fatal(err)
	}
	body := sbsd.Encode(fp.Marshal(), cs, seed)

	// a capturelive-shaped JSON: the SBSD fields filled, the _abck fields present but empty (a no-SBSD-only run).
	cap := map[string]any{
		"pageUrl":       "https://accounts.zalando.com/login",
		"cleared":       true,
		"abckFinal":     "0",
		"sbsdScriptUrl": scriptURL,
		"sbsdScript":    script,
		"sbsdScopePath": "/sbsd/x",
		"sbsdPosts":     []string{body, body}, // a duplicate to prove de-dup by body
	}
	capPath := filepath.Join(dir, "capture.json")
	raw, _ := json.MarshalIndent(cap, "", " ")
	if err := os.WriteFile(capPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// an existing pool whose device must survive the merge
	out := filepath.Join(dir, "device_pool.json")
	keep := sbsd.Device{Renderer: "ANGLE (Intel, keep)", Vendor: "Google Inc. (Intel)", From: "old"}
	existing, _ := json.MarshalIndent(sbsd.DonorPool{Devices: []sbsd.Device{keep}}, "", " ")
	_ = os.WriteFile(out, existing, 0o644)

	storePath := filepath.Join(dir, "builds.json")
	if err := runSbsdWredPool([]string{"--from-chrome", capPath, "--out", out, "--store", storePath}); err != nil {
		t.Fatalf("wred-pool --from-chrome: %v", err)
	}

	pool, err := readDonorPool(out)
	if err != nil {
		t.Fatal(err)
	}
	var haveKeep, haveNew bool
	for _, d := range pool.Devices {
		haveKeep = haveKeep || d.Renderer == keep.Renderer
		haveNew = haveNew || d.Renderer == testRenderer
	}
	if !haveKeep {
		t.Error("merge dropped the pre-existing device")
	}
	if !haveNew {
		t.Errorf("chrome-harvested device not in pool; got %d device(s)", len(pool.Devices))
	}
	// the duplicate body must have deduped to a single harvested device (+ the keeper)
	if len(pool.Devices) != 2 {
		t.Errorf("want 2 devices (keeper + one deduped chrome device), got %d", len(pool.Devices))
	}
	// the build the capture delivered must have been learned into the store with its page template
	st, err := sbsd.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := st.Get(sbsd.BuildID(script)); !ok || b.Bases["accounts.zalando.com"] == "" {
		t.Error("chrome capture did not add the build template to the store")
	}
}

// TestChromeSbsdSamples: a capture with no SBSD fields yields nothing (not an error); a filled one yields the build.
func TestChromeSbsdSamples(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "none.json")
	_ = os.WriteFile(empty, []byte(`{"pageUrl":"x","posts":["abc"]}`), 0o644)
	b, err := chromeSbsdSamples(empty)
	if err != nil || b != nil {
		t.Errorf("a no-SBSD capture should yield (nil,nil); got %v %v", b, err)
	}

	full := filepath.Join(dir, "full.json")
	_ = os.WriteFile(full, []byte(`{"sbsdScriptUrl":"https://h/s?v=1","sbsdScript":"var a=1;","sbsdPosts":["BODY1","BODY2"]}`), 0o644)
	b, err = chromeSbsdSamples(full)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 1 {
		t.Fatalf("want 1 build, got %d", len(b))
	}
	for _, bs := range b {
		if len(bs.samples) != 2 || bs.samples[0].ScriptURL != "https://h/s?v=1" {
			t.Errorf("samples not carried through: %+v", bs.samples)
		}
	}
}

func TestValidSbsdFirstPost(t *testing.T) {
	const seed = 7
	scriptURL := "https://accounts.zalando.com/sbsd/x?v=zzz"
	cs, err := sbsd.CipherSeed(scriptURL)
	if err != nil {
		t.Fatal(err)
	}
	c := sbsd.Constants{TransposeSeed: seed}

	good := sbsd.Encode(sampleFirstPost(testRenderer, testVendor, 70).Marshal(), cs, seed)
	if fp, why := validSbsdFirstPost(sbsd.Sample{ScriptURL: scriptURL, Body: good}, c); fp == nil {
		t.Errorf("a valid body was rejected: %s", why)
	}

	// undecodable: wrong seed shape -> decode or shape fails
	if fp, _ := validSbsdFirstPost(sbsd.Sample{ScriptURL: scriptURL, Body: "not-a-real-body"}, c); fp != nil {
		t.Error("garbage body accepted")
	}

	// decodes but no device (renderer absent)
	noDev := sampleFirstPost("not-a-renderer", "not-a-vendor", 70)
	body := sbsd.Encode(noDev.Marshal(), cs, seed)
	if fp, why := validSbsdFirstPost(sbsd.Sample{ScriptURL: scriptURL, Body: body}, c); fp != nil {
		t.Errorf("a deviceless body was accepted (why=%q)", why)
	}
}

func TestMergeDonorPools(t *testing.T) {
	a := sbsd.Device{Renderer: "ANGLE (A)", Vendor: "Google Inc. (A)", From: "run1"}
	aAgain := a
	aAgain.From = "run2" // same machine, different provenance -> must dedupe
	b := sbsd.Device{Renderer: "ANGLE (B)", Vendor: "Google Inc. (B)", From: "run3"}
	base := &sbsd.DonorPool{Devices: []sbsd.Device{a}, Constants: []string{"heap=1"}}
	add := &sbsd.DonorPool{Devices: []sbsd.Device{aAgain, b}, Constants: []string{"heap=1", "list=2"}}
	got := mergeDonorPools(base, add)
	if len(got.Devices) != 2 {
		t.Errorf("want 2 devices after dedupe, got %d", len(got.Devices))
	}
	if len(got.Constants) != 2 {
		t.Errorf("want 2 constants after union, got %v", got.Constants)
	}
	// nothing removed from base
	if got.Devices[0].Renderer != "ANGLE (A)" {
		t.Error("base device dropped")
	}
}

func TestCollectWredSbsdHarsSkips(t *testing.T) {
	dir := t.TempDir()
	// an ours flow (kept), a bypass flow (skipped), an uncleared flow (skipped under --require-cleared)
	writeSbsdHar(t, filepath.Join(dir, "flow01_ours", "sbsd.har"), "https://h/s?v=1", "https://h/s", "x", "b")
	oursP, _ := json.Marshal(savedPost{Sbsd: "ours", Abck: "0"})
	_ = os.WriteFile(filepath.Join(dir, "flow01_ours", "p0.json"), oursP, 0o644)

	writeSbsdHar(t, filepath.Join(dir, "flow02_bypass", "sbsd.har"), "https://h/s?v=1", "https://h/s", "x", "b")
	byP, _ := json.Marshal(savedPost{Sbsd: "bypass"})
	_ = os.WriteFile(filepath.Join(dir, "flow02_bypass", "p0.json"), byP, 0o644)

	writeSbsdHar(t, filepath.Join(dir, "flow03_ours", "sbsd.har"), "https://h/s?v=1", "https://h/s", "x", "b")
	unclr, _ := json.Marshal(savedPost{Sbsd: "ours", Abck: "-1"})
	_ = os.WriteFile(filepath.Join(dir, "flow03_ours", "p0.json"), unclr, 0o644)

	all, err := collectWredSbsdHars([]string{dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 { // ours + uncleared ours; bypass skipped
		t.Errorf("want 2 hars without --require-cleared, got %d: %v", len(all), all)
	}
	cleared, err := collectWredSbsdHars([]string{dir}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cleared) != 1 { // only the cleared ours flow
		t.Errorf("want 1 har with --require-cleared, got %d: %v", len(cleared), cleared)
	}
}
