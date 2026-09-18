package sensor

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// profiledrift_test.go checks the DEVICE half of a generated sensor against a profile captured off this
// machine's real browser (`wre sandbox capture`, profiles/*.json — gitignored, so this skips elsewhere).
//
// WHY. The device fields are copied from a capture taken at one moment. Chrome updates, a GPU swap or a
// resolution change makes them stale, and nothing in the payload complains: the sensor stays internally
// consistent while describing a machine that no longer exists. A captured profile is regenerable ground
// truth, so drift becomes a test failure instead of a silent wrong answer.
//
// Only UNAMBIGUOUS mappings are asserted. Values whose derivation is not established (the fingerprint
// hashes, the s1xx block) are left alone: a guessed mapping that fails would be noise, and one that
// passes would prove nothing.
//
//	wre sandbox capture --root <this dir> --label "<device>"
func TestGeneratedDeviceMatchesCapturedProfile(t *testing.T) {
	prof := loadCapturedProfile(t)

	const (
		cipherSeed = 4342068
		tseed      = 5198923
		section0   = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		pageURL    = "https://accounts.zalando.com/authenticate"
		scriptURL  = "https://accounts.zalando.com/irsQOE-1JtgZiuHy9acrJIEBjNU/XiYhr0LEJ3Ea4VOQ/IBRT/aHV/bIiA9YR4B"
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		anchor     = int64(1787150869513)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+",
		Key: tseed, Ver: section0,
		Ajr: &AjrEncoding{Kind: "sha256-sum"},
	}
	out := GenerateLoginSensor(cipherSeed, tseed, sd, section0, pageURL, scriptURL, ua,
		"pl-PL,pl;q=0.9", anchor+4000, anchor, 1, rand.New(rand.NewSource(7)))
	r := DecodeV3(out)
	if !r.OK {
		t.Fatalf("decode: %s", r.Reason)
	}
	flat, err := FlattenGrid(InvTransposeGrid(r.Plain, tseed))
	if err != nil {
		t.Fatal(err)
	}
	unquote := func(s string) string { return strings.Trim(s, `"`) }

	// screen metrics
	assertProfileInt(t, flat, "din.asw", prof.iface("Screen", "availWidth"))
	assertProfileInt(t, flat, "din.ash", prof.iface("Screen", "availHeight"))
	assertProfileInt(t, flat, "din.swi", prof.iface("Screen", "width"))
	assertProfileInt(t, flat, "din.she", prof.iface("Screen", "height"))

	// the js heap CEILING is a machine constant; the used/total move per session
	if cols := strings.Split(unquote(flat["wsl"]), ","); len(cols) > 0 {
		assertSame(t, "wsl[0] (js heap limit)", cols[0], fmt.Sprintf("%.0f", prof.num("memory.js_heap_size_limit")))
	} else {
		t.Error("wsl has no columns")
	}

	// fpt carries the timezone offset and the colour/pixel depth
	fpt := strings.Split(unquote(flat["fpt"]), ";")
	if len(fpt) < 12 {
		t.Fatalf("fpt has %d fields: %q", len(fpt), flat["fpt"])
	}
	assertSame(t, "fpt timezone offset", fpt[7], fmt.Sprintf("%.0f", prof.num("intl.timezone_offset")))
	assertSame(t, "fpt colorDepth", fpt[9], fmt.Sprintf("%.0f", prof.iface("Screen", "colorDepth")))
	assertSame(t, "fpt pixelDepth", fpt[10], fmt.Sprintf("%.0f", prof.iface("Screen", "pixelDepth")))

	// navigator.plugins.length
	assertProfileInt(t, flat, "din.npl", float64(len(prof.list("plugins"))))

	// the WebGL vendor string (37445). The cleared browser capture carries the VENDOR in BOTH wev and
	// wre — not the ANGLE renderer (37446) — so only the vendor is asserted here.
	vendor := prof.str("webgl_parameters.37445")
	for _, key := range []string{"dsi.wev", "dsi.wre"} {
		if got := unquote(flat[key]); vendor != "" && !strings.HasPrefix(got, vendor) {
			t.Errorf("%s = %q, does not start with this machine's WebGL vendor %q", key, got, vendor)
		}
	}
}

// capturedProfile is the subset of a `wre sandbox capture` profile this test reads.
type capturedProfile struct{ raw map[string]any }

func loadCapturedProfile(t *testing.T) capturedProfile {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join("..", "profiles", "*.json"))
	if len(matches) == 0 {
		t.Skip("no captured profile — run `wre sandbox capture --root <gofast dir>`")
	}
	body, err := os.ReadFile(matches[0])
	if err != nil {
		t.Skip(err)
	}
	var file struct {
		ID      string         `json:"id"`
		Profile map[string]any `json:"profile"`
	}
	if json.Unmarshal(body, &file) != nil || file.Profile == nil {
		t.Skipf("%s is not a sandbox profile", matches[0])
	}
	t.Logf("checking against captured profile %q (%s)", file.ID, filepath.Base(matches[0]))
	return capturedProfile{raw: file.Profile}
}

// lookup walks a dotted path, and also searches one level down for a bare key (the capture nests some
// values under an interface name).
func (p capturedProfile) lookup(path string) any {
	var cur any = p.raw
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		if v, ok := m[part]; ok {
			cur = v
			continue
		}
		found := false
		for _, v := range m {
			if inner, ok := v.(map[string]any); ok {
				if hit, ok := inner[part]; ok {
					cur, found = hit, true
					break
				}
			}
		}
		if !found {
			return nil
		}
	}
	return cur
}

// iface reads one property of a captured DOM interface, keyed by its brand (Navigator, Screen, Window)
// rather than by its position, which is an artifact of the capture order.
func (p capturedProfile) iface(brand, property string) float64 {
	var entries []any
	switch list := p.raw["interfaces"].(type) {
	case []any:
		entries = list
	case map[string]any:
		for _, e := range list {
			entries = append(entries, e)
		}
	}
	for _, entry := range entries {
		e, ok := entry.(map[string]any)
		if !ok || e["brand"] != brand {
			continue
		}
		props, _ := e["properties"].(map[string]any)
		v, _ := props[property].(float64)
		return v
	}
	return 0
}

func (p capturedProfile) num(path string) float64 {
	v, _ := p.lookup(path).(float64)
	return v
}

func (p capturedProfile) str(path string) string {
	s, _ := p.lookup(path).(string)
	return s
}

func (p capturedProfile) list(path string) []any {
	l, _ := p.lookup(path).([]any)
	return l
}

func assertProfileInt(t *testing.T, flat map[string]string, field string, want float64) {
	t.Helper()
	if want == 0 {
		t.Logf("%s: the profile records no value, skipped", field)
		return
	}
	got, err := strconv.Atoi(strings.Trim(flat[field], `"`))
	if err != nil {
		t.Errorf("%s = %q, not a number", field, flat[field])
		return
	}
	if float64(got) != want {
		t.Errorf("%s = %d, this machine reports %.0f — the canonical's device data has drifted", field, got, want)
		return
	}
	t.Logf("%-16s %d == profile", field, got)
}

func assertSame(t *testing.T, what, got, want string) {
	t.Helper()
	if want == "0" || want == "" {
		t.Logf("%s: the profile records no value, skipped", what)
		return
	}
	if got != want {
		t.Errorf("%s = %s, this machine reports %s — the canonical's device data has drifted", what, got, want)
		return
	}
	t.Logf("%-16s %s == profile", what, got)
}
