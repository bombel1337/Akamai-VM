package pipeline

import (
	"os"
	"regexp"
	"testing"
)

// TestLocateAccumulatorSite finds the integrity accumulator in a raw delivery and reports the byte offset
// of the call that CONSUMES it, so a debugger breakpoint can be aimed there.
//
// Text search cannot find this site: the delivery reaches `indexOf` through the string cipher, so the raw
// script contains the literal "indexOf" exactly once (an unrelated Array polyfill). The accumulator has to
// be found by SHAPE — ExtractIntegrityOps ranks by `*=` count, since the dispatcher's state counter only
// ever adds and subtracts.
//
// The consuming site is the one where the accumulator is a CALL ARGUMENT rather than an assignment target.
// On the first delivery this was `var W73=H3(MB3,tJb)`, where MB3 turned out to be the 23 fingerprint
// fields and H3 applies the permutation — i.e. the din selection itself.
//
//	GOFAST_SCRIPT=/path/to/live.js go test ./pipeline -run LocateAccumulator -v
func TestLocateAccumulatorSite(t *testing.T) {
	path := os.Getenv("GOFAST_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("capture not present at %s", path)
	}
	src := string(raw)
	t.Logf("script: %d bytes", len(src))

	acc, ok := ExtractIntegrityOps(src)
	if !ok {
		t.Fatal("no accumulator identified — shape differs from the deliveries this was built against")
	}
	t.Logf("accumulator: %q (%d mutations)", acc.Name, len(acc.Ops))

	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc.Name) + `\b`)
	locs := word.FindAllStringIndex(src, -1)
	t.Logf("occurrences: %d", len(locs))

	// A consuming site has the accumulator as a call argument: preceded by '(' or ',' and followed by ')'
	// or ',' once whitespace is ignored. The din site is further distinguished by the call's RESULT being
	// assigned to a fresh variable that is then returned, rather than folded back into the accumulator.
	found := 0
	for _, l := range locs {
		before, after := prevMeaningfulByte(src, l[0]), nextMeaningfulByte(src, l[1])
		if (before != ',' && before != '(') || (after != ')' && after != ',') {
			continue
		}
		// Walk back to the enclosing statement start — the position a breakpoint must be aimed at.
		st := l[0]
		for st > 0 && src[st-1] != ';' && src[st-1] != '{' && src[st-1] != '}' {
			st--
		}
		stmt := src[st:min(st+90, len(src))]
		// Skip the mutation helpers: those feed the result straight back into the accumulator.
		if regexp.MustCompile(`^\s*` + regexp.QuoteMeta(acc.Name) + `\s*=`).MatchString(stmt) {
			continue
		}
		found++
		t.Logf("\n-- CANDIDATE  acc-offset=%d  stmt-offset=%d (use as gw_vm column)\n   %s", l[0], st, stmt)
		if found >= 8 {
			t.Log("(more suppressed)")
			break
		}
	}
	if found == 0 {
		t.Log("no consuming call sites found")
	}
}

func prevMeaningfulByte(s string, i int) byte {
	for i--; i >= 0; i-- {
		if c := s[i]; c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return c
		}
	}
	return 0
}

func nextMeaningfulByte(s string, i int) byte {
	for ; i < len(s); i++ {
		if c := s[i]; c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return c
		}
	}
	return 0
}
