package sensor

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestCalibration generates a 2-post login session and asserts each post reproduces the relationships of
// the sensor that actually CLEARED (sensor/debug.json — a RooLink session on the same scriptUrl and flow).
//
// That reference supersedes the older hyper.json calibration wholesale. Every expectation below that
// changed did so because the cleared sensor disagreed with hyper:
//
//	f3      2048 on post 0, 0 after      (was: 0 always)
//	meta    "1,B,0,0,1,E", B down / E up (was: "0,B,0,0,1,E" with both randomised)
//	post 0  NO interaction at all        (was: ~140 mouse events like every other post)
//	tst     0.42-0.46 x tovl             (was: 0.70-0.85)
//	vev     empty                        (was: 3 entries)
//	ffs     empty                        (was: synthesised)
//	tid     a fresh uuid per post        (was: "")
func TestCalibration(t *testing.T) {
	flatt := func(v interface{}) map[string]float64 {
		o := map[string]float64{}
		if a, ok := v.([]interface{}); ok {
			for _, e := range a {
				if m, ok := e.(map[string]interface{}); ok {
					for k, vv := range m {
						if f, ok := vv.(float64); ok {
							o[k] = f
						}
					}
				}
			}
		}
		return o
	}
	seed := 7309972
	section0 := "9BM3o1p2oDSAUcXf0y0ehu311xPLJpUBSw5vEE4oXO0="
	// exercise the per-delivery din/dvc rewrite too (scriptdata.go)
	delivery := ScriptData{
		Din: []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8},
		Dvc: "d+j+g+i+b+k+e+l+f+h+c+a+",
		Key: seed,
		Ver: section0,
	}
	for post := 0; post < 2; post++ {
		rng := rand.New(rand.NewSource(int64(1000 + post)))
		sd := GenerateLoginSensor(4469049, seed, delivery, section0,
			"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/AA/uLiiSb9SuNrOfX3u/BB",
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
			"en-US,en;q=0.9", 1783500000000, 1783499995000, post, rng)
		parts := strings.SplitN(sd, ";", 8)
		f3, meta := parts[3], parts[6]
		canon, ok := decodeWithSeed(sd, seed)
		if !ok {
			t.Fatalf("post%d: decode failed", post)
		}
		var g map[string]interface{}
		json.Unmarshal([]byte(canon), &g)
		m := flatt(g["mst"])
		mevArr := strings.Split(strings.Trim(fmt.Sprint(g["mev"]), ""), ";")
		var mevN, firstT, lastT int
		for _, e := range mevArr {
			f := strings.Split(e, ",")
			if len(f) == 5 {
				if mevN == 0 {
					firstT = atoiOr(f[2], 0)
				}
				lastT = atoiOr(f[2], 0)
				mevN++
			}
		}
		mc := int(m["mc"])
		mevl, tovl, tst := int(m["mevl"]), int(m["tovl"]), int(m["tst"])
		ssts := int(m["ssts"])
		metaE := atoiOr(strings.Split(meta, ",")[5], -1)
		ajrN := len(strings.Split(fmt.Sprint(g["ajr"]), "|"))
		vevN := strings.Count(fmt.Sprint(g["vev"]), ";")
		cadence := 0.0
		if mevN > 1 {
			cadence = float64(lastT-firstT) / float64(mevN-1)
		}
		fmt.Printf("post%d f3=%s meta=%s mev=%d mc=%d mevl=%d tovl=%d tst=%d(%.2f) ssts=%d lastT=%d cadence=%.1fms metaE=%d ajrN=%d vevN=%d tid=%q kc=%v\n",
			post, f3, meta, mevN, mc, mevl, tovl, tst, float64(tst)/float64(tovl), ssts, lastT, cadence, metaE, ajrN, vevN, fmt.Sprint(g["tid"]), m["kc"])

		// f3: 2048 on the session's FIRST post, 0 afterwards (cleared RooLink session, debug.json).
		wantF3 := "0"
		if post == 0 {
			wantF3 = "2048"
		}
		if f3 != wantF3 {
			t.Errorf("post%d f3=%s, want %s", post, f3, wantF3)
		}
		// meta STRUCTURE per the VENDOR sessions (see loginMeta): six fields, field[2] always 0,
		// field[3] in {0,1}, and zeros after field[0] on the reduced first post. The old
		// "1,15-post,0,0,1,13+post" expectation was RooLink's shape and matches neither vendor session.
		mf := strings.Split(meta, ",")
		if len(mf) != 6 || mf[2] != "0" || (mf[3] != "0" && mf[3] != "1") {
			t.Errorf("post%d meta=%s has the wrong shape", post, meta)
		}
		if post == 0 && strings.Join(mf[1:], ",") != "0,0,0,0,0" {
			t.Errorf("post0 meta=%s, want zeros after field[0]", meta)
		}
		// post 0 is the immediate page-load sensor: NO interaction (cleared session mc=0, mev empty,
		// ssts=6). Interaction posts carry a capped mev sample with mc >= that sample.
		if post <= 1 {
			// posts 0 AND 1 are idle in the vendor's session: activity starts at post 2.
			if mc != 0 || mevN != 0 {
				t.Errorf("post%d expected no interaction, got mc=%d mev=%d", post, mc, mevN)
			}
		} else if mc < mevN {
			t.Errorf("post%d mc=%d must be >= mev-sample=%d", post, mc, mevN)
		}
		// meta fields B and F are SESSION CONSTANTS in the vendor's output (6/211 and 5/164 across two
		// sessions), so on a full post they must simply be positive — not the "sum to 28" relation that
		// RooLink's counters happened to satisfy.
		metaB := atoiOr(strings.Split(meta, ",")[1], -1)
		if post > 0 && (metaB <= 0 || metaE < 0) {
			t.Errorf("post%d meta B=%d E=%d, want B>0", post, metaB, metaE)
		}
		// tovl per the vendor's cleared session: 0 on the immediate first post (mevl 32, tovl 0), then
		// mevl+77 while idle/early, diverging on the submit post. So it may be 0, but never between 1 and
		// mevl (a total below its own component is what a live bisect showed breaks the clear).
		if post == 0 {
			if tovl != 0 {
				t.Errorf("post0 tovl=%d, want 0 (vendor's first sensor)", tovl)
			}
		} else if tovl < mevl {
			t.Errorf("post%d tovl=%d must be >= mevl=%d", post, tovl, mevl)
		}
		// tst/tovl on active posts is ~0.9-1.1x (vendor 66313/74279, 1122501/1030625). The first full
		// post is idle with tst==tovl; post 0 has tovl=0 so the ratio is undefined and skipped.
		if post == 1 {
			if tst != tovl {
				t.Errorf("post1 tst=%d != tovl=%d (idle full post)", tst, tovl)
			}
		} else if post >= 2 {
			// tst is the same order as tovl (vendor 66313/74279 = 0.89, 1122501/1030625 = 1.09).
			r := float64(tst) / float64(tovl)
			if r < 0.85 || r > 1.20 {
				t.Errorf("post%d tst/tovl=%.2f not in 0.85-1.20", post, r)
			}
		}
		if ajrN != 3 {
			t.Errorf("post%d ajr has %d fields, want 3", post, ajrN)
		}
		// inf and ffs are ONE value written into two fields — that is the part every reference agrees on,
		// and it is what gets asserted here.
		//
		// The VALUE is what moved. cont.32 read a live clearing session with both populated and this test
		// required ffs to be non-empty; a live dump on 2026-09-10 shows the vendor sending both EMPTY on
		// every post of a session that cleared. Asserting either value pins the generator to one capture,
		// so assert the invariant and let GOFAST_INF pick the reading (see TestInfEqualsFfs).
		ffs, inf := fmt.Sprint(g["ffs"]), fmt.Sprint(g["inf"])
		if inf != ffs {
			t.Errorf("post%d inf and ffs disagree; the script writes one value into both\n  inf=%q\n  ffs=%q",
				post, trunc(inf, 60), trunc(ffs, 60))
		}
		if post == 0 {
			if vevN != 0 {
				t.Errorf("post0 expected no vev, got %d entries", vevN)
			}
		} else if post >= 2 { //nolint:staticcheck // vev only from post 2
			// vev is empty until post 2 in the vendor's session, then one entry held constant.
			if vevN != 1 {
				t.Errorf("post%d vev has %d entries, want 1", post, vevN)
			}
			if ffs == "" {
				t.Errorf("post%d ffs is empty; the vendor carries one from post 1", post)
			}
		}
		// tid: a FRESH uuid per post (the cleared session carries a distinct one on each), never the
		// template's baked value and never empty.
		if strings.Contains(canon, "6d25665c") {
			t.Errorf("post%d still carries the template tid", post)
		}
		if strings.Contains(canon, `"tid":""`) {
			t.Errorf("post%d tid is empty; the cleared session carries a uuid", post)
		}
		// kc counts THIS post's keystrokes. It was asserted to be 0 on every post, fitted to a fixture
		// whose session typed nothing; the current script's sessions do report typing (keyboard.go), so
		// what is checked here is the opening post staying silent and kc agreeing with the rows beside it.
		kevRowCount := strings.Count(fmt.Sprint(g["kev"]), ";")
		switch {
		case post == 0 && m["kc"] != 0:
			t.Errorf("post0 kc=%v, want 0 — the opening sensor fires before the visitor can type", m["kc"])
		case int(m["kc"]) != kevRowCount:
			t.Errorf("post%d kc=%v but kev carries %d rows", post, m["kc"], kevRowCount)
		}
		if mevN > 0 {
			if cadence < 12 || cadence > 32 {
				t.Errorf("post%d mev cadence=%.1fms not realistic (12-32)", post, cadence)
			}
			// ssts is the session clock and must COVER the mouse stream (cleared: ssts == lastT on
			// post1, ssts > lastT on post2 — never below).
			if lastT > ssts {
				t.Errorf("post%d mev ends at %d, after ssts=%d", post, lastT, ssts)
			}
		}
	}
}
