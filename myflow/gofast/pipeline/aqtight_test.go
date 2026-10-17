package pipeline

import (
	"encoding/hex"
	"testing"
)

// TestAqTightReadsSmallFirstKey pins the EIuHMgXB Aq run (2026-10-04), copied from its program bytes 520-567:
// the tail of the preceding push, then five `03 <int32> [marker] 40 00` entries whose first key, 2398, is
// below aqPlausibleKey's 1e4 floor. The forward reader accepted `00 03 00 00` (196608) one byte early, taking
// the true operand's `09 5e` as filler; the tight reader must pick the zero-filler parse instead.
// The whole delivery is pinned against bypass's cleared sensor by captures/delivery_EIuHMg_smallaqkey.json.
func TestAqTightReadsSmallFirstKey(t *testing.T) {
	code, err := hex.DecodeString(
		"026d48eb00" + // end of the previous instruction
			"030000095e" + "4000" +
			"03001668a759" + "4000" +
			"0301266abc" + "4000" +
			"0300002e8c" + "4000" +
			"0300003392" + "4000" +
			"2405380002")
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{2398, 1468583, 19294908, 11916, 13202}

	if got := aqRunAt(code, 0x40, 0, len(want)); got != nil && got[0] == want[0] {
		t.Fatalf("precondition: the 1e4-floor reader now reads the small key (%v); this test no longer covers the gap", got)
	}
	got := aqTightRun(code, 0x40, 0, len(want))
	if len(got) != len(want) {
		t.Fatalf("tight run = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tight run = %v, want %v", got, want)
		}
	}
}
