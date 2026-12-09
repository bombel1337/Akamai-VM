package sensor

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// These files contain raw wire strings, not JSON-quoted strings. A trailing
// quote belongs to the ciphertext: trimming it corrupts a token that transpose
// can move into the middle of the grid. Require strict JSON before counting.
func loadFieldSetCapture(t *testing.T, path string, seed int) (string, map[string]string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Debug dumps may have one text-file line ending. Space is a ciphertext
	// character, so TrimSpace would corrupt valid payloads too.
	wire := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	return wire, fieldSetFromWire(t, wire, seed)
}

// Debug files change with each run. Bind each payload to its own recorded
// context instead of applying one historical delivery's seed to every file.
func loadDebugFieldSet(t *testing.T, post int) (int, map[string]string) {
	t.Helper()
	path := fmt.Sprintf("../jsrun/debug/post%d", post)
	raw, err := os.ReadFile(path + "_context.txt")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := decodeContext(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	seed := ctx.TSeed
	if seed == 0 && ctx.SD != nil {
		seed = ctx.SD.Key
	}
	if seed <= 0 {
		t.Fatal("debug context has no verified transpose seed")
	}
	wire, fields := loadFieldSetCapture(t, path+"_sensor.txt", seed)
	d := DecodeV3(wire)
	if d.Section0 != ctx.Section0 || d.Seed != ctx.Seed || ctx.Seq != post {
		t.Fatal("debug payload does not match its recorded context")
	}
	return seed, fields
}

func fieldSetFromWire(t *testing.T, wire string, seed int) map[string]string {
	t.Helper()
	d := DecodeV3(wire)
	if !d.OK {
		t.Fatalf("decode: %s", d.Reason)
	}
	grid := InvTransposeGrid(d.Plain, seed)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(grid), &fields); err != nil {
		t.Fatalf("invalid decoded grid (transpose seed %d): %v", seed, err)
	}
	if len(fields) == 0 || string(fields["ver"]) != fmt.Sprintf("%q", d.Section0) {
		t.Fatal("decoded grid has no fields or does not match wire section0")
	}
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		out[k] = string(v)
	}
	return out
}

func TestFieldSetCapturePreservesCiphertextQuote(t *testing.T) {
	for post := 0; post < 4; post++ {
		t.Run(fmt.Sprintf("p%d", post), func(t *testing.T) {
			wire, _ := loadFieldSetCapture(t, fmt.Sprintf("../captures/win_cleared/win_cleared_p%d.txt", post), 5577796)
			if !strings.HasSuffix(wire, `"`) {
				t.Fatal("fixture no longer exercises a trailing ciphertext quote")
			}
			d := DecodeV3(wire)
			grid := InvTransposeGrid(d.Plain, 5577796)
			if got := ReEncode(wire, grid, 5577796); got != wire {
				t.Fatal("capture did not round-trip byte for byte")
			}
			// The former diagnostic removed this byte and silently counted the
			// malformed result as a smaller field set.
			broken := DecodeV3(strings.Trim(wire, `"`))
			if json.Valid([]byte(InvTransposeGrid(broken.Plain, 5577796))) {
				t.Fatal("fixture no longer exposes the quote-trimming corruption")
			}
		})
	}
}

// Generate with the reference's Windows Chrome identity, exact page URL and
// delivery constants. Expected keys come from the raw capture, never a copied
// allowlist or the generator's canonical.
func generateFieldSetCapture(t *testing.T, post int) (map[string]string, map[string]string) {
	t.Helper()
	const seed = 5577796 // captures/win_cleared/README.txt
	wire, want := loadFieldSetCapture(t, fmt.Sprintf("../captures/win_cleared/win_cleared_p%d.txt", post), seed)
	d := DecodeV3(wire)
	grid := InvTransposeGrid(d.Plain, seed)
	sd, _, err := deliveryFromCanonical(ScriptData{Key: seed, Ver: d.Section0}, grid)
	if err != nil {
		t.Fatal(err)
	}
	getString := func(key string) string {
		t.Helper()
		v, ok := GetGridField(grid, key)
		var value string
		if !ok || json.Unmarshal([]byte(v), &value) != nil {
			t.Fatalf("reference has no string %q", key)
		}
		return value
	}
	getInt := func(key string) int64 {
		t.Helper()
		v, ok := GetGridField(grid, key)
		value, err := strconv.ParseInt(v, 10, 64)
		if !ok || err != nil {
			t.Fatalf("reference has no integer %q", key)
		}
		return value
	}
	anchor := getInt("sts")
	generated := GenerateLoginSensor(d.Seed, seed, sd, d.Section0,
		getString("pur"), "", getString("ua"), getString("nal"),
		anchor+getInt("delt"), anchor, post, rand.New(rand.NewSource(anchor+int64(post))))
	return fieldSetFromWire(t, generated, seed), want
}

func TestLoginFieldSetMatchesWindowsCleared(t *testing.T) {
	t.Setenv("GOFAST_GEN1030", "off") // the reference predates the 2026-10-30 fields (scriptgen.go addCurrentGenFields)
	t.Setenv("GOFAST_GEN1205", "off") // and the 2026-12-05 s219..s240 + perf block (scriptgen.go addScriptGenV2Fields)
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_S1XX", "")
	t.Setenv("GOFAST_SWW", "")
	for post := 0; post < 4; post++ {
		t.Run(fmt.Sprintf("p%d", post), func(t *testing.T) {
			got, want := generateFieldSetCapture(t, post)
			for key := range got {
				if _, ok := want[key]; !ok {
					t.Errorf("generated field %q absent from cleared reference", key)
				}
			}
			for key := range want {
				if _, ok := got[key]; !ok {
					t.Errorf("missing cleared reference field %q", key)
				}
			}
			// The capture's opening URL has a decoded redirect_uri; its later
			// URLs retain percent escapes. Preserve both forms byte for byte.
			if got["pur"] != want["pur"] {
				t.Errorf("pur changed the supplied captured URL: got %s, want %s", got["pur"], want["pur"])
			}
			t.Logf("generated=%d, cleared=%d fields; exact keys and page URL checked", len(got), len(want))
		})
	}
}
