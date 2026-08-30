package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestFindDinFieldNames searches every cracked table at EVERY offset for the din block's field names.
//
// The per-entry offset picker chooses one alignment by readability, which is unreliable for short
// strings — so an entry can decode correctly at an offset the picker did not choose. Searching all
// offsets against a known word list is the way to tell "not in this table" from "picked wrong".
func TestFindDinFieldNames(t *testing.T) {
	want := map[string]bool{}
	for _, f := range []string{"ua", "xag", "nps", "nal", "nap", "npl", "pha", "wdr", "dau", "hz1",
		"tsd", "asw", "ash", "swi", "she", "wiw", "wih", "wow", "adp", "ucs", "ran", "hal", "ibr"} {
		want[f] = true
	}
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Skip(err)
	}
	s1, _, err := inlineOperatorsCounted(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	src, _, _, err := foldConstantsCounted(s1)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := ExtractStringTables(src)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, tab := range tables {
		hints := TableIndexHintsAliased(src, tab.Name)
		key, _, ok := CrackTable(tab.Raw, hints)
		if !ok {
			continue
		}
		for i, s := range tab.Raw {
			for f := 0; f < offsetSpan; f++ {
				d := xorStr(s, key, f, false)
				if want[d] {
					if _, seen := found[d]; !seen {
						found[d] = tab.Name
						t.Logf("  %-4s -> %s[%d] offset %d", d, tab.Name, i, f)
					}
				}
			}
		}
	}
	t.Logf("din field names located: %d / %d", len(found), len(want))
	if len(found) < 5 {
		t.Logf("most din names are NOT in the cracked tables")
	}
}
