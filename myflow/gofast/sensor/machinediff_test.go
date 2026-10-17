package sensor

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestOursVsClearedSameMachine decodes our live post and a REAL cleared post from the same Windows machine
// (scratchpad win_cleared_*), and lists every top-level grid field whose value differs. Fields that describe
// the machine rather than the session must be identical; any that are not are concrete evidence.
func TestOursVsClearedSameMachine(t *testing.T) {
	const dir = "../captures/win_cleared"
	normalize := func(m map[string]string) map[string]string {
		// din's ORDER is per-delivery by design; compare its content only.
		if v, ok := m["din"]; ok {
			var objects []json.RawMessage
			if err := json.Unmarshal([]byte(v), &objects); err != nil {
				t.Fatalf("din: %v", err)
			}
			parts := make([]string, len(objects))
			for i, object := range objects {
				parts[i] = string(object)
			}
			sort.Strings(parts)
			m["din"] = "[sorted]" + strings.Join(parts, " | ")
		}
		return m
	}
	for _, pair := range [][2]string{{"1", "1"}, {"2", "2"}} {
		post, _ := strconv.Atoi(pair[0])
		_, ours := loadDebugFieldSet(t, post)
		_, real := loadFieldSetCapture(t, dir+"/win_cleared_p"+pair[1]+".txt", 5577796)
		ours, real = normalize(ours), normalize(real)
		keys := map[string]bool{}
		for k := range ours {
			keys[k] = true
		}
		for k := range real {
			keys[k] = true
		}
		var ks []string
		for k := range keys {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		t.Logf("===== ours post%s (%d fields) vs REAL cleared post%s (%d fields)", pair[0], len(ours), pair[1], len(real))
		same := 0
		for _, k := range ks {
			a, okA := ours[k]
			b, okB := real[k]
			if okA && okB && a == b {
				same++
				continue
			}
			if !okA {
				a = "<absent>"
			}
			if !okB {
				b = "<absent>"
			}
			t.Logf("  %-5s ours=%.200s", k, a)
			t.Logf("  %-5s real=%.200s", "", b)
		}
		t.Logf("  (%d fields identical)", same)
	}
}
