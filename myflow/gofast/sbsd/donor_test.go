package sbsd

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// TestWithDonorOnEveryStoredTemplate: every stored template takes a donor device; only role-shaped values change,
// each keeps its role (same shift, same separator), a value in several signals moves in all of them, the script
// constants stay, and ten bodies carry several GPUs.
func TestWithDonorOnEveryStoredTemplate(t *testing.T) {
	st, err := OpenStore("../sbsd_builds.json")
	if err != nil || len(st.m) == 0 {
		t.Skip("no ../sbsd_builds.json")
	}
	pool := EmbeddedDonors()
	if len(pool.Devices) < 10 {
		t.Skipf("embedded pool has %d devices", len(pool.Devices))
	}
	consts := pool.constSet()
	rng := rand.New(rand.NewSource(1))
	applied, total := 0, 0
	for id, b := range st.m {
		bases := b.Bases
		if len(bases) == 0 {
			bases = map[string]string{"any": b.Base}
		}
		for host, plain := range bases {
			tpl, err := ParseFirstPost(plain)
			if err != nil {
				continue
			}
			total++
			enc := tpl.EncodesValues()
			gpus := map[string]bool{}
			for i := 0; i < 10; i++ {
				m, d := tpl.WithDonor(pool, rng, rng)
				if d == nil {
					break
				}
				for j := range tpl.Signals {
					was, now := tpl.Signals[j].Raw, m.Signals[j].Raw
					if string(was) == string(now) {
						continue
					}
					// the new value is read under the old one's shift (a donor's digits may read as digits under a
					// neighbouring shift too, which shapeOf would call ambiguous)
					a, ok1 := shapeOf(was, enc)
					var s string
					json.Unmarshal(now, &s)
					zr, zparts, zsep, ok2 := readRole(shiftAlpha(s, -a.shift))
					z := shaped{zr, zparts, zsep, a.shift}
					if !ok1 || !ok2 || a.role != z.role || len(z.parts) > 1 && a.sep != z.sep {
						t.Fatalf("%s %s %s: %s -> %s is not a role swap", id, host, tpl.Signals[j].Key, was, now)
					}
					if consts[constKey(a.role, a.parts)] {
						t.Fatalf("%s %s %s: a script constant moved", id, host, tpl.Signals[j].Key)
					}
					if a.role == roleRenderer {
						gpus[z.parts[0]] = true
					}
				}
				// one value, all its signals: no signal still says the template's renderer
				for j := range m.Signals {
					if sh, ok := shapeOf(m.Signals[j].Raw, enc); ok && sh.role == roleRenderer && sh.parts[0] != d.Renderer && sh.parts[0] == tplRenderer(tpl) {
						t.Fatalf("%s %s: %s still says %s next to the donor's %s", id, host, m.Signals[j].Key, sh.parts[0], d.Renderer)
					}
				}
			}
			if len(gpus) > 0 {
				applied++
				if len(gpus) < 4 {
					t.Errorf("%s %s: 10 bodies carried only %d GPUs", id, host, len(gpus))
				}
			} else {
				t.Logf("%s %s: no donor applies (template GPU roles not one value each)", id, host)
			}
		}
	}
	t.Logf("donor applied on %d/%d templates", applied, total)
	if applied*2 < total {
		t.Errorf("donor applied on only %d of %d templates", applied, total)
	}
}

func tplRenderer(f *FirstPost) string {
	d, _ := DeviceOf(f, EmbeddedDonors().constSet())
	return d.Renderer
}

func TestFixNetRTT(t *testing.T) {
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
	for _, k := range []int{0, 65, 67} {
		for _, sep := range []string{",", "@"} {
			plain := `["4g"` + sep + `0` + sep + `"null"]`
			// the shifted UA makes it an encoding build's post, read under every shift
			f := &FirstPost{Signals: []KV{{"a", JSString(shiftAlpha(plain, k))}, {"b", JSString(shiftAlpha(`["4g",-1,"null"]`, k))},
				{"u", JSString(shiftAlpha(ua, k))}}}
			if n := f.FixNetRTT(); n != 1 {
				t.Fatalf("shift %d sep %q: %d fixed, want 1", k, sep, n)
			}
			var got string
			json.Unmarshal(f.Signals[0].Raw, &got)
			if want := `["4g"` + sep + `-1` + sep + `"null"]`; shiftAlpha(got, -k) != want {
				t.Errorf("shift %d: %s, want %s", k, shiftAlpha(got, -k), want)
			}
		}
	}
}

// TestSetChromeFullMovesThePatch: a template already on 156 takes another 156 build in uaFullVersion and the
// fullVersionList; the UA and the short brand list stay.
func TestSetChromeFullMovesThePatch(t *testing.T) {
	const (
		ua     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
		full48 = `[{"brand":"Not:A-Brand","version":"8.0.0.0"},{"brand":"Chromium","version":"156.0.8078.48"},{"brand":"Google Chrome","version":"156.0.8078.48"}]`
		short  = `[{"brand":"Not:A-Brand","version":"8"},{"brand":"Chromium","version":"156"},{"brand":"Google Chrome","version":"156"}]`
	)
	for _, k := range []int{0, 65} {
		f := &FirstPost{}
		for i, v := range []string{ua, "156.0.8078.48", full48, short} {
			f.Signals = append(f.Signals, KV{string(rune('a' + i)), JSString(shiftAlpha(v, k))})
		}
		if _, err := f.SetChromeFull("156", "156.0.8078.74"); err != nil {
			t.Fatal(err)
		}
		get := func(i int) string { var s string; json.Unmarshal(f.Signals[i].Raw, &s); return shiftAlpha(s, -k) }
		if get(0) != ua || get(3) != short {
			t.Errorf("shift %d: UA or short brands changed: %s / %s", k, get(0), get(3))
		}
		if get(1) != "156.0.8078.74" || get(2) != strings.ReplaceAll(full48, "8078.48", "8078.74") {
			t.Errorf("shift %d: full version not moved: %s / %s", k, get(1), get(2))
		}
	}
	if _, err := (&FirstPost{}).SetChromeFull("156", "155.0.8059.85"); err == nil {
		t.Error("a build of another major was accepted")
	}
}
