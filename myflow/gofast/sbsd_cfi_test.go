package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"gofast/sbsd"
)

// Chrome's own a7c7 body (captures/sbsd, 2026-10-16) with both checksums blanked: the oracle, given only Chrome's
// bm_so and the body, must write back exactly Chrome's cg294 and cg488.
func TestSbsdFixChecksumsReproducesChrome(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	raw, err := os.ReadFile("captures/sbsd/cfi_20261016_progs_calls.json")
	if err != nil {
		t.Skip("capture not present: ", err)
	}
	script, err := os.ReadFile("captures/sbsd/cfi_20261016_sbsd_a7c7ec47.js")
	if err != nil {
		t.Skip("capture not present: ", err)
	}
	var capt struct {
		Body string `json:"body"`
		Cc   string `json:"cc"`
	}
	if err := json.Unmarshal(raw, &capt); err != nil {
		t.Fatal(err)
	}
	fp, err := sbsd.ParseFirstPost(capt.Body)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for i, kv := range fp.Signals {
		if kv.Key == "cg294" || kv.Key == "cg488" {
			var s string
			json.Unmarshal(kv.Raw, &s)
			want[kv.Key] = s
			fp.Signals[i].Raw = sbsd.JSString("1")
		}
	}
	if want["cg294"] != "605478" || want["cg488"] != "4379228" {
		t.Fatalf("capture changed: %v", want)
	}
	const scriptURL = "https://www.zalando.pl/abc/def?v=4fb2f296-1160-a860-72d2-27d35df90210"
	cs, _ := sbsd.CipherSeed(scriptURL)
	const ts = 12345
	body := sbsd.Encode(fp.Marshal(), cs, ts)
	fixed, info, err := sbsdFixChecksums(script, scriptURL, "https://www.zalando.pl/robots.txt", "", capt.Cc, body, ts)
	if err != nil {
		t.Fatalf("%v (oracle said %+v)", err, info)
	}
	plain, err := sbsd.Decode(fixed, cs, ts)
	if err != nil {
		t.Fatal(err)
	}
	if plain != capt.Body {
		t.Fatalf("fixed body differs from Chrome's: chain1 %s=%s chain2 %s=%s", info.Chain1Key, info.Chain1, info.Chain2Key, info.Chain2)
	}
}

// A second build from another day (here.har, 2026-09-29, real Chrome on the accounts login page): its chain 1 probes
// document.fonts / document.removeChild, which the mock lacked until 10-17 (Cd = "undef#", both values wrong).
func TestSbsdFixChecksumsReproducesChromeHere(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	rb, err := os.ReadFile("captures/sbsd/browser_here.json")
	if err != nil {
		t.Skip(err)
	}
	var fx struct {
		ScriptUrl string `json:"scriptUrl"`
		PageUrl   string `json:"pageUrl"`
		Script    string `json:"script"`
		Constants struct {
			TransposeSeed int `json:"transposeSeed"`
		} `json:"constants"`
		Posts []struct {
			Body    string            `json:"body"`
			Cookies map[string]string `json:"cookies"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(rb, &fx); err != nil {
		t.Fatal(err)
	}
	cs, _ := sbsd.CipherSeed(fx.ScriptUrl)
	ts := fx.Constants.TransposeSeed
	for _, p := range fx.Posts {
		plain, err := sbsd.Decode(p.Body, cs, ts)
		if err != nil {
			continue
		}
		fp, err := sbsd.ParseFirstPost(plain)
		if err != nil {
			continue
		}
		for i, kv := range fp.Signals {
			if kv.Key == "XH500" || kv.Key == "XH003" {
				fp.Signals[i].Raw = sbsd.JSString("1")
			}
		}
		fixed, info, err := sbsdFixChecksums([]byte(fx.Script), fx.ScriptUrl, fx.PageUrl, "", p.Cookies["bm_so"], sbsd.Encode(fp.Marshal(), cs, ts), ts)
		if err != nil {
			t.Fatalf("%v (oracle said %+v)", err, info)
		}
		if got, _ := sbsd.Decode(fixed, cs, ts); got != plain {
			t.Fatalf("fixed body differs from Chrome's: %s=%s %s=%s", info.Chain1Key, info.Chain1, info.Chain2Key, info.Chain2)
		}
		// the same body as a "provider" answer: the self-check must call it OK
		t.Setenv("GOFAST_DEBUG_DUMP", "0")
		req, _ := json.Marshal(map[string]string{"script": base64.StdEncoding.EncodeToString([]byte(fx.Script)), "script_url": fx.ScriptUrl,
			"url": fx.PageUrl, "sbsd_o": p.Cookies["bm_so"]})
		if v := sbsdCfiCheckProvider(req, sbsd.Build{ID: "here", Constants: sbsd.Constants{TransposeSeed: ts}}, p.Body); v != "OK" {
			t.Fatalf("self-check on Chrome's own body = %q, want OK", v)
		}
		return
	}
	t.Skip("fixture has no first post")
}

// Build 3ee9ac728d6f (10-17): two transpose seeds decode the provider's body to valid JSON; LearnBuild kept 7642, whose
// template is scrambled, and every body built from it was refused (runs/e2e-cfi.log). Node's own POST settles it on
// 11404, the re-decoded template is the provider's real message, and the checksum self-check then agrees with the
// provider.
func TestSbsdSettleByNodeAndSelfCheck3ee9(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	script, err := os.ReadFile("captures/sbsd/cfi_20261017_3ee9ac728d6f_www.js")
	if err != nil {
		t.Skip(err)
	}
	mb, err := os.ReadFile("captures/sbsd/cfi_20261017_3ee9ac728d6f_www.json")
	if err != nil {
		t.Skip(err)
	}
	var m struct {
		ScriptURL string `json:"script_url"`
		URL       string `json:"url"`
		SbsdO     string `json:"sbsd_o"`
		Body      string `json:"body"`
	}
	if err := json.Unmarshal(mb, &m); err != nil {
		t.Fatal(err)
	}
	b, err := sbsd.LearnBuild(string(script), []sbsd.Sample{{ScriptURL: m.ScriptURL, Body: m.Body}}, "test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if b.Settled() {
		t.Fatalf("expected an ambiguous build, got seed %d settled", b.Constants.TransposeSeed)
	}
	seed, err := sbsdSettleByNode(script, m.ScriptURL, b)
	if err != nil {
		t.Fatal(err)
	}
	if seed != 11404 {
		t.Fatalf("node settled on %d, want 11404", seed)
	}
	if err := b.Resettle(seed); err != nil {
		t.Fatal(err)
	}
	cs, _ := sbsd.CipherSeed(m.ScriptURL)
	want, err := sbsd.Decode(m.Body, cs, seed)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := b.BaseFor(sbsd.HostOf(m.ScriptURL)); got != want {
		t.Fatal("re-decoded template differs from the provider's message under the true seed")
	}
	t.Setenv("GOFAST_DEBUG_DUMP", "0")
	req, _ := json.Marshal(map[string]string{"script": base64.StdEncoding.EncodeToString(script), "script_url": m.ScriptURL, "url": m.URL, "sbsd_o": m.SbsdO})
	if v := sbsdCfiCheckProvider(req, b, m.Body); v != "OK" {
		t.Fatalf("self-check = %q, want OK", v)
	}
}
