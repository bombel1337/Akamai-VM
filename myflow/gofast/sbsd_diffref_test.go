package main

import "testing"

// The diffref classifier is a triage aid; this pins each class to one real 11-12 a75c example so a change to the
// heuristics that silently reclassifies the new-build gap is caught.
func TestDiffrefClassify(t *testing.T) {
	// ours/ref maps as decoded signal raw-JSON, lifted from runs/ab-1112w build a75c (see PLAN.md 11-12).
	ours := map[string]string{
		"tB149": `"1080"`,                         // encoding: plain number vs a 2-char code
		"tB296": `"true,false,true"`,              // encoding: comma list vs ^-joined codes
		"tB314": `true`,                           // placeholder: boolean where a number belongs
		"tB550": `"e"`,                            // placeholder: node-errored where a hash belongs
		"tB498": `"s1:-90|s2:discrete"`,           // swap: our value is ref's tB813 value
		"tB813": `"google chrome"`,                // swap partner
		"tB867": `"abcd1234"`,                     // device: a hash, meant to differ
		"tB999": `"only-ours"`,                    // extra
	}
	ref := map[string]string{
		"tB149": `"E8"`,
		"tB296": `"D3^3Z^E8"`,
		"tB314": `"2560"`,
		"tB550": `"d8ed7f9b"`,
		"tB498": `"0"`,
		"tB813": `"s1:-90|s2:discrete"`,
		"tB867": `"ef567890"`,
		"tB820": `"google chrome"`, // ours' tB813 value lives here in the reference (the swap partner)
		"tB111": `"only-ref"`,       // missing
	}
	oursByVal, refByVal := byValue(ours), byValue(ref)
	want := map[string]string{
		"tB149": "encoding",
		"tB296": "encoding",
		"tB314": "placeholder",
		"tB550": "placeholder",
		"tB498": "swap",
		"tB813": "swap",
		"tB867": "device",
		"tB999": "extra",
		"tB111": "missing",
	}
	for k, exp := range want {
		o, okO := ours[k]
		r, okR := ref[k]
		got := classify(k, o, okO, r, okR, oursByVal, refByVal, "")
		if got != exp {
			t.Errorf("classify(%s): got %q, want %q (ours=%q ref=%q)", k, got, exp, o, r)
		}
	}
}

func TestLooksCoded(t *testing.T) {
	coded := []string{"E8", "P7", "Q9^0J", "P7#Y8#7B", "M8^M8^M8^M8^7B^7B", "fine^fine"}
	plain := []string{"1080", "72px", "0,0", "true,false,true", "1;1;1", "fine,fine", "google chrome"}
	for _, v := range coded {
		if !looksCoded(v) {
			t.Errorf("looksCoded(%q) = false, want true", v)
		}
	}
	for _, v := range plain {
		if looksCoded(v) {
			t.Errorf("looksCoded(%q) = true, want false", v)
		}
	}
}
