package pipeline

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCrackOracleTable is the ground-truth gate: the oracle script's table must decode, and entry 7 must
// come out as the delivery's known section0. That value is in sensor/debug.json as `scriptData.ver`, so
// this is a real oracle rather than eyeballing plausible-looking strings.
func TestCrackOracleTable(t *testing.T) {
	const wantVer = "De1NvM9irTknoEji0PiR8q7lR71XF5xPcRX7QpPCCOA="
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skipf("no oracle: %v", err)
	}
	// pull the script out without unmarshalling 600 KB of JSON structure
	var cap struct {
		Script string `json:"script"`
	}
	if err := jsonUnmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skipf("oracle has no script: %v", err)
	}
	// Deobfuscate first: step 03 + step 04 turn `cN[Ep]` into `cN[148]`, which is what makes the
	// bootstrap index readable instead of brute-forced.
	start := time.Now()
	s1, _, err := inlineOperatorsCounted(cap.Script)
	if err != nil {
		t.Fatalf("step03: %v", err)
	}
	deob, _, _, err := foldConstantsCounted(s1)
	if err != nil {
		t.Fatalf("step04: %v", err)
	}
	tables, err := ExtractStringTables(deob)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	t.Logf("tables found: %d (in %v)", len(tables), time.Since(start))

	found := false
	for _, tab := range tables {
		if len(tab.Raw) < 8 {
			continue
		}
		hints := TableIndexHintsAliased(deob, tab.Name)
		t.Logf("  %s: %d entries, index hints %v", tab.Name, len(tab.Raw), hints)
		key, score, ok := CrackTable(tab.Raw, hints)
		if !ok {
			t.Logf("  %s (%d entries): not cracked (best score %d)", tab.Name, len(tab.Raw), score)
			continue
		}
		dec := DecodeTable(tab.Raw, key)
		t.Logf("  %s (%d entries): CRACKED score=%d key=%q", tab.Name, len(tab.Raw), score, key)
		for i, s := range dec {
			if s == wantVer {
				t.Logf("    >>> entry %d == the delivery's section0", i)
				found = true
			}
		}
		shown := 0
		for _, s := range dec {
			if identLike(s) && shown < 8 {
				t.Logf("    sample: %s", s)
				shown++
			}
		}
	}
	if !found {
		t.Errorf("no table decoded to the known section0 %q", wantVer)
	}
	t.Logf("total %v", time.Since(start))
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

var _ = strings.Contains

// TestExtractSection0Static is the shippable gate: section0 straight from the script bytes, no Node, no
// execution, matching the delivery's known value.
func TestExtractSection0Static(t *testing.T) {
	const wantVer = "De1NvM9irTknoEji0PiR8q7lR71XF5xPcRX7QpPCCOA="
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skipf("no oracle: %v", err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skipf("oracle has no script: %v", err)
	}
	start := time.Now()
	got, ok := ExtractSection0Static(cap.Script)
	took := time.Since(start)
	if !ok {
		t.Fatalf("section0 not recovered (in %v)", took)
	}
	if got != wantVer {
		t.Fatalf("section0 = %q, want %q", got, wantVer)
	}
	t.Logf("section0 recovered statically in %v: %s", took, got)
}

// TestSection0StaticOnBothDeliveries checks the OTHER constant cont.66 claimed as statically recoverable.
//
// `key` turned out to be oracle-specific: delivery 2's numeric table decodes perfectly and its transpose
// seed is simply not in it (TestTransposeSeedIsNotAlwaysInTheTable). `ver` had never been checked against a
// second delivery at all, so this asserts it against both — against each capture's OWN recorded section0,
// not a hardcoded string.
func TestSection0StaticOnBothDeliveries(t *testing.T) {
	for _, tc := range []struct{ name, file string }{
		{"oracle", "../sensor/debug.json"},
		{"delivery2", "../cap2.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Skip(err)
			}
			var cap struct {
				Script     string `json:"script"`
				Section0   string `json:"section0"`
				ScriptData struct {
					Ver string `json:"ver"`
				} `json:"scriptData"`
			}
			if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
				t.Skip("no script")
			}
			want := cap.Section0
			if want == "" {
				want = cap.ScriptData.Ver
			}
			if want == "" {
				t.Skip("capture records no section0")
			}
			start := time.Now()
			got, ok := ExtractSection0Static(cap.Script)
			took := time.Since(start)
			if !ok {
				t.Fatalf("section0 not recovered (in %v); want %s", took, want)
			}
			if got != want {
				t.Fatalf("section0 = %q, want %q (in %v)", got, want, took)
			}
			t.Logf("section0 recovered statically in %v: %s", took, got)
		})
	}
}
