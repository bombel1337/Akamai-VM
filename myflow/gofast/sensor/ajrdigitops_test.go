package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// digitopsCapture is the 2026-10-13 accounts delivery LvaRmD7U run under akrun: three posts akamai's own code
// built, whose one-number ajr the digit-ops rule must reproduce from each post's own delt.
const digitopsCapture = "../captures/akrun_LvaRmD7U_digitops.json"

var lvaDigitOps = AjrEncoding{Kind: "digitops", Mod: 1000, Offset: 3}

// TestDigitOpsAjr pins the rule to values read inside the script (akrun taps, PLAN.md 10-13): c -> ajr.
func TestDigitOpsAjr(t *testing.T) {
	for _, c := range []struct {
		delt int
		want string
	}{
		{42, "192"}, {34, "163"}, {4, "17"}, // node's posts
		{6, "-4"}, {59, "72"}, {77, "58"}, {120, "116"}, // c read off parseInt inside the builder
		{1120, "116"}, // the modulus: c = delt % 1000
	} {
		if got := DigitOpsAjr(lvaDigitOps, c.delt); got != c.want {
			t.Errorf("delt %d: ajr %s, want %s", c.delt, got, c.want)
		}
	}
	if err := (AjrEncoding{Kind: "digitops"}).Valid(); err == nil {
		t.Error("digitops without a modulus was accepted")
	}
}

func TestDigitOpsFromScriptPosts(t *testing.T) {
	raw, err := os.ReadFile(digitopsCapture)
	if err != nil {
		t.Skip(err)
	}
	var c struct {
		Section0      string   `json:"section0"`
		TransposeSeed int      `json:"transposeSeed"`
		Payloads      []string `json:"payloads"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	got, err := AjrEncodingFromPayloads(c.Payloads, c.TransposeSeed, c.Section0)
	if err != nil || *got != lvaDigitOps {
		t.Fatalf("AjrEncodingFromPayloads = %+v, %v; want %+v", got, err, lvaDigitOps)
	}
	if _, err := AjrEncodingFromPayloads(c.Payloads[:1], c.TransposeSeed, c.Section0); err == nil {
		t.Error("a single one-number sample was accepted as a rule")
	}

	// A login session on this delivery — the default (grid_clone) arm and the generator — posts the rule's
	// value for each post's own delt, and reads back as the same encoding.
	sd := ScriptData{Ver: c.Section0, Key: c.TransposeSeed, Din: []int{11, 1, 17, 10, 2, 9, 21, 15, 12, 13, 22, 0, 14, 4, 20, 6, 7, 19, 16, 3, 18, 5, 8},
		Dvc: "c+h+f+e+a+g+i+l+b+d+j+k+", Ajr: &lvaDigitOps}
	ua := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"
	for _, exp := range []string{"clone_mouse_shift,grid_clone", ""} {
		act := &LoginActivity{Exp: exp}
		anchor := int64(1791902739924)
		var wires []string
		for post := 0; post < 3; post++ {
			w := GenerateLoginSensor(4342068, c.TransposeSeed, sd, c.Section0, "https://accounts.zalando.com/authenticate",
				"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor+int64(post)*1300, anchor, post,
				rand.New(rand.NewSource(int64(post))), act)
			wires = append(wires, w)
			f, err := FlattenGrid(InvTransposeGrid(DecodeV3(w).Plain, c.TransposeSeed))
			if err != nil {
				t.Fatalf("%q post %d: %v", exp, post, err)
			}
			delt, _ := strconv.Atoi(strings.Trim(f["mst.delt"], `"`))
			if got, want := strings.Trim(f["ajr"], `"`), DigitOpsAjr(lvaDigitOps, delt); got != want {
				t.Errorf("%q post %d: ajr %s, rule gives %s for delt %d", exp, post, got, want, delt)
			}
		}
		if exp != "" && act.Fallback != 0 {
			t.Errorf("%q: %d posts fell back to the generator on a digitops delivery", exp, act.Fallback)
		}
		if got, err := AjrEncodingFromPayloads(wires, c.TransposeSeed, c.Section0); err != nil || *got != lvaDigitOps {
			t.Errorf("%q: our posts read back as %+v, %v", exp, got, err)
		}
	}
}
