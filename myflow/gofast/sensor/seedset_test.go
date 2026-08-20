package sensor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// seedset_test.go is the stage-by-stage diagnostic harness (plan Phase 1). seedset.json holds 5
// hyper-cleared login sessions; all 15 posts share ONE script delivery, so section0 and the
// transpose seed are single baked constants. Each check validates one gofast stage against the
// real hyper sensorData:
//   - TestSeedsetDecode   : cipher decode/encode round-trips the real sensor byte-exact
//   - TestSeedsetGrid     : one brute-forced transpose seed decodes every post to valid canonical JSON
//   - TestSeedsetExtract  : the Node extractors (section0 + transpose seed) reproduce the ground truth
//
// The extractor test spawns `node` against jsrun/, so it needs GOFAST_JSRUN pointing at
// myflow/gofast/jsrun (the test runs in ./sensor). It Skips if unset.

type ssPost struct {
	Abck       string `json:"abck"`
	Bmsz       string `json:"bmsz"`
	Context    string `json:"context"`
	Script     string `json:"script"`
	SensorData string `json:"sensorData"`
}

type ssSession struct {
	P1        ssPost `json:"1"`
	P2        ssPost `json:"2"`
	P3        ssPost `json:"3"`
	ScriptUrl string `json:"scriptUrl"`
	UserAgent string `json:"userAgent"`
}

func (s ssSession) posts() []ssPost { return []ssPost{s.P1, s.P2, s.P3} }

func loadSeedset(t *testing.T) []ssSession {
	b, err := os.ReadFile("seedset.json")
	if err != nil {
		t.Skipf("seedset.json: %v", err)
	}
	var s []ssSession
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("parse seedset.json: %v", err)
	}
	if len(s) == 0 {
		t.Skip("seedset.json empty")
	}
	return s
}

// TestSeedsetDecode proves the cipher + prefix parsing are a clean involution: decoding a real
// hyper sensor then re-encoding it reproduces the original bytes exactly.
func TestSeedsetDecode(t *testing.T) {
	for si, s := range loadSeedset(t) {
		for pi, p := range s.posts() {
			if p.SensorData == "" {
				continue
			}
			r := DecodeV3(p.SensorData)
			if !r.OK {
				t.Errorf("s%d p%d decode: %s", si, pi+1, r.Reason)
				continue
			}
			got := r.Prefix + encodeV3(r.Section0, r.Meta, r.Seed, r.Plain)
			if got != p.SensorData {
				t.Errorf("s%d p%d round-trip mismatch", si, pi+1)
			}
		}
	}
}

// TestSeedsetGrid brute-forces the delivery's transpose seed ONCE, then confirms that single seed
// decodes every post of every session to valid canonical JSON whose ver == section0. That is the
// passing-case invariant: one delivery => one seed => all posts inverse-transpose cleanly.
func TestSeedsetGrid(t *testing.T) {
	ss := loadSeedset(t)
	canon0, _, seed, ok := DecodeWire(ss[0].P1.SensorData)
	if !ok {
		t.Fatalf("brute transpose seed failed on session0/post1")
	}
	sec0 := DecodeV3(ss[0].P1.SensorData).Section0
	t.Logf("delivery: transposeSeed=%d section0=%s canonKeys=%d", seed, sec0, countKeys(canon0))

	for si, s := range ss {
		for pi, p := range s.posts() {
			if p.SensorData == "" {
				continue
			}
			r := DecodeV3(p.SensorData)
			if r.Section0 != sec0 {
				t.Errorf("s%d p%d: section0 %s != delivery %s", si, pi+1, r.Section0, sec0)
			}
			canon, ok := decodeWithSeed(p.SensorData, seed)
			if !ok {
				t.Errorf("s%d p%d: decodeWithSeed not ok", si, pi+1)
				continue
			}
			if !json.Valid([]byte(canon)) {
				t.Errorf("s%d p%d: canonical NOT valid JSON with delivery seed %d", si, pi+1, seed)
				continue
			}
			if !strings.HasPrefix(canon, `{"ver":"`+sec0+`"`) {
				t.Errorf("s%d p%d: canonical does not start with ver==section0", si, pi+1)
			}
		}
	}
}

// TestSeedsetExtract runs the production Node extractors against the delivery body and asserts they
// reproduce the ground-truth section0 and transpose seed (what the real hyper sensor decodes to).
// This is the decisive extractor-correctness check (plan Phase 0/2B/2C). Slow (spawns node); needs
// GOFAST_JSRUN. All posts share one body, so this runs the extractors once (cache) on session0.
func TestSeedsetExtract(t *testing.T) {
	if os.Getenv("GOFAST_JSRUN") == "" {
		t.Skip("set GOFAST_JSRUN=<abs path to myflow/gofast/jsrun> to run the node extractors")
	}
	ss := loadSeedset(t)
	s := ss[0]
	ua := s.UserAgent

	r := DecodeV3(s.P1.SensorData)
	_, _, wantSeed, ok := DecodeWire(s.P1.SensorData)
	if !ok {
		t.Fatalf("DecodeWire failed on real hyper sensor")
	}
	t.Logf("ground truth: section0=%s transposeSeed=%d cipherSeed=%d", r.Section0, wantSeed, r.Seed)

	gotSec0, err := ExtractSection0(s.P1.Script, ua)
	if err != nil {
		t.Fatalf("ExtractSection0: %v", err)
	}
	if gotSec0 != r.Section0 {
		t.Errorf("section0 MISMATCH: got %q want %q", gotSec0, r.Section0)
	} else {
		t.Logf("section0 OK: %s", gotSec0)
	}

	gotSeed, err := ExtractSeedAbck(s.P1.Script, s.P1.Bmsz, ua, s.P1.Abck)
	if err != nil {
		t.Fatalf("ExtractSeedAbck: %v", err)
	}
	if gotSeed != wantSeed {
		t.Errorf("transpose seed MISMATCH: got %d want %d", gotSeed, wantSeed)
	} else {
		t.Logf("transpose seed OK: %d", gotSeed)
	}
}

// countKeys counts top-level grid objects in the canonical JSON (rough: split on "},{" ).
func countKeys(canon string) int {
	if canon == "" {
		return 0
	}
	return strings.Count(canon, "},{") + 1
}
