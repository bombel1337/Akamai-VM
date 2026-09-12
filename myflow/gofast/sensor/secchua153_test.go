package sensor

import "testing"

// TestSecChUaMatchesTheCallerHeader pins the Sec-CH-UA our grid implies to the header the caller sends.
//
// The sensor's userAgentData brands and the request's Sec-CH-UA are the same data read two ways, so a
// real Chrome cannot have them disagree — and akamai cross-checks them (RE_STATE cont.35, two days of
// silent ~-1~). The caller's flow sends a fixed header, so the check is exact and belongs in the
// generator, not in a comment.
//
// The literal below is the header the repo owner's flow actually sends, quoted verbatim.
func TestSecChUaMatchesTheCallerHeader(t *testing.T) {
	const callerSecChUa = `"Google Chrome";v="153", "Not_A Brand";v="8", "Chromium";v="153"`
	const callerUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"

	g := normalizeUAVersion(loginCanonRaw, callerUA)
	got := brandsHeader(g, "s047")
	if got != callerSecChUa {
		t.Errorf("the grid's brands do not render to the caller's Sec-CH-UA\n  grid   %s\n  caller %s", got, callerSecChUa)
	} else {
		t.Logf("Sec-CH-UA agrees exactly: %s", got)
	}

	// The canonical was harvested on Chrome 153, so serving a 153 caller must be a NO-OP rewrite: any
	// difference here means normalizeUAVersion is editing a grid it should have left alone.
	if g != loginCanonRaw {
		t.Errorf("normalizing a 153 canonical to a 153 UA changed the grid; it should be untouched")
	} else {
		t.Logf("no rewrite applied — the canonical already is this browser")
	}
}
