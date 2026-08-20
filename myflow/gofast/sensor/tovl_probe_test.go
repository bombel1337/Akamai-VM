package sensor

import (
	"fmt"
	"math/rand"
	"testing"
)

// TestTovlAjrRelations inspects the two fields the live bisect showed break the clear when OUR values
// are substituted into the vendor's cleared grid: tovl and ajr. mc, mevl and tst were each fine alone,
// so magnitude is not the whole story — the question is which INTERNAL RELATION we break.
func TestTovlAjrRelations(t *testing.T) {
	fx := loadFixtureForTest(t)
	t.Log("VENDOR (its own cleared posts):")
	for _, p := range fx.FullPosts() {
		f, err := FlattenGrid(p.Canonical)
		if err != nil {
			continue
		}
		t.Logf("  mevl=%-9s tovl=%-9s tst=%-9s  tovl-mevl=%-8s ajr=%.52s",
			f["mst.mevl"], f["mst.tovl"], f["mst.tst"], sub(f["mst.tovl"], f["mst.mevl"]), f["ajr"])
	}

	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	t.Log("GOFAST (same delivery):")
	const anchor = int64(1787155178871)
	for post := 0; post < 4; post++ {
		rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
		wire := GenerateLoginSensor(4471110, sd.Key, sd, sd.Ver,
			"https://accounts.zalando.com/authenticate", fx.Endpoint,
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
			"en-US,en;q=0.9", anchor+int64(post)*2000+1000, anchor, post, rng)
		r := DecodeV3(wire)
		f, err := FlattenGrid(invTranspose(r.Plain, ":", sd.Key))
		if err != nil {
			continue
		}
		t.Logf("  mevl=%-9s tovl=%-9s tst=%-9s  tovl-mevl=%-8s ajr=%.52s",
			f["mst.mevl"], f["mst.tovl"], f["mst.tst"], sub(f["mst.tovl"], f["mst.mevl"]), f["ajr"])
	}
}

func sub(a, b string) string {
	var x, y int
	fmt.Sscan(a, &x)
	fmt.Sscan(b, &y)
	return fmt.Sprint(x - y)
}
