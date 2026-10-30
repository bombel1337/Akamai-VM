package sensor

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestChromeLookupLive asks Google's release history for real (network): GOFAST_LIVE=1 go test -run Live ./sensor
func TestChromeLookupLive(t *testing.T) {
	if os.Getenv("GOFAST_LIVE") != "1" {
		t.Skip("set GOFAST_LIVE=1 to call versionhistory.googleapis.com")
	}
	for _, p := range []string{"win", "mac"} {
		b, err := lookupChromeBuild("155", p)
		t.Logf("155 on %s: %q %v", p, b, err)
		if err != nil || !strings.HasPrefix(b, "8059.") {
			t.Errorf("155 on %s: %q %v, want an 8059.x build", p, b, err)
		}
	}
	if b, _ := lookupChromeBuild("199", "win"); b != "" {
		t.Errorf("199 has no release, got %q", b)
	}
}

// The sensor's navigator.userAgentData and the request's Sec-CH-UA are the same data from the same
// browser. A real Chrome cannot have them disagree, and akamai cross-checks them (RE_STATE cont.35 —
// two days of silent _abck ~-1~ while every other value in the grid was already right).
//
// A run that did not clear had the grid claiming Chrome 150's GREASE brand and a build that never
// shipped, while the client sent Chrome 152's:
//
//	grid    [{"Not;A=Brand","8"},{"Chromium","152"},{"Google Chrome","152"}]   s061 "152.0.7871.46"
//	header  "Chromium";v="152", "Not?A_Brand";v="24", "Google Chrome";v="152"
//
// normalizeUAVersion could not fix it: the GREASE version is a fixed token, not the Chrome major, so the
// version regex never matched it, and its name and list position are not versions at all.

// wantSecChUa152 is the header the client actually sent on the failing run (failed.har). The generated
// grid has to render to exactly this, or the two halves of the request disagree.
const wantSecChUa152 = `"Chromium";v="152", "Not?A_Brand";v="24", "Google Chrome";v="152"`

func TestBrandsMatchSecChUaForChrome152(t *testing.T) {
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
	g := normalizeUAVersion(loginCanonRaw, ua)

	if got := brandsHeader(g, "s047"); got != wantSecChUa152 {
		t.Errorf("s047 renders to a header the client does not send:\n got  %s\n want %s", got, wantSecChUa152)
	}
	// s048/s062/s066 are the EVEN twins of these fields. The script generation captured in the current
	// canonical no longer emits any even sww key (scriptgen.go), so they are checked only where a
	// canonical still carries them — asserting on a field the script does not send would fail forever.
	if _, ok := GetGridField(g, "s048"); ok {
		if got := brandsHeader(g, "s048"); got != wantSecChUa152 {
			t.Errorf("s048 disagrees with s047:\n got  %s\n want %s", got, wantSecChUa152)
		}
	}
	for _, f := range []string{"s065", "s066"} {
		if _, ok := GetGridField(g, f); !ok {
			continue
		}
		got := brandsHeader(g, f)
		if !strings.Contains(got, "152.0.7977.75") {
			t.Errorf("%s does not carry the real Chrome 152 build: %s", f, got)
		}
		if strings.Contains(got, "7871.46") {
			t.Errorf("%s still carries the Chrome 150 build 7871.46: %s", f, got)
		}
	}
	// uaFullVersion: a build that never shipped is the contradiction this exists to prevent.
	for _, f := range []string{"s061", "s062"} {
		if _, ok := GetGridField(g, f); !ok {
			continue
		}
		if !strings.Contains(g, `"`+f+`":"152.0.7977.75"`) {
			t.Errorf("%s is not the real Chrome 152 build 152.0.7977.75", f)
		}
	}
	if strings.Contains(g, "152.0.7871.46") {
		t.Error("the grid still contains 152.0.7871.46 — a build that never shipped")
	}
	// the GREASE brand must be gone entirely, name included
	if strings.Contains(g, "Not;A=Brand") {
		t.Error("the grid still carries Chrome 150's GREASE brand name Not;A=Brand")
	}
}

// TestGeneratedSensorBrandsMatchSecChUa closes the loop end-to-end: it goes through the REAL generator,
// decodes the wire sensor, and checks the brands that actually ship — not just what normalizeUAVersion
// does to the canonical in isolation.
//
// This is the assertion that matters, because it is the same path serve takes and the same value
// SecChUaHeaders reads back to tell the caller which Sec-CH-UA to send.
func TestGeneratedSensorBrandsMatchSecChUa(t *testing.T) {
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const anchor = int64(1787155178871)
	rng := rand.New(rand.NewSource(anchor))
	// post 1: the first FULL grid — post 0's sww is reduced and carries no brands.
	wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
		"https://accounts.zalando.com/authenticate", fx.Endpoint, ua, "pl-PL,pl;q=0.9",
		anchor+3000, anchor, 1, rng)

	canon, _, _, ok := DecodeWire(wire)
	if !ok {
		t.Fatal("could not decode the generated sensor")
	}
	if got := brandsHeader(canon, "s047"); got != wantSecChUa152 {
		t.Errorf("the SHIPPED grid disagrees with the Sec-CH-UA the client sends:\n got  %s\n want %s",
			got, wantSecChUa152)
	}
	if strings.Contains(canon, "Not;A=Brand") || strings.Contains(canon, "7871.46") {
		t.Error("the shipped grid still carries Chrome 150's GREASE brand or build")
	}
}

// TestBrandsMatchClearedFixtureForChrome151 checks the table against ground truth: the cleared vendor
// fixture is a Chrome 151 session, so normalising to its UA must reproduce its brands exactly.
func TestBrandsMatchClearedFixtureForChrome151(t *testing.T) {
	const ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	g := normalizeUAVersion(loginCanonRaw, ua)
	const want = `"Not=A?Brand";v="99", "Google Chrome";v="151", "Chromium";v="151"`
	if got := brandsHeader(g, "s047"); got != want {
		t.Errorf("Chrome 151 brands do not match the cleared fixture:\n got  %s\n want %s", got, want)
	}
	if !strings.Contains(g, `"s061":"151.0.7922.138"`) {
		t.Error("s061 is not the fixture's build 151.0.7922.138")
	}
}

// TestKnownChromeUACH gates the request path: a major with no profile cannot be served safely, because
// the grid would keep the template's GREASE brand and a build that never shipped for it.
func TestKnownChromeUACH(t *testing.T) {
	t.Setenv("GOFAST_CHROME_LOOKUP", "0") // no network: an unlisted major stays unknown
	t.Setenv("GOFAST_CHROME_BUILDS", filepath.Join(t.TempDir(), "chrome_builds.json"))
	for _, ua := range []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
	} {
		if !KnownChromeUACH(ua) {
			t.Errorf("major of %q should be known", ua)
		}
	}
	for _, ua := range []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/199.0.0.0 Safari/537.36",
		"",
		"Mozilla/5.0 (Macintosh) Safari/605.1.15",
	} {
		if KnownChromeUACH(ua) {
			t.Errorf("major of %q should NOT be known", ua)
		}
	}
}
