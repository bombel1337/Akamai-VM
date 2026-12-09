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

// TestSha256BtoaDeltAjr pins the 2026-11-30 accounts ajr kind: hex(sha256(btoa(str(delt)))). Ground truth is
// the delt 25 value from the live 422 (unsettled_WBJZP2qW…): sha256("MjU=").
func TestSha256BtoaDeltAjr(t *testing.T) {
	const want = "2d6f845e80431e65a83d40a0604283544acc2e195b35035deeabbf54c53fcba5"
	if got := Sha256BtoaDeltAjr(25); got != want {
		t.Errorf("Sha256BtoaDeltAjr(25) = %s, want %s", got, want)
	}
	// it hashes the base64 of the decimal, so it must differ from plain sha256-delt (else the resolver would
	// mis-route one for the other)
	if Sha256BtoaDeltAjr(25) == Sha256DeltAjr(25) {
		t.Error("sha256-btoa-delt must differ from sha256-delt")
	}
}

// TestResolveSha256BtoaDeltFromCapture confirms the resolver now SETTLES the 2026-11-30 unsettled captures to
// sha256-btoa-delt (they used to 422), and that Sha256BtoaDeltAjr reproduces every captured ajr. Skips if the
// (untracked) captures are absent.
func TestResolveSha256BtoaDeltFromCapture(t *testing.T) {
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
		if err != nil || enc == nil || enc.Kind != "sha256-btoa-delt" {
			continue // not a btoa-delt capture (other unsettled shapes live here too)
		}
		// serve's 422 is `if solved.Data.Ajr == nil`; a non-nil resolve means serve no longer 422s this version.
		if enc.Valid() != nil {
			t.Errorf("%s: resolved encoding is not Valid(): %v", filepath.Base(path), enc.Valid())
		}
		// and ours must GENERATE this kind (RowlessAjr), not only recognise it, so /sensor produces a real body
		if got, ok := RowlessAjr(enc, rand.New(rand.NewSource(0)), 25, "", 0); !ok || got != Sha256BtoaDeltAjr(25) {
			t.Errorf("%s: RowlessAjr did not build sha256-btoa-delt (ok=%v got=%s)", filepath.Base(path), ok, got)
		}
		// every payload's ajr must reproduce from Sha256BtoaDeltAjr of its own delt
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
			d, derr := strconv.Atoi(deltRaw)
			if len(ajr) != 64 || derr != nil {
				continue
			}
			if got := Sha256BtoaDeltAjr(d); got != ajr {
				t.Errorf("%s: Sha256BtoaDeltAjr(%d)=%s, capture ajr=%s", filepath.Base(path), d, got, ajr)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Skip("no sha256-btoa-delt capture present")
	}
	t.Logf("settled + reproduced sha256-btoa-delt on %d capture(s)", checked)
}
