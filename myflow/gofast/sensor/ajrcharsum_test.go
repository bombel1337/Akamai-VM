package sensor

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"testing"
)

// charsumCapture is the 2026-10-10 accounts delivery solved in the wred sandbox: six posts akamai's own
// script built in a real browser, every ajr of the two-number form.
const charsumCapture = "../captures/sandbox/sandbox_8F4dzyG24BDj0wldMLXVHjijFPLq_OCEK_SHZXbo_.json"

// TestCharsumAjrMatchesTheBrowser: the expected values are the sandbox posts' own ajr, with their own delt
// and UA — not computed by the code under test.
func TestCharsumAjrMatchesTheBrowser(t *testing.T) {
	const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	for _, c := range []struct {
		r, delt int
		want    string
	}{
		{37193, 26, "50865|37193"},
		{11376, 3252, "25338|11376"},
		{98593, 70278, "112682|98593"},
		{70259, 70626, "84246|70259"},
		{72665, 80049, "86649|72665"},
		{20275, 80063, "34267|20275"},
	} {
		if got := CharsumAjr(c.r, c.delt, mac); got != c.want {
			t.Errorf("CharsumAjr(%d, delt %d) = %q, want %q", c.r, c.delt, got, c.want)
		}
	}
}

// TestCharsumReadOffPayloads: the payload reader names the form from the script's own output, and holds
// every sample to its own grid rather than accepting any two numbers.
func TestCharsumReadOffPayloads(t *testing.T) {
	raw, err := os.ReadFile(charsumCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != (AjrEncoding{Kind: "charsum"}) {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want charsum", got, err)
	}
	// A hint from a row-based reading does not outvote the payloads.
	if got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0, &AjrEncoding{Kind: "divisors", Limit: 6}); err != nil || got.Kind != "charsum" {
		t.Fatalf("with a divisors hint: %+v, %v; want charsum", got, err)
	}
	// One sample is not a rule.
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0); err == nil {
		t.Error("a single charsum sample was accepted as a rule")
	}

	// A two-number ajr that does not commit to its grid's delt is refused.
	d := DecodeV3(c.Payloads[0])
	grid := InvTransposeGrid(d.Plain, c.TransposeSeed)
	if err := charsumOnly("50865|37193", grid); err != nil {
		t.Fatalf("the genuine sample was refused: %v", err)
	}
	if err := charsumOnly("50866|37193", grid); err == nil {
		t.Error("an off-by-one head was accepted")
	}
}

// charsumOnly holds a two-number sample to the charsum rule specifically (twoPartKind also knows sqrt).
func charsumOnly(sample, grid string) error {
	kind, err := twoPartKind(sample, grid)
	if err == nil && kind != "charsum" {
		err = fmt.Errorf("ajr %q follows %s, not charsum", sample, kind)
	}
	return err
}

// TestCharsumLoginSensor: a login sensor built for a charsum delivery carries an ajr that commits to the
// delt and UA in the same grid — the check the payload reader applies to akamai's own posts.
func TestCharsumLoginSensor(t *testing.T) {
	raw, err := os.ReadFile(charsumCapture)
	if err != nil {
		t.Skip("capture not present")
	}
	var c corpusCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	sd := ScriptData{Ver: c.Section0, Key: c.TransposeSeed, Din: c.Din, Dvc: c.Dvc, Ajr: &AjrEncoding{Kind: "charsum"}}
	if err := sd.Valid(); err != nil {
		t.Fatalf("script data: %v", err)
	}
	const (
		ua     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		anchor = int64(1791613210725)
	)
	activity := &LoginActivity{}
	var wires []string
	for post := 0; post < 3; post++ {
		rng := rand.New(rand.NewSource(int64(post) + 5))
		wire := GenerateLoginSensor(4342068, c.TransposeSeed, sd, c.Section0,
			"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/x/y", ua,
			"pl-PL,pl;q=0.9", anchor+int64(post)*4000, anchor, post, rng, activity)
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
		if err := charsumOnly(sample, grid); err != nil {
			t.Errorf("post %d: %v", post, err)
		}
		wires = append(wires, wire)
	}
	// And the payload reader, run over our own posts, names the same form.
	if got, err := AjrEncodingFromPayloads(wires, c.TransposeSeed, c.Section0); err != nil || got.Kind != "charsum" {
		t.Errorf("our posts read back as %+v, %v; want charsum", got, err)
	}
}
