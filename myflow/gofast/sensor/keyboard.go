package sensor

import (
	"fmt"
	"math/rand"
	"strings"
)

// keyboard.go carries the typing the visitor does into the login form.
//
// WHY IT IS BACK. `emitSynthKeyboard` was measured OFF (login.go) because one reference session posted
// `kev:""` on every post and cleared, and matching the thing that clears beat reasoning about what a
// login "ought" to contain. Two references now contradict that for the current script, measured head to
// head on ONE delivery (v9LOoB/bfjX2…, 2026-09-18, mergedcompare/merged.har):
//
//	hyper  kev populated on posts 1 and 2 (kc 15, 24)   cleared 8 of 8
//	ours   kev empty on every post                      cleared 2 of 8
//
// and the real Windows browser capture that cleared (captures/win_cleared) carries kev on its p2 and p3.
// So this script's sessions do report typing, and ours were the only ones claiming a form was filled
// without touching the keyboard.
//
// WHAT IS REPRODUCED, and from where. The row shape and every counter relation are read off those two
// references, not modelled:
//
//	row     idx,type,t,code,0,0,W       three rows per character: type 1 keydown, 3 keypress, 2 keyup
//	code    -2                          hyper uses -2 throughout; the browser capture uses -2 for normal
//	                                    characters and real codes only for Backspace(8)/Shift(16)/Enter(13)
//	W       the page layout width       constant within a post (864 in the capture, matching our own ffs)
//	kc      = number of rows in THIS post's window
//	kevl    = 1 + sum of every column of those rows        (exact on both references)
//	tovl    = (mevl-32) + (kevl-1) + dmvl + devl           (already how login.go computes it)
//
// WINDOWED, NOT CUMULATIVE. Unlike mev, each post carries only the keystrokes since the previous post:
// the capture's p2 row (t=172604) does not reappear in p3, whose rows start at t=174621 and are
// renumbered from 0. Hyper does the same. Emitting the whole history would double-count kevl and make
// tovl disagree with the sum the edge recomputes.
//
// te/pte/if/tcd stay at 0/""/{}: hyper carries keystrokes with all four empty and clears, and the one
// capture that fills them is its SUBMIT post, which our three-post flow does not reach.

// keyRow is one key event: `idx,type,t,code,0,0,width`.
type keyRow struct {
	kind int // 1 keydown, 3 keypress, 2 keyup
	t    int // ms since session start
	code int // -2 for a masked character key
}

// typing rhythm, from the references' inter-event gaps.
const (
	keyDwellMinMs  = 60  // keydown -> keyup for one character (hyper: 96-130)
	keyDwellVarMs  = 80  //
	keyFlightMinMs = 90  // keyup -> next keydown (hyper: 100-350, capture: 40-200)
	keyFlightVarMs = 220 //
	keyMaskedCode  = -2
)

// sessionKeyRows is the whole session's typing: the visitor focuses the form and fills it, so the
// keystrokes run from `startMs` at a human rhythm. The caller windows it per post.
//
// chars is the number of characters typed across the session (an address plus a password).
func sessionKeyRows(anchorMs int64, startMs, chars int) []keyRow {
	rng := rand.New(rand.NewSource(anchorMs ^ 0x6b6579)) // "key": independent of the mouse and grid draws
	var rows []keyRow
	t := startMs
	for i := 0; i < chars; i++ {
		rows = append(rows,
			keyRow{kind: 1, t: t, code: keyMaskedCode},
			keyRow{kind: 3, t: t, code: keyMaskedCode},
		)
		t += keyDwellMinMs + rng.Intn(keyDwellVarMs)
		rows = append(rows, keyRow{kind: 2, t: t, code: keyMaskedCode})
		t += keyFlightMinMs + rng.Intn(keyFlightVarMs)
		// A visitor moving between the address and password fields pauses for longer than a keystroke.
		if i == chars/2 {
			t += 400 + rng.Intn(900)
		}
	}
	return rows
}

// prevClaimedAgeMs is the age the previous post of this session claimed, or 0 for a caller carrying no
// session state.
func prevClaimedAgeMs(activity []*LoginActivity) int {
	if len(activity) > 0 && activity[0] != nil {
		return int(activity[0].LastElapsedMs)
	}
	return 0
}

// minPostGapMs is how much older each post claims to be than the one before it, when the caller posts
// faster than a person fills a form. The bands are hyper's own spacing on the sessions that cleared
// (ssts 11 -> 1871 -> 7270), which is also long enough for this grid's typing and mouse streams to have
// happened before the post that reports them.
func minPostGapMs(postIdx int, rng *rand.Rand) int {
	if postIdx == 1 {
		return 1700 + rng.Intn(1100) // the visitor has focused the form and typed into it
	}
	return 3900 + rng.Intn(2200) // and has finished filling it and moved the pointer
}

// shortPostGapMs is short_age (experiment.go): bypass's own spacing on the same deliveries — post 1 at
// 1.27-1.52 s, post 2 at 3.3-5.0 s (runs ip-1/ip-2). It maps the default gap's draw into that band, so the
// per-post rng stream is consumed exactly as in the default arm.
func shortPostGapMs(postIdx, defaultGap int) int {
	if postIdx == 1 {
		return 1200 + (defaultGap-1700)*400/1100 // 1200-1600
	}
	return 1900 + (defaultGap-3900)*1600/2200 // 1900-3500
}

// keyRowsBetween returns the events in (fromMs, toMs], renumbered from 0 as each post does.
func keyRowsBetween(rows []keyRow, fromMs, toMs int) []keyRow {
	var out []keyRow
	for _, r := range rows {
		if r.t > fromMs && r.t <= toMs {
			out = append(out, r)
		}
	}
	return out
}

// formatKev renders a window in the wire shape, `row;row;…;`, or "" when the visitor typed nothing yet.
func formatKev(rows []keyRow, width int) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	for i, r := range rows {
		fmt.Fprintf(&b, "%d,%d,%d,%d,0,0,%d;", i, r.kind, r.t, r.code, width)
	}
	return b.String()
}

// kevlOf is the accumulator the script reports: 1 plus every column of every row it emitted.
// Verified exactly against hyper (44429, 90237) and the browser capture (174897, 11150950).
func kevlOf(rows []keyRow, width int) int {
	sum := 1
	for i, r := range rows {
		sum += i + r.kind + r.t + r.code + width
	}
	return sum
}

// typeField is one session's typed-into field: a stable 8-hex element hash (what tcd keys itself on) and a
// generic autogenerated-looking field name (what `if` carries). Seeded by the session anchor so both stay the
// same across the session's posts, as the vendor repeats one hash across a session's tcd entries.
func typeField(anchorMs int64) (hash, name string) {
	r := rand.New(rand.NewSource(anchorMs ^ 0x74636421)) // "tcd!", independent of the mouse/key/grid draws
	hash = sessionFieldHash(r)
	prefix := []string{"query", "term", "field", "search", "input", "station-field", "query-field"}[r.Intn(7)]
	if r.Intn(2) == 0 {
		name = fmt.Sprintf("%s_%d", prefix, r.Intn(100))
	} else {
		const hex = "0123456789abcdef"
		b := make([]byte, 6)
		for i := range b {
			b[i] = hex[r.Intn(16)]
		}
		name = prefix + "-" + string(b)
	}
	return hash, name
}

// typeCounters renders te/pte, tcd and the `if` field from the keystrokes typed by uptoMs — cumulative, as
// bypass sends them. The relations are pinned on six bypass references (runs\ab-2026-11-05 flow04/30/46/48/68):
//
//	tcd  {"<hash>_k":[K,0,0],"<hash>_i":[K,0,0],"<hash>_c":[1,0,0]}   K = keydowns so far in the field
//	te = pte = sum of every count in tcd                             (2*K + 1; flow46 K=7 -> te 15, flow48 11)
//	if   "<width>,<name>,<K>,0,<K-1>,0,<lastKeyMs>,20;"              the input-field summary
//
// te/pte are counts, not velocities, so they do not feed tovl (login.go keeps tevl/pevl at their opening 32/0).
func typeCounters(rows []keyRow, uptoMs int, hash, name string, width int) (te int, tcd, iff string) {
	keys, lastT := 0, 0
	for _, r := range rows {
		if r.t <= uptoMs && r.kind == 1 { // one keydown per character
			keys++
			lastT = r.t
		}
	}
	if keys == 0 {
		return 0, "{}", ""
	}
	tcd = fmt.Sprintf(`{"%s_k":[%d,0,0],"%s_i":[%d,0,0],"%s_c":[1,0,0]}`, hash, keys, hash, keys, hash)
	iff = fmt.Sprintf("%d,%s,%d,0,%d,0,%d,20;", width, name, keys, keys-1, lastT)
	return 2*keys + 1, tcd, iff
}
