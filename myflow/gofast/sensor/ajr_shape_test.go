package sensor

import (
	"encoding/base64"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestAjrShapeAcrossSeeds checks our ajr against the vendor's structural invariants over many seeds,
// since a live bisect showed it breaks on SOME runs (the RNG occasionally picks a bad shape).
func TestAjrShapeAcrossSeeds(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, _ := fx.ScriptData()
	seeds := int64(200)
	if testing.Short() {
		seeds = 40 // each seed builds 3 full sensors (trajectory search); keep -short runnable
	}
	bad := 0
	for seed := int64(0); seed < seeds; seed++ {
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
		t.Errorf("ajr shape violations: %d of %d", bad, seeds*3)
	} else {
		t.Logf("ajr shape valid on all %d generated posts", seeds*3)
	}
}

// ajrViolates checks the vendor's invariants for `<head>|N|tail`. Returns "" when the shape is valid.
//
// Part 1 has TWO accepted forms, because the script changed. Current deliveries emit a per-post SHA-256
// as base64 of its 64-char hex text; older ones emitted index/value pairs `1,V,2,V/2,K,V/K` with exact
// divisions. Both are checked so the GOFAST_AJR=numeric escape hatch stays covered.
//
// Parts 2 and 3 did not change: N, then a tail whose first element repeats N when N >= 0.
func ajrViolates(ajr, mc string) string {
	parts := strings.Split(ajr, "|")
	if len(parts) != 3 {
		return "not 3 pipe-parts"
	}
	if pf := strings.Split(parts[0], ","); len(pf) == 6 {
		// legacy pair form
		V := atoiOr(pf[1], -1)
		v2 := atoiOr(pf[3], -1)
		K := atoiOr(pf[4], -1)
		vk := atoiOr(pf[5], -1)
		if K == 0 || V/2 != v2 || V/K != vk {
			return "V/2 or V/K not exact"
		}
	} else {
		// current digest form: base64 of a 64-char lowercase hex string
		raw, err := base64.StdEncoding.DecodeString(parts[0])
		if err != nil {
			return "head is neither 6 pair-fields nor base64"
		}
		if len(raw) != 64 {
			return fmt.Sprintf("head decodes to %d chars, want a 64-char hex digest", len(raw))
		}
		for _, c := range string(raw) {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return "head decodes to non-hex"
			}
		}
	}
	// tail[0] == N only when N >= 0. On idle posts N is -1 and the tail opens with a small count
	// instead (vendor: "…|-1|4,1,37,…"), so the equality does not apply there.
	tail := strings.Split(parts[2], ",")
	if parts[1] != "-1" && parts[1] != tail[0] {
		return "tail[0] != N"
	}
	return ""
}
