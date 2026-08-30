package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestAccumulatorOpsDeobfuscated dumps the integrity accumulator's mutations from the DEOBFUSCATED source.
//
// Why this matters: every previous attempt ran ExtractIntegrityOps on RAW script text, where each operand
// is an obfuscated call — `PH[Gj()[lC(lEb)](N6,cW)]()` — so the ops came back as `*= <expr>` with no
// value. Eight searches then tried to guess the arithmetic (cont.103) without knowing a single operand.
//
// The pipeline already has the machinery to fix that: Beautify -> DecodeHex -> InlineOperators ->
// FoldConstants is what vmProgramsFromScript runs before cracking the string tables. Running the same
// chain first should turn those operands into literals.
//
// With operands resolved AND a known target (Z6d = 1946357489427 = Aq[3], cont.104), reconstructing the
// arithmetic becomes a checkable problem instead of a blind search.
func TestAccumulatorOpsDeobfuscated(t *testing.T) {
	truthPath := os.Getenv("DIN_TRUTH")
	if truthPath == "" {
		truthPath = "../captures/din_truth_553403.json"
	}
	scriptPath := os.Getenv("DIN_SCRIPT")
	if scriptPath == "" {
		scriptPath = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	rawTruth, err := os.ReadFile(truthPath)
	if err != nil {
		t.Skipf("no ground truth at %s", truthPath)
	}
	var truth struct {
		ScriptBytes int    `json:"scriptBytes"`
		Accumulator int64  `json:"accumulator"`
		AccVar      string `json:"accumulatorVar"`
	}
	if err := json.Unmarshal(rawTruth, &truth); err != nil {
		t.Fatalf("parse: %v", err)
	}
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	if len(src) != truth.ScriptBytes {
		t.Skipf("script is %d bytes, capture is for %d — delivery rotated", len(src), truth.ScriptBytes)
	}
	t.Logf("target: %s = %d (known from a live frame)", truth.AccVar, truth.Accumulator)

	// Raw first, as the baseline that has been used until now.
	if acc, ok := ExtractIntegrityOps(string(src)); ok {
		lit := 0
		for _, o := range acc.Ops {
			if o.Literal || o.IsTableRef {
				lit++
			}
		}
		t.Logf("RAW      : accumulator %q, %d ops, %d with resolved operands", acc.Name, len(acc.Ops), lit)
	}

	// Now the deobfuscated source.
	out, err := Beautify(string(src))
	if err != nil {
		t.Fatalf("beautify: %v", err)
	}
	if out, err = DecodeHex(out); err != nil {
		t.Fatalf("decodehex: %v", err)
	}
	if out, err = InlineOperators(out); err != nil {
		t.Fatalf("inline: %v", err)
	}
	if out, err = FoldConstants(out); err != nil {
		t.Fatalf("fold: %v", err)
	}
	t.Logf("deobfuscated: %d bytes (raw was %d)", len(out), len(src))

	acc, ok := ExtractIntegrityOps(out)
	if !ok {
		t.Fatal("no accumulator found in the deobfuscated source")
	}
	lit := 0
	for _, o := range acc.Ops {
		if o.Literal || o.IsTableRef {
			lit++
		}
	}
	t.Logf("DEOBFUSC : accumulator %q, %d ops, %d with resolved operands", acc.Name, len(acc.Ops), lit)
	for i, o := range acc.Ops {
		switch {
		case o.Literal:
			t.Logf("  [%2d] %s= %d", i, o.Op, o.Value)
		case o.IsTableRef:
			t.Logf("  [%2d] %s= <numtable[%d]>", i, o.Op, o.TableIndex)
		default:
			t.Logf("  [%2d] %s= <expr>", i, o.Op)
		}
	}
	if lit == 0 {
		t.Log("NOTE: still no resolved operands — deobfuscation alone does not expose them")
	}
}
