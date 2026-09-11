package sensor

import (
	"math/rand"
	"os"
	"strings"
	"testing"
)

func TestAjrOnTheWire(t *testing.T) {
	if os.Getenv("AJRCHECK") == "" {
		t.Skip("set AJRCHECK=1")
	}
	fx := loadFixtureForTest(t)
	sd, _ := fx.ScriptData()
	const anchor = int64(1787155178871)
	for post := 0; post < 3; post++ {
		rng := rand.New(rand.NewSource(anchor + int64(post)))
		wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
			"https://accounts.zalando.com/authenticate", fx.Endpoint,
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36",
			"pl-PL,pl;q=0.9", anchor+int64(post)*2000+1000, anchor, post, rng)
		canon, _, _, ok := DecodeWire(wire)
		if !ok {
			t.Fatalf("post%d: decode failed", post)
		}
		v, _ := GetGridField(canon, "ajr")
		v = strings.Trim(v, `"`)
		head := strings.Split(v, "|")[0]
		t.Logf("post%d prefix=%s", post, strings.Join(strings.Split(wire, ";")[:4], ";"))
		t.Logf("        ajr=%.72s", v)
		if len(head) < 40 {
			t.Errorf("post%d: ajr head is not the base64 digest form: %q", post, head)
		}
	}
}
