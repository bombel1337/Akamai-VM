package pipeline

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDumpCheckConditions prints the `if (…)` condition guarding each accumulator mutation.
//
// cont.109 disproved the all-PASS assumption by breakpoint: the ELSE arms of at least two nested checks
// execute, and the tail that reproduces the measured Z6d needs their else operands (*111, -982). So the
// arm taken is decided by each check's CONDITION, and Z6d cannot be computed without evaluating them.
//
// What the conditions TEST decides how much work cold start needs:
//
//   - probes of the script/delivery only  -> Z6d stays a pure function of the script
//   - probes of navigator/screen/window   -> Z6d is coupled to the browser profile we claim
//
// Reading them is cheaper and more reliable than inferring it from behaviour.
func TestDumpCheckConditions(t *testing.T) {
	// Load the script directly: this analysis needs no ground-truth pairing, so it must not be gated on
	// one matching the capture currently on disk.
	path := os.Getenv("DIN_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	src, acc := deobfuscate(t, string(raw))
	t.Logf("script %d bytes", len(raw))

	// SimplifyMembers resolves the string-cipher lookups (`qQ()[Ms(11)].apply(null,[…])`) into the actual
	// property names. Without it the conditions are unreadable and there is no way to tell WHICH browser
	// feature each check probes — which is exactly what has to be known to evaluate them offline.
	if simplified, err := SimplifyMembers(src); err == nil {
		t.Logf("simplified: %d bytes (was %d)", len(simplified), len(src))
		src = simplified
	} else {
		t.Logf("SimplifyMembers failed (%v) — conditions will stay obfuscated", err)
	}

	// Environment probes worth flagging by name.
	envRe := regexp.MustCompile(`\b(navigator|screen|window|document|location|Date|performance|WebGL|canvas|userAgent|platform|languages|plugins|hardwareConcurrency|deviceMemory|innerWidth|innerHeight)\b`)

	// Find each mutation, then walk back to the nearest enclosing `if (`.
	site := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*(=|\+=|-=|\*=|/=)`)
	locs := site.FindAllStringIndex(src, -1)
	t.Logf("accumulator %q, %d mutation sites", acc, len(locs))

	seen := map[int]bool{}
	shown := 0
	for _, l := range locs {
		// Scan backwards for the closest `if (` that is not already reported.
		start := l[0] - 4000
		if start < 0 {
			start = 0
		}
		window := src[start:l[0]]
		i := strings.LastIndex(window, "if (")
		if i < 0 {
			continue
		}
		abs := start + i
		if seen[abs] {
			continue
		}
		seen[abs] = true

		// Take the condition text up to the opening brace of the consequent.
		end := abs + 600
		if end > len(src) {
			end = len(src)
		}
		cond := src[abs:end]
		if j := strings.Index(cond, ") {"); j > 0 {
			cond = cond[:j+1]
		}
		cond = strings.Join(strings.Fields(cond), " ")
		if len(cond) > 300 {
			cond = cond[:300] + "…"
		}

		probes := envRe.FindAllString(cond, -1)
		tag := "delivery-only"
		if len(probes) > 0 {
			tag = "ENV: " + strings.Join(dedupe(probes), ",")
		}
		shown++
		t.Logf("[%2d] site=%d  %s\n     %s", shown, l[0], tag, cond)
		if shown >= 14 {
			t.Log("(more suppressed)")
			break
		}
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
