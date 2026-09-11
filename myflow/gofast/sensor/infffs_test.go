package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

// `inf` and `ffs` are ONE value the script writes into two fields. Every reference agrees on that even
// where they disagree on the value: a live vendor session that CLEARED carries inf === ffs (both empty)
// on all three posts, and the cont.32 clearing session carried them byte-identical while POPULATED.
//
// We were emitting inf="" alongside a 180-character ffs on every post — a self-contradiction inside one
// request, the same class of defect as the UA-CH mismatch rather than a mere difference from a stored
// session. This test makes the invariant unbreakable in BOTH modes, so the value can still be A/B'd
// without either half drifting on its own.
func TestInfEqualsFfs(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const anchor = int64(1787155178871)

	for _, mode := range []struct{ name, env string }{
		{"default (both populated — the login-form page)", ""},
		{"GOFAST_INF=empty (both empty — the bare page)", "empty"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			if mode.env == "" {
				os.Unsetenv("GOFAST_INF")
			} else {
				t.Setenv("GOFAST_INF", mode.env)
			}
			for post := 0; post < 3; post++ {
				rng := rand.New(rand.NewSource(anchor + int64(post)))
				wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
					"https://accounts.zalando.com/authenticate", fx.Endpoint,
					"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
					"pl-PL,pl;q=0.9", anchor+int64(post)*3000, anchor, post, rng)
				r := DecodeV3(wire)
				if !r.OK {
					t.Fatalf("post%d: DecodeV3: %s", post, r.Reason)
				}
				var grid map[string]json.RawMessage
				if err := json.Unmarshal([]byte(InvTransposeGrid(r.Plain, sd.Key)), &grid); err != nil {
					t.Fatalf("post%d: unmarshal: %v", post, err)
				}
				inf, ffs := string(grid["inf"]), string(grid["ffs"])
				if inf != ffs {
					t.Errorf("post%d: inf and ffs disagree — the script writes one value into both\n  inf=%.60s\n  ffs=%.60s",
						post, inf, ffs)
				}
				// and the mode must actually have taken effect, or the test above passes vacuously
				empty := inf == `""`
				if mode.env == "" && empty {
					t.Errorf("post%d: default mode left inf/ffs empty; the login-form page carries the stream", post)
				}
				if mode.env == "empty" && !empty {
					t.Errorf("post%d: GOFAST_INF=empty left inf/ffs populated (%.40s)", post, inf)
				}
			}
		})
	}
}

// TestKeyboardWidthSurvivesEmptyFfs guards the coupling the fix had to preserve: the keyboard block's
// page width is read from ffs field 4, so emptying ffs must not silently swap in a default.
func TestKeyboardWidthSurvivesEmptyFfs(t *testing.T) {
	const withFfs = `{"ffs":"0,2,0,1,864,864,0;","kev":""}`
	if got := ffsLayoutWidth(withFfs); got != 864 {
		t.Errorf("ffsLayoutWidth read %d from a populated ffs, want 864", got)
	}
	// after the value is blanked the reader can only fall back — which is why it is now called first
	if got := ffsLayoutWidth(`{"ffs":"","kev":""}`); got != 864 {
		t.Errorf("fallback width = %d, want 864", got)
	}
}
