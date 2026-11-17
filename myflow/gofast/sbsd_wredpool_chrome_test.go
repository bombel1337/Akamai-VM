package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gofast/sbsd"
)

// sbsd_wredpool_chrome_test.go — pins `gofast sbsd wred-pool --from-chrome` against a REAL SBSD wire body.
//
// The fixture testdata/sbsd/chrome_capture_browser_here.json is a capturelive-shaped JSON built from the
// repo's own real human-cleared SBSD capture (captures/sbsd/browser_here.json): the genuine SBSD delivery
// script, its ?v= script URL, and the three encoded {"body":...} POST wires that session actually sent. It
// carries NO synthetic sbsd.Encode output — every field is wire-captured — so these tests prove the path
// decodes a real Akamai SBSD body end to end (seed brute-learned from the bodies, first post parsed, device
// donated) rather than merely round-tripping our own encoder (as the sibling TestWredPoolFromChrome does).
//
// Keep this fixture in sync with captures/sbsd/browser_here.json via tools/capturelive's shape; regenerate it
// by reading scriptUrl/script/posts[].body out of that capture into the sbsd* fields below.

const chromeSbsdFixture = "testdata/sbsd/chrome_capture_browser_here.json"

// the real device the one first post in browser_here.json carries (its gp renderer/vendor signals).
const realSbsdRenderer = "AMD Radeon RX 6700 XT"

func requireChromeSbsdFixture(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat(chromeSbsdFixture); err != nil {
		t.Fatalf("missing real-SBSD fixture %s (regenerate from captures/sbsd/browser_here.json): %v", chromeSbsdFixture, err)
	}
	return chromeSbsdFixture
}

// TestChromeSbsdSamplesRealCapture: chromeSbsdSamples on the real capture yields exactly one build carrying the
// three real wire bodies under the captured script URL — and that build's seed is learnable from those bodies
// and decodes at least one of them to a well-formed first post (the end-to-end decode, independent of ingest).
func TestChromeSbsdSamplesRealCapture(t *testing.T) {
	path := requireChromeSbsdFixture(t)

	builds, err := chromeSbsdSamples(path)
	if err != nil {
		t.Fatalf("chromeSbsdSamples: %v", err)
	}
	if len(builds) != 1 {
		t.Fatalf("want exactly 1 build from the capture, got %d", len(builds))
	}
	var bs *sbsdBuildSamples
	for _, v := range builds {
		bs = v
	}
	if len(bs.samples) != 3 {
		t.Fatalf("want 3 real SBSD bodies, got %d", len(bs.samples))
	}
	if !strings.Contains(bs.samples[0].ScriptURL, "?v=") {
		t.Errorf("sample script URL lost its ?v= (cipher seed source): %q", bs.samples[0].ScriptURL)
	}

	// the seed must be learnable from the real bodies alone, and decode at least one to a valid first post.
	b, err := sbsd.LearnBuild(bs.script, bs.samples, "test", time.Now())
	if err != nil {
		t.Fatalf("LearnBuild did not settle a seed from the real bodies: %v", err)
	}
	firstPosts := 0
	for _, smp := range bs.samples {
		if fp, _ := validSbsdFirstPost(smp, b.Constants); fp != nil {
			firstPosts++
			if _, ok := sbsd.DeviceOf(fp, nil); !ok {
				t.Error("the decoded first post donated no device")
			}
		}
	}
	if firstPosts == 0 {
		t.Error("no real body decoded to a valid SBSD first post under the learned seed")
	}
}

// TestWredPoolFromChromeRealBody: the --from-chrome ingest decodes the real body, merges the real donor device
// into a pre-existing pool without dropping it, and learns the build template into the store.
func TestWredPoolFromChromeRealBody(t *testing.T) {
	path := requireChromeSbsdFixture(t)
	dir := t.TempDir()

	// a pre-existing pool whose device must survive the merge.
	out := filepath.Join(dir, "device_pool.json")
	keep := sbsd.Device{Renderer: "ANGLE (Intel, keep-me)", Vendor: "Google Inc. (Intel)", From: "preexisting"}
	existing, _ := json.MarshalIndent(sbsd.DonorPool{Devices: []sbsd.Device{keep}}, "", " ")
	if err := os.WriteFile(out, existing, 0o644); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, "builds.json")

	if err := runSbsdWredPool([]string{"--from-chrome", path, "--out", out, "--store", storePath}); err != nil {
		t.Fatalf("wred-pool --from-chrome on the real capture: %v", err)
	}

	pool, err := readDonorPool(out)
	if err != nil {
		t.Fatal(err)
	}
	var haveKeep bool
	var realDev *sbsd.Device
	for i := range pool.Devices {
		d := &pool.Devices[i]
		if d.Renderer == keep.Renderer {
			haveKeep = true
		}
		if strings.Contains(d.Renderer, realSbsdRenderer) {
			realDev = d
		}
	}
	if !haveKeep {
		t.Error("merge dropped the pre-existing device")
	}
	if realDev == nil {
		t.Fatalf("real SBSD device (%q) not harvested into the pool; got %d device(s): %+v",
			realSbsdRenderer, len(pool.Devices), pool.Devices)
	}
	if realDev.Vendor == "" {
		t.Error("harvested real device has no vendor")
	}
	if len(pool.Devices) != 2 {
		t.Errorf("want 2 devices (keeper + one real donor), got %d", len(pool.Devices))
	}

	// the store must now carry the build the capture delivered, with a learned template Base.
	st, err := sbsd.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	id := sbsd.BuildID(mustReadSbsdScript(t, path))
	b, ok := st.Get(id)
	if !ok {
		t.Fatalf("the delivered build %s was not learned into the store", id)
	}
	if b.Base == "" && len(b.Bases) == 0 {
		t.Error("the learned build carries no template Base")
	}
	if b.Constants.TransposeSeed == 0 {
		t.Error("the learned build carries no transpose seed")
	}
}

// TestWredPoolFromChromeRefuses: the two refuse paths — a capture with no SBSD fields contributes nothing (and
// the run errors that no samples were found), and a capture whose SBSD bodies do not decode is rejected rather
// than poisoning the pool.
func TestWredPoolFromChromeRefuses(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "device_pool.json")

	// (a) no SBSD fields at all -> chromeSbsdSamples yields (nil,nil), the run finds no samples.
	none := filepath.Join(dir, "no_sbsd.json")
	if err := os.WriteFile(none, []byte(`{"pageUrl":"x","posts":["abc"],"cleared":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := chromeSbsdSamples(none); err != nil || b != nil {
		t.Errorf("a no-SBSD capture should yield (nil,nil); got %v %v", b, err)
	}
	if err := runSbsdWredPool([]string{"--from-chrome", none, "--out", out}); err == nil {
		t.Error("a capture with no SBSD fields must refuse (no samples), but the run succeeded")
	}

	// (b) SBSD fields present but the bodies are not real SBSD wires -> no valid first post harvested.
	garbage := filepath.Join(dir, "garbage_sbsd.json")
	bad := map[string]any{
		"sbsdScriptUrl": "https://accounts.zalando.com/sbsd/x?v=deadbeef",
		"sbsdScript":    "/* not the real build */ var a=1;",
		"sbsdScopePath": "/sbsd/x",
		"sbsdPosts":     []string{strings.Repeat("Zm9vYmFy", 40), strings.Repeat("YmFyYmF6", 40)},
	}
	raw, _ := json.MarshalIndent(bad, "", " ")
	if err := os.WriteFile(garbage, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// chromeSbsdSamples still returns the samples (shape is right); the ingest is what rejects them.
	if b, err := chromeSbsdSamples(garbage); err != nil || len(b) != 1 {
		t.Errorf("a shaped-but-garbage capture should still parse to one build; got %v %v", b, err)
	}
	if err := runSbsdWredPool([]string{"--from-chrome", garbage, "--out", out}); err == nil {
		t.Error("a capture whose bodies do not decode must refuse, but the run succeeded")
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a refused run must not have written a pool")
	}
}

// mustReadSbsdScript pulls the sbsdScript field out of the capture so the test can compute the build id.
func mustReadSbsdScript(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cap struct {
		SbsdScript string `json:"sbsdScript"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Fatal(err)
	}
	return cap.SbsdScript
}
