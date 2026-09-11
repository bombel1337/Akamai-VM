package sensor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A dvc token is a repeat-free selection from the twelve-letter operand vocabulary. Its LENGTH is not a
// correctness signal: a delivery uses the subset of checks it contains.
//
// The tempting mistake is to require all twelve. The cleared vendor fixture disproves it — akamai's own
// script, _abck ~0~, emits `d+b+f+i+c+a+e+g+h+k+` (ten letters, no j, no l) on all eight posts. A length
// rule would reject a session that demonstrably clears.
func TestValidDvcPerm(t *testing.T) {
	cases := []struct {
		name string
		tok  string
		ok   bool
	}{
		{"twelve letters", "c+e+i+l+g+d+h+j+a+b+f+k+", true},
		{"the cleared fixture's ten", "d+b+f+i+c+a+e+g+h+k+", true},
		// '+' is only a delimiter (see normalizeDvcPerm) — validity is a property of the letter SET
		{"delimiters are not what is checked", "cegilbdhjafk", true},
		{"eight letters is still well-formed", "k+a+c+i+j+b+l+e+", true},
		{"repeated letter", "a+a+c+e+i+l+g+d+h+j+b+f+", false},
		{"letter outside the vocabulary", "z+e+i+l+g+d+h+j+a+b+f+k+", false},
		{"empty", "", false},
		{"delimiters only", "+++", false},
	}
	for _, c := range cases {
		err := validDvcPerm(c.tok)
		if c.ok && err != nil {
			t.Errorf("%s: %q rejected: %v", c.name, c.tok, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: %q accepted, want rejected", c.name, c.tok)
		}
	}
}

// TestClearedFixtureDvcIsAccepted is the regression that matters: whatever rule guards dvc, the token a
// cleared session actually used must pass it.
func TestClearedFixtureDvcIsAccepted(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	if err := validDvcPerm(sd.Dvc); err != nil {
		t.Errorf("the cleared fixture's own dvc %q was rejected: %v", sd.Dvc, err)
	}
	if err := sd.Valid(); err != nil {
		t.Errorf("the cleared fixture's own ScriptData was rejected: %v", err)
	}
}

// TestCachedDeliveriesDvcLetterCounts reports the spread of dvc lengths across the cache. It asserts only
// well-formedness; the counts are logged because a delivery whose extraction is short will fail live on
// the dvc check, and there is no way to tell short-because-missed from short-because-that-is-the-delivery
// without the script or a reference sensor.
func TestCachedDeliveriesDvcLetterCounts(t *testing.T) {
	// scriptDataCachePath is relative to the module root; tests run in the package directory.
	path := scriptDataCachePath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if raw, err = os.ReadFile(filepath.Join("..", path)); err != nil {
			t.Skipf("no scriptdata cache: %v", err)
		}
	}
	var m map[string]ScriptData
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("cache is not readable: %v", err)
	}
	counts := map[int]int{}
	for hash, sd := range m {
		if err := validDvcPerm(sd.Dvc); err != nil {
			t.Errorf("delivery %s: %v", hash[:12], err)
			continue
		}
		counts[strings.Count(sd.Dvc, "+")]++
	}
	t.Logf("%d cached deliveries; dvc letter counts: %v", len(m), counts)
}
