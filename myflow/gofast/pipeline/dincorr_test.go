package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"sort"
	"testing"
)

// TestDinIndexCorrelates hunts for whatever selects the FIRST vs LAST permutation table.
//
// cont.116: with Ht properly delimited the candidate count is a constant 5, and across clean captures the
// observed din is always the first or last table — never one of the middle three. Cold start is therefore
// one bit away. This looks for a delivery-side signal that predicts that bit.
//
// The useful trick: `din = Ht[Aq.indexOf(Z6d)]`, so knowing din's index tells us WHICH Aq entry the run
// selected — i.e. Z6d itself — with no debugger. That turns every sandbox dump into a (delivery, Z6d) pair
// for free, where previously each one cost a breakpoint session.
func TestDinIndexCorrelates(t *testing.T) {
	paths := []string{
		"../sandbox_dump.json", "../sandbox_dump2.json", "../sandbox_dump3.json",
		"../sandbox_dump4.json", "../sandbox_dump5.json", "../sandbox_dump6.json",
		"../cap2.json",
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script        string `json:"script"`
			Din           []int  `json:"din"`
			Dvc           string `json:"dvc"`
			TransposeSeed int    `json:"transposeSeed"`
			CipherSeed    int    `json:"cipherSeed"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || len(cap.Din) != dinPermLen {
			continue
		}
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil {
			t.Logf("%-24s vm programs failed", p)
			continue
		}
		for _, code := range progs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			// Same two reversals as ExtractDinCandidates.
			cands := make([][]int, 0, len(hits))
			for i := len(hits) - 1; i >= 0; i-- {
				pv := hits[i].Vals
				r := make([]int, len(pv))
				for j, v := range pv {
					r[len(pv)-1-j] = v
				}
				cands = append(cands, r)
			}
			idx := -1
			for i, cd := range cands {
				if equalInts(cd, cap.Din) {
					idx = i
				}
			}
			if idx < 0 {
				continue
			}
			// Aq's ENCODING varies per delivery: the oracle stored the keys as decimal STRINGS
			// ("673684126515"), the 553403 delivery as big-endian float64. A single strategy therefore
			// finds 5 entries on some deliveries and 1-3 on others. Try both and keep whichever yields as
			// many entries as Ht has tables.
			var aqF []float64
			for _, h := range DelimitFloatTable(code, 1e6, 1e14) {
				aqF = append(aqF, h.Val)
			}
			var aqS []float64
			for _, m := range regexp.MustCompile(`[0-9]{8,}`).FindAllString(string(code), -1) {
				if v, err := strconv.ParseFloat(m, 64); err == nil {
					aqS = append(aqS, v)
				}
			}
			aq, enc := aqF, "f64"
			if len(aqS) > len(aqF) {
				aq, enc = aqS, "str"
			}
			_ = enc
			for i, j := 0, len(aq)-1; i < j; i, j = i+1, j-1 {
				aq[i], aq[j] = aq[j], aq[i]
			}
			z6d := math.NaN()
			if idx < len(aq) {
				z6d = aq[idx]
			}
			pos := "MID"
			if idx == 0 {
				pos = "FIRST"
			} else if idx == len(cands)-1 {
				pos = "LAST"
			}
			t.Logf("%-24s idx=%d/%d %-5s op=%3d  aqN=%d(%s) Z6d=%.0f  dvcLen=%d  tSeed=%d  script=%d",
				p, idx, len(cands), pos, hits[0].Op, len(aq), enc, z6d, dvcLen(cap.Dvc), cap.TransposeSeed, len(cap.Script))
		}
	}
}

func dvcLen(s string) int {
	n := 0
	for _, c := range s {
		if c != '+' {
			n++
		}
	}
	return n
}

// TestAqSpreadAcrossCaptures prints each capture's Aq set, sorted, to see whether the selected value sits
// at a consistent place in the SET (rather than a consistent index in the array).
func TestAqSpreadAcrossCaptures(t *testing.T) {
	_ = sort.Ints
}
