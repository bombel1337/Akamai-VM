package sensor

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestFailingGridVsClearedFixture diffs a sensor that did NOT clear against the vendor fixture that DID
// — akamai's own script on the same login endpoint, _abck ~0~.
//
// Constants and encoding are already exonerated for the failing session: both extractors agree on ver,
// key and dvc, the validator's arrayOrder check passes (so din is right), and every post scores 13/13 on
// internal consistency. What is left is CONTENT, and the fixture is the only ground truth for it.
//
//	FAIL_SENSOR=<path to a posted sensor> go test ./sensor -run FailingGridVsCleared -v -count=1
func TestFailingGridVsClearedFixture(t *testing.T) {
	p := os.Getenv("FAIL_SENSOR")
	if p == "" {
		t.Skip("set FAIL_SENSOR to a sensor body that did not clear")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	sd := strings.TrimSpace(string(raw))
	var wrap struct {
		SensorData string `json:"sensor_data"`
	}
	if json.Unmarshal(raw, &wrap) == nil && wrap.SensorData != "" {
		sd = wrap.SensorData
	}
	// DecodeWire brutes the transpose seed and can settle on a COLLISION — a seed that also inverts to
	// valid JSON but permutes the tokens differently, which silently moves blocks between keys and makes
	// any diff built on it fiction. Pass the delivery's real seed when it is known.
	var canon string
	if v := os.Getenv("FAIL_SEED"); v != "" {
		seed, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("FAIL_SEED: %v", err)
		}
		r := DecodeV3(sd)
		if !r.OK {
			t.Fatalf("DecodeV3: %s", r.Reason)
		}
		canon = InvTransposeGrid(r.Plain, seed)
		if !json.Valid([]byte(canon)) {
			t.Fatalf("seed %d does not invert this sensor to valid JSON", seed)
		}
		// json.Valid alone is NOT enough. A collision seed permutes the tokens differently and can still
		// yield valid JSON — with blocks silently moved between keys, which turns any diff built on it
		// into fiction. The grid's own `ver` must equal the prefix's section0; that is the same check
		// bruteTransposeSeed uses to know it found the real seed.
		var head struct {
			Ver string `json:"ver"`
		}
		if err := json.Unmarshal([]byte(canon), &head); err != nil {
			t.Fatalf("seed %d: grid does not unmarshal: %v", seed, err)
		}
		if head.Ver != r.Section0 {
			t.Fatalf("seed %d is a COLLISION, not this delivery's seed: grid ver=%q but the prefix "+
				"carries section0=%q — any diff from this decode would be fiction", seed, head.Ver, r.Section0)
		}
		t.Logf("decoded with seed %d (verified: grid ver == prefix section0)", seed)
	} else {
		var ok bool
		var ts int
		canon, _, ts, ok = DecodeWire(sd)
		if !ok {
			t.Fatalf("could not decode the failing sensor")
		}
		t.Logf("decoded with BRUTED seed %d (may be a collision — set FAIL_SEED to the real one)", ts)
	}
	ours, err := FlattenGrid(canon)
	if err != nil {
		t.Fatalf("flatten ours: %v", err)
	}
	t.Logf("failing sensor: %d bytes, %d flattened fields", len(sd), len(ours))

	fx := loadFixtureForTest(t)
	// the fixture's comparable post: the first FULL one (post 0 is the reduced opening grid)
	var theirs map[string]string
	for _, post := range fx.Posts {
		if post.Index == 1 {
			theirs, err = FlattenGrid(post.Canonical)
			if err != nil {
				t.Fatalf("flatten fixture: %v", err)
			}
		}
	}
	if theirs == nil {
		t.Skip("fixture has no post 1")
	}

	keys := map[string]bool{}
	for k := range ours {
		keys[k] = true
	}
	for k := range theirs {
		keys[k] = true
	}
	var all []string
	for k := range keys {
		all = append(all, k)
	}
	sort.Strings(all)

	// Structural differences only: present-vs-absent, and empty-vs-populated. Value differences are
	// mostly device profile and timing, which legitimately differ between two sessions on two devices.
	var onlyOurs, onlyTheirs, weEmpty, theyEmpty []string
	empty := func(s string) bool { return s == "" || s == `""` || s == "[]" || s == "{}" }
	for _, k := range all {
		o, haveO := ours[k]
		h, haveH := theirs[k]
		switch {
		case haveO && !haveH:
			onlyOurs = append(onlyOurs, k)
		case !haveO && haveH:
			onlyTheirs = append(onlyTheirs, k)
		case empty(o) && !empty(h):
			weEmpty = append(weEmpty, k)
		case !empty(o) && empty(h):
			theyEmpty = append(theyEmpty, k)
		}
	}
	t.Logf("fields only in OURS (%d): %s", len(onlyOurs), strings.Join(onlyOurs, " "))
	t.Logf("fields only in CLEARED (%d): %s", len(onlyTheirs), strings.Join(onlyTheirs, " "))
	t.Logf("empty in ours, populated in cleared (%d): %s", len(weEmpty), strings.Join(weEmpty, " "))
	t.Logf("populated in ours, empty in cleared (%d): %s", len(theyEmpty), strings.Join(theyEmpty, " "))

	for _, k := range []string{"ffl", "inf", "ffs", "kev", "vev", "pev", "mst.kc", "mst.mc", "og", "o9"} {
		t.Logf("  %-8s ours=%.60q  cleared=%.60q", k, ours[k], theirs[k])
	}

	// The UA-CH block, rendered as the Sec-CH-UA header it has to agree with. The grid and the request
	// carry the same data read from the same browser, so this is checkable against the HAR directly —
	// unlike most of the grid, where a difference from another session proves nothing.
	t.Logf("--- UA-CH (must equal the Sec-CH-UA the client sends) ---")
	t.Logf("  s047 -> %s", brandsHeader(canon, "s047"))
	t.Logf("  s061 =  %s", ours["sww.s061"])

	// The BEHAVIOURAL counters. Structure being identical says nothing about these: they are what the
	// session claims the visitor did, and a login that reports no interaction at all is a tell no field
	// layout can hide. Compared as values, ratio included, because magnitude is the whole point.
	t.Log("--- mst counters (ours vs cleared) ---")
	for _, k := range []string{
		"mst.kevl", "mst.mevl", "mst.tevl", "mst.devl", "mst.dmvl", "mst.pevl", "mst.tovl",
		"mst.kc", "mst.mc", "mst.pc", "mst.tc", "mst.ssts", "mst.delt", "mst.tst", "mst.fct",
	} {
		o := strings.Trim(ours[k], `"`)
		h := strings.Trim(theirs[k], `"`)
		mark := "  "
		if o != h {
			mark = "!="
		}
		t.Logf("  %s %-10s ours=%-14s cleared=%s", mark, strings.TrimPrefix(k, "mst."), o, h)
	}
}
