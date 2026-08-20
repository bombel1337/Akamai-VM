package sensor

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// TestVersionConsistency asserts that after genFromBundle normalizes a real Chrome-150 capture to a target
// Chrome-146 UA, NO residual capture-version token (Chrome/150, brand "150"/"150.x.x.x") remains anywhere in the
// decoded grid, and every browser-version token equals the single target version. This is the offline gate for the
// cross-layer identity-consistency fix (RE_STATE: the mixed-version sensor was the ~-1~ cause).
func TestVersionConsistency(t *testing.T) {
	if PoolSize() == 0 {
		t.Skip("empty pool")
	}
	targetUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"
	prog, ok := pickProgression(0)
	if !ok {
		t.Fatal("no progression")
	}
	rng := rand.New(rand.NewSource(1))
	sd := genFromBundle(prog.Posts[0], 4337972, 520228,
		"9BM3o1p2oDSAUcXf0y0ehu311xPLJpUBSw5vEE4oXO0=",
		"https://accounts.zalando.com/authenticate",
		"https://accounts.zalando.com/AA/uLiiSb9SuNrOfX3u/BB",
		targetUA, 1783400000000, rng)

	canon, _, _, dok := DecodeWire(sd)
	if !dok {
		t.Fatal("generated sensor did not decode")
	}

	// capture major (from the pool bundle) must be GONE; target major must be the ONLY Chrome version present.
	capMaj := chromeMajor(prog.Posts[0].Canon) // e.g. "150"
	tgtMaj := chromeMajor(targetUA)            // "146"
	t.Logf("capture major=%s target major=%s", capMaj, tgtMaj)

	// 1) no residual Chrome/<capMaj> anywhere
	if capMaj != tgtMaj && strings.Contains(canon, "Chrome/"+capMaj) {
		t.Errorf("residual Chrome/%s in output UA fields", capMaj)
	}
	// 2) no residual brand version "<capMaj>" (as a version value)
	if capMaj != tgtMaj {
		if m := regexp.MustCompile(`"version":"` + capMaj + `(?:\.\d+)*"`).FindString(canon); m != "" {
			t.Errorf("residual brand version %q in output", m)
		}
	}
	// 3) every Chrome/NN token equals the target major
	for _, m := range regexp.MustCompile(`Chrome/(\d+)`).FindAllStringSubmatch(canon, -1) {
		if m[1] != tgtMaj {
			t.Errorf("Chrome/%s token != target %s", m[1], tgtMaj)
		}
	}
	// 4) every Chromium / Google Chrome brand version's major equals the target
	for _, m := range regexp.MustCompile(`"brand":"(?:Chromium|Google Chrome)","version":"(\d+)`).FindAllStringSubmatch(canon, -1) {
		if m[1] != tgtMaj {
			t.Errorf("brand version major %s != target %s", m[1], tgtMaj)
		}
	}
	// 5) identity actually swapped
	if !strings.Contains(canon, `"ver":"9BM3o1p2`) {
		t.Error("ver (section0) not swapped")
	}
	// count how many Chrome tokens + brand versions we normalized (sanity)
	nChrome := len(regexp.MustCompile(`Chrome/`+tgtMaj).FindAllString(canon, -1))
	nBrand := len(regexp.MustCompile(`"brand":"(?:Chromium|Google Chrome)","version":"`+tgtMaj).FindAllString(canon, -1))
	t.Logf("normalized: Chrome/%s tokens=%d, brand(%s) versions=%d", tgtMaj, nChrome, tgtMaj, nBrand)
	if nChrome == 0 || nBrand == 0 {
		t.Errorf("expected normalized UA(%d)+brand(%d) tokens present", nChrome, nBrand)
	}
}
