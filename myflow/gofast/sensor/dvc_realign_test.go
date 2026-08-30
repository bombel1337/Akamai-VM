package sensor

import (
	"math/rand"
	"strings"
	"testing"
)

// The live harness ALIGNS our UA to the browser's Chrome major before generating, so din.ua is rewritten by
// normalizeUAVersion while synthDvcPrefix is handed the caller's `ua` string. If those two disagree by even
// one byte the posted dvc hashes a different UA than the grid carries, and the server recomputing dvc from
// posted data would reject it. The fixture test only ever used the canonical's own version, where
// normalizeUAVersion is a no-op — so it could not see this.
func TestDvcSelfConsistentUnderUARealignment(t *testing.T) {
	t.Logf("canonical UA: %s", CanonicalLoginUA())
	fx := loadFixtureForTest(t)
	sd, _ := fx.ScriptData()
	for _, ua := range []string{
		CanonicalLoginUA(),
		strings.Replace(CanonicalLoginUA(), "Chrome/151.0.0.0", "Chrome/168.0.0.0", 1),
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/168.0.0.0 Safari/537.36",
	} {
		for post := 0; post < 6; post++ {
			rng := rand.New(rand.NewSource(int64(post)*7 + 1))
			wire := GenerateLoginSensor(4471110, sd.Key, sd, sd.Ver,
				"https://accounts.zalando.com/authenticate", fx.Endpoint, ua,
				"en-US,en;q=0.9", 1787155178871+int64(post)*2000, 1787155178871, post, rng)
			grid := InvTransposeGrid(DecodeV3(wire).Plain, sd.Key)
			postedUA, _ := GetGridField(grid, "ua")
			postedUA = strings.Trim(postedUA, `"`)
			synced, ok := RecomputeDvc(grid)
			if changed := ok && synced != grid; changed {
				t.Errorf("ua=%q post%d: dvc NOT self-consistent (RecomputeDvc changed it); grid ua=%q",
					shortUA(ua), post, shortUA(postedUA))
			}
			if postedUA != ua {
				t.Logf("  ua=%q post%d: grid din.ua DIFFERS from the ua passed in -> %q",
					shortUA(ua), post, shortUA(postedUA))
			}
		}
	}
}

func shortUA(s string) string {
	if i := strings.Index(s, "Chrome/"); i >= 0 {
		return s[i:]
	}
	return s
}
