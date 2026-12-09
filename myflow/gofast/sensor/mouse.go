package sensor

import (
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
)

// mouse.go models the session's mouse stream as ONE trajectory that the posts reveal progressively,
// instead of inventing an unrelated stream per post. Three exact relationships, each read off requests
// the vendor's own script built, drive the design:
//
//  1. The stream is CUMULATIVE. The cleared fixture's post3 `mev` begins with all 21 of post2's rows,
//     byte-identical, and adds three more. Each post shows the same history, longer.
//  2. `mevl` is not a movement magnitude. It is exactly 32 + the sum of the first five columns of
//     every row — fixture 74202 and 86102, current vendor 1421833 / 1626357 / 77522 (Codex, S12 cont.9;
//     re-verified by TestVendorAjrTailMatchesMouseSamples). `mc` equals the row count on those posts.
//  3. The active `ajr` tail is a verbatim copy of the row whose index it names (14,1,3241,325,103 is
//     row 14 of that very request's mev).
//
// gofast broke all three: a fresh trajectory per post, a clock-rate mevl (Session 12 cont.6 — wrong,
// it could report LESS total than its own visible rows), and an independently drawn ajr tail. Each is
// a contradiction inside one request, which is the class of evidence this project trusts.
//
// The anchor seeds a reproducible trajectory. GenerateLoginSensor offsets its
// times by the end of the opening idle phase, carried in LoginActivity, before
// selecting the rows that have happened by the current snapshot's ssts.

// mouseRow is one sampled move event: `idx,1,t,x,y`.
//
// `ev` is NOT emitted. It carries the cumulative count of raw movement events at the moment this row was
// sampled, so `mc` can be derived without re-deriving the trajectory: mev is a SAMPLE of the stream and
// mc is the TOTAL, and they diverge as a session ages (human capture: 92 rows/mc 92 at 1.1s, 107/317 at
// 2.7s, 122/442 at 7.5s).
type mouseRow struct{ idx, t, x, y, ev, typ int }

// typeCode is the row's event type: 1 (move) unless set — 3 is a click (experiment click_end).
func (r mouseRow) typeCode() int {
	if r.typ == 0 {
		return 1
	}
	return r.typ
}

// maxMouseRows is the COLLECTOR's limit on recorded move rows (type 1), not a modelling choice.
//
// 2026-09-16: the 122-row count this constant was once raised to (140) was a misread. It counted every
// mev row, but rows past the first hundred are clicks (types 2/3/4), not moves. By type,
// captures/human_win153_short.json (a real human, CLEARED) is:
//
//	ssts 596   moves 21   mc 21        ssts 1760  moves 100 (+4 clicks)  mc 174
//	ssts 1129  moves 92   mc 92        ssts 4303  moves 100 (+19)        mc 413
//	ssts 1280  moves 100 (+1 click) mc 116     ssts 7509  moves 100 (+22) mc 442
//
// and hyper's payload that cleared on 2026-09-16 carries exactly 100 moves plus one type-3 row at
// index 120 (mc 121). A row's index is the GLOBAL event counter. Below the cap every move is recorded,
// so mc == moves; past it, moves still count toward mc but get no row. gofast emitted 119-129 move
// rows with mc up to 256 at 9s, which the real script cannot produce.
const maxMouseRows = 100

// sessionMouseRows returns the session's full trajectory: bursts of movement between form fields,
// separated by pauses (typing, reading). Times are relative to the activity
// origin; GenerateLoginSensor adds the idle-phase offset to obtain session ages.
// NOTE, 2026-09-13: this deliberately does NOT take the session age. Four attempts to pin the newest row
// to the post by extending the trajectory to a requested age all failed, each on a different binding
// constraint (budget vs cap, cap vs horizon, loop condition vs the row-append guard), the last of them
// producing byte-identical output at ~300x the cost. The tail gap is still open — see RE_STATE cont.37.
// The captures describe a movement PROFILE, not a clock-driven stream, and that is where the next
// attempt should start rather than re-patching these bounds.
func sessionMouseRows(anchorMs int64) []mouseRow {
	rows, _ := sessionMouseStream(anchorMs)
	return rows
}

// sessionMouseStream returns the recorded rows plus the time of EVERY move event, recorded or not.
// mc at a session age is the number of event times at or before it.
func sessionMouseStream(anchorMs int64) ([]mouseRow, []int) {
	return sessionMouseStreamIn(anchorMs, defaultMouseWinW, defaultMouseWinH)
}

// defaultMouseWinW/H are the viewport the stream assumed before it took one: endpoints 60..1860 x 60..900
// and rows clamped to 1900 x 940 are a 1920 x 960 window.
const defaultMouseWinW, defaultMouseWinH = 1920, 960

// sessionMouseStreamIn is the stream inside a winW x winH viewport — the grid's own window.innerWidth /
// innerHeight (din wiw/wih). mousemove reports clientX/clientY, which cannot exceed the viewport.
//
// 2026-10-10: the stream was laid out for a 1920 x 960 window while the canonical reports innerWidth 1249,
// so a session could post mouse rows at x 1300-1615 past its own window edge. In apa.har that happened on 3
// of 10 sessions and all 3 failed (all 4 cleared sessions stayed inside). Bypass never leaves its window.
func sessionMouseStreamIn(anchorMs int64, winW, winH int) ([]mouseRow, []int) {
	return sessionMouseStreamOpt(anchorMs, winW, winH, false)
}

// sessionMouseStreamOpt is the stream with the mouse60 experiment's option: sample at ~60 Hz (bypass's rows
// are 16-17 ms apart on every session; ours were 8-10 ms) and never record a move to the pixel the pointer is
// already on (a browser does not fire mousemove without movement; bypass shows 0-3 such rows per session, ours
// showed 7-28 — runs ip-1, 2026-10-11).
func sessionMouseStreamOpt(anchorMs int64, winW, winH int, sixty bool) ([]mouseRow, []int) {
	hz := 110
	if sixty {
		hz = 60
	}
	if winW < 400 || winH < 300 {
		winW, winH = defaultMouseWinW, defaultMouseWinH
	}
	maxEndX, maxEndY := float64(winW-60), float64(winH-60)
	rng := rand.New(rand.NewSource(anchorMs ^ 0x6d6f757365)) // "mouse": independent of other session draws
	cur := cpt{float64(200 + rng.Intn(1200)), float64(150 + rng.Intn(650))}
	cur = cpt{math.Min(cur[0], maxEndX), math.Min(cur[1], maxEndY)}
	// First movement at ~400ms. The old 1500-3000ms came from a wred fixture whose first event is at
	// 2947ms; the human session that cleared starts at t=404 and keeps that start pinned across all its
	// posts (captures/human_win153_short.json).
	t := 350 + rng.Intn(150)
	var rows []mouseRow
	var eventTimes []int
	events := 0
	lastX, lastY, moved := 0, 0, false // mouse60: the last position an event reported
	// The stream is bounded by how much the visitor MOVED, not by the clock. That distinction is the one
	// the two captures force:
	//
	//	human, 7.5s session:  122 rows  (moved almost continuously)
	//	long,  172s session:   21 rows  (idle until 172.6s, then one 111ms movement)
	//
	// A clock-driven model cannot produce both — it made 67s and 172s sessions pin at maxMouseRows while
	// the real 172s session carries 21 rows. So draw a per-session movement budget and stop when it is
	// spent: a session that keeps moving reaches the human capture's plateau (~120), one that does not
	// stays small however old it gets.
	// 95-124, strictly BELOW maxMouseRows so the budget is what binds and the cap is only a backstop.
	// An earlier draw of 95-134 against a cap of 140 overlapped it, so high draws let the cap bind first
	// and long sessions pinned at 140 again — the very symptom the budget exists to remove.
	budget := 95 + rng.Intn(30)
	// The budget bounds the DENSE opening phase; maxMouseRows is the backstop on the whole stream.
	// TERMINATE ON THE HORIZON, not on the row cap. With `len(rows) < maxMouseRows` in this condition the
	// cap bound first and the tail froze wherever the rows ran out (gap 60297ms at 67s, 165390ms at
	// 172.7s) — the cap doing the job `budget` was introduced to do. The captures rule out the
	// alternative of evicting old rows to stay under a ceiling: the human session's first row stays at
	// t=404 across all eleven posts while the count grows 21 -> 122, so real streams never drop history.
	// maxMouseRows survives as a backstop on the DENSE phase (below), not as a reason to stop early.
	// The row cap no longer ends generation: moves past it still advance mc.
	for burst := 0; burst < 400 && t < mouseHorizonMs; burst++ {
		ang := rng.Float64() * 2 * math.Pi
		// 150-450px: a move between neighbouring form fields.
		reach := 150.0 + rng.Float64()*300.0
		end := cpt{
			math.Max(60, math.Min(maxEndX, cur[0]+math.Cos(ang)*reach)),
			math.Max(60, math.Min(maxEndY, cur[1]+math.Sin(ang)*reach)),
		}
		// ~110Hz, from the human capture's measured sampling: 104.7/s over its first burst and 125.9/s
		// over its second. The previous 60Hz is roughly half what a real session samples at.
		pts, tim := generateCursoryTrajectory(cur, end, hz, 3, rng)
		for i := range pts {
			if burst > 0 && i == 0 {
				continue // the burst starts where the last one stopped; don't repeat the join point
			}
			if sixty {
				px, py := clampI(int(pts[i][0]+0.5), 0, winW-20), clampI(int(pts[i][1]+0.5), 0, winH-20)
				if moved && px == lastX && py == lastY {
					continue // no movement, no mousemove (and no event for mc either)
				}
				lastX, lastY, moved = px, py, true
			}
			events++
			eventTimes = append(eventTimes, t+tim[i])
			if len(rows) == maxMouseRows {
				continue // counted in mc, not recorded
			}
			rows = append(rows, mouseRow{
				idx: events - 1, // the global event counter; equals len(rows) below the cap
				t:   t + tim[i],
				x:   clampI(int(pts[i][0]+0.5), 0, winW-20),
				y:   clampI(int(pts[i][1]+0.5), 0, winH-20),
				ev:  events,
			})
		}
		// TWO PHASES, fitted to the human session that cleared (p0-p11 of
		// captures/human_win153_short.json; its p12+ is a SECOND session in the same trace and must not
		// be fitted against). Instantaneous row rate against ssts:
		//
		//	596ms   21 rows   109/s  |  2711ms  107 rows   3.2/s
		//	1129ms  92 rows   133/s  |  3539ms  116 rows  12.7/s
		//	1280ms  101 rows   60/s  |  7509ms  122 rows   2.4/s
		//
		// i.e. a dense opening burst reaching ~92 rows inside the first 1.1s, then a KNEE: roughly three
		// rows per movement, seconds apart, plateauing near 122. An earlier attempt kept the fast phase
		// running to 2000ms and hit the row cap at every session age, which reproduced the original defect
		// (a stale tail) at a higher ceiling.
		last := eventTimes[len(eventTimes)-1]
		if last < 1100 && events < budget {
			t = last + 40 + rng.Intn(90) // opening sweep across the form, ~110-130 rows/s
		} else {
			// FIFTH ATTEMPT AT THE LONG-AGE GAP, REVERTED — do not retry this shape either. Spacing the
			// remaining budget geometrically (gap *= 1.35^n past budget/2) made every axis worse except
			// one:
			//
			//	rows        115 -> 76     (human capture carries 119-122 at these ages)
			//	gap @4.2s   413 -> 3090   (was INSIDE the observed 0..2686 band; this pushed it out)
			//	gap @67s  60297 -> 66471
			//	gap @172s 165390 -> 78173 (the only improvement)
			//
			// The stretch starves the budget, so the opening ends at t=1153 and short sessions — which
			// already matched the captures — regressed. Five attempts have now each damaged a working
			// case to chase the long-age gap, which says the opening-plus-episodes SHAPE cannot express
			// both regimes, not that a constant is mistuned. A derived movement profile is needed, and
			// two captures do not supply one (cont.37, cont.38).
			t = last + 900 + rng.Intn(2400) // read, type, then one short corrective movement

		}
		// No events during the pause. mc outruns the row count only because moves past the cap go
		// unrecorded (and clicks); below the cap the human capture has mc == moves (21/21, 92/92).
		// Draw anyway so the trajectory stream keeps its previous order.
		_ = rng.Float64()
		cur = end
	}
	return rows, eventTimes
}

// mouseEventsUpTo counts the move events that have happened by session age tMax.
func mouseEventsUpTo(eventTimes []int, tMax int) int {
	n := 0
	for n < len(eventTimes) && eventTimes[n] <= tMax {
		n++
	}
	return n
}

// mouseHorizonMs bounds trajectory generation. Nothing observed runs this long; it exists so a caller
// passing an absurd session age cannot spin.
const mouseHorizonMs = 200000

// mouseRowsUpTo is what the page has seen by session age tMax: the rows that have already happened.
func mouseRowsUpTo(rows []mouseRow, tMax int) []mouseRow {
	n := 0
	for n < len(rows) && rows[n].t <= tMax {
		n++
	}
	return rows[:n]
}

func (r mouseRow) String() string {
	return fmt.Sprintf("%d,%d,%d,%d,%d", r.idx, r.typeCode(), r.t, r.x, r.y)
}

// formatMev renders rows in the wire shape: `row;row;...;` (trailing delimiter), or "" when none.
func formatMev(rows []mouseRow) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.String())
		b.WriteByte(';')
	}
	return b.String()
}

// uaCharSum is the script's c8b(LT()): the UA with backslashes and quotes stripped, then the sum of its
// char codes below 128.
func uaCharSum(ua string) int {
	ua = strings.NewReplacer("\\", "", "\"", "").Replace(ua)
	n := 0
	for _, r := range ua {
		if r < 128 {
			n += int(r)
		}
	}
	return n
}

// gridInt reads a numeric grid field by key (e.g. din's {"wiw":1249}); 0 when absent or not a number.
func gridInt(g, name string) int {
	v, ok := GetGridField(g, name)
	if !ok {
		return 0
	}
	return atoiOr(strings.Trim(strings.TrimSpace(v), `"`), 0)
}

// gridInt64 reads a field as int64 (for values like sts, the ms epoch, that overflow a 32-bit int).
func gridInt64(g, name string) int64 {
	v, ok := GetGridField(g, name)
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(strings.Trim(strings.TrimSpace(v), `"`), 10, 64)
	return n
}

// mevlOf is the accumulator the script reports: 32 plus, for every row, idx + type + t + x + y.
func mevlOf(rows []mouseRow) int {
	s := 32
	for _, r := range rows {
		s += r.idx + r.typeCode() + r.t + r.x + r.y
	}
	return s
}
