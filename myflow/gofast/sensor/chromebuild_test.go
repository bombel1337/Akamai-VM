package sensor

import (
	"math/rand"
	"strings"
	"testing"
)

// TestPickChromeFullVersion: the SBSD patch draw stays within the major's seen builds, and names a real build the
// fullVersionList can be rendered from. (The sensor does not rotate its patch — see poolinject.go.)
func TestPickChromeFullVersion(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	seen := map[string]bool{}
	for i := 0; i < 40; i++ {
		full := PickChromeFullVersion("156", rng)
		if !strings.HasPrefix(full, "156.0.") {
			t.Fatalf("drew %q, not a 156 build", full)
		}
		if _, ok := BrandsJSONFull(full); !ok {
			t.Fatalf("no fullVersionList for %q", full)
		}
		seen[full] = true
	}
	if len(seen) < 4 {
		t.Errorf("40 draws gave %d builds, want several: %v", len(seen), seen)
	}
}
