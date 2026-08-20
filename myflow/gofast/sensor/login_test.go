package sensor

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// invTranspose lives in wiredecode.go (non-test) so the pool builder can use it too.

// TestGenerateLoginSensor: a generated login sensor decodes, and inverse-transposing the payload with the same
// seed recovers a valid canonical JSON grid carrying our per-session identity (section0/pageURL/UA). This proves
// the full pipeline (build canonical -> transpose -> cipher) is self-consistent and akamai-invertible.
func TestGenerateLoginSensor(t *testing.T) {
	const (
		cipherSeed = 3356996
		tseed      = 1174181 // real captured transpose seed for this cipher seed (from _transpose_capture.md P5)
		section0   = "eaZxLJaBWXZLKsojUy3cfgJzQ+7IGA/8kNNKIT45iss="
		pageURL    = "https://accounts.zalando.com/authenticate?client_id=fashion-store-web"
		scriptURL  = "https://accounts.zalando.com/ksOvSo/CK/Ax/BIvx/3aO7kdNYQHqUk/AbCdEfGhIjKlMnOp/VT0bAQ/Hz0NAkk/gXlIB"
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
		anchor     = int64(1783032900000)
	)
	rng := rand.New(rand.NewSource(1))
	delivery := ScriptData{
		Din: []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8},
		Dvc: "d+j+g+i+b+k+e+l+f+h+c+a+",
		Key: tseed,
		Ver: section0,
	}
	sd := GenerateLoginSensor(cipherSeed, tseed, delivery, section0, pageURL, scriptURL, ua, "en-US,en;q=0.9", anchor+8508, anchor, 0, rng)

	r := DecodeV3(sd)
	if !r.OK {
		t.Fatalf("decode: %s", r.Reason)
	}
	if r.Section0 != section0 {
		t.Fatalf("section0 = %q, want %q", r.Section0, section0)
	}
	if r.Seed != cipherSeed {
		t.Fatalf("cipher seed = %d, want %d", r.Seed, cipherSeed)
	}
	// r.Plain is the transposed grid; inverse-transpose it back to canonical and require valid JSON.
	canon := invTranspose(r.Plain, ":", tseed)
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canon), &obj); err != nil {
		t.Fatalf("inverse-transposed grid is not valid JSON: %v\nhead: %.200s", err, canon)
	}
	// identity substitutions landed in the canonical grid
	if got := string(obj["ver"]); got != `"`+section0+`"` {
		t.Fatalf("ver = %s, want section0", got)
	}
	if !strings.Contains(canon, pageURL) {
		t.Fatalf("pageURL not substituted into pur")
	}
	if !strings.Contains(canon, "AbCdEfGhIjKlMnOp") {
		t.Fatalf("scriptUrl segment not substituted into ffl")
	}
	if strings.Contains(canon, "HeadlessChrome") {
		t.Fatalf("HeadlessChrome artifact not normalized")
	}
	// meta shape: 6 comma-separated numbers
	if n := strings.Count(r.Meta, ",") + 1; n != 6 {
		t.Fatalf("meta %q has %d fields, want 6", r.Meta, n)
	}
}
