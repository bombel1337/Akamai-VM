package sensor

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// vendor_conformance_test.go scores gofast's output against a VENDOR FIXTURE — a session captured from
// Akamai's own script in the web-re-toolkit sandbox, which CLEARED (_abck ~0~).
//
// The point is to make "are the values right?" measurable BEFORE a live run, instead of posting and
// guessing from a ~-1~. Three properties are checked, in decreasing order of certainty:
//
//	1. CLASS DISCIPLINE  — fields the vendor holds constant for a whole session must be constant in ours
//	                       too. This needs no shared device and no shared delivery, so it is a hard
//	                       assertion: violating it is unambiguously a bug.
//	2. SHAPE             — the reduced first post, key counts, and the delivery bindings (din/dvc/ffl).
//	3. VALUE AGREEMENT   — reported as a SCOREBOARD, not an assertion. The fixture's device block is
//	                       whatever machine the sandbox profile describes (currently a Mac), so device
//	                       fields differ legitimately; the scoreboard tracks progress without pretending
//	                       a device mismatch is a defect.
//
// Set GOFAST_VENDOR_DIR to point at a different fixture directory.

func loadFixtureForTest(t *testing.T) *VendorFixture {
	t.Helper()
	dir := os.Getenv("GOFAST_VENDOR_DIR")
	if dir == "" {
		dir = filepath.Join("vendor")
	}
	fixtures, err := VendorFixtures(dir)
	if err != nil || len(fixtures) == 0 {
		t.Skipf("no vendor fixtures in %s (%v)", dir, err)
	}
	return fixtures[0]
}

// generateSession builds n gofast posts for the fixture's delivery and returns their flattened grids.
func generateSession(t *testing.T, fx *VendorFixture, n int) []map[string]string {
	t.Helper()
	sd, err := fx.ScriptData()
	if err != nil {
		t.Fatalf("fixture ScriptData: %v", err)
	}
	const (
		pageURL = "https://accounts.zalando.com/authenticate"
		ua      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
		anchor  = int64(1787155178871)
	)
	out := make([]map[string]string, 0, n)
	for post := 0; post < n; post++ {
		rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
		wire := GenerateLoginSensor(fx.Posts[0].CipherSeed, sd.Key, sd, fx.Section0,
			pageURL, fx.Endpoint, ua, "en-US,en;q=0.9",
			anchor+int64(post)*2000+1000, anchor, post, rng)
		r := DecodeV3(wire)
		if !r.OK {
			t.Fatalf("post %d: DecodeV3: %s", post, r.Reason)
		}
		canon := invTranspose(r.Plain, ":", sd.Key)
		flat, err := FlattenGrid(canon)
		if err != nil {
			t.Fatalf("post %d: flatten: %v", post, err)
		}
		out = append(out, flat)
	}
	return out
}

// TestVendorClassDiscipline is the hard one: every field the vendor treats as session-constant must be
// byte-identical across our own posts. Independent of device and delivery, so a failure here is a bug.
func TestVendorClassDiscipline(t *testing.T) {
	fx := loadFixtureForTest(t)
	all := generateSession(t, fx, 4)
	// Compare only the FULL posts. The class table was derived by diffing the vendor's full posts, so
	// including our reduced first post would flag fields the vendor itself changes there (dme/doe are 0
	// on its first post and constant after) as if they were violations.
	ours := all[1:]

	var offenders []string
	checked := 0
	for _, field := range fx.FieldClass.SessionConst {
		vals := make([]string, 0, len(ours))
		present := true
		for _, g := range ours {
			v, ok := g[field]
			if !ok {
				present = false
				break
			}
			vals = append(vals, v)
		}
		if !present {
			continue // field we do not emit at all; shape test covers that
		}
		checked++
		same := true
		for _, v := range vals[1:] {
			if v != vals[0] {
				same = false
				break
			}
		}
		if !same {
			offenders = append(offenders, fmt.Sprintf("%s: %s", field, strings.Join(trimAll(vals, 26), " | ")))
		}
	}
	sort.Strings(offenders)
	t.Logf("session-constant fields checked: %d, violations: %d", checked, len(offenders))
	for _, o := range offenders {
		t.Errorf("  varies across our posts but is session-constant in the vendor: %s", o)
	}
}

// TestVendorPerPostFieldsVary is the mirror: fields the vendor changes per post must not be frozen in
// ours. Catches over-correcting the bug above.
func TestVendorPerPostFieldsVary(t *testing.T) {
	fx := loadFixtureForTest(t)
	ours := generateSession(t, fx, 3)

	// Fields whose variation is driven by behaviour the vendor run had and our synthesis may not
	// (typing, clicks, form focus). Absence of variation there is not a defect worth failing on.
	behaviourDriven := map[string]bool{
		"kev": true, "if": true, "tcd": true, "te": true, "pte": true, "oev": true,
		"mst.kc": true, "mst.kevl": true, "mst.pc": true,
		// ffs is the form-field LAYOUT stream. This test used to pass for it by accident: our post 0 emitted
		// ffs="" while posts 1+ shared one canonical string, so "" vs X read as variation. Post 0 now carries
		// the stream like the vendor's does, which unmasks the fact that we have never actually varied ffs.
		// A live clearing session settles which behaviour is right: its vendor ffs was byte-identical on
		// posts 0, 1 and 2 (`vendor fielddiff --groups streams --all`), so constant is correct here and the
		// fixture's variation is layout/focus-driven, not per-post by nature.
		"ffs": true,
	}
	var frozen []string
	checked := 0
	for _, field := range fx.FieldClass.PerPost {
		if behaviourDriven[field] {
			continue
		}
		vals := make([]string, 0, len(ours))
		for _, g := range ours {
			if v, ok := g[field]; ok {
				vals = append(vals, v)
			}
		}
		if len(vals) != len(ours) {
			continue
		}
		checked++
		allSame := true
		for _, v := range vals[1:] {
			if v != vals[0] {
				allSame = false
				break
			}
		}
		if allSame {
			frozen = append(frozen, field+"="+trim(vals[0], 30))
		}
	}
	sort.Strings(frozen)
	t.Logf("per-post fields checked: %d, frozen: %d", checked, len(frozen))
	for _, f := range frozen {
		t.Errorf("  frozen across our posts but per-post in the vendor: %s", f)
	}
}

// TestVendorShape checks the structural facts: the reduced first post, full grids afterwards, and that
// our sensors bind to the delivery the same way the vendor's do.
func TestVendorShape(t *testing.T) {
	t.Setenv("GOFAST_GEN1030", "off") // the reference predates the 2026-10-30 fields (scriptgen.go addCurrentGenFields)
	fx := loadFixtureForTest(t)

	first := fx.FirstPost()
	if first == nil {
		t.Skip("fixture has no reduced first post")
	}
	var firstGrid map[string]json.RawMessage
	if err := json.Unmarshal([]byte(first.Canonical), &firstGrid); err != nil {
		t.Fatalf("fixture first post: %v", err)
	}
	full := fx.FullPosts()
	var fullGrid map[string]json.RawMessage
	if err := json.Unmarshal([]byte(full[0].Canonical), &fullGrid); err != nil {
		t.Fatalf("fixture full post: %v", err)
	}
	t.Logf("vendor shape: first post %d keys, full posts %d keys, omitted on first: %d",
		len(firstGrid), len(fullGrid), len(fx.FieldClass.OmittedOnFirstPost))

	ours := generateSession(t, fx, 3)
	oursTop := func(g map[string]string) int {
		seen := map[string]bool{}
		for k := range g {
			seen[strings.SplitN(k, ".", 2)[0]] = true
		}
		return len(seen)
	}
	if got, want := oursTop(ours[0]), len(firstGrid); got != want {
		t.Errorf("our first post has %d top-level keys, vendor's reduced first post has %d", got, want)
	}
	// The fixture is August's script generation; the one being served now emits nine more top-level
	// fields (scriptgen.go), so a full post is legitimately the fixture's count plus those. Still an
	// exact equality — any other key appearing or going missing fails.
	wantFull := len(fullGrid)
	if os.Getenv("GOFAST_S1XX") != "off" {
		wantFull += len(currentGenFields)
	}
	// GEN1205 (per-delivery, default OFF): addScriptGenV2Fields adds the s219..s240 run plus the `perf` object
	// — all new top-level keys — on full posts, but ONLY for a delivery known to be GEN1205. The current
	// (2026-12-07/08) deliveries omit them, so account for them only when the knob is explicitly on.
	if os.Getenv("GOFAST_GEN1205") == "on" {
		wantFull += len(scriptGenV2SBlock) + 1 // s2xx block + perf
	}
	for i := 1; i < len(ours); i++ {
		if got := oursTop(ours[i]); got != wantFull {
			t.Errorf("our post %d has %d top-level keys, want %d (vendor fixture %d + %d added since)",
				i, got, wantFull, len(fullGrid), wantFull-len(fullGrid))
		}
	}
}

// TestVendorValueScoreboard reports how close our values are to the vendor's, per class. It never
// fails: the fixture's device block belongs to the sandbox profile, so exact agreement is neither
// expected nor desirable on device fields. It exists so progress between runs is visible.
func TestVendorValueScoreboard(t *testing.T) {
	fx := loadFixtureForTest(t)
	ours := generateSession(t, fx, 3)
	full := fx.FullPosts()
	vendor, err := FlattenGrid(full[0].Canonical)
	if err != nil {
		t.Fatalf("flatten vendor: %v", err)
	}

	// Fields that differ BY CONSTRUCTION: the fixture was captured on the sandbox's macOS profile and in
	// a different session, so these describe a different machine and a different run. They are reported
	// in their own bucket rather than dropped, so nothing is quietly defined away.
	//
	// The named ones are device measurements that are not under a din./sww./dsi. prefix:
	// dme/doe/dmvl/devl (sensor-collection durations), dd2/ww8 (device counters — ours 19074/3179 vs the
	// Mac's 19118/3186), the s148/s150/s151/s153 perf timings, s158 (a device hash), and fwd.fmz
	// (device pixel ratio: 2 on the retina Mac, 1 on this machine).
	deviceBound := map[string]bool{
		"dme": true, "doe": true, "mst.dmvl": true, "mst.devl": true,
		"mst.dd2": true, "mst.ww8": true, "fwd.fmz": true, "s158": true,
		"s148": true, "s150": true, "s151": true, "s153": true,
	}
	deviceish := func(f string) bool {
		return strings.HasPrefix(f, "din.") || strings.HasPrefix(f, "sww") || strings.HasPrefix(f, "dsi.") ||
			f == "ver" || f == "pur" || f == "ffl" || f == "fpt" || f == "fpc" || f == "wsl" || f == "hls" ||
			f == "fwd.ssh" || f == "mst.tid" || f == "mst.sts" || f == "din.hal"
	}

	match, differ, missing, deviceDiff := 0, 0, 0, 0
	var diffs, deviceDiffs []string
	for _, field := range fx.FieldClass.SessionConst {
		if deviceish(field) {
			continue
		}
		want, ok := vendor[field]
		if !ok {
			continue
		}
		got, have := ours[1][field]
		if !have {
			missing++
			diffs = append(diffs, fmt.Sprintf("  MISSING %-14s vendor=%s", field, trim(want, 40)))
			continue
		}
		if got == want {
			match++
			continue
		}
		if deviceBound[field] {
			deviceDiff++
			deviceDiffs = append(deviceDiffs, fmt.Sprintf("  device  %-14s ours=%-24s vendor=%s", field, trim(got, 24), trim(want, 30)))
			continue
		}
		differ++
		diffs = append(diffs, fmt.Sprintf("  DIFF    %-14s ours=%-30s vendor=%s", field, trim(got, 30), trim(want, 40)))
	}
	sort.Strings(diffs)
	sort.Strings(deviceDiffs)
	total := match + differ + missing
	pct := 0.0
	if total > 0 {
		pct = 100 * float64(match) / float64(total)
	}
	t.Logf("SCOREBOARD (comparable session-constant): %d/%d match (%.0f%%), %d differ, %d missing",
		match, total, pct, differ, missing)
	for _, d := range diffs {
		t.Log(d)
	}
	t.Logf("device-bound, expected to differ (fixture is the sandbox's macOS profile): %d", deviceDiff)
	for _, d := range deviceDiffs {
		t.Log(d)
	}
}

func trim(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func trimAll(ss []string, n int) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = trim(s, n)
	}
	return out
}
