package sensor

import (
	"errors"
	"testing"
)

// staticGot is what static extraction produced for the 2026-09-20 class: everything but section0.
func staticGot(seed int) ExtractedScriptData {
	return ExtractedScriptData{
		Data: ScriptData{
			Din: []int{10, 8, 5, 3, 6, 18, 13, 22, 7, 14, 11, 0, 12, 15, 4, 9, 16, 21, 19, 2, 20, 17, 1},
			Dvc: "a+f+d+k+g+c+j+b+i+l+e+h+",
			Ajr: &AjrEncoding{Kind: "rotate-tail", Rotate: 2},
		},
		Confidence:    ExtractConfidence{Din: true, Dvc: true},
		SeedCandidate: seed,
	}
}

func fakeAkrun(t *testing.T, ver string, key int, err error) *int {
	t.Helper()
	calls := 0
	prev := runLocalFor
	runLocalFor = func(script, bmsz, ua string) (localRun, error) {
		calls++
		if err != nil {
			return localRun{}, err
		}
		return localRun{data: ExtractedScriptData{
			Data:       ScriptData{Ver: ver, Key: key},
			Confidence: ExtractConfidence{Ver: ver != "", Key: key > 0},
		}}, nil
	}
	t.Cleanup(func() { runLocalFor = prev; ForgetLocalVerMemory() })
	ForgetLocalVerMemory()
	return &calls
}

// TestLocalVerCompletesTheOneMissingConstant is the 2026-09-20 delivery's whole story: static reads din,
// dvc, the ajr format and a transpose seed off the script, and section0 is not in it to read.
func TestLocalVerCompletesTheOneMissingConstant(t *testing.T) {
	const ver = "nvEnQ1w0xNSK2wYX1IVQCvom4OcEGmJDk9Qu1MP8mR0="
	calls := fakeAkrun(t, ver, 2685257, nil)

	got, ran, err := CompleteVerLocally("the script", staticGot(2685257), "", "")
	if err != nil || !ran {
		t.Fatalf("ran=%v err=%v, want a completed extraction", ran, err)
	}
	if got.Data.Ver != ver || !got.Confidence.Ver {
		t.Errorf("ver = %q (confident %v), want %q", got.Data.Ver, got.Confidence.Ver, ver)
	}
	if got.Data.Key != 2685257 || !got.Confidence.Key {
		t.Errorf("key = %d (confident %v), want 2685257", got.Data.Key, got.Confidence.Key)
	}
	if len(got.MissingConstants()) != 0 {
		t.Errorf("still missing %v", got.MissingConstants())
	}

	// One run per script, however many sessions ask: a cold version otherwise spawns one node per request.
	if _, _, err := CompleteVerLocally("the script", staticGot(2685257), "", ""); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Errorf("node ran %d times for one script, want 1", *calls)
	}
}

// TestLocalVerRefusesADisagreeingSeed holds the check that makes taking akrun's key safe. Static's seed is
// a lone survivor of a filter and cannot be verified on its own; akrun's comes from akamai's own shuffle
// pair. When they disagree, one of them is reading a delivery this code does not understand — and a wrong
// seed transposes the grid so akamai cannot invert it, which burns the session with no error anywhere.
func TestLocalVerRefusesADisagreeingSeed(t *testing.T) {
	fakeAkrun(t, "nvEnQ1w0xNSK2wYX1IVQCvom4OcEGmJDk9Qu1MP8mR0=", 7265373, nil)

	got, ran, err := CompleteVerLocally("the script", staticGot(2685257), "", "")
	if err == nil {
		t.Fatal("a seed disagreement was accepted")
	}
	if ran || got.Confidence.Ver {
		t.Error("a refused run still merged its ver")
	}
}

// TestLocalVerIsSkippedWhenItCannotHelp: node supplies ver and key and nothing else, so a delivery also
// missing din or dvc ends in 422 either way — spawning node there only adds seconds to the refusal.
func TestLocalVerIsSkippedWhenItCannotHelp(t *testing.T) {
	calls := fakeAkrun(t, "unused", 1, nil)

	bare := ExtractedScriptData{}
	if _, ran, err := CompleteVerLocally("the script", bare, "", ""); ran || err != nil {
		t.Errorf("ran=%v err=%v on an extraction node cannot complete", ran, err)
	}

	// And it is skippable outright, which is what keeps a pure-Go deployment possible.
	t.Setenv("GOFAST_AKRUN", "0")
	if _, ran, err := CompleteVerLocally("the script", staticGot(2685257), "", ""); ran || err != nil {
		t.Errorf("ran=%v err=%v with GOFAST_AKRUN=0", ran, err)
	}
	if *calls != 0 {
		t.Errorf("node ran %d times when it could not help, want 0", *calls)
	}
}

// TestLocalVerLeavesAConfidentExtractionAlone: the common case reads section0 statically, and must not pay
// for a node spawn.
func TestLocalVerLeavesAConfidentExtractionAlone(t *testing.T) {
	calls := fakeAkrun(t, "should not be used", 1, nil)

	st := staticGot(2685257)
	st.Data.Ver, st.Confidence.Ver = "HudW0wDXXZ6+Pns0/iIZbbvMCcKKzJcV6T5PYOc2D+U=", true
	st.Data.Key, st.Confidence.Key = 2685257, true
	got, ran, err := CompleteVerLocally("the script", st, "", "")
	if ran || err != nil {
		t.Errorf("ran=%v err=%v on an extraction that already has ver and key", ran, err)
	}
	if got.Data.Ver != st.Data.Ver {
		t.Errorf("ver changed to %q", got.Data.Ver)
	}
	if *calls != 0 {
		t.Errorf("node ran %d times with ver and key already known, want 0", *calls)
	}
}

// TestLocalVerFillsAMissingKey: static read ver, din and dvc but no seed in the band (10-27, u1sJqjCE…); the key
// comes from akamai's own shuffle under node, provided node's ver is static's.
func TestLocalVerFillsAMissingKey(t *testing.T) {
	const ver = "u1sJqjCEKN9kWmJ5yxmqRBr6beSsCjzdpHeNCQy0YyA="
	fakeAkrun(t, ver, 8378705, nil)
	st := staticGot(0)
	st.Data.Ver, st.Confidence.Ver = ver, true
	got, ran, err := CompleteVerLocally("the script", st, "", "")
	if !ran || err != nil || got.Data.Key != 8378705 || got.Data.Ver != ver {
		t.Fatalf("ran=%v err=%v key=%d ver=%q", ran, err, got.Data.Key, got.Data.Ver)
	}

	ForgetLocalVerMemory()
	fakeAkrun(t, "AnotherVerAnotherVerAnotherVerAnotherVer1234=", 8378705, nil)
	if _, ran, err := CompleteVerLocally("the script", st, "", ""); ran || err == nil {
		t.Fatalf("a node run of another section0 was taken: ran=%v err=%v", ran, err)
	}
}

// TestLocalVerReportsAFailedRun rather than silently serving an incomplete delivery.
func TestLocalVerReportsAFailedRun(t *testing.T) {
	fakeAkrun(t, "", 0, errors.New("node is not on PATH"))

	if _, ran, err := CompleteVerLocally("the script", staticGot(2685257), "", ""); err == nil || ran {
		t.Errorf("ran=%v err=%v, want the node failure reported", ran, err)
	}
}
