package sensor

import (
	"strings"
	"testing"
)

// TestVendorPayloadRoundTrip re-encodes the vendor's own decoded grid with OUR transpose + cipher and
// checks the result is byte-identical to what the vendor script emitted.
//
// This isolates the two halves of the problem. Everything gofast produces is content + encoding; if the
// encoding reproduces a vendor payload exactly, then any remaining live failure is purely the CONTENT
// of the grid, and no amount of crypto work would help. If it does not, the encoding is the bug and
// field tuning is wasted effort.
func TestVendorPayloadRoundTrip(t *testing.T) {
	fx := loadFixtureForTest(t)

	checked := 0
	for _, p := range fx.Posts {
		r := DecodeV3(p.SensorData)
		if !r.OK {
			t.Errorf("post%d: DecodeV3: %s", p.Index, r.Reason)
			continue
		}

		// canonical -> transpose -> encrypt -> full wire string, using only gofast's own primitives
		rebuilt := loginPrefix(p.CipherSeed, 0)
		rebuilt = strings.Replace(rebuilt, "3;0;1;2048;", strings.Join(strings.Split(p.Prefix, ";")[:4], ";")+";", 1)
		body := encodeV3(p.Section0, p.Meta, p.CipherSeed, transpose(p.Canonical, ":", fx.TransposeSeed))
		got := rebuilt + body

		if got == p.SensorData {
			checked++
			continue
		}
		// narrow down which layer diverged
		reTransposed := transpose(p.Canonical, ":", fx.TransposeSeed)
		if reTransposed != r.Plain {
			t.Errorf("post%d: TRANSPOSE differs — re-transposing the decoded grid does not reproduce the plaintext", p.Index)
		} else if encryptSub(r.Plain, p.CipherSeed) != strings.SplitN(p.SensorData[len(p.Prefix):], ";", 3)[2] {
			t.Errorf("post%d: CIPHER differs — re-encrypting the plaintext does not reproduce the body", p.Index)
		} else {
			t.Errorf("post%d: prefix/meta assembly differs\n got %.60s\nwant %.60s", p.Index, got, p.SensorData)
		}
	}
	t.Logf("re-encoded %d/%d vendor payloads byte-identically", checked, len(fx.Posts))
	if checked == len(fx.Posts) {
		t.Log("=> transpose + cipher + assembly are EXACT; any live failure is grid CONTENT, not encoding")
	}
}
