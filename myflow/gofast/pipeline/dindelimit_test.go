package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDelimitedDinIndex re-asks the cold-start question with the permutation table properly delimited.
//
// cont.115: across five CLEAN (clearing) sandbox captures the observed din came out at candidate[5] of 6
// twice and candidate[0] of 5 twice — always an extreme, never the same one. The candidate COUNT varying
// (5, 6, 7) for a fixed-size array is the tell that ExtractDinCandidates picks up permutation-shaped byte
// runs that are not part of Ht, and one spurious entry at either end shifts every index.
//
// DelimitPermTable keeps only the tables read under a single push opcode and non-overlapping. If that is
// the whole story, the index should now be CONSTANT across clean captures — and cold-start din is solved
// without Z6d. If it is not, the accumulator really is required.
// TestDelimitIgnoresPadRotation reproduces delivery Cxwx3kk8's Ht program shape (2026-10-13): five tables
// 96 bytes apart, each element `push v; push 0`, tables 2-5 opened by an extra `push 0` after MKARRAY 23.
// The last table ends in 0, so a window starting on the previous table's trailing pad is a permutation too
// (the real table rotated by one). The delimited table must be the one at the regular spacing.
func TestDelimitIgnoresPadRotation(t *testing.T) {
	tables := [][]int{
		{14, 10, 3, 7, 20, 12, 6, 9, 8, 4, 18, 5, 15, 16, 22, 2, 21, 1, 17, 19, 0, 13, 11},
		{4, 12, 17, 19, 14, 9, 1, 7, 3, 21, 8, 16, 10, 0, 20, 22, 6, 13, 5, 18, 2, 11, 15},
		{11, 14, 13, 16, 1, 2, 17, 6, 15, 10, 7, 19, 20, 21, 22, 4, 12, 8, 5, 0, 18, 3, 9},
		{3, 22, 14, 1, 0, 20, 11, 17, 6, 4, 5, 18, 7, 19, 12, 2, 10, 15, 9, 8, 13, 16, 21},
		{10, 5, 12, 3, 19, 16, 18, 11, 1, 15, 21, 9, 17, 2, 8, 14, 7, 6, 4, 22, 20, 13, 0},
	}
	code := []byte{0x6f, 0x00, 0x00, 0x03}
	for i, tb := range tables {
		if i > 0 {
			code = append(code, 0xf6, 0x00)
		}
		for _, v := range tb {
			code = append(code, 0xf6, byte(v), 0xf6, 0x00)
		}
		code = append(code, 0xb2, 0x17)
	}
	hits := DelimitPermTable(code, dinPermLen)
	if len(hits) != len(tables) {
		t.Fatalf("%d tables, want %d", len(hits), len(tables))
	}
	for i, h := range hits {
		if !equalInts(h.Vals, tables[i]) {
			t.Errorf("table %d at %d = %v, want %v", i, h.Off, h.Vals, tables[i])
		}
	}
}

func TestDelimitedDinIndex(t *testing.T) {
	captures := []struct{ path, label string }{
		{"../sandbox_dump.json", "sandbox #1 (CLEARED)"},
		{"../sandbox_dump2.json", "sandbox #2 (CLEARED)"},
		{"../sandbox_dump3.json", "sandbox #3 (CLEARED)"},
		{"../sandbox_dump4.json", "sandbox #4 (CLEARED)"},
		{"../cap2.json", "cap2 (vendor)"},
	}
	for _, c := range captures {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			t.Logf("%-22s absent", c.label)
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || len(cap.Din) != dinPermLen {
			t.Logf("%-22s unusable", c.label)
			continue
		}
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil {
			t.Logf("%-22s vm programs failed: %v", c.label, err)
			continue
		}
		reported := false
		for _, code := range progs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			// Same two reversals as ExtractDinCandidates: each table is built LIFO, and the outer MKARRAY
			// reverses the slice, so the LAST table pushed is Ht[0].
			cands := make([][]int, 0, len(hits))
			for i := len(hits) - 1; i >= 0; i-- {
				p := hits[i].Vals
				r := make([]int, len(p))
				for j, v := range p {
					r[len(p)-1-j] = v
				}
				cands = append(cands, r)
			}
			// Report the index under BOTH slice orderings. Index 4-of-5 and 0-of-5 are exact mirrors, so
			// the position is probably stable and only the outer reversal is being applied wrongly on
			// some deliveries. Whichever column is constant across captures is the real rule.
			for i, cd := range cands {
				if !equalInts(cd, cap.Din) {
					continue
				}
				pushIdx := len(cands) - 1 - i
				offs := make([]int, len(hits))
				for k, h := range hits {
					offs[k] = h.Off
				}
				t.Logf("%-22s op=%3d n=%d  revIdx=%d pushIdx=%d  dinOff=%d  offsets=%v",
					c.label, hits[0].Op, len(cands), i, pushIdx, hits[pushIdx].Off, offs)
				reported = true
			}
		}
		if !reported {
			t.Logf("%-22s din NOT among the delimited tables", c.label)
		}
	}
}
