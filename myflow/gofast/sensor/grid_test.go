package sensor

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// TestNKSFingerprintShape: the synthesized kc must match kcRe (so the assembler/server can
// locate it by shape) and round-trip its |total.
func TestNKSFingerprintShape(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 200; i++ {
		kc, total := nKSFingerprint(rng)
		m := kcRe.FindStringSubmatch(kc)
		if m == nil {
			t.Fatalf("kc %q does not match kcRe", kc)
		}
		if got, _ := strconv.ParseInt(m[1], 10, 64); got != total {
			t.Fatalf("kc %q total=%d, want %d", kc, got, total)
		}
	}
}

// TestSessionSignalsConsistency drives a multi-POST session through the real
// generate -> cipher -> decode round-trip and checks that, for every POST, the emitted
// signals <hash> equals SignalsHash recomputed from the grid's OWN values (kc, do6) plus the
// session's bnq/h46/ua/anchor — i.e. exactly what the server recomputes (RE_STATE cont.11).
// This proves GenerateSession emits per-POST self-consistent signals (not the stale template one).
func TestSessionSignalsConsistency(t *testing.T) {
	const anchor = int64(1782497117144) // == the template's session-anchor epoch
	ua := tmpl.OrigInputs.UserAgent

	// deterministic clock: each GenerateSession call advances send time by 1500ms.
	var sendMs int64 = anchor
	orig := nowMsFn
	nowMsFn = func() int64 { return sendMs }
	defer func() { nowMsFn = orig }()

	in := SensorInput{
		UserAgent: ua,
		// not Zalando hosts: those go to the real-grid generator (IsLoginFlow); this test covers Generate
		PageUrl:   "https://shop.example/",
		ScriptUrl: "https://shop.example/x/" + tmpl.OrigInputs.ScriptToken + "/y",
		Bmsz:      "x~" + strconv.Itoa(tmpl.SeedExample) + "~y",
		AnchorMs:  anchor,
	}

	ctx := ""
	for post := 0; post < 4; post++ {
		sendMs = anchor + int64(post)*1500 // bnq for this POST
		bnq := sendMs - anchor

		sd, next, err := GenerateSession(in, ctx)
		if err != nil {
			t.Fatalf("post %d: GenerateSession: %v", post, err)
		}
		ctx = next

		r := DecodeV3(sd)
		if !r.OK {
			t.Fatalf("post %d: decode: %s", post, r.Reason)
		}

		// locate the signals field + kc by shape, exactly as the server reads them.
		sig := signalsFieldRe.FindString(r.Plain)
		if sig == "" {
			t.Fatalf("post %d: no signals field in plaintext", post)
		}
		gotHash := strings.SplitN(sig, ",", 2)[0]

		kc := kcRe.FindString(r.Plain)
		if kc == "" {
			t.Fatalf("post %d: no kc field in plaintext", post)
		}
		do6 := int64(0)
		if i := strings.LastIndexByte(kc, '|'); i >= 0 {
			do6, _ = strconv.ParseInt(kc[i+1:], 10, 64)
		}

		// the server's recompute: hash over the grid's own values + session state.
		want := SignalsHash(bnq, kc, int64(post), do6, ua, anchor)
		if gotHash != want {
			t.Fatalf("post %d: signals hash mismatch\n  emitted: %s\n  recompute(bnq=%d,h46=%d,do6=%d): %s",
				post, gotHash, bnq, post, do6, want)
		}

		// sanity: the anchor really is set to the stable session anchor.
		if a := anchorEpochRe.FindString(r.Plain); a != strconv.FormatInt(anchor, 10) {
			t.Fatalf("post %d: anchor epoch in grid = %q, want %d", post, a, anchor)
		}
	}
}
