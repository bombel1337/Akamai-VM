package sensor

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDinProvenanceFromPostedPayload reads the din permutation straight out of a capture's OWN posted
// sensor payload and compares it against the din recorded alongside it in that capture's JSON.
//
// This is a provenance check, not a new derivation. pipeline/cont.42 treats the captures' din/dvc as
// ground truth; if the two were recovered by different means and paired after the fact, that is exactly
// the mistake that produced three retractions earlier in this project (S13 cont.31/33/36). Decoding the
// payload the session actually SENT settles it: the din block's field order IS the permutation.
func TestDinProvenanceFromPostedPayload(t *testing.T) {
	for _, p := range []string{
		"../sensor-values-key-fixed.json",
		"../sensor-values-auth-baseline.json",
		"../sensor-values-gate.json",
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Din           []int    `json:"din"`
			Dvc           string   `json:"dvc"`
			TransposeSeed int      `json:"transposeSeed"`
			Vendor        []string `json:"vendor"`
		}
		if err := json.Unmarshal(raw, &cap); err != nil || len(cap.Vendor) == 0 {
			t.Logf("%s: no vendor payloads", p)
			continue
		}
		d := DecodeV3(cap.Vendor[0])
		if !d.OK {
			t.Logf("%s: vendor payload did not decode", p)
			continue
		}
		g := InvTransposeGrid(d.Plain, cap.TransposeSeed)
		// The din block is a JSON array of single-key objects; its ORDER is the permutation.
		var order []int
		pos := map[string]int{}
		for i, n := range dinBaseOrder {
			pos[n] = i
		}
		if i := strings.Index(g, `"din":[`); i >= 0 {
			for _, m := range regexp.MustCompile(`\{"([a-z0-9]{2,3})":`).FindAllStringSubmatch(g[i:], -1) {
				idx, ok := pos[m[1]]
				if !ok {
					break // left the din block
				}
				order = append(order, idx)
				if len(order) == len(dinBaseOrder) {
					break
				}
			}
		}
		got, _ := json.Marshal(order)
		want, _ := json.Marshal(cap.Din)
		verdict := "MISMATCH — recorded din did NOT come from this payload"
		if string(got) == string(want) {
			verdict = "MATCH — recorded din is this session's own"
		}
		if len(order) != len(cap.Din) {
			verdict = "INCONCLUSIVE — read " + string(got)
		}
		t.Logf("%-38s %s", p[3:], verdict)
		t.Logf("      payload din %s", got)
		t.Logf("      recorded    %s", want)
		// dvc travels in the grid too; read it back the same way.
		if v, ok := GetGridField(g, "dvc"); ok {
			t.Logf("      grid dvc %q vs recorded %q", strings.Trim(v, `"`), cap.Dvc)
		}
	}
}
