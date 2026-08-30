package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestExtractIntegrityOpsOnOracle checks the accumulator is identifiable by SHAPE, not by name — the name
// differs per delivery, so anything hardcoded to `Z6d` would be useless on the next script.
func TestExtractIntegrityOpsOnOracle(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
	}{
		{"oracle", "../sensor/debug.json"},
		{"delivery2", "../cap2.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Skip(err)
			}
			var cap struct {
				Script string `json:"script"`
			}
			if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
				t.Skip("no script")
			}
			src, err := Beautify(cap.Script)
			if err != nil {
				t.Fatal(err)
			}
			if src, err = DecodeHex(src); err != nil {
				t.Fatal(err)
			}
			if src, err = InlineOperators(src); err != nil {
				t.Fatal(err)
			}
			if src, err = FoldConstants(src); err != nil {
				t.Fatal(err)
			}
			acc, ok := ExtractIntegrityOps(src)
			if !ok {
				t.Fatalf("no integrity accumulator identified")
			}
			lit, nonlit := 0, 0
			for _, o := range acc.Ops {
				if o.Literal {
					lit++
				} else {
					nonlit++
				}
			}
			t.Logf("accumulator %q: %d sites (%d literal operands, %d non-literal)",
				acc.Name, len(acc.Ops), lit, nonlit)
			byOp := map[string]int{}
			for _, o := range acc.Ops {
				byOp[o.Op]++
			}
			t.Logf("  by operator: + %d   - %d   * %d   / %d", byOp["+"], byOp["-"], byOp["*"], byOp["/"])
			if byOp["*"] < minIntegrityMuls {
				t.Errorf("only %d multiplications, expected at least %d", byOp["*"], minIntegrityMuls)
			}
		})
	}
}

// TestIntegrityTriplesResolveOnBothDeliveries pins the extraction quality that took three passes to reach:
// all twelve of the oracle's checks, with their operands resolved to numbers wherever the script's own
// constant table supplies them.
func TestIntegrityTriplesResolveOnBothDeliveries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		file     string
		minTrips int
	}{
		{"oracle", "../sensor/debug.json", 12},
		{"delivery2", "../cap2.json", 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Skip(err)
			}
			var cap struct {
				Script string `json:"script"`
			}
			if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
				t.Skip("no script")
			}
			vals, _, _ := ExtractNumberTable(cap.Script)
			src, err := Beautify(cap.Script)
			if err != nil {
				t.Fatal(err)
			}
			if src, err = DecodeHex(src); err != nil {
				t.Fatal(err)
			}
			if src, err = InlineOperators(src); err != nil {
				t.Fatal(err)
			}
			if src, err = FoldConstants(src); err != nil {
				t.Fatal(err)
			}
			name, trips, ok := ExtractIntegrityTriples(src)
			if !ok {
				t.Fatal("no triples extracted")
			}
			trips = ResolveTableRefs(trips, vals)
			if len(trips) < tc.minTrips {
				t.Errorf("%s: %d triples, want at least %d — a missed check makes the accumulator unsolvable",
					name, len(trips), tc.minTrips)
			}
			unresolved := 0
			for _, tr := range trips {
				if !tr.PassLiteral {
					unresolved++
				}
				if !tr.FailLiteral {
					unresolved++
				}
			}
			t.Logf("%s: %d triples, %d operands still non-literal", name, len(trips), unresolved)
		})
	}
}

// TestTriplesAreInDocumentOrder guards the ordering the accumulator's value depends on.
//
// tripleScan records each `if` on the way DOWN so siblings come out in source order. Recording on the way
// up (after VisitChildrenWith) puts nested checks ahead of the ones enclosing them, and a scrambled order
// is indistinguishable from a wrong one — it silently invalidated a round of solving (RE_STATE cont.94/95).
//
// The oracle's operands are checked by VALUE because they also caught a second bug: feeding
// AllNumberConstants (a concatenation of every table) into ResolveTableRefs makes `sG[65]` resolve against
// the wrong table, turning 333/749/842 into 3000/1001/499 with no error anywhere.
func TestTriplesAreInDocumentOrder(t *testing.T) {
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	// INDEX-ALIGNED values only: ResolveTableRefs needs sG[N] to mean index N of the primary table.
	vals, _, ok := ExtractNumberTable(cap.Script)
	if !ok {
		t.Fatal("numeric table did not decode")
	}
	src, err := Beautify(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = DecodeHex(src); err != nil {
		t.Fatal(err)
	}
	if src, err = InlineOperators(src); err != nil {
		t.Fatal(err)
	}
	if src, err = FoldConstants(src); err != nil {
		t.Fatal(err)
	}
	_, trips, ok := ExtractIntegrityTriples(src)
	if !ok {
		t.Fatal("no triples")
	}
	trips = ResolveTableRefs(trips, vals)
	if len(trips) != 12 {
		t.Fatalf("expected 12 triples, got %d", len(trips))
	}
	// The multiplying checks, in the order the script performs them, with table refs resolved.
	want := []struct {
		at         int
		op         string
		pass, fail int
	}{
		{5, "*", 123, 5},
		{6, "*", 5, 87},
		{7, "*", 333, 875}, // pass is sG[65]
		{8, "*", 111, 749}, // fail is sG[66]
		{10, "*", 77, 842}, // fail is sG[69]
	}
	for _, w := range want {
		got := trips[w.at]
		if got.Op != w.op || got.Pass != w.pass || got.Fail != w.fail {
			t.Errorf("triple[%d] = %s %d/%d, want %s %d/%d",
				w.at, got.Op, got.Pass, got.Fail, w.op, w.pass, w.fail)
		}
	}
}
