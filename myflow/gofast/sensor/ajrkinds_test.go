package sensor

import "testing"

// Every expected head below was produced by the delivery's OWN code, read off the sensors it built under
// node — not computed by the code under test.

// TestAjrSumAndProductHeads: the two btoa-of-a-number formats, with samples from cap2 / sandbox_dump (sum)
// and the 2026-09-02 delivery Z8J1 (product). Neither had an encoder before, so both scripts 422'd.
func TestAjrSumAndProductHeads(t *testing.T) {
	for _, c := range []struct {
		enc  AjrEncoding
		tail []int
		want string
	}{
		{AjrEncoding{Kind: "sum"}, []int{51, 1, 98, 506, 354}, "MTAxMA=="}, // 1010
		{AjrEncoding{Kind: "sum"}, []int{2, 1, 66, 209, 129}, "NDA3"},      // 407
		{AjrEncoding{Kind: "product"}, []int{17, 1, 82, 304, 218}, "OTIzODMxNjg="},
		// A real 7-column row: -1 and 0 are skipped by the script's `v && v > 0`.
		{AjrEncoding{Kind: "product"}, []int{80, 3, 95, 300, 300, -1, 0}, "MjA1MjAwMDAwMA=="},
	} {
		if got := c.enc.head(c.tail); got != c.want {
			t.Errorf("%s%v = %q, want %q", c.enc.Kind, c.tail, got, c.want)
		}
	}
}

// TestAjrSpliceCanonicalForm: `row.push/unshift.apply(row, row.splice(start, count))`, canonicalised so a
// move that amounts to a rotation IS that rotation — what makes a static reading, a cached value and a
// payload-derived one compare equal.
func TestAjrSpliceCanonicalForm(t *testing.T) {
	for _, c := range []struct {
		start, count int
		prepend      bool
		want         AjrEncoding
	}{
		// Every delivery up to 2026-09-20: push(splice(0, 2)) — rotation 2.
		{0, 2, false, AjrEncoding{Kind: "rotate-tail", Rotate: 2}},
		// 2026-09-21: unshift(splice(3, 2)) — the last two columns to the front, which is rotation 3.
		{3, 2, true, AjrEncoding{Kind: "rotate-tail", Rotate: 3}},
		// The same splice PUSHED puts the cut straight back: the row unchanged.
		{3, 2, false, AjrEncoding{Kind: "rotate-tail", Rotate: 0}},
		// splice clamps: a count past the row's end cuts to the end.
		{3, 9, true, AjrEncoding{Kind: "rotate-tail", Rotate: 3}},
		// A move that is no rotation keeps its splice.
		{1, 2, false, AjrEncoding{Kind: "rotate-tail", Rotate: 2, Start: 1}},
	} {
		got, err := NewAjrMove(c.start, c.count, c.prepend)
		if err != nil || got != c.want {
			t.Errorf("NewAjrMove(%d, %d, prepend=%v) = %+v, %v; want %+v", c.start, c.count, c.prepend, got, err, c.want)
		}
	}
	// splice(1, 2) pushed: [a,b,c,d,e] -> [a,d,e,b,c].
	if got := (AjrEncoding{Kind: "rotate-tail", Rotate: 2, Start: 1}).head([]int{1, 2, 3, 4, 5}); got != "1,4,5,2,3" {
		t.Errorf("splice(1, 2) pushed = %q, want 1,4,5,2,3", got)
	}
}

// TestAjrInferenceFindsEachKind: payload inference must single out the right rule for every format now
// known, from the delivery's own samples — including unshift, which the payload reader is what caught.
func TestAjrInferenceFindsEachKind(t *testing.T) {
	for _, c := range []struct {
		samples []string
		want    AjrEncoding
	}{
		{[]string{"MTAxMA==|51|51,1,98,506,354", "NDMw|2|2,1,55,214,158"}, AjrEncoding{Kind: "sum"}},
		{[]string{"OTIzODMxNjg=|17|17,1,82,304,218", "Mjg2NzY3MA==|-1|3,1,30,129,247"}, AjrEncoding{Kind: "product"}},
		{[]string{"4,5,1,2,3|0|1,2,3,4,5", "9,8,6,7,5|1|6,7,5,9,8"}, AjrEncoding{Kind: "rotate-tail", Rotate: 3}},
	} {
		got, err := InferAjrEncoding(c.samples)
		if err != nil || *got != c.want {
			t.Errorf("InferAjrEncoding(%v) = %+v, %v; want %+v", c.samples, got, err, c.want)
		}
	}
}
