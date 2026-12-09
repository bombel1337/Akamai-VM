package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestSha256BtoaDeltStsAjr pins the 2026-12-07 accounts ajr kind: hex(sha256(btoa(str(delt+sts)))). Ground truth
// is akamai's own wred post (captures/sandbox/unsettled_CE8lbWwsjcts7…): sts 1796665468081, delt 26 -> 5943…8bef.
func TestSha256BtoaDeltStsAjr(t *testing.T) {
	const sts = int64(1796665468081)
	want := "59435db8f90ef4244bccdf75d0bb69393c68657cfd64f9b4cc06db3d49dc8bef"
	if got := Sha256BtoaDeltStsAjr(26, sts); got != want {
		t.Errorf("Sha256BtoaDeltStsAjr(26, %d) = %s, want %s", sts, got, want)
	}
	// it hashes the absolute epoch (delt+sts), so it must differ from the no-sts form (else the resolver would
	// never tell them apart, and a sts-less body would clear a sts-gated delivery).
	if Sha256BtoaDeltStsAjr(26, sts) == Sha256BtoaDeltAjr(26) {
		t.Error("sha256-btoa-delt-sts must differ from sha256-btoa-delt")
	}
	if Sha256BtoaDeltStsAjr(26, 0) != Sha256BtoaDeltAjr(26) {
		t.Error("sts=0 must collapse to sha256-btoa-delt")
	}
}

// TestResolveSha256BtoaDeltStsFromCapture proves the resolver NAMES this delivery's hex kind as
// sha256-btoa-delt-sts (it used to 422), and that Sha256BtoaDeltStsAjr reproduces every captured ajr from the
// post's own delt and sts. Skips if the (untracked) capture is absent.
func TestResolveSha256BtoaDeltStsFromCapture(t *testing.T) {
	caps, _ := filepath.Glob("../captures/sandbox/unsettled_*.json")
	checked := 0
	for _, path := range caps {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var cap struct {
			Payloads      []string `json:"payloads"`
			Section0      string   `json:"section0"`
			TransposeSeed int      `json:"transposeSeed"`
		}
		if json.Unmarshal(raw, &cap) != nil || len(cap.Payloads) == 0 {
			continue
		}
		enc, err := AjrEncodingFromPayloads(cap.Payloads, cap.TransposeSeed, cap.Section0)
		if err != nil || enc == nil || enc.Kind != "sha256-btoa-delt-sts" {
			continue // not a btoa-delt-sts capture (other unsettled shapes live here too)
		}
		// serve's 422 is `if solved.Data.Ajr == nil`; a non-nil resolve means serve no longer 422s this version.
		if enc.Valid() != nil {
			t.Errorf("%s: resolved encoding is not Valid(): %v", filepath.Base(path), enc.Valid())
		}
		// and ours must GENERATE this kind (RowlessAjr), not only recognise it, so /sensor produces a real body
		if got, ok := RowlessAjr(enc, rand.New(rand.NewSource(0)), 26, "", 1796665468081); !ok || got != Sha256BtoaDeltStsAjr(26, 1796665468081) {
			t.Errorf("%s: RowlessAjr did not build sha256-btoa-delt-sts (ok=%v got=%s)", filepath.Base(path), ok, got)
		}
		// every payload's ajr must reproduce from Sha256BtoaDeltStsAjr of its own delt and sts
		for _, w := range cap.Payloads {
			grid, gerr := FlattenGrid(InvTransposeGrid(DecodeV3(w).Plain, cap.TransposeSeed))
			if gerr != nil {
				continue
			}
			ajr := strings.Trim(grid["ajr"], `"`)
			deltRaw := strings.Trim(grid["delt"], `"`)
			if deltRaw == "" {
				deltRaw = strings.Trim(grid["mst.delt"], `"`)
			}
			stsRaw := strings.Trim(grid["sts"], `"`)
			if stsRaw == "" {
				stsRaw = strings.Trim(grid["mst.sts"], `"`)
			}
			d, derr := strconv.Atoi(deltRaw)
			s, serr := strconv.ParseInt(stsRaw, 10, 64)
			if len(ajr) != 64 || derr != nil || serr != nil {
				continue
			}
			if got := Sha256BtoaDeltStsAjr(d, s); got != ajr {
				t.Errorf("%s: Sha256BtoaDeltStsAjr(%d, %d)=%s, capture ajr=%s", filepath.Base(path), d, s, got, ajr)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Skip("no sha256-btoa-delt-sts capture present")
	}
	t.Logf("settled + reproduced sha256-btoa-delt-sts on %d capture(s)", checked)
}
