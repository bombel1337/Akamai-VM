package pipeline

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// encodeNumTokens builds a table in the SHAPE the real script ships: every digit substituted through a
// cipher alphabet, with one character reserved as the exponent/decimal marker. Plain decimal strings are
// not a valid fixture — exponentCandidates only offers characters that occur in the tokens, so a table of
// bare digits has no marker to find and never reaches the 75% decode rate.
func encodeNumTokens(values []string) []string {
	const cipher = "qwertyuiop" // digit d -> cipher[d]
	const marker = "z"
	out := make([]string, len(values))
	for i, v := range values {
		var b strings.Builder
		for j := 0; j < len(v); j++ {
			if v[j] == '.' {
				b.WriteString(marker)
				continue
			}
			b.WriteByte(cipher[v[j]-'0'])
		}
		out[i] = b.String()
	}
	return out
}

func TestNumericTableNamesKeepEqualIndicesSeparate(t *testing.T) {
	// the LCG cribs the solver anchors on, then small integers, then a fractional entry like the real
	// integrity-check operands (1.67 / 1.73) so the exponent marker is present.
	values := []string{"65793", "4282663", "8388607", "4294967295", "65535", "111",
		"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "1.67"}
	first, _ := json.Marshal(encodeNumTokens(values))
	values[5] = "2"
	second, _ := json.Marshal(encodeNumTokens(values))
	source := fmt.Sprintf("var first = decode(7, [%s, false]); second = decode(7, [%s, false]);", first, second)
	tables, _, ok := extractNamedNumberTablesFloat(source)
	if !ok {
		t.Fatal("number tables not recovered")
	}
	values5 := map[string]float64{}
	for _, table := range tables {
		values5[table.name] = table.values[5]
	}
	if len(values5) != 2 || values5["first"] != 111 || values5["second"] != 2 {
		t.Fatalf("same-index values lost their table identity: %v", values5)
	}
}
