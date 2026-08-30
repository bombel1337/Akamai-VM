package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

// TestDumpAqBytes hex-dumps the Aq region so its encoding can be read rather than guessed.
//
// cont.122: din is now predicted end to end on cap2, and the ONLY thing blocking the other six captures is
// Aq extraction — its entries use mixed encodings within a delivery and the float64 scan finds 1-3 of 5.
// cap2 works because all five of its keys happen to be float64 at a uniform stride:
//
//	off 526 538 549 560 572   (deltas 12 11 11 12)   each preceded by byte 136
//
// A delivery where only two keys are float64 must encode the rest more compactly. Reading the bytes tells
// us how.
func TestDumpAqBytes(t *testing.T) {
	for _, p := range []string{"../sandbox_dump3.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil {
			continue
		}
		for _, code := range progs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			start := hits[len(hits)-1].Off + 2*dinPermLen
			end := start + 130
			if end > len(code) {
				end = len(code)
			}
			t.Logf("=== %s : program %d bytes, Ht last table @%d, dumping [%d,%d)",
				p, len(code), hits[len(hits)-1].Off, start, end)

			// Hex, 16 bytes per line, with the offset.
			for i := start; i < end; i += 16 {
				j := i + 16
				if j > end {
					j = end
				}
				var b strings.Builder
				for k := i; k < j; k++ {
					fmt.Fprintf(&b, "%02x ", code[k])
				}
				t.Logf("  %4d  %s", i, b.String())
			}
			// Any float64 in the window, with its preceding byte.
			for i := start; i+8 <= end; i++ {
				v := math.Float64frombits(binary.BigEndian.Uint64(code[i : i+8]))
				a := math.Abs(v)
				if math.IsNaN(v) || math.IsInf(v, 0) || a < 1e5 || a > 1e16 || v != math.Trunc(v) {
					continue
				}
				t.Logf("      float64 @%d (prev %3d): %.0f", i, code[i-1], v)
			}
		}
	}
}
