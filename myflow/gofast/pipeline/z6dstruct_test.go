package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// checkGroup is one guarded integrity check: an `if` branch, an `else` branch and a `catch` branch, all
// mutating the accumulator with the same operator but different operands.
type checkGroup struct {
	Off   int      // byte offset of the first site, in the deobfuscated source
	Op    string   // "+", "-", "*", "/round"
	Sites []int    // byte offset of each site
	Vals  []string // operand text per site, in source order: if, else, catch
}

// extractCheckGroups reads the accumulator's mutation sites POSITIONALLY out of deobfuscated source and
// groups them into checks.
//
// Positional extraction is the point. ExtractIntegrityOps returns operands in AST-traversal order, which
// says nothing about WHICH check an operand belongs to — and the arithmetic depends on pairing each
// operator with its own PASS value. Reading `ACC op= operand` straight out of the text keeps that pairing.
//
// Two shapes occur:
//
//	ACC *= 123                      simple compound assignment
//	ACC = Math.round(DIV(ACC, X))   the division checks, wrapped in a rounding call
func extractCheckGroups(src, acc string) []checkGroup {
	name := regexp.QuoteMeta(acc)
	// InlineOperators EXPANDS compound assignments, so after deobfuscation most checks are written out as
	// `ACC = ACC + X` rather than `ACC += X`. Matching only the compound form silently dropped the
	// addition and division checks and made the structure look three checks short. Handle every shape:
	//
	//	ACC += X                       compound survives in places
	//	ACC = ACC + X                  the expanded form
	//	ACC = <round call>(ACC / X)    the division checks
	//	ACC = 1                        the declaration
	compound := regexp.MustCompile(`\b` + name + `\s*([+\-*/])=\s*([A-Za-z0-9_$\[\]().]{1,40}?)\s*[;,)}]`)
	expanded := regexp.MustCompile(`\b` + name + `\s*=\s*` + name + `\s*([+\-*/])\s*([A-Za-z0-9_$\[\]().]{1,40}?)\s*;`)
	// The divisor is not always a table entry: some checks divide by a FUNCTION-CALL result (the "RZ"
	// value), whose source text is a long obfuscated member chain. A 40-character operand class missed
	// those checks entirely — and dropping a check also drops its POSITION, which the arithmetic depends
	// on. Capture whatever sits there and let the caller mark it unresolved.
	round := regexp.MustCompile(`\b` + name + `\s*=\s*[^;]{0,400}?\(\s*` + name + `\s*/\s*([^;]{1,200}?)\s*\)\s*;`)

	type hit struct {
		off int
		op  string
		val string
	}
	var hits []hit
	for _, m := range compound.FindAllStringSubmatchIndex(src, -1) {
		hits = append(hits, hit{m[0], src[m[2]:m[3]], src[m[4]:m[5]]})
	}
	for _, m := range expanded.FindAllStringSubmatchIndex(src, -1) {
		hits = append(hits, hit{m[0], src[m[2]:m[3]], src[m[4]:m[5]]})
	}
	for _, m := range round.FindAllStringSubmatchIndex(src, -1) {
		hits = append(hits, hit{m[0], "/round", src[m[2]:m[3]]})
	}
	// Sort by offset.
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].off < hits[j-1].off; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	// Group: sites of one check sit close together; a new check starts after a large gap.
	const gap = 1200
	var groups []checkGroup
	for _, h := range hits {
		if n := len(groups); n > 0 && h.off-groups[n-1].Sites[len(groups[n-1].Sites)-1] < gap && groups[n-1].Op == h.op {
			groups[n-1].Sites = append(groups[n-1].Sites, h.off)
			groups[n-1].Vals = append(groups[n-1].Vals, h.val)
			continue
		}
		groups = append(groups, checkGroup{Off: h.off, Op: h.op, Sites: []int{h.off}, Vals: []string{h.val}})
	}
	return groups
}

// TestExtractCheckStructure prints the per-check structure the solver will enumerate over.
func TestExtractCheckStructure(t *testing.T) {
	src, acc, target := loadDeobfuscated(t)
	t.Logf("accumulator %q, target %d", acc, target)

	groups := extractCheckGroups(src, acc)
	t.Logf("check groups: %d", len(groups))

	// Resolve numeric-table references so operands like `nt[52]` become numbers.
	nums, _, haveNums := ExtractNumberTable(src)
	if haveNums {
		t.Logf("numeric table: %d entries", len(nums))
	}
	idx := regexp.MustCompile(`\[(\d+)\]`)
	for i, g := range groups {
		t.Logf("[%2d] off=%7d  op=%-6s  sites=%d", i, g.Off, g.Op, len(g.Sites))
		for j, v := range g.Vals {
			resolved := ""
			if n, err := strconv.Atoi(v); err == nil {
				resolved = " = " + strconv.Itoa(n)
			} else if m := idx.FindStringSubmatch(v); m != nil && haveNums {
				if k, _ := strconv.Atoi(m[1]); k >= 0 && k < len(nums) {
					resolved = " = " + strconv.Itoa(nums[k])
				}
			}
			label := []string{"if  ", "else", "catch"}
			tag := "extra"
			if j < 3 {
				tag = label[j]
			}
			t.Logf("       %-5s %s%s", tag, v, resolved)
		}
	}
}

// loadDeobfuscated returns the deobfuscated live capture, its accumulator name, and the observed target.
func loadDeobfuscated(t *testing.T) (string, string, int64) {
	t.Helper()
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
		ScriptBytes int   `json:"scriptBytes"`
		Accumulator int64 `json:"accumulator"`
	}
	if err := json.Unmarshal(rawTruth, &truth); err != nil {
		t.Fatalf("parse: %v", err)
	}
	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	if len(raw) != truth.ScriptBytes {
		t.Skipf("script is %d bytes, capture is for %d — delivery rotated", len(raw), truth.ScriptBytes)
	}
	out, err := Beautify(string(raw))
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
	a, ok := ExtractIntegrityOps(out)
	if !ok {
		t.Fatal("no accumulator in deobfuscated source")
	}
	return out, a.Name, truth.Accumulator
}
