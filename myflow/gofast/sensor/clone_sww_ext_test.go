package sensor

import (
	"math/rand"
	"strings"
	"testing"
)

// hasSwwExt reports whether a grid's raw sww string carries an `ext` key, tolerating the escaped and
// unescaped JSON forms the other sww tests check.
func hasSwwExt(g string) bool {
	sww, ok := GetGridField(g, "sww")
	if !ok {
		return false
	}
	return strings.Contains(sww, `"ext":`) || strings.Contains(sww, `\"ext\":`)
}

// cloneFullPost1 builds a grid_clone session (charsum ajr + an anchor that reliably clones, as the
// clone_sww_odd test uses) and returns post 1, a full post, as an inv-transposed grid string.
func cloneFullPost1(t *testing.T) string {
	t.Helper()
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_EXP", "")
	t.Setenv("GOFAST_INF", "")
	const (
		tseed    = 5198923
		section0 = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		ua       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"
		anchor   = int64(1791613244000)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: section0, Ajr: &AjrEncoding{Kind: "charsum"},
	}
	act := &LoginActivity{Exp: "grid_clone"}
	wire := GenerateLoginSensor(4342068, tseed, sd, section0, "https://accounts.zalando.com/authenticate",
		"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor+300, anchor, 1,
		rand.New(rand.NewSource(1)), act)
	r := DecodeV3(wire)
	if !r.OK {
		t.Fatalf("post 1 did not decode: %s", r.Reason)
	}
	if act.Clone == 0 {
		t.Fatalf("post 1 fell back to the fresh generator, not a clone — test anchor no longer clones")
	}
	return InvTransposeGrid(r.Plain, tseed)
}

// TestCloneSwwExtGatedByGen1205 pins the 2026-12-08 per-delivery rule: sww.ext is part of the GEN1205 block,
// which is PER-DELIVERY and default OFF. The 2026-12-05/06 deliveries emitted it (Hyper's hypergood.har carried
// sww.ext="29|0,0,0"), but the 2026-12-07/08 deliveries (realbrows.har Chrome 158, CE8 sandbox) do NOT — a
// non-GEN1205 body that ships ext clears _abck but fails username-lookup. So by DEFAULT the clone STRIPS ext
// (matching the current real browser); only GOFAST_GEN1205=on keeps it, for a delivery known to be GEN1205.
func TestCloneSwwExtGatedByGen1205(t *testing.T) {
	// default (no override): the current-script shape — ext dropped.
	if g := cloneFullPost1(t); hasSwwExt(g) {
		sww, _ := GetGridField(g, "sww")
		t.Errorf("default clone must STRIP sww.ext to match the current real browser (non-GEN1205): %.120s", sww)
	}

	// explicit on: the 2026-12-05/06 GEN1205 shape — ext kept.
	t.Setenv("GOFAST_GEN1205", "on")
	if g := cloneFullPost1(t); !hasSwwExt(g) {
		sww, _ := GetGridField(g, "sww")
		t.Errorf("GOFAST_GEN1205=on must keep sww.ext (the GEN1205 delivery emits it): %.120s", sww)
	}
}
