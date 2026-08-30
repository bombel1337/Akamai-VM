package pipeline

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func loadBlob(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Skip(err)
	}
	code, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return code
}

// TestDetectStringOps pins the delivery's two string opcodes. Both fixtures come from the SAME delivery,
// so they must agree — that agreement is the check, not the specific byte values.
func TestDetectStringOps(t *testing.T) {
	zy := DetectStringOps(loadBlob(t, "vmblob_zy.b64"))
	other := DetectStringOps(loadBlob(t, "vmblob_other.b64"))
	if len(zy) != 2 || len(other) != 2 {
		t.Fatalf("expected 2 string opcodes per program, got %v and %v", zy, other)
	}
	same := (zy[0] == other[0] && zy[1] == other[1]) || (zy[0] == other[1] && zy[1] == other[0])
	if !same {
		t.Errorf("two programs of one delivery disagree on the string opcodes: %v vs %v", zy, other)
	}
	t.Logf("string opcodes: 0x%02x, 0x%02x", zy[0], zy[1])

	// The detection must actually be reading text: decode one and check for a known identifier.
	code := loadBlob(t, "vmblob_other.b64")
	if !strings.Contains(string(code), "navigator") {
		t.Error("fixture does not contain the expected identifier")
	}
}

// TestExtractPermutationsFindsDinTables is the cont.66 finding as a regression test: the ZY program
// carries five 23-element permutations, and the delivery's real din is NOT among them.
func TestExtractPermutationsFindsDinTables(t *testing.T) {
	perms := ExtractPermutations(loadBlob(t, "vmblob_zy.b64"), 23)
	if len(perms) != 5 {
		t.Errorf("expected 5 permutation tables in the ZY program, got %d", len(perms))
	}
	for _, p := range perms {
		t.Logf("  %v", p)
	}
	// The oracle delivery's true din, from sensor/debug.json's scriptData.
	din := []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8}
	for _, p := range perms {
		if equalInts(p, din) {
			t.Error("din IS one of the baked tables — cont.66 concluded otherwise; recheck the analysis")
		}
	}
	// The other program has no 23-permutations: the tables belong to the din builder specifically.
	if got := ExtractPermutations(loadBlob(t, "vmblob_other.b64"), 23); len(got) != 0 {
		t.Errorf("unexpected 23-permutations in the non-din program: %v", got)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestDinIsAmongTheExtractedCandidates is the gate for static din recovery: the oracle delivery's REAL din
// must be one of the tables ExtractDinCandidates returns, in the VM's own order.
//
// cont.66 concluded din was none of the five, which was wrong — the tables were read in PUSH order while the
// VM's array-build opcode pops a LIFO stack and therefore reverses them. This test would have caught that.
func TestDinIsAmongTheExtractedCandidates(t *testing.T) {
	cands := ExtractDinCandidates(loadBlob(t, "vmblob_zy.b64"))
	if len(cands) != 5 {
		t.Fatalf("expected 5 din candidates, got %d", len(cands))
	}
	// The oracle delivery's true din, from sensor/debug.json's scriptData (script sha256 855a960b…).
	din := []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8}
	at := -1
	for i, c := range cands {
		if equalInts(c, din) {
			at = i
			break
		}
	}
	if at < 0 {
		for i, c := range cands {
			t.Logf("  candidate[%d] = %v", i, c)
		}
		t.Fatalf("the oracle's din is NOT among the extracted candidates:\n  din = %v", din)
	}
	t.Logf(">>> oracle din recovered statically as candidate[%d] of 5", at)

	// Every candidate must be a real 23-permutation, or the extraction is picking up noise.
	for i, c := range cands {
		seen := make([]bool, 23)
		for _, v := range c {
			if v < 0 || v > 22 || seen[v] {
				t.Errorf("candidate[%d] is not a permutation of 0..22: %v", i, c)
				break
			}
			seen[v] = true
		}
	}
}
