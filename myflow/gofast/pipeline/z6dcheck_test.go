package pipeline

import (
	"os"
	"sort"
	"strconv"
	"testing"
)

// TestAccumulatorInConstants tests the din model against an accumulator value read from a LIVE debugger
// frame, which is the first time that value has ever been observed rather than searched for.
//
// Background: din is selected as `Ht[Aq.indexOf(Z6d)]` (RE_STATE cont.81) where Z6d is an anti-tamper
// accumulator. Eight static searches for Z6d all returned zero (cont.103), and the honest conclusion was
// that a premise was wrong somewhere no parameter expressed. Breaking at the consuming call site in a live
// delivery produced it directly: tJb = 10903328981.
//
// This asks the question that decides whether cold start is solvable statically: is the runtime
// accumulator present among the delivery's OWN baked constants? If yes, its index selects the permutation
// and din becomes computable offline. If no, the accumulator is genuinely runtime-derived and no amount of
// static extraction will produce it.
//
// Run against a captured delivery:
//
//	GOFAST_SCRIPT=/path/to/live.js GOFAST_ACC=10903328981 go test ./pipeline -run Accumulator -v
func TestAccumulatorInConstants(t *testing.T) {
	// Defaults point at the capture this was first run against: the 581309-byte zalando delivery whose
	// accumulator was read from a paused frame at the `H3(MB3,tJb)` call site.
	path := os.Getenv("GOFAST_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live.js`
	}
	accStr := os.Getenv("GOFAST_ACC")
	if accStr == "" {
		accStr = "10903328981"
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("capture not present at %s", path)
	}
	target, err := strconv.Atoi(accStr)
	if err != nil {
		t.Fatalf("GOFAST_ACC: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	t.Logf("script: %d bytes | accumulator from live frame: %d", len(raw), target)

	vals, ok := AllNumberConstants(string(raw))
	if !ok {
		t.Fatal("AllNumberConstants: could not decode the delivery's numeric tables")
	}
	t.Logf("decoded %d numeric constants", len(vals))

	at := -1
	for i, v := range vals {
		if v == target {
			at = i
			break
		}
	}
	if at >= 0 {
		t.Logf("*** FOUND accumulator at flat index %d ***", at)
	} else {
		t.Logf("accumulator NOT present among decoded constants")
	}

	// The Aq entries are large (9-12 digits). Print that band regardless, so the accumulator's neighbours
	// are visible even when the exact value is absent — a near-miss says something different from a total
	// absence.
	var big []int
	for _, v := range vals {
		if v >= 100000000 {
			big = append(big, v)
		}
	}
	sort.Ints(big)
	t.Logf("constants >= 1e8 (%d):", len(big))
	for _, v := range big {
		if v == target {
			t.Logf("  %d   <== ACCUMULATOR", v)
		} else {
			t.Logf("  %d", v)
		}
	}
}
