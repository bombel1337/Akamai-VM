package sensor

import (
	"path/filepath"
	"testing"
)

// TestFingerprintFindsAPrimedDeliveryAgain is why `gofast prime` is worth running on the class of
// delivery whose section0 static extraction cannot read.
//
// akamai re-randomises a delivery's bytes per fetch, so the next session's script hashes differently and
// the script-hash key misses. The section0 index cannot help either: section0 is the value this class
// hides. What static DOES read on these scripts is din, dvc and a transpose seed, so the cache is matched
// on those three — otherwise priming a version would serve exactly one session.
func TestFingerprintFindsAPrimedDeliveryAgain(t *testing.T) {
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(t.TempDir(), "scriptdata.json"))
	ForgetScriptDataMemory()
	t.Cleanup(ForgetScriptDataMemory)

	primed := ScriptData{
		Din: []int{12, 4, 9, 20, 18, 3, 5, 11, 14, 2, 7, 19, 10, 0, 1, 15, 8, 21, 6, 13, 16, 17, 22},
		Dvc: "g+c+d+h+a+e+f+l+j+i+b+",
		Key: 9180579,
		Ver: "78ShPnH3ddFSfHuQ4ixEVGH35SiCpmro6pl5prAkQsA=",
		Ajr: &AjrEncoding{Kind: "rotate-tail", Rotate: 2},
	}
	if err := ImportScriptData("the bytes this session happened to be served", primed); err != nil {
		t.Fatal(err)
	}

	got, ok := ScriptDataForFingerprint(primed.Din, primed.Dvc, primed.Key)
	if !ok {
		t.Fatal("a re-randomised fetch of a primed delivery was not recognised")
	}
	if got.Ver != primed.Ver || got.Ajr == nil || *got.Ajr != *primed.Ajr {
		t.Errorf("recognised the delivery but recovered ver %q ajr %v, want %q and %v",
			got.Ver, got.Ajr, primed.Ver, primed.Ajr)
	}

	// Strict: every constant must match, and a caller missing one of them gets nothing rather than a guess.
	otherDin := append([]int(nil), primed.Din...)
	otherDin[0], otherDin[1] = otherDin[1], otherDin[0]
	for _, c := range []struct {
		name string
		din  []int
		dvc  string
		key  int
	}{
		{"a different din", otherDin, primed.Dvc, primed.Key},
		{"a different dvc", primed.Din, "a+b+c+", primed.Key},
		{"a different seed", primed.Din, primed.Dvc, primed.Key + 1},
		{"no din at all", nil, primed.Dvc, primed.Key},
		{"no seed at all", primed.Din, primed.Dvc, 0},
	} {
		if _, ok := ScriptDataForFingerprint(c.din, c.dvc, c.key); ok {
			t.Errorf("%s still matched the primed delivery", c.name)
		}
	}
}
