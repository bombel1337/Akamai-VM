package sensor

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// TestFieldCountAcrossPosts prints the field SET size of each post in a session, to see whether real
// sessions send a full grid once and deltas after (our generator sends a full grid every post).
func TestFieldCountAcrossPosts(t *testing.T) {
	const dir = "../captures/win_cleared"
	report := func(label string, m map[string]string) {
		var ks []string
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		t.Logf("%-18s %2d fields: %s", label, len(ks), strings.Join(ks, " "))
	}
	dump := func(label, path string, seed int) {
		_, m := loadFieldSetCapture(t, path, seed)
		report(label, m)
	}
	for i := 0; i < 4; i++ {
		dump("REAL cleared p"+string(rune('0'+i)), dir+"/win_cleared_p"+string(rune('0'+i))+".txt", 5577796)
	}
	for i := 0; i < 3; i++ {
		seed, fields := loadDebugFieldSet(t, i)
		report(fmt.Sprintf("SAVED post%d key=%d", i, seed), fields)
	}
	for i := 0; i < 4; i++ {
		generated, _ := generateFieldSetCapture(t, i)
		report("GENERATED post"+string(rune('0'+i)), generated)
	}
}
