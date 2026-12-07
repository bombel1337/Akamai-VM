package sbsd

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestSetLanguagesLocalizes proves SetLanguages rewrites navigator.language/languages to the session's
// Accept-Language (and ONLY those signals), handling the per-signal encAlphabet shift. It builds a tiny message whose
// language signals carry an en-US donor at two different shifts (the page's copy and the worker's, as real bodies do),
// then asks for a pl-PL session.
func TestSetLanguagesLocalizes(t *testing.T) {
	// plain donor values: navigator.language (singular, region form) and navigator.languages (array)
	single := "en-US"
	array := `["en-US","en"]`
	// a non-language signal that must NOT be touched, even though it contains locale-ish text
	untouched := "America/New_York"

	fp := &FirstPost{Signals: []KV{
		{Key: "da1", Raw: JSString(shiftAlpha(single, 2))},  // page copy, shift 2
		{Key: "da2", Raw: JSString(shiftAlpha(array, 2))},   // page copy, shift 2
		{Key: "da3", Raw: JSString(shiftAlpha(single, 65))}, // worker copy, shift 65
		{Key: "da4", Raw: JSString(shiftAlpha(array, 65))},  // worker copy, shift 65
		{Key: "da5", Raw: JSString(untouched)},              // must stay
	}}

	n, err := fp.SetLanguages("pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7")
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("rewrote %d signals, want 4 (two singular + two array, across two shifts)", n)
	}

	wantSingle := "pl-PL"
	wantArray := `["pl-PL","pl","en-US","en"]`
	unshift := func(raw json.RawMessage, k int) string {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return shiftAlpha(s, -k)
	}
	if got := unshift(fp.Signals[0].Raw, 2); got != wantSingle {
		t.Errorf("da1 singular shift2: got %q want %q", got, wantSingle)
	}
	if got := unshift(fp.Signals[1].Raw, 2); got != wantArray {
		t.Errorf("da2 array shift2: got %q want %q", got, wantArray)
	}
	if got := unshift(fp.Signals[2].Raw, 65); got != wantSingle {
		t.Errorf("da3 singular shift65: got %q want %q", got, wantSingle)
	}
	if got := unshift(fp.Signals[3].Raw, 65); got != wantArray {
		t.Errorf("da4 array shift65: got %q want %q", got, wantArray)
	}
	var u string
	if json.Unmarshal(fp.Signals[4].Raw, &u); u != untouched {
		t.Errorf("da5 non-language signal was changed: got %q want %q", u, untouched)
	}
}

// TestSetLanguagesEmptyIsNoop: an empty Accept-Language (every existing caller) leaves the body untouched.
func TestSetLanguagesEmptyIsNoop(t *testing.T) {
	orig := []KV{
		{Key: "da1", Raw: JSString(shiftAlpha("en-US", 2))},
		{Key: "da2", Raw: JSString(shiftAlpha(`["en-US","en"]`, 2))},
	}
	fp := &FirstPost{Signals: append([]KV(nil), orig...)}
	n, err := fp.SetLanguages("")
	if err != nil || n != 0 {
		t.Fatalf("empty header: n=%d err=%v, want 0/nil", n, err)
	}
	if !reflect.DeepEqual(fp.Signals, orig) {
		t.Errorf("empty header changed the signals")
	}
}

func TestParseAcceptLanguage(t *testing.T) {
	got := parseAcceptLanguage("pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7")
	want := []string{"pl-PL", "pl", "en-US", "en"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
	if g := parseAcceptLanguage("en-US,en-US,en"); !reflect.DeepEqual(g, []string{"en-US", "en"}) {
		t.Errorf("dedup failed: %v", g)
	}
}
