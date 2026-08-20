package sensor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// debugCapture mirrors sensor/debug.json — a RooLink-generated login session that CLEARED
// (_abck ~-1~ -> ~0~ on the third POST). It is the ground truth for the per-delivery ScriptData.
type debugCapture struct {
	ScriptData ScriptData `json:"scriptData"`
	P1         debugPost  `json:"1"`
	P2         debugPost  `json:"2"`
	P3         debugPost  `json:"3"`
}

type debugPost struct {
	Sensor    string `json:"sensor"`
	Index     int    `json:"index"`
	AbckAfter string `json:"abckAfter"`
	Bmsz      string `json:"bmsz"`
	Stepper   bool   `json:"stepper"`
}

func (d debugCapture) posts() []debugPost { return []debugPost{d.P1, d.P2, d.P3} }

func loadDebugCapture(t *testing.T) debugCapture {
	t.Helper()
	raw, err := os.ReadFile("debug.json")
	if err != nil {
		t.Skipf("debug.json not present: %v", err)
	}
	var d debugCapture
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("parse debug.json: %v", err)
	}
	if err := d.ScriptData.Valid(); err != nil {
		t.Fatalf("debug.json scriptData invalid: %v", err)
	}
	return d
}

// decodeToCanonical reverses a wire sensor back to its pre-transpose canonical grid.
func decodeToCanonical(t *testing.T, sensorData string, tseed int) string {
	t.Helper()
	r := DecodeV3(sensorData)
	if !r.OK {
		t.Fatalf("DecodeV3: %s", r.Reason)
	}
	return invTranspose(r.Plain, ":", tseed)
}

// dinNames returns the din block's field names in order.
func dinNames(t *testing.T, canon string) []string {
	t.Helper()
	open, closing, ok := findJSONArray(canon, "din")
	if !ok {
		t.Fatal("no din array")
	}
	elems := splitJSONObjects(canon[open+1 : closing])
	out := make([]string, len(elems))
	for i, e := range elems {
		out[i] = FieldKey(strings.TrimPrefix(e, "{"))
	}
	return out
}

// TestClearedCaptureDecodes is the anchor: RooLink's scriptData.key really is the transpose seed and
// scriptData.ver really is section0, on all three posts of a session that cleared.
func TestClearedCaptureDecodes(t *testing.T) {
	d := loadDebugCapture(t)
	for i, p := range d.posts() {
		r := DecodeV3(p.Sensor)
		if !r.OK {
			t.Fatalf("post %d: DecodeV3: %s", i+1, r.Reason)
		}
		if r.Section0 != d.ScriptData.Ver {
			t.Errorf("post %d: section0 %q != scriptData.ver %q", i+1, r.Section0, d.ScriptData.Ver)
		}
		canon := invTranspose(r.Plain, ":", d.ScriptData.Key)
		if !json.Valid([]byte(canon)) {
			t.Errorf("post %d: invTranspose with key %d did not yield valid JSON", i+1, d.ScriptData.Key)
		}
	}
	if got := d.P3.AbckAfter; !strings.Contains(got, "~0~") {
		t.Errorf("expected the third post to have cleared (~0~), got %.40s", got)
	}
}

// TestDinBaseOrder checks the base ordering reproduces the cleared delivery's din exactly, and that
// gofast's own canonical (a DIFFERENT delivery) resolves against the same base to a permutation.
func TestDinBaseOrder(t *testing.T) {
	d := loadDebugCapture(t)
	canon := decodeToCanonical(t, d.P3.Sensor, d.ScriptData.Key)

	want := dinNames(t, canon)
	if len(want) != dinFieldCount {
		t.Fatalf("cleared din has %d fields, want %d", len(want), dinFieldCount)
	}
	for i, p := range d.ScriptData.Din {
		if dinBaseOrder[p] != want[i] {
			t.Errorf("din[%d]: base[%d]=%q, cleared grid has %q", i, p, dinBaseOrder[p], want[i])
		}
	}

	// gofast's canonical must hold the same 23 fields and resolve to a valid permutation.
	got := dinNames(t, strings.TrimSpace(loginCanonRaw))
	seen := make(map[int]bool, dinFieldCount)
	for _, name := range got {
		idx := -1
		for i, b := range dinBaseOrder {
			if b == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatalf("canonical din field %q is not in dinBaseOrder", name)
		}
		if seen[idx] {
			t.Fatalf("canonical din field %q resolves to a duplicate base index", name)
		}
		seen[idx] = true
	}
	if len(seen) != dinFieldCount {
		t.Errorf("canonical din resolved %d distinct base indices, want %d", len(seen), dinFieldCount)
	}
}

// TestApplyScriptData is the point of the whole change: applying the delivery's ScriptData to
// gofast's canonical must produce the cleared delivery's din ORDER and dvc permutation.
func TestApplyScriptData(t *testing.T) {
	d := loadDebugCapture(t)
	cleared := decodeToCanonical(t, d.P3.Sensor, d.ScriptData.Key)

	out, err := ApplyScriptData(strings.TrimSpace(loginCanonRaw), d.ScriptData)
	if err != nil {
		t.Fatalf("ApplyScriptData: %v", err)
	}

	wantOrder := dinNames(t, cleared)
	gotOrder := dinNames(t, out)
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("din order mismatch:\n got %v\nwant %v", gotOrder, wantOrder)
	}

	// the applied grid must still be valid JSON and must not have lost or gained fields
	if !json.Valid([]byte(out)) {
		t.Error("ApplyScriptData produced invalid JSON")
	}
	before, after := dinNames(t, strings.TrimSpace(loginCanonRaw)), gotOrder
	if len(before) != len(after) {
		t.Errorf("din length changed: %d -> %d", len(before), len(after))
	}

	// dvc: prefix and counter preserved, permutation swapped for the delivery's
	gotDvc := dvcValue(t, out)
	parts := strings.SplitN(gotDvc, ",", 3)
	if len(parts) != 3 {
		t.Fatalf("dvc %q is not <prefix>,<n>,<perm>", gotDvc)
	}
	if parts[2] != d.ScriptData.Dvc {
		t.Errorf("dvc perm = %q, want %q", parts[2], d.ScriptData.Dvc)
	}
	origParts := strings.SplitN(dvcValue(t, strings.TrimSpace(loginCanonRaw)), ",", 3)
	if parts[0] != origParts[0] || parts[1] != origParts[1] {
		t.Errorf("dvc prefix/counter should be untouched: got %q,%q want %q,%q",
			parts[0], parts[1], origParts[0], origParts[1])
	}
}

func dvcValue(t *testing.T, canon string) string {
	t.Helper()
	const key = `"dvc":"`
	i := strings.Index(canon, key)
	if i < 0 {
		t.Fatal("no dvc field")
	}
	start := i + len(key)
	end := strings.IndexByte(canon[start:], '"')
	if end < 0 {
		t.Fatal("unterminated dvc field")
	}
	return canon[start : start+end]
}

// TestApplyDinIsOrderIndependent: reordering is driven by field NAME, so applying a permutation to
// an already-permuted grid gives the same result as applying it to the original.
func TestApplyDinIsOrderIndependent(t *testing.T) {
	d := loadDebugCapture(t)
	base := strings.TrimSpace(loginCanonRaw)

	once, err := applyDin(base, d.ScriptData.Din)
	if err != nil {
		t.Fatalf("applyDin: %v", err)
	}
	twice, err := applyDin(once, d.ScriptData.Din)
	if err != nil {
		t.Fatalf("applyDin (second): %v", err)
	}
	if once != twice {
		t.Error("applyDin is not idempotent — the reorder depends on input order")
	}
}

func TestScriptDataValid(t *testing.T) {
	good := ScriptData{
		Din: []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8},
		Dvc: "d+j+g+i+b+k+e+l+f+h+c+a+",
		Key: 4807943,
		Ver: "De1NvM9irTknoEji0PiR8q7lR71XF5xPcRX7QpPCCOA=",
	}
	if err := good.Valid(); err != nil {
		t.Fatalf("good ScriptData rejected: %v", err)
	}

	bad := []struct {
		name string
		mut  func(*ScriptData)
	}{
		{"short din", func(s *ScriptData) { s.Din = s.Din[:5] }},
		{"repeated din index", func(s *ScriptData) { s.Din[0] = s.Din[1] }},
		{"din out of range", func(s *ScriptData) { s.Din[0] = 99 }},
		{"empty dvc", func(s *ScriptData) { s.Dvc = "" }},
		{"key non-positive", func(s *ScriptData) { s.Key = 0 }},
		{"short ver", func(s *ScriptData) { s.Ver = "nope" }},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			s := good
			s.Din = append([]int(nil), good.Din...)
			tc.mut(&s)
			if err := s.Valid(); err == nil {
				t.Errorf("%s should have been rejected", tc.name)
			}
		})
	}
}

// TestDinBaseOrderSecondDelivery is the independent confirmation of dinBaseOrder: a delivery with no
// relation to the one the base was derived from. script/sensor_data.json is a product-page capture
// (ver tgjYz+3W…) whose ScriptData came from RooLink /parse — key 6094933, a different permutation,
// and a 10-token dvc. base[perm[i]] must predict its decoded din order exactly.
func TestDinBaseOrderSecondDelivery(t *testing.T) {
	const (
		key  = 6094933
		ver  = "tgjYz+3WUrZ0z3B4YHmx8XHAYNYUVsGHIV1XBnLpcz0="
		dvcP = "b+k+j+f+g+h+a+c+l+e+"
	)
	perm := []int{13, 9, 10, 19, 12, 3, 18, 11, 7, 22, 14, 4, 15, 17, 20, 16, 21, 8, 2, 1, 6, 0, 5}

	raw, err := os.ReadFile("../script/sensor_data.json")
	if err != nil {
		t.Skipf("second-delivery capture not present: %v", err)
	}
	r := DecodeV3(ExtractSensorData(string(raw)))
	if !r.OK {
		t.Fatalf("DecodeV3: %s", r.Reason)
	}
	if r.Section0 != ver {
		t.Skipf("capture is delivery %q, not the expected %q", r.Section0, ver)
	}

	canon := invTranspose(r.Plain, ":", key)
	if !json.Valid([]byte(canon)) {
		t.Fatalf("invTranspose with key %d did not yield valid JSON", key)
	}
	got := dinNames(t, canon)
	if len(got) != dinFieldCount {
		t.Fatalf("din has %d fields, want %d", len(got), dinFieldCount)
	}
	for i, p := range perm {
		if dinBaseOrder[p] != got[i] {
			t.Errorf("din[%d]: base[%d]=%q, capture has %q", i, p, dinBaseOrder[p], got[i])
		}
	}
	if v := dvcValue(t, canon); !strings.HasSuffix(v, dvcP) {
		t.Errorf("dvc %q does not carry the delivery permutation %q", v, dvcP)
	}
}

// TestKeyAbove2Pow23Accepted: transpose seeds are not confined to the LCG's 23-bit mask — transpose()
// uses the raw seed for its first extraction. Delivery MMBvFM3m… really has key=8771719 (> 2^23), and
// an earlier range check wrongly rejected it. Also pins that such a seed is NOT equivalent to its
// masked value, which is why bruteTransposeSeed's [0,2^23) search cannot find it.
func TestKeyAbove2Pow23Accepted(t *testing.T) {
	sd := ScriptData{
		Din: []int{3, 16, 18, 4, 5, 6, 17, 20, 21, 0, 1, 2, 22, 11, 19, 8, 13, 9, 14, 12, 10, 15, 7},
		Dvc: "e+a+b+g+d+l+i+c+k+f+h+j+",
		Key: 8771719,
		Ver: "MMBvFM3mEnhnFTFdhBz7jxf40TmSE3eXRpXOrZCdPJY=",
	}
	if err := sd.Valid(); err != nil {
		t.Fatalf("key above 2^23 must be accepted: %v", err)
	}

	const grid = `{"a":1}:{"b":2}:{"c":3}:{"d":4}:{"e":5}`
	if raw, masked := transpose(grid, ":", sd.Key), transpose(grid, ":", sd.Key&0x7FFFFF); raw == masked {
		t.Error("expected a seed above 2^23 to transpose differently from its masked value")
	}
}

// TestParseScriptDataShapes: /parse is documented as {"scriptData":{...}} but captures store it bare.
func TestParseScriptDataShapes(t *testing.T) {
	inner := `{"din":[10,14,21,5,7,11,1,17,9,3,20,13,18,12,2,22,19,6,16,4,0,15,8],` +
		`"dvc":"d+j+g+i+b+k+e+l+f+h+c+a+","key":4807943,` +
		`"ver":"De1NvM9irTknoEji0PiR8q7lR71XF5xPcRX7QpPCCOA="}`

	for _, body := range []string{inner, `{"scriptData":` + inner + `}`} {
		sd, err := ParseScriptData([]byte(body))
		if err != nil {
			t.Fatalf("ParseScriptData: %v", err)
		}
		if err := sd.Valid(); err != nil {
			t.Fatalf("parsed ScriptData invalid: %v", err)
		}
		if sd.Key != 4807943 || sd.Dvc != "d+j+g+i+b+k+e+l+f+h+c+a+" {
			t.Errorf("unexpected parse: %+v", sd)
		}
	}
}
