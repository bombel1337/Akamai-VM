package pipeline

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestExtractTransposeSeed is the gate that matters: recover the delivery's transpose seed from the
// script BYTES, with nothing executed, and match the value in sensor/debug.json.
func TestExtractTransposeSeed(t *testing.T) {
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script     string `json:"script"`
		ScriptData struct {
			Key int    `json:"key"`
			Ver string `json:"ver"`
		} `json:"scriptData"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skip("no oracle script")
	}
	want := cap.ScriptData.Key
	if want == 0 {
		t.Skip("oracle has no key")
	}
	start := time.Now()
	vals, m, ok := ExtractNumberTable(cap.Script)
	if !ok {
		t.Fatalf("number table not recovered (in %v)", time.Since(start))
	}
	t.Logf("alphabet: %v", printableMap(m))
	t.Logf("decoded %d numeric constants in %v", len(vals), time.Since(start))

	found := -1
	for i, v := range vals {
		if v == want {
			found = i
			break
		}
	}
	if found < 0 {
		t.Fatalf("transpose seed %d not present in the decoded table", want)
	}
	t.Logf(">>> transpose seed %d recovered statically at index %d", want, found)

	// The cribs must decode to themselves, or the alphabet is wrong in a way that happens to fit.
	for _, w := range []int{65793, 4282663, 8388607} {
		hit := false
		for _, v := range vals {
			if v == w {
				hit = true
				break
			}
		}
		if !hit {
			t.Errorf("LCG constant %d missing from the decoded table", w)
		}
	}
}

func printableMap(m map[byte]byte) string {
	out := make([]byte, 0, len(m)*4)
	for c, d := range m {
		out = append(out, c, '=', d, ' ')
	}
	return string(out)
}

// TestSelectTransposeSeedBlind is the honest version of TestExtractTransposeSeed: it recovers the seed
// with no knowledge of the answer, and only afterwards compares. The earlier test SEARCHES the decoded
// table for the known key, which proves the table decodes but not that a cold caller could pick the right
// entry out of it — that selection is the part a live /sensor actually depends on.
func TestSelectTransposeSeedBlind(t *testing.T) {
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script     string `json:"script"`
		ScriptData struct {
			Key int `json:"key"`
		} `json:"scriptData"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skip("no oracle script")
	}
	start := time.Now()
	vals, _, ok := ExtractNumberTable(cap.Script)
	if !ok {
		t.Fatal("number table not recovered")
	}
	got, cands, ok := SelectTransposeSeed(vals)
	took := time.Since(start)
	if !ok {
		t.Fatalf("seed not uniquely determined; candidates=%v", cands)
	}
	if want := cap.ScriptData.Key; got != want {
		t.Fatalf("blind seed = %d, want %d (candidates %v)", got, want, cands)
	}
	t.Logf(">>> transpose seed %d selected blind in %v (sole candidate of %d table entries)", got, took, len(vals))
}

// TestSeedBandAdmitsSmallLiveSeed guards the bound that was wrong once. A live delivery used transpose key
// 330220, well under the original 1<<20 floor, so the selector would have refused to recover it. The band
// must admit a seed that small while still resolving the oracle to a single candidate.
func TestSeedBandAdmitsSmallLiveSeed(t *testing.T) {
	const observedLiveSeed = 330220
	if observedLiveSeed < seedBandLo || observedLiveSeed >= seedBandHi {
		t.Fatalf("seed band [%d,%d) excludes the observed live seed %d", seedBandLo, seedBandHi, observedLiveSeed)
	}
	if regularConstant(observedLiveSeed) {
		t.Errorf("%d is classified as a regular constant, so it would be filtered out", observedLiveSeed)
	}
	// Widening must not cost uniqueness on the delivery we can actually check.
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script     string `json:"script"`
		ScriptData struct {
			Key int `json:"key"`
		} `json:"scriptData"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skip("no oracle script")
	}
	vals, _, ok := ExtractNumberTable(cap.Script)
	if !ok {
		t.Fatal("number table not recovered")
	}
	got, cands, ok := SelectTransposeSeed(vals)
	if !ok {
		t.Fatalf("oracle seed no longer unique after widening the band: candidates=%v", cands)
	}
	if got != cap.ScriptData.Key {
		t.Fatalf("oracle seed = %d, want %d", got, cap.ScriptData.Key)
	}
}

// TestNumberTableDecodesBothDeliveries guards the per-delivery EXPONENT MARKER.
//
// The oracle writes exponents with 'G' ('rQO3GQQQQQQ'), a second live delivery with 's' ('DHf8sHHHHHH').
// While `digitsOf` hardcoded 'G', that delivery's exponent-bearing tokens were never split, its marker had
// no digit mapping, and ExtractNumberTable reported outright failure on a table whose alphabet had actually
// solved — leaving seven of its integrity-check operands unresolvable (RE_STATE cont.88/89).
//
// Correctness is asserted with the CRIBS, not with the transpose seed: the LCG constants must appear in the
// decoded output or the alphabet is wrong. The seed is a separate question — see
// TestTransposeSeedIsNotAlwaysInTheTable.
func TestNumberTableDecodesBothDeliveries(t *testing.T) {
	for _, tc := range []struct{ name, file string }{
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
			vals, m, ok := ExtractNumberTable(cap.Script)
			if !ok {
				t.Fatal("numeric table did not decode")
			}
			t.Logf("decoded %d constants, alphabet %v", len(vals), printableMap(m))
			have := map[int]bool{}
			for _, v := range vals {
				have[v] = true
			}
			for _, crib := range []int{65793, 4282663, 8388607} {
				if !have[crib] {
					t.Errorf("LCG crib %d missing from the decoded table — the alphabet is wrong", crib)
				}
			}
		})
	}
}

// TestSeedRecoveredFromAllTables is the real gate for static `key` recovery, and it took two corrections
// to get here.
//
// cont.89 concluded key recovery was oracle-specific: delivery 2's decoded table simply did not contain its
// seed. That was true of the table the extractor picked, and false of the delivery. A delivery keeps its
// constants in SEVERAL tables sharing ONE alphabet — delivery 2's seed lives in a 27-entry table that cannot
// be solved alone (too few LCG cribs to pin an alphabet) but decodes 27/27 under the alphabet recovered from
// its neighbour. The alphabet is a property of the delivery, not of a table.
//
// Both deliveries now resolve to a SINGLE candidate, which is what makes the selector safe to trust: a wrong
// seed makes the grid unparseable, so ambiguity has to mean refusal.
func TestSeedRecoveredFromAllTables(t *testing.T) {
	for _, tc := range []struct{ name, file string }{
		{"oracle", "../sensor/debug.json"},
		{"delivery2", "../cap2.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Skip(err)
			}
			var cap struct {
				Script        string `json:"script"`
				TransposeSeed int    `json:"transposeSeed"`
				ScriptData    struct {
					Key int `json:"key"`
				} `json:"scriptData"`
			}
			if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
				t.Skip("no script")
			}
			want := cap.TransposeSeed
			if want == 0 {
				want = cap.ScriptData.Key
			}
			if want == 0 {
				t.Skip("capture records no seed")
			}
			all, ok := AllNumberConstants(cap.Script)
			if !ok {
				t.Fatal("no numeric tables decoded")
			}
			seed, cands, sel := SelectTransposeSeed(all)
			if !sel {
				t.Fatalf("selector refused over %d constants; want %d (candidates %v)", len(all), want, cands)
			}
			if seed != want {
				t.Fatalf("selected %d, want %d (candidates %v)", seed, want, cands)
			}
			if len(cands) != 1 {
				t.Errorf("seed must be the SOLE candidate or the selector is guessing; got %v", cands)
			}
			t.Logf(">>> seed %d recovered from %d constants across all tables, sole candidate", seed, len(all))
		})
	}
}

// TestSeedAbsentFromTheSingleBestTable pins WHY the single-table reading failed, so the multi-table path is
// not "optimised away" later by someone who sees two functions doing similar work.
func TestSeedAbsentFromTheSingleBestTable(t *testing.T) {
	raw, err := os.ReadFile("../cap2.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script        string `json:"script"`
		TransposeSeed int    `json:"transposeSeed"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || cap.TransposeSeed == 0 {
		t.Skip("no capture")
	}
	vals, _, ok := ExtractNumberTable(cap.Script)
	if !ok {
		t.Fatal("primary table did not decode")
	}
	for _, v := range vals {
		if v == cap.TransposeSeed {
			t.Fatalf("seed %d IS in the primary table now — the multi-table path may no longer be needed; "+
				"re-check before simplifying", cap.TransposeSeed)
		}
	}
	t.Logf("seed %d absent from the primary %d-entry table, as expected — it lives in a sibling table",
		cap.TransposeSeed, len(vals))
}
