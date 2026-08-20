package sensor

import (
	"strconv"
	"testing"
)

// TestSection0Passthrough: a caller-supplied section0 (the per-session static token, RE_STATE cont.23)
// must appear verbatim in the generated body's section0 slot, and stay stable across a session's POSTs.
func TestSection0Passthrough(t *testing.T) {
	const supplied = "c0Dq9rIut3DMGdOlyTnatQVjhWPwnqyOzjbjJsOHw3o=" // a real captured section0
	in := SensorInput{
		UserAgent: tmpl.OrigInputs.UserAgent,
		Bmsz:      "x~" + strconv.Itoa(tmpl.SeedExample) + "~y",
		AnchorMs:  1782497117144,
		Section0:  supplied,
	}

	// single Generate
	sd, err := Generate(in, in.AnchorMs)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if r := DecodeV3(sd); !r.OK || r.Section0 != supplied {
		t.Fatalf("Generate section0 = %q, want %q (ok=%v)", r.Section0, supplied, r.OK)
	}

	// session flow: section0 carried in Context, stable across POSTs even when omitted on later calls
	orig := nowMsFn
	nowMsFn = func() int64 { return in.AnchorMs }
	defer func() { nowMsFn = orig }()

	sd0, ctx, err := GenerateSession(in, "")
	if err != nil {
		t.Fatalf("GenerateSession #0: %v", err)
	}
	if r := DecodeV3(sd0); r.Section0 != supplied {
		t.Fatalf("session POST#0 section0 = %q, want %q", r.Section0, supplied)
	}
	// next POST omits Section0 — must reuse the carried one
	next := in
	next.Section0 = ""
	sd1, _, err := GenerateSession(next, ctx)
	if err != nil {
		t.Fatalf("GenerateSession #1: %v", err)
	}
	if r := DecodeV3(sd1); r.Section0 != supplied {
		t.Fatalf("session POST#1 section0 = %q, want %q (not carried in Context)", r.Section0, supplied)
	}

	// no section0 supplied -> falls back to template (unchanged behavior)
	sdT, err := Generate(SensorInput{Bmsz: in.Bmsz}, in.AnchorMs)
	if err != nil {
		t.Fatalf("Generate (no section0): %v", err)
	}
	if r := DecodeV3(sdT); r.Section0 != tmpl.Section0 {
		t.Fatalf("fallback section0 = %q, want template %q", r.Section0, tmpl.Section0)
	}
}
