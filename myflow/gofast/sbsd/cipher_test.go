package sbsd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The bodies below were produced by akamai's own SBSD script running in a real Chrome 154 (browser_here.json)
// and by bypass.fast (bypass_check.json) — neither by this code. The constants they are decoded with come from
// the fixtures' "constants" block.

type consts struct {
	TransposeSeed int    `json:"transposeSeed"`
	Ver           string `json:"ver"`
	SignalsPrefix string `json:"signalsPrefix"`
}

type sample struct {
	label     string
	scriptURL string
	body      string
	c         consts
}

func loadSamples(t *testing.T) []sample {
	t.Helper()
	var out []sample

	rb, err := os.ReadFile("../captures/sbsd/browser_here.json")
	if err != nil {
		t.Skip(err)
	}
	var b struct {
		ScriptUrl string `json:"scriptUrl"`
		Constants consts `json:"constants"`
		Posts     []struct {
			Body string `json:"body"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(rb, &b); err != nil {
		t.Fatal(err)
	}
	for i, p := range b.Posts {
		out = append(out, sample{"browser post " + string(rune('0'+i)), b.ScriptUrl, p.Body, b.Constants})
	}

	ry, err := os.ReadFile("../captures/sbsd/bypass_check.json")
	if err != nil {
		t.Skip(err)
	}
	var y struct {
		Constants consts `json:"constants"`
		Calls     []struct {
			ScriptUrl string `json:"scriptUrl"`
			OutBody   string `json:"outBody"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(ry, &y); err != nil {
		t.Fatal(err)
	}
	for i, c := range y.Calls {
		out = append(out, sample{"bypass call " + string(rune('0'+i)), c.ScriptUrl, c.OutBody, y.Constants})
	}
	return out
}

// TestCipherSeedIsTheSumOfV pins the derivation to values the oracle produced: three different UUIDs, a
// one-character change, and two degenerate inputs.
func TestCipherSeedIsTheSumOfV(t *testing.T) {
	for _, c := range []struct {
		v    string
		want int
	}{
		{"4fb2f296-1160-a860-72d2-27d35df90210", 2218},
		{"4fb2f296-1160-a860-72d2-27d35df90211", 2219}, // last char +1 moves the seed by exactly 1
		{"00000000-1111-2222-3333-444444444444", 1788},
		{"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", 3356},
		{"ffffffff-ffff-ffff-ffff-ffffffffffff", 3444},
		{"a", 97},
		{"12345", 255},
		{"bcbfd2b8-a23f-6e92-95d5-760c9db80210", 2468}, // the bypass.fast script's page load
	} {
		if got := SeedFromV(c.v); got != c.want {
			t.Errorf("SeedFromV(%q) = %d, want %d", c.v, got, c.want)
		}
	}
	if _, err := CipherSeed("https://accounts.zalando.com/x/y"); err == nil {
		t.Error("a script URL with no v= produced a seed")
	}
	if got, err := CipherSeed("https://accounts.zalando.com/a/b?t=190960107&v=5611c925-7c2c-3f0e-8d1e-cc42fb346851"); err != nil || got != 2370 {
		t.Errorf("CipherSeed with v after t = %d, %v; want 2370", got, err)
	}
}

// TestRealBodiesDecodeAndRoundTrip is Gate 2: all six real bodies decode to valid JSON, and re-encoding the
// decoded text reproduces each body EXACTLY. Byte-exact round-tripping is the strong claim — it holds only
// when the cipher, the transpose, the separator and both seeds are all right.
func TestRealBodiesDecodeAndRoundTrip(t *testing.T) {
	for _, s := range loadSamples(t) {
		seed, err := CipherSeed(s.scriptURL)
		if err != nil {
			t.Fatalf("%s: %v", s.label, err)
		}
		plain, err := Decode(s.body, seed, s.c.TransposeSeed)
		if err != nil {
			t.Errorf("%s: %v", s.label, err)
			continue
		}
		if got := Encode(plain, seed, s.c.TransposeSeed); got != s.body {
			t.Errorf("%s: re-encoding the decoded body does not reproduce it (len %d vs %d)", s.label, len(got), len(s.body))
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(plain), &obj); err != nil {
			t.Errorf("%s: not an object: %v", s.label, err)
			continue
		}
		var ver string
		json.Unmarshal(obj["ver"], &ver)
		if ver != s.c.Ver {
			t.Errorf("%s: ver = %q, want the script's %q", s.label, ver, s.c.Ver)
		}
	}
}

// TestWrongSeedsAreDetected: a wrong seed must fail loudly rather than yield plausible-looking text, since
// serving a body built with the wrong one is a silent rejection at the edge.
func TestWrongSeedsAreDetected(t *testing.T) {
	s := loadSamples(t)[0]
	seed, _ := CipherSeed(s.scriptURL)
	if _, err := Decode(s.body, seed+1, s.c.TransposeSeed); err == nil {
		t.Error("a cipher seed off by one still decoded")
	}
	if _, err := Decode(s.body, seed, s.c.TransposeSeed+1); err == nil {
		t.Error("a transpose seed off by one still decoded")
	}
}

// TestBodyShapes records what the real payloads contain, so the generator is built against facts.
func TestBodyShapes(t *testing.T) {
	first := map[string]bool{"ver": true, "signals": true, "perf": true, "s": true, "tid": true}
	later := map[string]bool{"ver": true, "ke": true, "me": true, "te": true, "se": true, "tve": true, "ts": true,
		"ind": true, "ref": true, "f": true, "s": true, "tid": true}
	for _, s := range loadSamples(t) {
		seed, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, seed, s.c.TransposeSeed)
		if err != nil {
			t.Fatalf("%s: %v", s.label, err)
		}
		var obj map[string]json.RawMessage
		json.Unmarshal([]byte(plain), &obj)
		var kind string
		json.Unmarshal(obj["s"], &kind)
		want := first
		if kind == "t" {
			want = later
		}
		for k := range obj {
			if !want[k] {
				t.Errorf("%s (s=%q): unexpected field %q", s.label, kind, k)
			}
		}
		for k := range want {
			if _, ok := obj[k]; !ok {
				t.Errorf("%s (s=%q): missing field %q", s.label, kind, k)
			}
		}
		if kind == "f" {
			var sig map[string]json.RawMessage
			json.Unmarshal(obj["signals"], &sig)
			if len(sig) != 120 {
				t.Errorf("%s: %d signals, both real scripts carry 120", s.label, len(sig))
			}
			for k := range sig {
				if !strings.HasPrefix(k, s.c.SignalsPrefix) {
					t.Errorf("%s: signal %q does not carry this script's prefix %q", s.label, k, s.c.SignalsPrefix)
					break
				}
			}
		}
	}
}

// TestPostURLFollowsT holds the routing rule to the four real POST URLs in check.har and here.har.
func TestPostURLFollowsT(t *testing.T) {
	const www = "https://www.zalando.pl/Z9EXOTeqH/5gKYAvWu/A/pwu3b8Di1aY3/DhoRAQ/"
	const acc = "https://accounts.zalando.com/Oa9BB/6it4/_Rm7/Vo2M/crj/LcOYwbuL/LhZteg/"
	for _, c := range []struct{ script, want string }{
		// with a challenge token: the token rides on the POST URL, v does not
		{www + "SCxf/PkItH3sO?v=5611c925-7c2c-3f0e-8d1e-cc42fb346851&t=190960107", www + "SCxf/PkItH3sO?t=190960107"},
		{www + "HDY9/cTdPaxAP?v=9bab9e5c-c019-151c-c9af-6f4dc8d40210&t=669702837", www + "HDY9/cTdPaxAP?t=669702837"},
		// without one (the login page): no query at all
		{acc + "UA1RJ/w9LTUIP?v=4fb2f296-1160-a860-72d2-27d35df90210", acc + "UA1RJ/w9LTUIP"},
		{acc + "HWUaY/gtXZ08P?v=bcbfd2b8-a23f-6e92-95d5-760c9db80210", acc + "HWUaY/gtXZ08P"},
		// parameter order must not matter
		{www + "SCxf/PkItH3sO?t=190960107&v=5611c925-7c2c-3f0e-8d1e-cc42fb346851", www + "SCxf/PkItH3sO?t=190960107"},
	} {
		got, err := PostURL(c.script)
		if err != nil || got != c.want {
			t.Errorf("PostURL(%s) = %q, %v; want %q", c.script, got, err, c.want)
		}
	}
}

// TestTDoesNotEnterTheCipher: the www sample was solved with a script URL that carried t=190960107. The seed
// that decodes it is the sum of v ALONE; every seed that involves t fails. Guards against "helpfully" folding
// t into the seed.
func TestTDoesNotEnterTheCipher(t *testing.T) {
	rb, err := os.ReadFile("../captures/sbsd/bypass_check.json")
	if err != nil {
		t.Skip(err)
	}
	var y struct {
		Constants consts `json:"constants"`
		Calls     []struct {
			ScriptUrl string `json:"scriptUrl"`
			OutBody   string `json:"outBody"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(rb, &y); err != nil {
		t.Fatal(err)
	}
	c := y.Calls[0]
	if !strings.Contains(c.ScriptUrl, "&t=190960107") {
		t.Fatalf("fixture call 0 no longer carries the t parameter: %s", c.ScriptUrl)
	}
	vSum, _ := CipherSeed(c.ScriptUrl)
	if _, err := Decode(c.OutBody, vSum, y.Constants.TransposeSeed); err != nil {
		t.Errorf("sum(v) does not decode the t-carrying body: %v", err)
	}
	for name, seed := range map[string]int{"sum(v)+sum(t)": vSum + SeedFromV("190960107"), "sum(t)": SeedFromV("190960107")} {
		if _, err := Decode(c.OutBody, seed, y.Constants.TransposeSeed); err == nil {
			t.Errorf("seed %s decoded the body; t must not be part of the cipher seed", name)
		}
	}
}
