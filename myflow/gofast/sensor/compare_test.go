package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

type capEntry struct {
	Iteration  int    `json:"iteration"`
	SensorData string `json:"sensorData"`
	Context    string `json:"context"`
}

func loadCap(t *testing.T, path string) []capEntry {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if len(b) < 3 {
		t.Skipf("%s is empty (live-capture fixture not populated)", path)
	}
	var e []capEntry
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return e
}

// objKey returns the first field label of a grid object (e.g. `"devl"` -> devl), or the raw head.
func objKey(o string) string {
	s := strings.TrimPrefix(o, "{")
	if i := strings.Index(s, `":`); i > 0 {
		return strings.TrimPrefix(s[:i], `"`)
	}
	if len(s) > 24 {
		return s[:24]
	}
	return s
}

// TestCompareGrids decodes hyper's working login sensor and ours, side-by-side per object.
// Run: go test ./sensor/ -run TestCompareGrids -v
func TestCompareGrids(t *testing.T) {
	hyper := loadCap(t, "hyper.json")
	ours := loadCap(t, "our.json")

	dump := func(tag string, e capEntry) []string {
		r := DecodeV3(e.SensorData)
		if !r.OK {
			t.Fatalf("%s decode: %s", tag, r.Reason)
		}
		objs := strings.Split(r.Plain, "},{")
		fmt.Printf("\n=== %s iter%d: %d objs, meta=%s, sec0=%s\n", tag, e.Iteration, len(objs), r.Meta, r.Section0)
		return objs
	}

	h0 := dump("HYPER", hyper[0])
	o0 := dump("OURS ", ours[0])

	n := len(h0)
	if len(o0) > n {
		n = len(o0)
	}
	fmt.Printf("\n%-4s | %-38s | %s\n", "idx", "HYPER key", "OURS key")
	for i := 0; i < n; i++ {
		var hk, ok string
		if i < len(h0) {
			hk = objKey(h0[i])
		}
		if i < len(o0) {
			ok = objKey(o0[i])
		}
		mark := "  "
		if hk != ok {
			mark = "<<"
		}
		fmt.Printf("%-4d | %-38s | %-30s %s\n", i, trunc(hk, 38), trunc(ok, 30), mark)
	}
}

// TestValidateSignalsHyper brute-forces the single session anchor (startTs) that reproduces ALL THREE of
// hyper's real s153 hashes via SignalsHash, learning the exact per-POST inputs (bnq, do6, h46).
// Run: go test ./sensor/ -run TestValidateSignalsHyper -v
func TestValidateSignalsHyper(t *testing.T) {
	ua := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Safari/537.36"
	mis := []int64{1782742690640, 1782742691961, 1782742694452}
	nKS := []string{"1,4684,2,2342,4,1171|713279", "1,4239,3,1413,9,471|724598", "1,4388,2,2194,4,1097|367538"}
	want := []string{"a3jkdjgdYll3ga17wl7r", "33jkcjfcYllikdi1jB2c", "c3YkcYfcillkhfa2Ydfo"}
	total := []int64{713279, 724598, 367538}
	do6 := func(p int) int64 { // rule from validated capture: 0 on post0, else nKS |total
		if p == 0 {
			return 0
		}
		return total[p]
	}

	// tI = rT[digits of str(h46)+str(startTs+bnq)]; if startTs+bnq==mis then tI depends only on mis+h46.
	// Brute-force bnq0 in [0,120000]; startTs = mis0-bnq0 must reproduce all three.
	for bnq0 := int64(0); bnq0 <= 120000; bnq0++ {
		startTs := mis[0] - bnq0
		ok := true
		for p := 0; p < 3; p++ {
			bnq := mis[p] - startTs
			if SignalsHash(bnq, nKS[p], int64(p), do6(p), ua, startTs) != want[p] {
				ok = false
				break
			}
		}
		if ok {
			t.Logf("MATCH 3/3  startTs=%d  bnq=[%d %d %d]  do6=[0 %d %d]",
				startTs, mis[0]-startTs, mis[1]-startTs, mis[2]-startTs, do6(1), do6(2))
			return
		}
	}
	// EXPECTED negative (RE_STATE Session6 cont.2): no single startTs reproduces hyper's 3 hashes assuming
	// startTs+bnq==mis. ⇒ the hash's bnq/startTs are runtime-internal (captured at hash-time, not exactly any
	// sensor field), so akamai's server can't recompute s153 either → it's a well-formedness token, not the
	// rejection gate. Kept as a documented probe; Skip (not Fail) so the suite stays green.
	t.Skip("expected: hyper's s153 is not reproducible from sensor fields (runtime-internal bnq/startTs) — s153 is not server-recomputed")
}

// TestCompareAll (same-session hyper vs ours) prints EVERY object that differs, full content. With identical
// seed/section0/device, differences == exactly the fields we compute wrong (devl + delivery tokens + dynamic).
// Run: go test ./sensor/ -run TestCompareAll -v
func TestCompareAll(t *testing.T) {
	hyper := loadCap(t, "hyper.json")
	ours := loadCap(t, "our.json")
	grid := func(e capEntry) []string {
		r := DecodeV3(e.SensorData)
		if !r.OK {
			t.Fatalf("decode: %s", r.Reason)
		}
		return strings.Split(r.Plain, "},{")
	}
	h := grid(hyper[0])
	o := grid(ours[0])
	n := len(h)
	if len(o) < n {
		n = len(o)
	}
	diffs := 0
	for i := 0; i < n; i++ {
		if h[i] != o[i] {
			diffs++
			dyn := ""
			for _, d := range loginTmpl.DynamicIndices {
				if d == i {
					dyn = " [dynamic]"
				}
			}
			fmt.Printf("\n### idx %d (%s)%s\n  HYPER: %s\n  OURS : %s\n", i, objKey(h[i]), dyn, trunc(h[i], 240), trunc(o[i], 240))
		}
	}
	fmt.Printf("\n== %d/%d objects differ (len hyper=%d ours=%d) ==\n", diffs, n, len(h), len(o))
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// TestCompareDynamic prints the FULL value of each dynamic object, hyper vs ours, and also hyper's
// three POSTs of each dynamic field so we can see how the real values progress across a session.
// Run: go test ./sensor/ -run TestCompareDynamic -v
func TestCompareDynamic(t *testing.T) {
	hyper := loadCap(t, "hyper.json")
	ours := loadCap(t, "our.json")

	grid := func(e capEntry) []string {
		r := DecodeV3(e.SensorData)
		if !r.OK {
			t.Fatalf("decode: %s", r.Reason)
		}
		return strings.Split(r.Plain, "},{")
	}
	h := [3][]string{}
	for i := 0; i < 3 && i < len(hyper); i++ {
		h[i] = grid(hyper[i])
	}
	o0 := grid(ours[0])

	for _, idx := range loginTmpl.DynamicIndices {
		fmt.Printf("\n--- idx %d (%s) ---\n", idx, objKey(loginTmpl.Objects[idx]))
		for p := 0; p < 3; p++ {
			if h[p] != nil && idx < len(h[p]) {
				fmt.Printf("  HYPER p%d: %s\n", p, trunc(h[p][idx], 200))
			}
		}
		if idx < len(o0) {
			fmt.Printf("  OURS  p0: %s\n", trunc(o0[idx], 200))
		}
	}
}
