package pipeline

import (
	"os"
	"strings"
	"testing"
)

// TestFindAjrInStringTables locates the grid field names in the delivery's string tables.
//
// `ajr` appears ZERO times as a literal in the script, and the two VM programs carry only
// window/navigator/isArray-style names, so the telemetry is assembled in the OUTER JS behind
// string-table lookups (the `hQ()[Jg(N)]` pattern). Finding which table holds "ajr", and at which index,
// is what turns the obfuscated assembly into something readable.
//
//	GOFAST_SCRIPT=<script.js> go test ./pipeline -run TestFindAjrInStringTables -v -count=1 -timeout 20m
func TestFindAjrInStringTables(t *testing.T) {
	path := os.Getenv("GOFAST_SCRIPT")
	if path == "" {
		t.Skip("set GOFAST_SCRIPT to a delivery script")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%v", err)
	}
	src, _, derr := Deobfuscate(string(raw))
	if derr != nil {
		t.Fatalf("deobfuscate: %v", derr)
	}
	tables, terr := ExtractStringTables(src)
	if terr != nil {
		t.Fatalf("string tables: %v", terr)
	}
	t.Logf("found %d string table(s)", len(tables))

	// grid field names we know the sensor emits, as the search targets
	want := []string{"ajr", "ajt", "mev", "mevl", "tovl", "ssts", "delt", "jsrf1", "dvc", "sts"}
	for _, tb := range tables {
		entries := tb.Decoded
		kind := "decoded"
		if entries == nil {
			// ExtractStringTables does not decode; crack each table here, seeded by the index hints the
			// source gives for it. Without this the entries are stage-2 ciphertext and nothing matches.
			hints := TableIndexHintsAliased(src, tb.Name)
			if len(hints) == 0 {
				hints = TableIndexHints(src, tb.Name)
			}
			if key, score, ok := CrackTable(tb.Raw, hints); ok {
				entries, kind = DecodeTable(tb.Raw, key), "cracked"
				tb.Key, tb.Score = key, score
			} else {
				entries, kind = tb.Raw, "RAW (crack failed)"
			}
		}
		var hits []string
		for i, e := range entries {
			for _, w := range want {
				if e == w {
					hits = append(hits, w+"@"+itoaSmall(i))
				}
			}
		}
		t.Logf("  table %-12s entries=%-5d %s score=%d key=%q", tb.Name, len(entries), kind, tb.Score, tb.Key)
		if len(hits) > 0 {
			t.Logf("      *** CONTAINS GRID FIELD NAMES: %s", strings.Join(hits, " "))
			// Show the neighbourhood: if this really is the telemetry field-name table, the entries
			// around ajr should be other grid fields rather than unrelated identifiers.
			for i, e := range entries {
				if e == "ajr" {
					lo, hi := i-6, i+7
					if lo < 0 {
						lo = 0
					}
					if hi > len(entries) {
						hi = len(entries)
					}
					t.Logf("      neighbourhood [%d..%d]: %q", lo, hi-1, entries[lo:hi])
				}
			}
			// And where the script reads this table, so the ajr assignment can be found.
			for _, h := range TableIndexHintsAliased(src, tb.Name) {
				if h == 117 {
					t.Logf("      index 117 is referenced by an aliased accessor for %s", tb.Name)
					break
				}
			}
		}
	}
}

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}
