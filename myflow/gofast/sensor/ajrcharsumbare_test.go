package sensor

import (
	"encoding/json"
	"os"
	"testing"
)

// charsumBareCapture is the 2026-10-19 accounts delivery (Vk87+6as…) solved in the wred sandbox: six posts akamai's
// own script built, every ajr one bare number.
const charsumBareCapture = "../captures/sandbox/sandbox_Vk87_6as2s7ffMsSo13nsRA5l9Bprr_wAlGdFuxn4IA_.json"

// TestCharsumBareMatchesTheBrowser: the expected values are the sandbox posts' own ajr with their own delt and UA.
func TestCharsumBareMatchesTheBrowser(t *testing.T) {
	const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	for _, c := range []struct {
		delt int
		want string
	}{{26, "13672"}, {3215, "14012"}, {67662, "13990"}, {67947, "13981"}, {77627, "14031"}, {77634, "14029"}} {
		if got := CharsumBareAjr(c.delt, mac); got != c.want {
			t.Errorf("CharsumBareAjr(delt %d) = %q, want %q", c.delt, got, c.want)
		}
	}
}

// TestCharsumBareReadOffPayloads: the payload reader names the kind from the script's own output (before this kind
// existed, these one-number samples went to digitops and were refused as matching no single rule), and the
// encoding builds the post's ajr through RowlessAjr.
func TestCharsumBareReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(charsumBareCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != (AjrEncoding{Kind: "charsum-bare"}) {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want charsum-bare", got, err)
	}
	if err := got.Valid(); err != nil || !got.Rowless() {
		t.Fatalf("charsum-bare: valid %v, rowless %v", err, got.Rowless())
	}
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0); err == nil {
		t.Error("a single charsum-bare sample was accepted as a rule")
	}
	if v, ok := RowlessAjr(got, nil, 26, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36", 0); !ok || v != "13672" {
		t.Errorf("RowlessAjr = %q, %v", v, ok)
	}
	// the digitops delivery still reads as digitops
	if raw, err := os.ReadFile("../captures/akrun_LvaRmD7U_digitops.json"); err == nil {
		var d corpusCapture
		if json.Unmarshal(raw, &d) == nil && len(d.Payloads) > 1 {
			if got, err := AjrEncodingFromPayloads(d.Payloads, d.TransposeSeed, d.Section0); err != nil || got.Kind != "digitops" {
				t.Errorf("digitops capture now reads as %+v, %v", got, err)
			}
		}
	}
}
