package sensor

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// TestWindowsGridStaysWindowsAcrossUAs asserts the one invariant the whole rebase rests on.
//
// The canonical is now a session harvested from a real Windows Chrome that cleared, so the device is
// genuinely Windows rather than a Mac grid with a device spliced into it (splicing was measured to break
// a payload that otherwise clears — the grid self-attests its device through derived hashes).
//
// Per-caller, ONLY the user agent and the UA-CH brands may change. This checks that for every Chrome
// major we can serve:
//
//   - the platform stays Win32 and the OS stays Windows — the caller's UA must never drag the device
//     somewhere else, which is exactly the MacIntel-under-a-Windows-UA contradiction that motivated all
//     of this;
//   - the grid's user agent is the caller's, verbatim;
//   - the full version's major agrees with the UA's major, so no build that never shipped is emitted.
func TestWindowsGridStaysWindowsAcrossUAs(t *testing.T) {
	canon := loginCanonRaw
	if canon == "" {
		t.Skip("canonical unavailable")
	}

	uaFor := func(major string) string {
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" +
			major + ".0.0.0 Safari/537.36"
	}
	reFull := regexp.MustCompile(`"s061":"(\d+)\.`)

	for _, major := range []string{"150", "151", "152", "153"} {
		ua := uaFor(major)
		if !KnownChromeUACH(ua) {
			t.Errorf("Chrome %s has no UA-CH profile — the request path will refuse it", major)
			continue
		}
		g := normalizeUAVersion(canon, ua)

		for _, want := range []struct{ key, val string }{
			{"s045", "Win32"},
			{"s057", "Windows"},
			{"s051", "x86"},
		} {
			if got := swwString(g, want.key); got != want.val {
				t.Errorf("Chrome %s: %s = %q, want %q — the device drifted off Windows", major, want.key, got, want.val)
			}
		}
		if got := swwString(g, "s041"); got != ua {
			t.Errorf("Chrome %s: grid ua = %q, want the caller's %q", major, got, ua)
		}
		if m := reFull.FindStringSubmatch(g); m == nil {
			t.Errorf("Chrome %s: no s061 full version in the grid", major)
		} else if m[1] != major {
			t.Errorf("Chrome %s: s061 full version starts %s — a build that never shipped for this major", major, m[1])
		}
		t.Logf("Chrome %s: Win32/Windows/x86 held, ua rewritten, s061 major %s", major, major)
	}
}

// swwString reads one string value out of the grid's sww object by key.
func swwString(grid, key string) string {
	re := regexp.MustCompile(`"` + key + `":("(?:[^"\\]|\\.)*")`)
	m := re.FindStringSubmatch(grid)
	if m == nil {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(m[1]), &s) != nil {
		return strings.Trim(m[1], `"`)
	}
	return s
}
