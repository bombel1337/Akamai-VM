package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDumpGetterDefinitions finds the definitions of the getter calls that appear as unresolved check
// operands, so the right inlining pass can be written rather than guessed.
//
// cont.120: the AST extractor now recovers every check, but some arms are call results — cap2's `+2222`
// arm is `call()` where the 592574 delivery had it as a plain table ref. Those calls are the last thing
// between the extractor and a complete operand set.
func TestDumpGetterDefinitions(t *testing.T) {
	raw, err := os.ReadFile("../cap2.json")
	if err != nil {
		t.Skip("cap2 absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("unusable")
	}
	src, acc := deobfuscate(t, cap.Script)
	if s, err := SimplifyMembers(src); err == nil {
		src = s
	}
	t.Logf("accumulator %q, source %d bytes", acc, len(src))

	// Print every accumulator mutation, so the call-valued arms can be read verbatim instead of guessed at.
	stmtRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*(?:[-+*/]?=)[^;]{1,220};`)
	stmts := stmtRe.FindAllString(src, -1)
	t.Logf("accumulator mutations: %d", len(stmts))
	shown := 0
	for _, s := range stmts {
		one := strings.Join(strings.Fields(s), " ")
		if !strings.Contains(one, "(") {
			continue // plain literal / table-ref arms are already resolved
		}
		shown++
		if shown > 10 {
			break
		}
		t.Logf("  %s", one)
	}

	// The getters hang off one object (cap2: `s9`). Find which, then dump how that object is built —
	// that is what an inlining pass has to understand.
	objRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*(?:[-+*/]?=)[^;]{0,220}?([A-Za-z0-9_$]{2,6})\[[^\]]{1,120}\]\s*\(\s*\)`)
	objs := map[string]int{}
	for _, m := range objRe.FindAllStringSubmatch(src, -1) {
		objs[m[1]]++
	}
	for name, n := range objs {
		t.Logf("getter object %q used %d time(s) in accumulator arms", name, n)
		for _, pat := range []string{
			`var\s+` + regexp.QuoteMeta(name) + `\s*=\s*[^;]{0,400};`,
			`\b` + regexp.QuoteMeta(name) + `\s*=\s*\{[^{}]{0,400}\}`,
			`\b` + regexp.QuoteMeta(name) + `\[[^\]]{1,80}\]\s*=\s*function[^{]{0,60}\{[^{}]{0,160}\}`,
		} {
			if m := regexp.MustCompile(pat).FindString(src); m != "" {
				t.Logf("    def: %s", strings.Join(strings.Fields(m), " ")[:min(240, len(strings.Join(strings.Fields(m), " ")))])
			}
		}
	}

	// Find calls of the shape obj["name"]() or obj.name() sitting next to the accumulator.
	callRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=[^;]{0,300}?([A-Za-z0-9_$]+)\[\s*"([^"]{2,40})"\s*\]\s*\(\s*\)`)
	seen := map[string]bool{}
	for _, m := range callRe.FindAllStringSubmatch(src, -1) {
		key := m[1] + "|" + m[2]
		if seen[key] {
			continue
		}
		seen[key] = true
		t.Logf("getter call: %s[%q]()", m[1], m[2])

		// Look for its definition: `"name": function ... { return X; }` or `name: function`.
		defRe := regexp.MustCompile(`["']?` + regexp.QuoteMeta(m[2]) + `["']?\s*:\s*function[^{]*\{([^{}]{0,200})\}`)
		if d := defRe.FindStringSubmatch(src); d != nil {
			t.Logf("    body: %s", strings.Join(strings.Fields(d[1]), " "))
		} else {
			// Or an assignment form: obj["name"] = function () { ... }
			asgRe := regexp.MustCompile(regexp.QuoteMeta(m[1]) + `\[\s*["']` + regexp.QuoteMeta(m[2]) + `["']\s*\]\s*=\s*function[^{]*\{([^{}]{0,200})\}`)
			if d := asgRe.FindStringSubmatch(src); d != nil {
				t.Logf("    body (assigned): %s", strings.Join(strings.Fields(d[1]), " "))
			} else {
				t.Logf("    definition NOT found by either pattern")
			}
		}
	}
	if len(seen) == 0 {
		t.Log("no getter calls found next to the accumulator")
	}
}
