package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDinIndexFromCapture answers what stands between us and cold-start din: is the CANDIDATE INDEX stable
// across deliveries?
//
// din = Ht[Aq.indexOf(Z6d)] (RE_STATE cont.81). The five Ht tables come out of any delivery's script; only
// the 0..4 index needs Z6d, and computing that means statically evaluating the script's integrity
// accumulator (cont.82). If the index is the same on every delivery, none of that is needed.
//
// Feed it a dump from `vendor accept --dump x.json`, which saves the delivery's own script alongside the
// din that session actually used:
//
//	DUMP=<abs path to x.json> go test ./pipeline -run TestDinIndexFromCapture -v
//
// NOTE the path must be ABSOLUTE: `go test` runs with the working directory set to the package.
func TestDinIndexFromCapture(t *testing.T) {
	path := os.Getenv("DUMP")
	if path == "" {
		// Default to the wred-sandbox capture. That arm CLEARS (_abck ~0~), so its din is the CLEAN-path
		// value — unlike every ghostwire/CDP capture in this session, which may have tripped the
		// `__driver_evaluate` automation checks and selected the bot-path din (RE_STATE cont.112).
		path = "../sandbox_dump.json"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if cap.Script == "" || len(cap.Din) != dinPermLen {
		t.Skip("dump lacks a script or a usable din")
	}

	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("VM programs recovered from this delivery: %d", len(progs))

	matched := false
	for _, code := range progs {
		cands := ExtractDinCandidates(code)
		if len(cands) < 5 {
			continue
		}
		at := -1
		for i, c := range cands {
			if equalInts(c, cap.Din) {
				at = i
				break
			}
		}
		t.Logf("program of %d bytes: %d din candidates", len(code), len(cands))
		if at < 0 {
			continue
		}
		matched = true
		t.Logf(">>> this delivery's din is candidate[%d] of %d  (the oracle delivery's was 1 of 5)", at, len(cands))
		if at != 1 || len(cands) != 5 {
			t.Logf("    differs from the oracle — the index is NOT trivially stable; Z6d is required (cont.82)")
		}
	}
	if !matched {
		t.Errorf("this delivery's real din is not among any program's candidates\n  din = %v", cap.Din)
	}
}

// vmProgramsFromScript runs the deobfuscation steps and recovers every VM program the delivery carries.
func vmProgramsFromScript(src string) ([][]byte, error) {
	out, err := Beautify(src)
	if err != nil {
		return nil, err
	}
	if out, err = DecodeHex(out); err != nil {
		return nil, err
	}
	if out, err = InlineOperators(out); err != nil {
		return nil, err
	}
	if out, err = FoldConstants(out); err != nil {
		return nil, err
	}
	tables, err := ExtractStringTables(out)
	if err != nil {
		return nil, err
	}
	keys := map[string]string{}
	for _, tab := range tables {
		if k, _, ok := CrackTable(tab.Raw, TableIndexHintsAliased(out, tab.Name)); ok {
			keys[tab.Name] = k
		}
	}
	return FindVMPrograms(tables, func(t StringTable) (string, bool) {
		k, ok := keys[t.Name]
		return k, ok
	}), nil
}
