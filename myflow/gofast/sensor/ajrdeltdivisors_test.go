package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

// deltDivisorsCapture is the 2026-11-10 accounts delivery (XmQ9Y2Q7…) solved in the wred sandbox by `gofast prime`
// after akm.kubap.pl attempt 49121 422'd on it ("malformed ajr sample"): four posts akamai's own script built, every
// ajr the divisor pairs of its own delt, no "|" at all.
const deltDivisorsCapture = "../captures/sandbox/sandbox_XmQ9Y2Q7dkC5hcWUAypzqdr9G_vg8E5IvgNXYPFnkAk_.json"

// TestDeltDivisorsMatchesTheBrowser: the sandbox posts' own ajr against their own delt, plus the loop's two edges
// (a perfect square lists its root once; the cap stops the list mid-way).
func TestDeltDivisorsMatchesTheBrowser(t *testing.T) {
	for _, c := range []struct {
		limit, delt int
		want        string
	}{
		{6, 26, "1,26,2,13"},
		{6, 3209, "1,3209"},
		{6, 67919, "1,67919,23,2953"},
		{6, 68284, "1,68284,2,34142,4,17071"},
		{6, 16, "1,16,2,8,4"},                     // 4*4: the root once
		{6, 720720, "1,720720,2,360360,3,240240"}, // stops at 6 entries
		{6, 0, ""},                                // the loop never runs
	} {
		if got := DeltDivisorsAjr(c.limit, c.delt); got != c.want {
			t.Errorf("DeltDivisorsAjr(%d, %d) = %q, want %q", c.limit, c.delt, got, c.want)
		}
	}
	// the row-based divisors head still runs the same loop on the row's max
	if got := (AjrEncoding{Kind: "divisors", Reduce: "max", Limit: 6}).head([]int{4, 1, 361, 513, 254}); got != "1,513,3,171,9,57" {
		t.Errorf("divisors head = %q", got)
	}
}

// TestDivisorLoopLimit reads the cap off the minified loop exactly as the delivery writes it.
func TestDivisorLoopLimit(t *testing.T) {
	src := `var Mr=function(KlK){var YtK=1;var CnK=[];var bfK=C2["Math"]["sqrt"](KlK);while(YtK<=bfK&&CnK["length"]<6){if(KlK%YtK===0){if(KlK/YtK===YtK){CnK["push"](YtK);}else{CnK["push"](YtK,KlK/YtK);}}YtK=YtK+1;}return CnK;};`
	if l, ok := DivisorLoopLimit(src); !ok || l != 6 {
		t.Errorf("DivisorLoopLimit = %d, %v; want 6", l, ok)
	}
	formatted := "while (i <= s && out[\"length\"] < 8) {\n  if (n % i === 0) {\n    if (n / i === i) {\n      out[\"push\"](i);\n    } else {\n      out[\"push\"](i, n / i);\n    }\n  }"
	if l, ok := DivisorLoopLimit(formatted); !ok || l != 8 {
		t.Errorf("formatted: DivisorLoopLimit = %d, %v; want 8", l, ok)
	}
	if _, ok := DivisorLoopLimit(src + src[:len(src)-1] + "x"); !ok {
		t.Error("a repeated loop with the same cap must still read")
	}
	if _, ok := DivisorLoopLimit(src + `while(a<=b&&c["length"]<4){if(n%a===0){if(n/a===a){c["push"](a);}else{c["push"](a,n/a);}}`); ok {
		t.Error("two loops with different caps must not pick one")
	}
	if _, ok := DivisorLoopLimit("var x = 1;"); ok {
		t.Error("no loop, no cap")
	}
}

// TestDeltDivisorsReadOffPayloads: the payload reader names the kind and its cap from the script's own output and
// the script's own loop, refuses a single sample, refuses to guess the cap without the loop, and the encoding
// rebuilds every post's ajr through RowlessAjr.
func TestDeltDivisorsReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(deltDivisorsCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	want := AjrEncoding{Kind: "delt-divisors", Limit: 6}
	if l, ok := DivisorLoopLimit(c.Script); !ok || l != 6 {
		t.Fatalf("DivisorLoopLimit(delivery) = %d, %v; want 6", l, ok)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0, divisorLoopHint(c.Script))
	if err != nil || *got != want {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want %+v", got, err, want)
	}
	if err := got.Valid(); err != nil || !got.Rowless() {
		t.Fatalf("delt-divisors: valid %v, rowless %v", err, got.Rowless())
	}
	// these four posts never hit the cap, so without the loop's own number the cap is not settled — no guess
	if g, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0); err == nil {
		t.Errorf("cap settled without the script's loop: %+v", g)
	}
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0, divisorLoopHint(c.Script)); err == nil {
		t.Error("a single delt-divisors sample was accepted as a rule")
	}
	// the sandbox path (deliveryFromSandboxPayloads) settles it with the script it fetched
	solved, err := deliveryFromSandboxPayloads(WredDelivery{Payloads: c.Payloads, Script: c.Script})
	if err != nil || solved.Data.Ajr == nil || *solved.Data.Ajr != want {
		t.Fatalf("sandbox path: ajr %+v, err %v / %v", solved.Data.Ajr, err, solved.AjrErr)
	}
	for i, wire := range c.Payloads {
		d := DecodeV3(wire)
		grid := InvTransposeGrid(d.Plain, c.TransposeSeed)
		deltRaw, _ := GetGridField(grid, "delt")
		ajrRaw, _ := GetGridField(grid, "ajr")
		var posted string
		_ = json.Unmarshal([]byte(ajrRaw), &posted)
		v, ok := RowlessAjr(got, rand.New(rand.NewSource(1)), atoiOr(deltRaw, -1), "", 0)
		if !ok || v != posted {
			t.Errorf("post %d: RowlessAjr = %q, akamai's own post says %q (delt %s)", i, v, posted, deltRaw)
		}
	}
}
