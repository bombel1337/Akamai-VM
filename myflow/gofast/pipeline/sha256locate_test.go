package pipeline

import (
	"os"
	"testing"
)

// TestLocateSha256Constants finds WHERE the script computes sha256.
//
// The `ajr` digest is base64(hex(sha256(X))) and the edge verifies it (RE_STATE cont.26), so X has to be
// recovered rather than guessed. Step one is locating the hash itself: a JS sha256 needs its round
// constants, and if the VM computes the hash then those constants live in the script's numeric tables —
// which this package already decodes.
//
//	GOFAST_SCRIPT=jsrun/debug/script.js go test ./pipeline -run TestLocateSha256Constants -v -count=1
func TestLocateSha256Constants(t *testing.T) {
	path := os.Getenv("GOFAST_SCRIPT")
	if path == "" {
		t.Skip("set GOFAST_SCRIPT to a delivery script")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%v", err)
	}
	src, _, derr := Deobfuscate(string(raw))
	if derr != nil {
		t.Fatalf("deobfuscate: %v", derr)
	}
	t.Logf("deobfuscated %d bytes -> %d", len(raw), len(src))

	// SHA-256's eight initial hash values (frac parts of sqrt of the first 8 primes) and the first few
	// round constants. Any real implementation carries them.
	initial := map[float64]string{
		1779033703: "h0 0x6a09e667", 3144134277: "h1 0xbb67ae85", 1013904242: "h2 0x3c6ef372",
		2773480762: "h3 0xa54ff53a", 1359893119: "h4 0x510e527f", 2600822924: "h5 0x9b05688c",
		528734635: "h6 0x1f83d9ab", 1541459225: "h7 0x5be0cd19",
	}
	round := map[float64]string{
		1116352408: "k0 0x428a2f98", 1899447441: "k1 0x71374491", 3049323471: "k2 0xb5c0fbcf",
		3921009573: "k3 0xe9b5dba5", 961987163: "k4 0x3956c25b", 1508970993: "k5 0x59f111f1",
	}

	tables, _, ok := ExtractNumberTablesFloat(src)
	if !ok {
		t.Fatal("no numeric tables recovered from this script")
	}
	t.Logf("recovered %d numeric table(s)", len(tables))

	foundInit, foundRound := 0, 0
	for ti, tab := range tables {
		var hitsI, hitsR []string
		for _, v := range tab {
			if n, okk := initial[v]; okk {
				hitsI = append(hitsI, n)
			}
			if n, okk := round[v]; okk {
				hitsR = append(hitsR, n)
			}
		}
		if len(hitsI) > 0 || len(hitsR) > 0 {
			t.Logf("  table %d (%d entries): initial=%v round=%v", ti, len(tab), hitsI, hitsR)
			foundInit += len(hitsI)
			foundRound += len(hitsR)
		}
	}
	switch {
	case foundInit >= 4 || foundRound >= 3:
		t.Logf("RESULT: sha256 IS computed by the VM — its constants are in the numeric tables, so the " +
			"preimage can be traced by following what reaches that routine")
	default:
		t.Logf("RESULT: sha256 constants NOT in the numeric tables (initial=%d round=%d). Either the "+
			"hash is native (crypto.subtle / a host call) or the constants are computed rather than "+
			"tabled — both change where to look next", foundInit, foundRound)
	}
}
