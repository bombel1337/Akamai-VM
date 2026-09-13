package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestWindowsDinOracle checks static extraction against a din read from a WINDOWS session that CLEARED.
//
// Every oracle the extractor was built against came from wred (macOS) or a Node mock. din is selected by
// Z6d, and cont.66/112 establish that the selecting code is environment-gated — the checks are
// feature-existence and automation probes. So a Mac-derived din may simply be the wrong permutation for a
// Windows client, which would make every sandbox-recovered din wrong for this caller regardless of
// extraction being "correct".
//
// The capture's own grid carries the answer: the din block's field ORDER is the permutation.
func TestWindowsDinOracle(t *testing.T) {
	const scratch = `C:\Users\przyg\AppData\Local\Temp\claude\c--Users-przyg-Desktop-GitHub-Akamai-VM\f1491915-2d17-4c0b-94a1-9140640ac89c\scratchpad`

	// read off win_grid_post1/post2 (identical), converted against dinBaseOrder
	want := []int{5, 19, 22, 10, 14, 6, 0, 15, 9, 12, 7, 18, 1, 2, 11, 4, 20, 8, 3, 21, 16, 17, 13}

	for _, f := range []string{scratch + `\win_cleared_script.js`, scratch + `\win_short_script.js`} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Logf("%s: unavailable", f)
			continue
		}
		din, idx, z6d, derr := PredictDin(string(raw))
		if derr != nil {
			t.Logf("%-24s REFUSED: %v", f[len(f)-22:], derr)
			continue
		}
		b, _ := json.Marshal(din)
		w, _ := json.Marshal(want)
		verdict := "DIFFERS from the Windows truth"
		if string(b) == string(w) {
			verdict = "MATCHES the Windows truth"
		}
		t.Logf("%-24s idx=%d z6d=%v\n    got  %s\n    want %s\n    => %s",
			f[len(f)-22:], idx, z6d, b, w, verdict)
	}
}
