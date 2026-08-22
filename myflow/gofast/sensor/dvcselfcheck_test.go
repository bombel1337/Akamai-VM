package sensor

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// TestDvcSelfConsistent decodes a gofast-generated login sensor and checks that its posted dvc equals
// synthDvcPrefix applied to that sensor's OWN posted fields (tovl/delt/ajr/ajt[1]/sts/ua). If the server
// validates dvc by recomputing from posted data, this self-consistency is what makes it clear.
func TestDvcSelfConsistent(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, _ := fx.ScriptData()
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	for post := 1; post < 4; post++ {
		rng := rand.New(rand.NewSource(int64(post) * 7))
		wire := GenerateLoginSensor(4471110, sd.Key, sd, sd.Ver,
			"https://accounts.zalando.com/authenticate", fx.Endpoint, ua,
			"en-US,en;q=0.9", 1787155178871+int64(post)*2000, 1787155178871, post, rng)
		r := DecodeV3(wire)
		f, _ := FlattenGrid(invTranspose(r.Plain, ":", sd.Key))
		tovl, _ := strconv.Atoi(strings.Trim(f["mst.tovl"], `"`))
		delt, _ := strconv.Atoi(strings.Trim(f["mst.delt"], `"`))
		sts, _ := strconv.ParseInt(strings.Trim(f["mst.sts"], `"`), 10, 64)
		ajr := strings.Trim(f["ajr"], `"`)
		ajt := strings.Split(strings.Trim(f["ajt"], `"`), ",")
		postedDvc := strings.Trim(f["mst.dvc"], `"`)
		postedUA := strings.Trim(f["din.ua"], `"`)
		L6 := 0
		if len(ajt) > 1 {
			L6, _ = strconv.Atoi(ajt[1])
		}
		want, _ := synthDvcPrefix(tovl, L6, delt, ajr, sts, postedUA)
		gotPrefix := strings.Split(postedDvc, ",")[0]
		t.Logf("post%d tovl=%d delt=%d sts=%d ajt=%v ua_match=%v", post, tovl, delt, sts, ajt, postedUA == ua)
		if gotPrefix != want {
			t.Errorf("post%d dvc NOT self-consistent: posted=%q recomputed=%q", post, gotPrefix, want)
		} else {
			t.Logf("post%d dvc self-consistent: %s", post, gotPrefix)
		}
	}
}
