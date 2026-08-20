package sensor

import (
	"math/rand"
	"strings"
	"testing"
)

// TestAjrShapeAcrossSeeds checks our ajr against the vendor's structural invariants over many seeds,
// since a live bisect showed it breaks on SOME runs (the RNG occasionally picks a bad shape).
func TestAjrShapeAcrossSeeds(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, _ := fx.ScriptData()
	bad := 0
	for seed := int64(0); seed < 200; seed++ {
		for post := 1; post < 4; post++ {
			rng := rand.New(rand.NewSource(seed*100 + int64(post)))
			wire := GenerateLoginSensor(4471110, sd.Key, sd, sd.Ver,
				"https://accounts.zalando.com/authenticate", fx.Endpoint,
				"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
				"en-US,en;q=0.9", 1787155178871+int64(post)*2000, 1787155178871, post, rng)
			r := DecodeV3(wire)
			f, _ := FlattenGrid(invTranspose(r.Plain, ":", sd.Key))
			ajr := strings.Trim(f["ajr"], `"`)
			mc := f["mst.mc"]
			if reason := ajrViolates(ajr, mc); reason != "" {
				bad++
				if bad <= 12 {
					t.Logf("seed %d post %d: %s  ajr=%s mc=%s", seed, post, reason, ajr, mc)
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("ajr shape violations: %d of %d", bad, 200*3)
	} else {
		t.Logf("ajr shape valid on all %d generated posts", 200*3)
	}
}

// ajrViolates checks the vendor's invariants: "1,V,2,V/2,K,V/K|N|N,..." with exact divisions and
// tail[0]==N. Returns "" when the shape is valid.
func ajrViolates(ajr, mc string) string {
	parts := strings.Split(ajr, "|")
	if len(parts) != 3 {
		return "not 3 pipe-parts"
	}
	pf := strings.Split(parts[0], ",")
	if len(pf) != 6 {
		return "pairs not 6 fields"
	}
	V := atoiOr(pf[1], -1)
	v2 := atoiOr(pf[3], -1)
	K := atoiOr(pf[4], -1)
	vk := atoiOr(pf[5], -1)
	if K == 0 || V/2 != v2 || V/K != vk {
		return "V/2 or V/K not exact"
	}
	// tail[0] == N only when N >= 0. On idle posts N is -1 and the tail opens with a small count
	// instead (vendor: "…|-1|4,1,37,…"), so the equality does not apply there.
	tail := strings.Split(parts[2], ",")
	if parts[1] != "-1" && parts[1] != tail[0] {
		return "tail[0] != N"
	}
	return ""
}
