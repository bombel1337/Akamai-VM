package sensor

import (
	"strings"
	"testing"
)

// TestInfFollowsThePage pins the `inf`/`ffs` value and keeps both readings reachable.
//
// The references disagreed for years of this log because they were captured on DIFFERENT PAGES. ffs is
// the page's form-field layout stream: the vendor sends it empty from the bare /authenticate page and
// sends our canonical's exact stream from the full login URL, where the form renders. The app posts from
// the full login URL, so populated is the default; GOFAST_INF=empty is the bare page. Either way
// inf === ffs (TestInfEqualsFfs).
//
// CORRECTED, 2026-09-12: field 2 is not a constant, so this test no longer demands one.
//
// It used to require the -1 form. That form is real — the Mac/Chrome-151 vendor fixture that CLEARED
// carries it — but so is 2, which the Windows/Chrome-153 capture that cleared carries. Both are genuine;
// the column varies by capture. The generator was forcing -1 over the canonical's own stream, and this
// test pinned that in place. It now asserts the canonical's value, whatever machine the canonical came
// from, which is what the generator emits.
func TestInfFollowsThePage(t *testing.T) {
	fx := loadFixtureForTest(t)
	// The first two layout entries of the session that cleared (sensor/login_canonical.json).
	const vendorFormHead = `0,2,0,1,864,864,0;1,2,0,0,2153,883,0;`

	t.Run("default carries the login form's stream", func(t *testing.T) {
		for i, g := range generateSession(t, fx, 3) {
			if !strings.HasPrefix(strings.Trim(g["ffs"], `"`), vendorFormHead) {
				t.Errorf("post%d: ffs=%.60q, want the login form's layout stream", i, g["ffs"])
			}
			if g["inf"] != g["ffs"] {
				t.Errorf("post%d: inf and ffs disagree\n  inf=%.60q\n  ffs=%.60q", i, g["inf"], g["ffs"])
			}
		}
	})

	t.Run("GOFAST_INF=empty is the bare page", func(t *testing.T) {
		t.Setenv("GOFAST_INF", "empty")
		for i, g := range generateSession(t, fx, 3) {
			empty := func(s string) bool { return s == "" || s == `""` }
			if !empty(g["inf"]) || !empty(g["ffs"]) {
				t.Errorf("post%d: GOFAST_INF=empty left inf=%.30q ffs=%.30q", i, g["inf"], g["ffs"])
			}
		}
	})
}
