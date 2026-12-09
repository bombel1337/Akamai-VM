package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

// sha256DeltCapture is the 2026-11-17 www delivery (BIk21lWD…) solved in the wred sandbox on akm.kubap.pl:
// four posts akamai's own script built, every ajr a bare 64-char lowercase-hex SHA-256 of the post's own delt
// (no mev row, no btoa, no R). Harvested as unsettled_ because the reader had no hex kind and split the token
// on "|" into one part ("malformed ajr sample"), which 422'd every session that got this version
// (serve_sandbox.go harvestUnsettled).
const sha256DeltCapture = "../captures/sandbox/unsettled_BIk21lWDrLYn_jWIli0QnFgx6bFkk8hOJyGKAYlxebA_.json"

// TestSha256DeltMatchesTheBrowser: the expected values are akamai's own sandbox posts' ajr for their own delt.
func TestSha256DeltMatchesTheBrowser(t *testing.T) {
	for _, c := range []struct {
		delt int
		want string
	}{
		{25, "b7a56873cd771f2c446d369b649430b65a756ba278ff97ec81bb6f55b2e73569"},
		{3244, "3157fb5efb99f26b67b76b54bc8cc16b8d9e3d905a7ef8af0e01042083a08b2d"},
		{67523, "54d9e729c775b69980074b0a02e0fea1e3cb174ae04bdcb60474507da1bd8480"},
		{67910, "f561ce044ea9f8a18e72b80e02e585187a4f336043805a479a73ca7f3d0e4bd2"},
	} {
		if got := Sha256DeltAjr(c.delt); got != c.want {
			t.Errorf("Sha256DeltAjr(delt %d) = %q, want %q", c.delt, got, c.want)
		}
	}
}

// TestSha256DeltReadOffPayloads: the payload reader names the kind from the script's own hex output (before this
// kind existed every one of these samples was "malformed ajr sample"), refuses a single sample, and the encoding
// rebuilds each post's ajr through RowlessAjr.
func TestSha256DeltReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(sha256DeltCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != (AjrEncoding{Kind: "sha256-delt"}) {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want sha256-delt", got, err)
	}
	if err := got.Valid(); err != nil || !got.Rowless() {
		t.Fatalf("sha256-delt: valid %v, rowless %v", err, got.Rowless())
	}
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0); err == nil {
		t.Error("a single sha256-delt sample was accepted as a rule")
	}
	// every post rebuilds through RowlessAjr: the value built for a grid's delt equals the ajr akamai posted.
	for i, wire := range c.Payloads {
		d := DecodeV3(wire)
		if !d.OK {
			t.Fatalf("post %d: %s", i, d.Reason)
		}
		grid := InvTransposeGrid(d.Plain, c.TransposeSeed)
		deltRaw, _ := GetGridField(grid, "delt")
		ajrRaw, _ := GetGridField(grid, "ajr")
		var posted string
		_ = json.Unmarshal([]byte(ajrRaw), &posted)
		v, ok := RowlessAjr(got, rand.New(rand.NewSource(1)), atoiOr(deltRaw, -1), "any UA: sha256-delt does not read it", 0)
		if !ok || v != posted {
			t.Errorf("post %d: RowlessAjr = %q, akamai posted %q (delt %s)", i, v, posted, deltRaw)
		}
	}
}
