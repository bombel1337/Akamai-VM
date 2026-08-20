package sensor

import (
	"strings"
	"testing"
)

// ApplySignals must locate the signals field + kc(nKS) in a transposed grid, keep the key and
// number, and substitute a freshly-computed hash for the given session params.
func TestApplySignals(t *testing.T) {
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	// a transposed-grid fragment carrying a kc(nKS) field and a signals field
	plain := `{"x":1},{"kc":"1,4402,2,2201,31,142|88"},{"y":"ddkmeg7kddmediafu2ir,3,g+c+h+a+i+d+l+e+f+j+b+k+"},{"z":0}`
	out, ok := ApplySignals(plain, 12, 0, ua, 1782590310572)
	if !ok {
		t.Fatal("ApplySignals did not find the signals field")
	}
	m := signalsFieldRe.FindString(out)
	if m == "" {
		t.Fatal("no signals field after apply")
	}
	parts := strings.Split(m, ",")
	// number(3) and key preserved; hash recomputed (== SignalsHash over the in-grid nKS, do6=88)
	if parts[1] != "3" {
		t.Errorf("number not preserved: %q", parts[1])
	}
	want := SignalsHash(12, "1,4402,2,2201,31,142|88", 0, 88, ua, 1782590310572)
	if parts[0] != want {
		t.Errorf("hash got %q want %q", parts[0], want)
	}
	// the whole hash must be alphabet chars
	for _, c := range parts[0] {
		if !strings.ContainsRune(signalsAlphabet, c) {
			t.Errorf("hash has non-alphabet char %q", c)
		}
	}
}

// Live-captured tuples (ghostwire/akamai/qt_capture.py session, startTs/UA matched).
// validate_c4.py confirmed these 3/3 in Python; this locks the Go port byte-exact.
func TestSignalsHash(t *testing.T) {
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	const startTs = int64(1782590310572)
	cases := []struct {
		bnq      int64
		nKS      string
		h46, do6 int64
		want     string
	}{
		{6, "1,4382,2,2191,7,626|63510", 0, 0, "acjkdilafcaijkxirrpa"},
		{1129, "1,4466,2,2233,7,638|3746", 1, 3746, "33ghceiad33ga3yxeraq"},
		{6741, "1,4712,2,2356,4,1178|80978", 2, 80978, "dcYjdhka9cY9c9acqswx"},
	}
	for i, c := range cases {
		got := SignalsHash(c.bnq, c.nKS, c.h46, c.do6, ua, startTs)
		if got != c.want {
			t.Errorf("case %d: got %q want %q", i, got, c.want)
		}
	}
}
