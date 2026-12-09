package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

// ratemulCapture is the 2026-11-02 accounts delivery (hZGdO0731…) solved in the wred sandbox on akm.kubap.pl:
// six posts akamai's own script built, every ajr "btoa(R * floor(delt/60))|R". Akamai A/B-serves it on the same
// endpoint as the sqrt variant, so the static/payload reader must name both. Harvested as unsettled_ because the
// two-part reader refused the base64 head before this kind existed (serve_sandbox.go harvestUnsettled).
const ratemulCapture = "../captures/sandbox/unsettled_hZGdO0731c8YN9G1Im788J_idEW7qTotibW8xPQIlbs_.json"

// TestRateMulMatchesTheBrowser: the expected values are the sandbox posts' own ajr with their own delt and R.
func TestRateMulMatchesTheBrowser(t *testing.T) {
	for _, c := range []struct {
		r, delt, div int
		want         string
	}{
		{51077, 26, 60, "MA==|51077"},           // delt < 60 -> floor(delt/60) = 0 -> btoa("0") = "MA=="
		{44646, 3208, 60, "MjM2NjIzOA==|44646"},  // 44646 * 53 = 2366238
		{74505, 68022, 60, "ODQ0MTQxNjU=|74505"}, // 74505 * 1133 = 84414165
		{68102, 68414, 60, "Nzc2MzYyODA=|68102"}, // 68102 * 1140 = 77636280
		{45324, 77584, 60, "NTg2MDM5MzI=|45324"}, // 45324 * 1293 = 58603932
		{71681, 77591, 60, "OTI2ODM1MzM=|71681"}, // 71681 * 1293 = 92683533
		{32782, 0, 60, "MA==|32782"},             // delt 0, as akrun's first post produces it
		{51077, 26, 0, "MA==|51077"},             // div 0 means the original 60
		// 2026-11-24 X6yVtDP… variant: div 1 -> head = R*delt
		{76251, 26, 1, "MTk4MjUyNg==|76251"}, // 76251 * 26 = 1982526
		{51704, 26, 1, "MTM0NDMwNA==|51704"}, // 51704 * 26 = 1344304
	} {
		if got := RateMulAjr(c.r, c.delt, c.div); got != c.want {
			t.Errorf("RateMulAjr(R %d, delt %d, div %d) = %q, want %q", c.r, c.delt, c.div, got, c.want)
		}
	}
}

// TestRateMulReadOffPayloads: the payload reader names the kind from the script's own base64 output (before this
// kind existed these samples were refused as "not two numbers", which 422'd every session that got this variant),
// refuses a single sample, and the encoding rebuilds the post's ajr through RowlessAjr.
func TestRateMulReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(ratemulCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != (AjrEncoding{Kind: "ratemul"}) {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want ratemul", got, err)
	}
	if err := got.Valid(); err != nil || !got.Rowless() {
		t.Fatalf("ratemul: valid %v, rowless %v", err, got.Rowless())
	}
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0); err == nil {
		t.Error("a single ratemul sample was accepted as a rule")
	}
	// a value built for a given delt reads back as ratemul against that delt's grid
	grid := ratemulGrid(t, c)
	deltRaw, _ := GetGridField(grid, "delt")
	delt := atoiOr(deltRaw, 0)
	v, ok := RowlessAjr(got, rand.New(rand.NewSource(1)), delt, "any UA: ratemul does not read it", 0)
	if !ok {
		t.Fatal("RowlessAjr refused ratemul")
	}
	if kind, err := twoPartKind(v, grid); err != nil || kind != "ratemul" {
		t.Errorf("RowlessAjr built %q, read back as %q, %v", v, kind, err)
	}
	// the sqrt delivery still reads as sqrt — the base64 branch must not steal plain-number heads
	if raw, err := os.ReadFile(sqrtCapture); err == nil {
		var d corpusCapture
		if json.Unmarshal(raw, &d) == nil {
			if got, err := AjrEncodingFromPayloads(d.Payloads, d.TransposeSeed, d.Section0); err != nil || got.Kind != "sqrt" {
				t.Errorf("sqrt capture now reads as %+v, %v", got, err)
			}
		}
	}
}

// div1Capture is the 2026-11-24 www delivery (X6yVtDP…): a ratemul variant whose baked divisor is 1, so the
// head is btoa(R*delt), not btoa(R*floor(delt/60)). Harvested as unsettled_ because the reader only knew div 60
// and 422'd the sessions that got it (the "base64 head N matches no known rule, ratemul would be 0" wave).
const div1Capture = "../captures/sandbox/unsettled_X6yVtDPPkurIWIVIgCtpHkLLBmbV69kQwUKY_1gples_.json"

// TestRateMulDiv1ReadOffPayloads: the payload reader infers div 1 from akamai's own posts and rebuilds them.
func TestRateMulDiv1ReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(div1Capture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != (AjrEncoding{Kind: "ratemul", Div: 1}) {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want ratemul div 1", got, err)
	}
	if err := got.Valid(); err != nil || !got.Rowless() {
		t.Fatalf("ratemul div 1: valid %v, rowless %v", err, got.Rowless())
	}
	// a value built for a post's delt reads back as ratemul against that post's grid
	grid := ratemulGrid(t, c)
	deltRaw, _ := GetGridField(grid, "delt")
	delt := atoiOr(deltRaw, 0)
	v, ok := RowlessAjr(got, rand.New(rand.NewSource(1)), delt, "any UA: ratemul does not read it", 0)
	if !ok {
		t.Fatal("RowlessAjr refused ratemul div 1")
	}
	if kind, err := twoPartKind(v, grid); err != nil || kind != "ratemul" {
		t.Errorf("RowlessAjr built %q, read back as %q, %v", v, kind, err)
	}
}

// ratemulGrid is the first sandbox post's grid, to check a value built for its delt against.
func ratemulGrid(t *testing.T, c corpusCapture) string {
	d := DecodeV3(c.Payloads[0])
	if !d.OK {
		t.Fatal(d.Reason)
	}
	return InvTransposeGrid(d.Plain, c.TransposeSeed)
}
