package sensor

import "testing"

// TestLoginIgnoresCallerAnchor pins what the 2026-10-04 anchor A/B actually changed on accounts: nothing.
//
// On the login flow GenerateSession re-anchors every session at its first send (send - 5..35 ms, stable per
// bm_sz) unless GOFAST_ANCHOR=caller. So a caller's anchorMs — sent or not, early or late — yields the SAME
// accounts sensor for the same bm_sz and send time. The `gofast flow --anchor on/off` arms (7/10 vs 3/10)
// therefore posted identically distributed accounts sensors, and their difference is chance, not the anchor.
func TestLoginIgnoresCallerAnchor(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_ANCHOR", "")
	t.Setenv("GOFAST_TSEED", "")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	const send int64 = 1789478595839
	orig := nowMsFn
	nowMsFn = func() int64 { return send }
	defer func() { nowMsFn = orig }()

	gen := func(anchor int64) string {
		in := SensorInput{
			PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
			UserAgent: CanonicalLoginUA(), Bmsz: "x~4471110~y", AnchorMs: anchor,
			Section0: delivery.Ver, TransposeSeed: delivery.Key, ScriptData: delivery, SendTimeMs: send,
		}
		sd, _, err := GenerateSession(in, "")
		if err != nil {
			t.Fatal(err)
		}
		return sd
	}
	none, early := gen(0), gen(send-4000)
	if none != early {
		t.Fatal("the caller's anchorMs changed the accounts sensor; the login re-anchor no longer applies — " +
			"update this test and RE_STATE/PLAN, the anchor A/B then means something")
	}

	t.Setenv("GOFAST_ANCHOR", "caller")
	if gen(send-4000) == none {
		t.Fatal("GOFAST_ANCHOR=caller should make the caller's anchor count")
	}
}
