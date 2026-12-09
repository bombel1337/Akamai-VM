package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
)

// sqrtCapture is the 2026-10-26 accounts delivery (7aTeKmpj…) solved in the wred sandbox on akm.kubap.pl: six posts
// akamai's own script built, every ajr "<floor(sqrt(delt*R))>|<R>".
const sqrtCapture = "../captures/sandbox/sandbox_7aTeKmpjm_6flVr4pQGn6vEQy60AGkMqxZ_eBdX0sX0_.json"

// TestSqrtMatchesTheBrowser: the expected values are the sandbox posts' own ajr with their own delt and R.
func TestSqrtMatchesTheBrowser(t *testing.T) {
	for _, c := range []struct {
		r, delt int
		want    string
	}{
		{105735, 26, "1658|105735"}, {91185, 3195, "17068|91185"}, {29071, 68481, "44618|29071"},
		{74910, 68726, "71751|74910"}, {39004, 78564, "55356|39004"}, {106245, 78574, "91367|106245"},
		{32782, 0, "0|32782"}, // delt 0, as akrun's first post produces it
	} {
		if got := SqrtAjr(c.r, c.delt); got != c.want {
			t.Errorf("SqrtAjr(R %d, delt %d) = %q, want %q", c.r, c.delt, got, c.want)
		}
	}
}

// TestSqrtReadOffPayloads: the payload reader names the kind from the script's own output (before this kind existed
// these samples were refused as matching no known rule, which failed every session on this delivery), refuses a
// single sample, and the encoding builds the post's ajr through RowlessAjr.
func TestSqrtReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(sqrtCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != (AjrEncoding{Kind: "sqrt"}) {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want sqrt", got, err)
	}
	if err := got.Valid(); err != nil || !got.Rowless() {
		t.Fatalf("sqrt: valid %v, rowless %v", err, got.Rowless())
	}
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0); err == nil {
		t.Error("a single sqrt sample was accepted as a rule")
	}
	v, ok := RowlessAjr(got, rand.New(rand.NewSource(1)), 26, "any UA: sqrt does not read it", 0)
	if !ok {
		t.Fatal("RowlessAjr refused sqrt")
	}
	if kind, err := twoPartKind(v, sqrtGrid(t, c)); err != nil || kind != "sqrt" {
		t.Errorf("RowlessAjr built %q, read back as %q, %v", v, kind, err)
	}
	// the charsum delivery still reads as charsum
	if raw, err := os.ReadFile(charsumCapture); err == nil {
		var d corpusCapture
		if json.Unmarshal(raw, &d) == nil {
			if got, err := AjrEncodingFromPayloads(d.Payloads, d.TransposeSeed, d.Section0); err != nil || got.Kind != "charsum" {
				t.Errorf("charsum capture now reads as %+v, %v", got, err)
			}
		}
	}
}

// sqrtGrid is the first sandbox post's grid (delt 26), to check a value built for that delt against.
func sqrtGrid(t *testing.T, c corpusCapture) string {
	d := DecodeV3(c.Payloads[0])
	if !d.OK {
		t.Fatal(d.Reason)
	}
	return InvTransposeGrid(d.Plain, c.TransposeSeed)
}

// TestSqrtLoginSensor: a login sensor built for this delivery carries an ajr that commits to its own grid's delt.
func TestSqrtLoginSensor(t *testing.T) {
	raw, err := os.ReadFile(sqrtCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	sd := ScriptData{Ver: c.Section0, Key: c.TransposeSeed, Din: c.Din, Dvc: c.Dvc, Ajr: &AjrEncoding{Kind: "sqrt"}}
	if err := sd.Valid(); err != nil {
		t.Fatalf("script data: %v", err)
	}
	const (
		ua     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
		anchor = int64(1793031762425)
	)
	activity := &LoginActivity{}
	for post := 0; post < 3; post++ {
		wire := GenerateLoginSensor(4342068, c.TransposeSeed, sd, c.Section0,
			"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/x/y", ua,
			"pl-PL,pl;q=0.9", anchor+int64(post)*4000, anchor, post, rand.New(rand.NewSource(int64(post)+5)), activity)
		r := DecodeV3(wire)
		if !r.OK {
			t.Fatalf("post %d: %s", post, r.Reason)
		}
		grid := InvTransposeGrid(r.Plain, c.TransposeSeed)
		ajr, _ := GetGridField(grid, "ajr")
		var sample string
		if err := json.Unmarshal([]byte(ajr), &sample); err != nil {
			t.Fatalf("post %d: ajr %s: %v", post, ajr, err)
		}
		if kind, err := twoPartKind(sample, grid); err != nil || kind != "sqrt" {
			t.Errorf("post %d: ajr %q read back as %q, %v", post, sample, kind, err)
		}
	}
}
