package sensor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ajrRecompute applies the recovered rule to an ajr field: the head must be base64 of the hex text of
// sha256 over the DECIMAL SUM of the tail's numbers, skipping falsy columns (`if (bJD)` in the script).
// Returns the emitted digest, the recomputed one, and whether the field had the expected shape.
func ajrRecompute(ajr string) (emitted, recomputed string, ok bool) {
	parts := strings.Split(ajr, "|")
	if len(parts) < 3 {
		return "", "", false
	}
	b, err := base64.StdEncoding.DecodeString(parts[0])
	if err != nil || len(b) != 64 {
		return "", "", false
	}
	sum := 0
	for _, f := range strings.Split(parts[2], ",") {
		v, cerr := strconv.Atoi(strings.TrimSpace(f))
		if cerr != nil || v == 0 {
			continue
		}
		sum += v
	}
	h := sha256.Sum256([]byte(strconv.Itoa(sum)))
	return string(b), hex.EncodeToString(h[:]), true
}

// TestAjrDigestMatchesCapturedSessions checks the recovered rule against payloads the VENDOR produced.
//
// The rule was read out of the delivery (`KAD`/`AtD`, see ajrHead) and confirmed by tapping the script's
// own sha256, but a rule recovered from one sandbox is worth nothing until it also explains real
// browser traffic — including a session that cleared. These are the captures committed in this package.
func TestAjrDigestMatchesCapturedSessions(t *testing.T) {
	// Read the ajr fields out of the committed fixtures rather than restating them here: a literal
	// pasted into a test is a value nobody can check, and the whole point of this rule is that it is
	// derived. Both branches appear in these files — idle (N=-1, the script's synthetic row) and active
	// (N>=0, a verbatim mev row, including the 6-column click form).
	files, err := filepath.Glob("*.json")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	more, _ := filepath.Glob(filepath.Join("vendor", "*.json"))
	files = append(files, more...)

	// ajr as it appears in these files, either raw or JSON-escaped inside an embedded grid string.
	re := regexp.MustCompile(`"ajr\\*":\\*"([A-Za-z0-9+/=]{40,}\|[-0-9]+\|[-0-9,]+)`)
	seen := map[string]bool{}
	checked, bad := 0, 0
	for _, f := range files {
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			continue
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			ajr := strings.ReplaceAll(m[1], `\`, "")
			if seen[ajr] {
				continue
			}
			seen[ajr] = true
			emitted, recomputed, ok := ajrRecompute(ajr)
			if !ok {
				continue
			}
			checked++
			if emitted != recomputed {
				bad++
				t.Errorf("%s: a CAPTURED ajr head does not commit to its tail\n  emitted    %s\n  recomputed %s\n  field %s",
					filepath.Base(f), emitted, recomputed, ajr)
			}
		}
	}
	if checked == 0 {
		t.Skip("no captured ajr fields in this package's fixtures")
	}
	t.Logf("rule holds on %d of %d captured ajr fields", checked-bad, checked)
}

// TestSynthAjrCommitsToItsTail is the regression guard on the generator.
//
// gofast used to emit 32 random bytes here, which is indistinguishable from a correct digest by shape
// and always wrong by value. Every post we build must now satisfy the same rule the vendor's do, on
// both branches, over many seeds — a single mismatch means the edge can reject the payload on a check
// it can perform with nothing but the payload itself.
func TestSynthAjrCommitsToItsTail(t *testing.T) {
	idle, active := 0, 0
	for seed := 0; seed < 300; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		rows := sessionMouseRows(int64(2000 + seed*137))
		for post := 0; post < 4; post++ {
			var use []mouseRow
			if post >= 2 {
				use = rows
			}
			ajr := synthAjr(rng, post, use)
			emitted, recomputed, ok := ajrRecompute(ajr)
			if !ok {
				t.Fatalf("seed %d post %d: malformed ajr %q", seed, post, ajr)
			}
			if emitted != recomputed {
				t.Fatalf("seed %d post %d: ajr head does not commit to its tail\n  emitted    %s\n  recomputed %s\n  field %s",
					seed, post, emitted, recomputed, ajr)
			}
			parts := strings.Split(ajr, "|")
			if parts[1] == "-1" {
				idle++
				// the script's own else-branch bounds: [ZT(1,5), 1, ZT(20,70), ZT(100,300), ZT(100,300)]
				cols := strings.Split(parts[2], ",")
				if len(cols) != 5 {
					t.Fatalf("seed %d post %d: idle tail should have 5 columns: %q", seed, post, parts[2])
				}
				lo := []int{1, 1, 20, 100, 100}
				hi := []int{5, 1, 70, 300, 300}
				for i, c := range cols {
					v, _ := strconv.Atoi(c)
					if v < lo[i] || v > hi[i] {
						t.Fatalf("seed %d post %d: idle tail column %d = %d is outside the script's ZT(%d,%d)",
							seed, post, i, v, lo[i], hi[i])
					}
				}
			} else {
				active++
				// N must name the row the tail copies — true in every genuine capture.
				if !strings.HasPrefix(parts[2], parts[1]+",") {
					t.Fatalf("seed %d post %d: N=%s does not name its own tail row %q", seed, post, parts[1], parts[2])
				}
			}
		}
	}
	if idle == 0 || active == 0 {
		t.Fatalf("both branches must be exercised (idle=%d active=%d)", idle, active)
	}
	t.Logf("ajr commits to its tail on %d idle and %d active posts", idle, active)
}
