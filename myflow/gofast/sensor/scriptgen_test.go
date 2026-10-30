package sensor

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// vendorSwwOrder is the sww key order read off a live vendor payload on 2026-09-10: s024, the two rt
// fields, then every ODD key s025..s073. No even key, no `ext`.
var vendorSwwOrder = []string{
	"s024", "swrt", "wrt", "s025", "s027", "s029", "s031", "s033", "s035", "s037", "s039", "s041",
	"s043", "s045", "s047", "s049", "s051", "s053", "s055", "s057", "s059", "s061", "s063", "s065",
	"s067", "s069", "s071", "s073",
}

// vendorTopTail is the vendor's trailing key run, where the nine new fields live.
var vendorTopTail = []string{
	"s127", "s162", "s163", "s166", "s170", "s171", "s172", "s173", "s177", "s180", "s181", "s183",
	"s184", "fwd",
}

func generateFullPost(t *testing.T, post int) string {
	t.Helper()
	fx := loadFixtureForTest(t)
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const anchor = int64(1787155178871)
	rng := rand.New(rand.NewSource(anchor + int64(post)))
	wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
		"https://accounts.zalando.com/authenticate", fx.Endpoint,
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
		"pl-PL,pl;q=0.9", anchor+int64(post)*3000, anchor, post, rng)
	r := DecodeV3(wire)
	if !r.OK {
		t.Fatalf("post%d: DecodeV3: %s", post, r.Reason)
	}
	return InvTransposeGrid(r.Plain, sd.Key)
}

// keyOrder returns a JSON object's keys in document order, by scanning the text (encoding/json sorts and
// would destroy the very property under test).
func keyOrder(obj string) []string {
	var out []string
	depth := 0
	inStr, esc := false, false
	for i := 0; i < len(obj); i++ {
		c := obj[i]
		if esc {
			esc = false
			continue
		}
		switch {
		case inStr && c == '\\':
			esc = true
		case c == '"':
			if !inStr {
				// a key is a string at depth 1 followed by ':'
				end := scanJSONValue(obj, i)
				if depth == 1 && end > 0 && end < len(obj) && obj[end] == ':' {
					out = append(out, strings.Trim(obj[i:end], `"`))
					i = end
					continue
				}
			}
			inStr = !inStr
		case inStr:
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}
	}
	return out
}

// TestSwwMatchesCurrentScriptGen pins the trimmed sww: the even keys and `ext` are gone, every odd key
// survives, and the order is the vendor's.
func TestSwwMatchesCurrentScriptGen(t *testing.T) {
	t.Setenv("GOFAST_GEN1030", "off") // the reference predates the 2026-10-30 fields (scriptgen.go addCurrentGenFields)
	canon := generateFullPost(t, 2)
	sww, ok := GetGridField(canon, "sww")
	if !ok {
		t.Fatal("generated grid has no sww")
	}
	got := keyOrder(sww)
	if strings.Join(got, " ") != strings.Join(vendorSwwOrder, " ") {
		t.Errorf("sww key order differs from the live vendor payload\n got  %s\n want %s",
			strings.Join(got, " "), strings.Join(vendorSwwOrder, " "))
	}
	// the grid must still be valid JSON after the text surgery
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(sww), &probe); err != nil {
		t.Fatalf("sww is not valid JSON after trimming: %v", err)
	}
	if len(probe) != len(vendorSwwOrder) {
		t.Errorf("sww has %d keys, want %d", len(probe), len(vendorSwwOrder))
	}
	// the values that survived must be intact — trimming must not have eaten a neighbour
	if ua, ok := GetGridField(sww, "s041"); !ok || !strings.Contains(ua, "Chrome/151") {
		t.Errorf("s041 (userAgent) damaged by the trim: %q", ua)
	}
	if r, ok := GetGridField(sww, "s073"); !ok || !strings.Contains(r, "ANGLE") {
		t.Errorf("s073 (WebGL renderer) damaged by the trim: %q", r)
	}
}

// TestNewTopLevelFieldsArePresentInOrder pins the nine fields the current script emits and their slots.
func TestNewTopLevelFieldsArePresentInOrder(t *testing.T) {
	canon := generateFullPost(t, 2)
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canon), &top); err != nil {
		t.Fatalf("grid is not valid JSON after the field-set adaptation: %v", err)
	}
	for _, f := range currentGenFields {
		if _, ok := top[f.name]; !ok {
			t.Errorf("%s missing — the current script emits it", f.name)
		}
	}
	// Read the tail out of the DOCUMENT's own order, then compare to the vendor's. Filtering the
	// expected list by presence instead would compare it against itself and pass on any ordering.
	want := map[string]bool{}
	for _, k := range vendorTopTail {
		want[k] = true
	}
	var tail []string
	for _, k := range keyOrder(canon) {
		if want[k] {
			tail = append(tail, k)
		}
	}
	if strings.Join(tail, " ") != strings.Join(vendorTopTail, " ") {
		t.Errorf("trailing key run differs from the vendor's\n got  %s\n want %s",
			strings.Join(tail, " "), strings.Join(vendorTopTail, " "))
	}
}

// TestOpeningPostFieldSetUnchanged guards the boundary: a live dump has post0 at 93 fields on BOTH sides
// with nothing missing on either, so the reduced grid was already right and must not grow.
func TestOpeningPostFieldSetUnchanged(t *testing.T) {
	canon := generateFullPost(t, 0)
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canon), &top); err != nil {
		t.Fatalf("opening grid is not valid JSON: %v", err)
	}
	for _, f := range currentGenFields {
		if _, ok := top[f.name]; ok {
			t.Errorf("%s was added to the OPENING post; the vendor's opening post does not carry it", f.name)
		}
	}
	if sww, ok := GetGridField(canon, "sww"); !ok || sww != `{"s024":-1}` {
		t.Errorf("opening sww = %q, want the reduced {\"s024\":-1}", sww)
	}
	// the four sweeps that have not run yet on the opening post, as the vendor reports them
	for _, tc := range []struct{ field, want string }{
		{"dme", `""`}, {"doe", `""`}, {"per", `"8"`}, {"ww8", `0`},
	} {
		got, ok := GetGridField(canon, tc.field)
		if !ok {
			t.Errorf("opening post has no %s", tc.field)
			continue
		}
		if got != tc.want {
			t.Errorf("opening %s = %s, want %s (the vendor's opening value)", tc.field, got, tc.want)
		}
	}
}

// TestFullPostsKeepTheirSweeps is the other half: the reduction must apply ONLY to the opening post.
// A live dump has these fields agreeing with the vendor on the full posts, so blanking them everywhere
// would trade one mismatch for another.
func TestFullPostsKeepTheirSweeps(t *testing.T) {
	canon := generateFullPost(t, 2)
	for _, f := range []string{"dme", "doe", "per"} {
		got, ok := GetGridField(canon, f)
		if !ok || got == `""` {
			t.Errorf("full post %s = %s, want the collected value", f, got)
		}
	}
	if got, ok := GetGridField(canon, "ww8"); !ok || got == "0" {
		t.Errorf("full post ww8 = %s, want the collected value", got)
	}
}

// TestDeleteObjectKeyRefusesAmbiguity locks in the safety rule: text surgery that cannot identify a
// unique target leaves the document alone rather than guessing.
func TestDeleteObjectKeyRefusesAmbiguity(t *testing.T) {
	for _, tc := range []struct{ name, in, key, want string }{
		{"middle member", `{"a":1,"b":2,"c":3}`, "b", `{"a":1,"c":3}`},
		{"last member", `{"a":1,"b":2}`, "b", `{"a":1}`},
		{"first member", `{"a":1,"b":2}`, "a", `{"b":2}`},
		{"object value", `{"a":1,"b":{"x":[1,2]},"c":3}`, "b", `{"a":1,"c":3}`},
		{"absent", `{"a":1}`, "zz", `{"a":1}`},
		{"ambiguous", `{"a":1,"n":{"a":2}}`, "a", `{"a":1,"n":{"a":2}}`},
		{"string with a brace", `{"a":"}{","b":2}`, "b", `{"a":"}{"}`},
	} {
		if got := deleteObjectKey(tc.in, tc.key); got != tc.want {
			t.Errorf("%s: deleteObjectKey(%s, %q) = %s, want %s", tc.name, tc.in, tc.key, got, tc.want)
		}
	}
}

// TestInsertGridFieldBefore covers placement and both refusal cases.
func TestInsertGridFieldBefore(t *testing.T) {
	for _, tc := range []struct{ name, in, before, key, val, want string }{
		{"places ahead of anchor", `{"a":1,"z":2}`, "z", "m", `"v"`, `{"a":1,"m":"v","z":2}`},
		{"already present", `{"m":9,"z":2}`, "z", "m", `"v"`, `{"m":9,"z":2}`},
		{"anchor absent", `{"a":1}`, "z", "m", `"v"`, `{"a":1}`},
		{"anchor ambiguous", `{"z":1,"n":{"z":2}}`, "z", "m", `"v"`, `{"z":1,"n":{"z":2}}`},
	} {
		if got := insertGridFieldBefore(tc.in, tc.before, tc.key, tc.val); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}
