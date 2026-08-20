package sensor

import (
	"sort"
	"strings"
	"testing"
)

// TestVendorPerPostProfile prints our per-post fields beside the vendor's, post by post, for the 24
// fields the script actually varies. Reporting only — it never fails.
//
// The session-constant half is already at 100% (TestVendorValueScoreboard). This is the other half: the
// counters and event streams. They cannot be asserted equal — they depend on how much the visitor
// moved and typed — but the SHAPE of the progression and the order of magnitude should agree with a
// session that cleared, and a glance at this table is how that gets checked.
func TestVendorPerPostProfile(t *testing.T) {
	fx := loadFixtureForTest(t)
	full := fx.FullPosts()
	if len(full) < 3 {
		t.Skip("fixture has too few full posts")
	}
	n := len(full)
	if n > 4 {
		n = 4
	}
	ours := generateSession(t, fx, n+1)[1:] // skip our reduced first post, as the fixture's is skipped

	vendorFlat := make([]map[string]string, 0, n)
	for i := 0; i < n; i++ {
		f, err := FlattenGrid(full[i].Canonical)
		if err != nil {
			t.Fatalf("flatten vendor post %d: %v", i, err)
		}
		vendorFlat = append(vendorFlat, f)
	}

	fields := append([]string(nil), fx.FieldClass.PerPost...)
	sort.Strings(fields)

	t.Logf("per-post profile over %d full posts (vendor session CLEARED with these values)", n)
	t.Logf("%-13s %-9s %s", "field", "source", "posts →")
	for _, f := range fields {
		vrow := make([]string, 0, n)
		orow := make([]string, 0, n)
		for i := 0; i < n; i++ {
			vrow = append(vrow, cell(vendorFlat[i][f]))
			if i < len(ours) {
				orow = append(orow, cell(ours[i][f]))
			}
		}
		t.Logf("%-13s %-9s %s", f, "vendor", strings.Join(vrow, " "))
		t.Logf("%-13s %-9s %s", "", "gofast", strings.Join(orow, " "))
	}
}

func cell(s string) string {
	s = strings.Trim(s, `"`)
	if s == "" {
		s = "-"
	}
	if len(s) > 16 {
		s = s[:16] + "…"
	}
	return padRight(s, 17)
}

func padRight(s string, n int) string {
	for len(s) < n {
		s += " "
	}
	return s
}
