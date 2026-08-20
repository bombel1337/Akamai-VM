package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// harcompare_test.go diffs a gofast sensor vs a hyper sensor captured in the SAME session/delivery
// (same section0 + cipher seed), to localize why gofast is rejected (~-1~) while hyper clears (~0~).
// Point GOFAST_HARSENSORS at a JSON file {gofast_p1, hyper_call4, hyper_call6_accepted}. Skips if unset.

func loadHarSensors(t *testing.T) map[string]string {
	p := os.Getenv("GOFAST_HARSENSORS")
	if p == "" {
		t.Skip("set GOFAST_HARSENSORS to the extracted har sensors json")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("parse: %v", err)
	}
	return m
}

func gridObjKey(o string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(o, "{"), `"`)
	if i := strings.Index(s, `"`); i >= 0 {
		return s[:i]
	}
	return o[:min(len(o), 12)]
}

// TestDecodeRealSensor brutes+decodes a single real browser sensor (path in GOFAST_REALSENSOR, either a
// {"sensor_data":"..."} JSON or a raw string) and prints its canonical grid so we can read the device block.
func TestDecodeRealSensor(t *testing.T) {
	p := os.Getenv("GOFAST_REALSENSOR")
	if p == "" {
		t.Skip("set GOFAST_REALSENSOR to a sensor json/string file")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	sd := strings.TrimSpace(string(b))
	var wrap struct {
		SensorData string `json:"sensor_data"`
	}
	if json.Unmarshal(b, &wrap) == nil && wrap.SensorData != "" {
		sd = wrap.SensorData
	}
	r := DecodeV3(sd)
	if !r.OK {
		t.Fatalf("decode: %s", r.Reason)
	}
	t.Logf("cipherSeed=%d section0=%s meta=%s", r.Seed, r.Section0, r.Meta)
	canon, _, ts, ok := DecodeWire(sd)
	if !ok {
		t.Fatalf("DecodeWire brute failed")
	}
	t.Logf("transposeSeed=%d", ts)
	// pretty-print each grid object on its own line
	objs := strings.Split(canon, "},{")
	var out strings.Builder
	for i, o := range objs {
		out.WriteString(fmt.Sprintf("%3d %s\n", i, o))
	}
	os.WriteFile(p+".decoded.txt", []byte(out.String()), 0644)
	t.Logf("wrote %s.decoded.txt (%d objs)", p, len(objs))
}

// TestHarSeedAndGrid brutes each sensor's transpose seed and, if they match, diffs the canonical grids.
func TestHarSeedAndGrid(t *testing.T) {
	m := loadHarSensors(t)
	gofast := m["gofast_p1"]
	hyper := m["hyper_call6_accepted"]
	if hyper == "" {
		hyper = m["hyper_call4"]
	}

	gr := DecodeV3(gofast)
	hr := DecodeV3(hyper)
	t.Logf("gofast: sec0=%s cipherSeed=%d meta=%s", gr.Section0, gr.Seed, gr.Meta)
	t.Logf("hyper : sec0=%s cipherSeed=%d meta=%s", hr.Section0, hr.Seed, hr.Meta)
	if gr.Section0 != hr.Section0 {
		t.Fatalf("section0 differ (different delivery) — not a clean same-delivery pair")
	}

	gSeed, gCanon, gOK := bruteTransposeSeed(gr.Plain, gr.Section0)
	hSeed, hCanon, hOK := bruteTransposeSeed(hr.Plain, hr.Section0)
	t.Logf("gofast transposeSeed brute: seed=%d ok=%v", gSeed, gOK)
	t.Logf("hyper  transposeSeed brute: seed=%d ok=%v", hSeed, hOK)

	if !hOK {
		t.Fatalf("could not brute hyper's transpose seed (needed as ground truth)")
	}
	if !gOK {
		t.Errorf("GOFAST grid does NOT inverse-transpose to valid canonical JSON with ANY seed under the ver==section0 constraint — gofast's grid is structurally malformed (wrong transpose seed or bad grid)")
		// still try to decode gofast with hyper's seed to inspect
		if c, ok := decodeWithSeed(gofast, hSeed); ok {
			t.Logf("gofast decoded with hyper seed %d (valid=%v):\n%s", hSeed, json.Valid([]byte(c)), trunc(c, 300))
		}
		return
	}
	if gSeed != hSeed {
		// The brute returns the SMALLEST seed satisfying (ver==section0 + valid JSON); different grids can
		// collide on different small seeds. Disambiguate: the real per-delivery seed must decode BOTH grids.
		gWithH, gwhOK := decodeWithSeed(gofast, hSeed)
		hWithG, hwgOK := decodeWithSeed(hyper, gSeed)
		gwhValid := gwhOK && json.Valid([]byte(gWithH)) && strings.HasPrefix(gWithH, `{"ver":"`+gr.Section0+`"`)
		hwgValid := hwgOK && json.Valid([]byte(hWithG)) && strings.HasPrefix(hWithG, `{"ver":"`+hr.Section0+`"`)
		t.Logf("cross-check: gofast-grid with hyper-seed %d valid=%v ; hyper-grid with gofast-seed %d valid=%v", hSeed, gwhValid, gSeed, hwgValid)
		if gwhValid {
			t.Logf("=> hyper's seed ALSO decodes gofast's grid: %d was a brute collision, seeds are NOT really different", hSeed)
		} else {
			t.Errorf("TRANSPOSE SEED MISMATCH (confirmed): gofast transposed with %d, but the delivery's real seed is %d (hyper cleared with it) and does NOT invert gofast's grid => akamai rejects => ~-1~", gSeed, hSeed)
			return
		}
	}
	t.Logf("transpose seeds MATCH (%d) — divergence is in GRID CONTENT, diffing…", gSeed)

	gObjs := strings.Split(gCanon, "},{")
	hObjs := strings.Split(hCanon, "},{")
	t.Logf("gofast grid objs=%d  hyper grid objs=%d", len(gObjs), len(hObjs))

	// key-set diff
	gKeys := map[string]string{}
	hKeys := map[string]string{}
	for _, o := range gObjs {
		gKeys[gridObjKey(o)] = o
	}
	for _, o := range hObjs {
		hKeys[gridObjKey(o)] = o
	}
	var onlyH, onlyG, both []string
	for k := range hKeys {
		if _, ok := gKeys[k]; ok {
			both = append(both, k)
		} else {
			onlyH = append(onlyH, k)
		}
	}
	for k := range gKeys {
		if _, ok := hKeys[k]; !ok {
			onlyG = append(onlyG, k)
		}
	}
	sort.Strings(onlyH)
	sort.Strings(onlyG)
	sort.Strings(both)
	fmt.Printf("\nKEYS only in HYPER (%d): %v\n", len(onlyH), onlyH)
	fmt.Printf("KEYS only in GOFAST (%d): %v\n", len(onlyG), onlyG)

	// value diffs on shared keys
	sort.Strings(both)
	diffN := 0
	for _, k := range both {
		if gKeys[k] != hKeys[k] {
			diffN++
			fmt.Printf("\n### %s\n  HYPER : %s\n  GOFAST: %s\n", k, trunc(hKeys[k], 200), trunc(gKeys[k], 200))
		}
	}
	fmt.Printf("\n== %d/%d shared keys differ ==\n", diffN, len(both))
}
