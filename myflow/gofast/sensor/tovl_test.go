package sensor

import (
	"encoding/json"
	"strings"
	"testing"
)

// tovl is a DERIVED total, not a free field: the server recomputes it from the velocity components the
// same grid posts, so a generator that invents it is self-contradictory on a check that costs the server
// nothing.
//
//	tovl == (kevl-kevl0) + (mevl-mevl0) + (tevl-tevl0) + devl + dmvl + pevl
//
// kevl0/mevl0/tevl0 are the session's OPENING values (post 0's: 1/32/32), so each accumulator contributes
// only what it gained during the session.
//
// This replaced `tovl = mevl + 77`, a constant fitted to the vendor fixture. 77 was right there purely by
// coincidence (devl+dmvl-mevl0 == 109-32), and wrong everywhere else: our own sessions run devl/dmvl 66/65
// and need 99. akamai-v3.fxnatic.dev's "sum of component velocities must match tovl" check reported our
// live posts exactly 22 short (109 vs 131, 76883 vs 76905), and correcting tovl took that post from 12/13
// to 13/13 validators passed.
func tovlInvariant(m map[string]float64, kevl0, mevl0, tevl0 float64) float64 {
	return (m["kevl"] - kevl0) + (m["mevl"] - mevl0) + (m["tevl"] - tevl0) + m["devl"] + m["dmvl"] + m["pevl"]
}

// mstOf flattens a grid's `mst` array-of-singletons into one numeric map.
func mstOf(t *testing.T, canon string) map[string]float64 {
	t.Helper()
	var g struct {
		Mst []map[string]interface{} `json:"mst"`
	}
	if err := json.Unmarshal([]byte(canon), &g); err != nil {
		t.Fatalf("unmarshal grid: %v", err)
	}
	out := map[string]float64{}
	for _, e := range g.Mst {
		for k, v := range e {
			if f, ok := v.(float64); ok {
				out[k] = f
			}
		}
	}
	return out
}

// TestTovlInvariantHoldsOnVendorFixture pins the invariant to ground truth: Akamai's OWN script, on the
// login endpoint, in a session that cleared (_abck ~0~). All 8 posts must satisfy it — including the
// submit posts, where kevl jumps and the old constant-gap model diverges by ~572k.
func TestTovlInvariantHoldsOnVendorFixture(t *testing.T) {
	fx := loadFixtureForTest(t)
	if len(fx.Posts) == 0 {
		t.Fatal("fixture has no posts")
	}
	base := mstOf(t, fx.Posts[0].Canonical)
	k0, m0, e0 := base["kevl"], base["mevl"], base["tevl"]
	for _, p := range fx.Posts {
		m := mstOf(t, p.Canonical)
		if want := tovlInvariant(m, k0, m0, e0); m["tovl"] != want {
			t.Errorf("post%d: tovl=%.0f, but its own components sum to %.0f", p.Index, m["tovl"], want)
		}
	}
}

// TestGeneratedTovlSatisfiesInvariant is the same check against what gofast emits.
func TestGeneratedTovlSatisfiesInvariant(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	grids := generateSession(t, fx, 4)
	_ = sd
	if len(grids) == 0 {
		t.Fatal("no grids generated")
	}
	// FlattenGrid namespaces nested singleton arrays, so these live under "mst.". Reading the bare names
	// makes every component 0 and the assertion vacuously true — which is exactly how the first version of
	// this test passed while checking nothing.
	atof := func(m map[string]string) map[string]float64 {
		o := map[string]float64{}
		for _, k := range []string{"kevl", "mevl", "tevl", "devl", "dmvl", "pevl", "tovl"} {
			raw, ok := m["mst."+k]
			if !ok {
				t.Fatalf("flattened grid has no mst.%s — FlattenGrid's key shape changed", k)
			}
			o[k] = float64(atoiOr(strings.Trim(raw, `"`), 0))
		}
		return o
	}
	base := atof(grids[0])
	k0, m0, e0 := base["kevl"], base["mevl"], base["tevl"]
	nonZero := false
	for i, flat := range grids {
		m := atof(flat)
		want := tovlInvariant(m, k0, m0, e0)
		if m["tovl"] != want {
			t.Errorf("post%d: generated tovl=%.0f, but our own components sum to %.0f (short by %.0f)",
				i, m["tovl"], want, want-m["tovl"])
		}
		if m["tovl"] != 0 {
			nonZero = true
		}
	}
	// guard against the vacuous pass: if every component read as 0 the assertion above is 0 == 0.
	if !nonZero {
		t.Fatal("every post reported tovl=0 — the components are not being read, so this proved nothing")
	}
}
