package sensor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// corpus_test.go is the regression gate for static extraction across every captured delivery.
//
// WHY THIS EXISTS. Akamai re-obfuscates and re-shapes deliveries continuously, and this project's history
// is a long series of extractor changes that fixed one delivery while silently breaking another — the same
// mistake was made four times in one session, each time only noticed by re-running ad-hoc greps. A single
// command that reports EVERY capture, per constant, makes that impossible to miss.
//
// THE CENTRAL DISTINCTION, and the reason this is a test rather than a report: there are two kinds of
// failure and they are not equally bad.
//
//	REFUSED  the extractor could not establish a constant and said so. SAFE. As the obfuscation changes
//	         this is the EXPECTED failure mode, and it costs a 422 and a retry. It does not fail the test.
//	WRONG    the extractor returned a value that disagrees with the delivery's real one. NEVER acceptable:
//	         akamai cannot inverse-transpose a grid built on a wrong constant, so the sensor is dead on
//	         arrival and the session, proxy and account are burned with no error raised anywhere. This
//	         FAILS the test.
//
// So the invariant this file enforces is not "extraction always works" — that will never be true for long
// against an adversary who changes the target. It is "extraction is never confidently wrong".
//
// ADDING A DELIVERY: drop a capture into the repo root or captures/ with `script` plus whichever of
// `section0`, `transposeSeed`, `din`, `dvc` are known. No code change — the corpus is discovered. Capture
// them with:
//
//	gofast vendor accept --page <url> --only vendor,gofast --constants vendor --dump mycapture.json

// corpusCapture is a delivery plus whatever ground truth was recorded with it. Every truth field is
// optional: a capture that only carries a script still exercises the "never wrong" invariant, because a
// constant with no truth to check simply is not compared.
type corpusCapture struct {
	Script        string `json:"script"`
	Section0      string `json:"section0"`
	TransposeSeed int    `json:"transposeSeed"`
	Din           []int  `json:"din"`
	Dvc           string `json:"dvc"`
	// ajr truth: stated, or read off payloads akamai's own script built (vendor / sandbox payloads).
	Ajr      *AjrEncoding `json:"ajr"`
	Vendor   []string     `json:"vendor"`
	Payloads []string     `json:"payloads"`
}

// ajrTruth is the capture's ajr format, or nil when it records none.
func (c corpusCapture) ajrTruth() *AjrEncoding {
	if c.Ajr != nil {
		return c.Ajr
	}
	for _, list := range [][]string{c.Vendor, c.Payloads} {
		if len(list) == 0 || c.TransposeSeed == 0 || c.Section0 == "" {
			continue
		}
		if enc, err := AjrEncodingFromPayloads(list, c.TransposeSeed, c.Section0); err == nil {
			return enc
		}
	}
	return nil
}

// findCorpus discovers capture files without a hardcoded list, so new deliveries are covered by dropping
// them in.
func findCorpus(t *testing.T) []string {
	t.Helper()
	var out []string
	// captures/sandbox/ is what /sensor-sandbox harvests: every solve is a static-extraction case.
	for _, pat := range []string{"../*.json", "../captures/*.json", "../captures/sandbox/*.json"} {
		hits, err := filepath.Glob(pat)
		if err != nil {
			continue
		}
		for _, p := range hits {
			// unsettled_*.json holds a delivery whose ajr format is not pinned yet (serve_sandbox.go
			// harvestUnsettled) — a half-known case kept for analysis, not a corpus truth.
			if strings.HasPrefix(filepath.Base(p), "unsettled_") {
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var c corpusCapture
			if json.Unmarshal(raw, &c) == nil && c.Script != "" {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// verdict is how one constant came out for one delivery.
type verdict int

const (
	vOK      verdict = iota // recovered and matches the recorded truth
	vRefused                // not recovered; the extractor said so — safe
	vWrong                  // recovered but disagrees with the truth — the failure that must never ship
	vUnknown                // recovered, but the capture carries no truth to compare against
)

func (v verdict) String() string {
	switch v {
	case vOK:
		return "OK"
	case vRefused:
		return "refused"
	case vWrong:
		return "WRONG"
	}
	return "no-truth"
}

// TestCorpusNeverWrong runs every captured delivery through ExtractStatic and fails only on a constant
// that is confidently wrong. Refusals are reported and tolerated.
func TestCorpusNeverWrong(t *testing.T) {
	if testing.Short() {
		t.Skip("corpus extraction is minutes of AST work")
	}
	files := findCorpus(t)
	if len(files) == 0 {
		t.Skip("no captures found")
	}

	type row struct {
		name                    string
		ver, key, din, dvc, ajr verdict
		took               time.Duration
		notes              []string
	}
	var rows []row
	wrong := 0

	for _, p := range files {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c corpusCapture
		if json.Unmarshal(raw, &c) != nil || c.Script == "" {
			continue
		}
		start := time.Now()
		got := ExtractStatic(c.Script)
		r := row{name: filepath.Base(p), took: time.Since(start), notes: got.Notes}

		judgeStr := func(conf bool, gotV, wantV string) verdict {
			switch {
			case !conf:
				return vRefused
			case wantV == "":
				return vUnknown
			case gotV == wantV:
				return vOK
			}
			return vWrong
		}
		r.ver = judgeStr(got.Confidence.Ver, got.Data.Ver, c.Section0)
		r.dvc = judgeStr(got.Confidence.Dvc, got.Data.Dvc, c.Dvc)
		switch {
		case !got.Confidence.Key:
			r.key = vRefused
		case c.TransposeSeed == 0:
			r.key = vUnknown
		case got.Data.Key == c.TransposeSeed:
			r.key = vOK
		default:
			r.key = vWrong
		}
		switch {
		case !got.Confidence.Din:
			r.din = vRefused
		case len(c.Din) == 0:
			r.din = vUnknown
		case equalIntSlice(got.Data.Din, c.Din):
			r.din = vOK
		default:
			r.din = vWrong
		}
		switch want := c.ajrTruth(); {
		case got.Data.Ajr == nil:
			r.ajr = vRefused
		case want == nil:
			r.ajr = vUnknown
		case *got.Data.Ajr == *want:
			r.ajr = vOK
		default:
			r.ajr = vWrong
		}
		for _, v := range []verdict{r.ver, r.key, r.din, r.dvc, r.ajr} {
			if v == vWrong {
				wrong++
			}
		}
		rows = append(rows, r)
	}

	t.Logf("%-26s %-9s %-9s %-9s %-9s %-9s %s", "DELIVERY", "ver", "key", "din", "dvc", "ajr", "time")
	okAll := 0
	for _, r := range rows {
		t.Logf("%-26s %-9s %-9s %-9s %-9s %-9s %v",
			r.name, r.ver, r.key, r.din, r.dvc, r.ajr, r.took.Round(time.Millisecond))
		if r.ver == vOK && r.key == vOK && r.din == vOK && r.dvc == vOK {
			okAll++
		}
	}
	t.Logf("")
	t.Logf("fully resolved: %d of %d deliveries", okAll, len(rows))

	// Detail only for the deliveries that did not fully resolve — that is where a new obfuscation shape
	// announces itself, and the note names which stage gave up.
	for _, r := range rows {
		if r.ver == vOK && r.key == vOK && r.din == vOK && r.dvc == vOK {
			continue
		}
		t.Logf("--- %s", r.name)
		for _, n := range r.notes {
			t.Logf("      %s", n)
		}
	}

	if wrong > 0 {
		t.Errorf("%d constant(s) came back WRONG rather than refused — a wrong constant produces an "+
			"unparseable grid and burns the session silently; refusing is always the correct fallback", wrong)
	}
}

func equalIntSlice(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
