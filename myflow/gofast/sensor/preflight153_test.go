package sensor

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// TestPreflightCallerSession builds a full session for the CALLER'S EXACT INPUT and checks every
// cross-field invariant we can check without the edge.
//
// Everything here has been verified piecemeal — the canonical is Windows, ajr commits to its tail, the
// brands render to the caller's header — but always on the canonical or on one field in isolation. This
// runs the real generator end to end, per post, and asserts them together on the bytes that would go out.
// It is the last thing that can fail offline; after this only the live run can say anything new.
func TestPreflightCallerSession(t *testing.T) {
	t.Setenv("GOFAST_GEN1030", "off") // the reference predates the 2026-10-30 fields (scriptgen.go addCurrentGenFields)
	const (
		callerUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		callerSecCh  = `"Google Chrome";v="153", "Not_A Brand";v="8", "Chromium";v="153"`
		callerLang   = "pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7"
		section0     = "iL7YX+y8v9sGZMigRsG8RNrBcI/jDErfLETF3+4zgzs=" // the delivery serve resolved
		tseed        = 5427464
		cipherSeed   = 3356996
		pageURL      = "https://accounts.zalando.com/authenticate?redirect_uri=https%3A%2F%2Fwww.zalando.pl%2Fsso%2Fcallback&client_id=fashion-store-web"
		scriptURL    = "https://accounts.zalando.com/pGSHcS/dF/2y/iy8a/MPNlyahaGCmYg/7c3bNSb51Gb1LNE9/DVUXRgE/RBUEKkY/BXEwB"
		anchor       = int64(1789222400000)
		postsToCheck = 3
	)
	if !KnownChromeUACH(callerUA) {
		t.Fatalf("serve would refuse this UA: no UA-CH profile")
	}
	delivery := ScriptData{
		Din: []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8},
		Dvc: "d+j+g+i+b+k+e+l+f+h+c+a+",
		Key: tseed,
		Ver: section0,
	}

	rng := rand.New(rand.NewSource(20260912))
	for post := 0; post < postsToCheck; post++ {
		wire := GenerateLoginSensor(cipherSeed, tseed, delivery, section0, pageURL, scriptURL,
			callerUA, callerLang, anchor+int64(2000*(post+1)), anchor, post, rng)

		r := DecodeV3(wire)
		if !r.OK {
			t.Fatalf("post%d: decode failed: %s", post, r.Reason)
		}
		grid := InvTransposeGrid(r.Plain, tseed)
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(grid), &obj); err != nil {
			t.Fatalf("post%d: grid is not valid JSON: %v", post, err)
		}

		failed := false
		fail := func(format string, args ...any) {
			failed = true
			t.Errorf(format, args...)
		}

		if post == 0 {
			// The opening f3=2048 post is a REDUCED grid: the device block has not been collected yet, so
			// the vendor sends sww {"s024":-1} and 39 top-level keys rather than the full 64. Measured on
			// the genuine Windows capture harvested for the canonical. Asserting Win32 here would be
			// asserting that we leak device data the real browser withholds.
			if got := strings.TrimSpace(swwRaw(grid)); got != `{"s024":-1}` {
				fail("post0: sww = %s, want {\"s024\":-1} — the opening post must not carry the device block", got)
			}
			if len(obj) != 39 {
				fail("post0: %d top-level keys, want 39 (the vendor's reduced opening grid)", len(obj))
			}
		} else {
			// 1. the device must still be the harvested Windows machine
			for _, want := range []struct{ key, val string }{
				{"s045", "Win32"}, {"s057", "Windows"}, {"s051", "x86"},
			} {
				if got := swwString(grid, want.key); got != want.val {
					fail("post%d: %s = %q, want %q — device drifted off Windows", post, want.key, got, want.val)
				}
			}
			// 2. the grid's user agent is the caller's, verbatim, everywhere it appears
			if got := swwString(grid, "s041"); got != callerUA {
				fail("post%d: sww.s041 = %q, want the caller's UA", post, got)
			}
			if din := dinPairs(t, grid); din["ua"] != callerUA {
				fail("post%d: din.ua = %v, want the caller's UA", post, din["ua"])
			}
			// 3. the brands must render to exactly the Sec-CH-UA the caller sends
			if got := brandsHeader(grid, "s047"); got != callerSecCh {
				fail("post%d: Sec-CH-UA mismatch\n  grid   %s\n  caller %s", post, got, callerSecCh)
			}
		}

		// 4. ffs/inf must carry the canonical's own stream. The generator used to force field 2 to -1 from
		// a 2026-09-11 reading; the Windows session that CLEARED carries 2 on all nine entries, and so does
		// the canonical (which IS that session). This was one of only four fields that differed when our
		// posted grids were diffed against it.
		for _, k := range []string{"ffs", "inf"} {
			v, has := GetGridField(grid, k)
			if !has {
				continue
			}
			s := strings.Trim(v, `"`)
			if s == "" {
				continue
			}
			for _, row := range strings.Split(strings.TrimSuffix(s, ";"), ";") {
				c := strings.Split(row, ",")
				if len(c) > 1 && c[1] != "2" {
					fail("post%d: %s entry %q has field 2 = %s, want 2 (the cleared session's value)", post, k, row, c[1])
					break
				}
			}
		}
		// The script writes both from one source, so they cannot disagree inside a single request.
		if a, okA := GetGridField(grid, "ffs"); okA {
			if b, okB := GetGridField(grid, "inf"); okB && a != b {
				fail("post%d: inf differs from ffs", post)
			}
		}

		// 5. devmotion durations must be the canonical's own, not a drawn band. The generator used to
		// overwrite dme/doe from dmvl drawn over 45..74 — a band fitted to a single capture, which cannot
		// produce the 270/271 that the cleared Windows session (and therefore the canonical) carries.
		// devmotion was a FIXES-3/3 group in the last admissible sweep.
		if post > 0 {
			for _, k := range []string{"dme", "doe"} {
				got, okG := GetGridField(grid, k)
				want, okW := GetGridField(loginCanonRaw, k)
				// Fail on a MISSING field too. `okG && okW && got != want` passes silently when either
				// lookup breaks, which is how a check ends up proving nothing — and logging the value is
				// what makes the pass readable as evidence rather than taken on trust.
				if !okG || !okW {
					fail("post%d: %s lookup failed (grid=%v canonical=%v)", post, k, okG, okW)
					continue
				}
				if got != want {
					fail("post%d: %s = %s, want the canonical's %s", post, k, got, want)
					continue
				}
				t.Logf("post%d: %s = %s (the canonical's own duration)", post, k, got)
			}
		}

		// 6. perf figures must be the canonical's own, not drawn. perf was FIXES-3/3 in the admissible
		// sweep (all six vendorbase controls ~0,0,0~), and the canonical — a session that CLEARED —
		// carries s148 4223, s150 891, s151 2261, s153 541. An earlier reading here dismissed the
		// difference as per-session noise because our draws "sat in a plausible range"; that was an
		// assumption, and the sweep contradicted it.
		if post > 0 {
			for _, k := range []string{"s148", "s150", "s151", "s153"} {
				got, okG := GetGridField(grid, k)
				want, okW := GetGridField(loginCanonRaw, k)
				if !okG || !okW {
					fail("post%d: %s lookup failed (grid=%v canonical=%v)", post, k, okG, okW)
					continue
				}
				if got != want {
					fail("post%d: %s = %s, want the canonical's %s", post, k, got, want)
					continue
				}
				t.Logf("post%d: %s = %s (the canonical's own figure)", post, k, got)
			}
		}

		// Counter coherence — LOGGED, not asserted. Raising devl/dmvl to the canonical's 271/270 moves
		// tovl (tovl = (kevl-1)+(mevl-32)+devl+dmvl), and tovl feeds tst, while delt/ssts still come from
		// our own short session. devmotion stayed FIXES-3/3 in the sweep taken after that change, so these
		// are printed beside the genuine session's for comparison rather than pinned to a ratio nobody has
		// established.
		if post > 0 {
			vals := make([]string, 0, 4)
			for _, k := range []string{"tovl", "tst", "delt", "ssts"} {
				if v, ok := GetGridField(grid, k); ok {
					vals = append(vals, k+"="+v)
				}
			}
			t.Logf("post%d counters: %s", post, strings.Join(vals, " "))
		}

		// 7. ajr's head must commit to its own tail, on every post
		ajr := ""
		if v, ok := GetGridField(grid, "ajr"); !ok {
			fail("post%d: no ajr in the grid", post)
		} else {
			ajr = strings.Trim(v, `"`)
			emitted, recomputed, shaped := ajrRecompute(ajr)
			switch {
			case !shaped:
				fail("post%d: ajr malformed: %q", post, ajr)
			case emitted != recomputed:
				fail("post%d: ajr head does not commit to its tail\n  emitted %s\n  recomp  %s", post, emitted, recomputed)
			}
		}
		if failed {
			continue // never print an OK line for a post that failed a check
		}
		tail := ajr
		if i := strings.Index(ajr, "|"); i >= 0 {
			tail = ajr[i:]
		}
		if post == 0 {
			t.Logf("post0 OK (%d bytes): reduced 39-key opening grid, no device block, ajr commits — %s", len(wire), tail)
		} else {
			t.Logf("post%d OK (%d bytes): Win32/Windows/x86, UA verbatim, Sec-CH-UA exact, ajr commits — %s",
				post, len(wire), tail)
		}
	}
}

// swwRaw returns the grid's sww value as raw JSON text.
func swwRaw(grid string) string {
	v, ok := GetGridField(grid, "sww")
	if !ok {
		return "(absent)"
	}
	return v
}
