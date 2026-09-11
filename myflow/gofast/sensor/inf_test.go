package sensor

import (
	"strings"
	"testing"
)

// TestInfFollowsThePage pins the `inf`/`ffs` value and keeps both readings reachable.
//
// The references disagreed for years of this log because they were captured on DIFFERENT PAGES. ffs is
// the page's form-field layout stream: the vendor sends it empty from the bare /authenticate page and
// sends our canonical's exact stream (field 2 = -1) from the full login URL, where the form renders.
// The app posts from the full login URL, so populated is the default; GOFAST_INF=empty is the bare page.
// Either way inf === ffs (TestInfEqualsFfs).
func TestInfFollowsThePage(t *testing.T) {
	fx := loadFixtureForTest(t)
	// The first nine-entry layout row the vendor sent from the login form on 2026-09-11.
	const vendorFormHead = `0,-1,0,1,864,864,0;1,-1,0,0,2153,883,0;`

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
