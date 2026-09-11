package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// TestAkrunDinDvcAgainstTruth asks whether akrun's din and dvc are trustworthy NOW.
//
// localextract.go's header records them as unusable — "din — WRONG (identity) … the permuting step does
// not run under the Node mock" and "dvc — NEARLY right: one character differs". That assessment was made
// while akrun REWROTE the script before eval (its VM-dump hook), which changed the source self-hash the
// string decoders are seeded by and made every decoded string wrong. With the rewrite gated off, the
// question is open again — and it matters, because a delivery whose static din/dvc fail can only be
// recovered dynamically if these are right.
//
// Compares against captures that carry both the script and the delivery's real constants.
func TestAkrunDinDvcAgainstTruth(t *testing.T) {
	if os.Getenv("GOFAST_AKRUN") != "1" {
		t.Skip("set GOFAST_AKRUN=1 to run the delivery in node")
	}
	fixtures := []string{
		"../cap2.json", "../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json",
	}
	checked := 0
	for _, p := range fixtures {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script   string `json:"script"`
			Section0 string `json:"section0"`
			Din      []int  `json:"din"`
			Dvc      string `json:"dvc"`
			Seed     int    `json:"transposeSeed"`
			Bmsz     string `json:"bmsz"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || cap.Dvc == "" || len(cap.Din) == 0 {
			continue
		}
		bmsz := cap.Bmsz
		if bmsz == "" {
			bmsz = "3224898~YAAQxyz~1~ABCDEF"
		}
		got, err := ExtractScriptDataLocal(cap.Script, bmsz, "", "")
		if err != nil {
			t.Logf("%s: akrun: %v", p, err)
			continue
		}
		checked++
		t.Logf("=== %s", p)
		t.Logf("    ver  got=%v  match=%v", got.Confidence.Ver, got.Data.Ver == cap.Section0)
		t.Logf("    key  got=%v  match=%v (%d vs %d)", got.Confidence.Key, got.Data.Key == cap.Seed, got.Data.Key, cap.Seed)
		t.Logf("    din  match=%v\n      got  %v\n      want %v", dinEq(got.Data.Din, cap.Din), got.Data.Din, cap.Din)
		t.Logf("    dvc  match=%v\n      got  %q\n      want %q", got.Data.Dvc == cap.Dvc, got.Data.Dvc, cap.Dvc)
	}
	if checked == 0 {
		t.Skip("no fixture carried both a script and its constants")
	}
	t.Logf("compared %d deliveries", checked)
}

// TestAkrunVsStaticOnScript cross-checks the two extractors on one delivery. Any field where they
// DISAGREE is a field one of them is getting wrong — and a wrong transpose seed is invisible to every
// offline check (the validator brute-forces it), while the live server uses the delivery's baked seed and
// simply cannot invert the grid.
//
//	AKRUN_SCRIPT=<path> GOFAST_JSRUN=<abs jsrun> go test ./sensor -run AkrunVsStatic -v -count=1
func TestAkrunVsStaticOnScript(t *testing.T) {
	path := os.Getenv("AKRUN_SCRIPT")
	if path == "" {
		t.Skip("set AKRUN_SCRIPT to a delivery")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	script := string(raw)

	st := ExtractStatic(script)
	t.Logf("STATIC: ver=%v(%s) key=%v(%d) din=%v dvc=%v(%s)",
		st.Confidence.Ver, st.Data.Ver, st.Confidence.Key, st.Data.Key,
		st.Confidence.Din, st.Confidence.Dvc, st.Data.Dvc)
	for _, n := range st.Notes {
		t.Logf("   note: %s", n)
	}

	loc, lerr := ExtractScriptDataLocal(script, "3224898~YAAQ~1~ABCDEF", "", "")
	if lerr != nil {
		t.Fatalf("akrun: %v", lerr)
	}
	t.Logf("AKRUN : ver=%v(%s) key=%v(%d) dvc=%v(%s)",
		loc.Confidence.Ver, loc.Data.Ver, loc.Confidence.Key, loc.Data.Key,
		loc.Confidence.Dvc, loc.Data.Dvc)

	if st.Confidence.Ver && loc.Confidence.Ver && st.Data.Ver != loc.Data.Ver {
		t.Errorf("VER DISAGREES: static=%q akrun=%q", st.Data.Ver, loc.Data.Ver)
	}
	if st.Confidence.Key && loc.Confidence.Key && st.Data.Key != loc.Data.Key {
		t.Errorf("KEY DISAGREES: static=%d akrun=%d — akrun's comes from akamai's own shuffle pair "+
			"(full-permutation match) and is the one to trust", st.Data.Key, loc.Data.Key)
	}
	if st.Confidence.Dvc && loc.Confidence.Dvc && st.Data.Dvc != loc.Data.Dvc {
		t.Errorf("DVC DISAGREES: static=%q akrun=%q", st.Data.Dvc, loc.Data.Dvc)
	}
}

func dinEq(a, b []int) bool {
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

var _ = fmt.Sprintf
