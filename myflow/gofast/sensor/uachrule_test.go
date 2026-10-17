package sensor

import (
	"fmt"
	"testing"
)

// TestChromeUACHFollowsChromesOwnRule holds every listed major against the rule chrome derives its brand
// list from, so a typo in an entry — a wrong GREASE character, version or position — fails here rather
// than in production, where it ships a browser that never existed and akamai rejects the session.
//
// The rule is chromium's GenerateBrandVersionList seeded by the major. It was recovered by checking it
// against the four majors measured from real sessions (150-153) and then confirmed by 154, which the
// repo owner's own Chrome 154.0.8037.58 reports exactly as the rule predicts.
//
// The BUILD is deliberately not covered: nothing derives it, which is why an unlisted major is refused
// rather than synthesised.
func TestChromeUACHFollowsChromesOwnRule(t *testing.T) {
	for major, entry := range chromeUACH {
		seed := 0
		if _, err := fmt.Sscanf(major, "%d", &seed); err != nil {
			t.Fatalf("major %q is not a number", major)
		}
		want := chromeBrandsFor(seed)
		if len(entry.Brands) != len(want) {
			t.Errorf("major %s: %d brands, want %d", major, len(entry.Brands), len(want))
			continue
		}
		for i := range want {
			if entry.Brands[i] != want[i] {
				t.Errorf("major %s: brand %d is %+v; chrome's rule says %+v", major, i, entry.Brands[i], want[i])
			}
		}
		if entry.Build == "" {
			t.Errorf("major %s: no build", major)
		}
	}
}

// chromeBrandsFor returns the whole brand list chrome builds for a major: the GREASE brand, Chromium and
// Google Chrome, permuted by the seed. An entry's empty Version means "this major", as the table spells it.
func chromeBrandsFor(seed int) []brandEntry {
	chars := []string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	versions := []string{"8", "99", "24"}
	parts := []brandEntry{
		{"Not" + chars[seed%11] + "A" + chars[(seed+1)%11] + "Brand", versions[seed%3]},
		{"Chromium", ""},
		{"Google Chrome", ""},
	}
	orders := [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {2, 0, 1}, {1, 2, 0}, {2, 1, 0}}
	var out []brandEntry
	for _, i := range orders[seed%6] {
		out = append(out, parts[i])
	}
	return out
}
