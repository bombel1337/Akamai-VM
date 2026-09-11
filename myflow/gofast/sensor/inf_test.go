package sensor

import (
	"testing"
)

// TestInfEmptyByDefault pins the `inf` decision and keeps both readings reachable.
//
// The two stored cleared references — the vendor fixture (akamai's own script, _abck ~0~, inf empty on
// all 8 posts) and hyper's cleared session — say empty. RE_STATE cont.32 recorded a live clearing session
// where inf == ffs. A structural diff of a session that did NOT clear against the fixture, decoded with
// the delivery's real transpose seed, found `inf` to be the ONLY field differing between them.
//
// So empty is the default and GOFAST_INF=ffs restores the other reading. This test exists because the
// evidence conflicts: whichever way a future session settles it, the switch must keep working.
func TestInfEmptyByDefault(t *testing.T) {
	fx := loadFixtureForTest(t)

	// SUPERSEDED 2026-09-10. This used to require ffs to stay POPULATED while inf went empty, from
	// cont.32's reading. A live `vendor accept --dump`, decoded on both sides of one session, shows the
	// vendor emitting inf === ffs === "" on every post of a session that CLEARED, while we emitted an
	// empty inf beside a 180-character ffs — so the old pair was not a valid state at all. The invariant
	// (one value, written twice) is what both readings actually agree on; see TestInfEqualsFfs.
	t.Run("default leaves both empty", func(t *testing.T) {
		for i, g := range generateSession(t, fx, 3) {
			empty := func(s string) bool { return s == "" || s == `""` }
			if !empty(g["inf"]) {
				t.Errorf("post%d: inf should be empty by default, got %.60q", i, g["inf"])
			}
			if !empty(g["ffs"]) {
				t.Errorf("post%d: ffs should be empty by default too, got %.60q", i, g["ffs"])
			}
		}
	})

	t.Run("GOFAST_INF=ffs restores inf==ffs", func(t *testing.T) {
		t.Setenv("GOFAST_INF", "ffs")
		for i, g := range generateSession(t, fx, 3) {
			if g["inf"] != g["ffs"] {
				t.Errorf("post%d: with GOFAST_INF=ffs, inf should equal ffs\n  inf=%.60q\n  ffs=%.60q",
					i, g["inf"], g["ffs"])
			}
		}
	})
}
