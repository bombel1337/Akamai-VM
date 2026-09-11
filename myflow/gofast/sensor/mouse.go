package sensor

import (
	"fmt"
	"math"
	"math/rand"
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
// Placement is by SESSION TIME, seeded from the anchor, so the stream needs nothing carried between
// calls: any caller that knows the anchor — serve through its context, the accept/bisect harnesses per
// post — regenerates the same trajectory and emits the rows that have happened by its own ssts.

// mouseRow is one sampled move event: `idx,1,t,x,y`.
type mouseRow struct{ idx, t, x, y int }

// maxMouseRows caps the whole session's stream.
//
// The cleared vendor session carries 21 rows at ssts=67507 and 24 at 67878 — the count does NOT keep
// growing with the clock, because the script SAMPLES the pointer rather than logging every move. A 100
// ceiling (hyper's figure) let a long session reveal five times the reference's stream: on a harness run
// our active post came out 6734 bytes against the vendor's 5319, and the whole 1.4KB gap was mev.
const maxMouseRows = 24

// sessionMouseRows returns the session's full trajectory: bursts of movement between form fields,
// separated by pauses (typing, reading). The first burst starts 1.5-3.0 s into the session — the
// fixture's first event is at 2947 ms — and every time is a session age in ms, comparable to ssts.
func sessionMouseRows(anchorMs int64) []mouseRow {
	rng := rand.New(rand.NewSource(anchorMs ^ 0x6d6f757365)) // "mouse": independent of other session draws
	cur := cpt{float64(200 + rng.Intn(1200)), float64(150 + rng.Intn(650))}
	t := 1500 + rng.Intn(1500)
	var rows []mouseRow
	for burst := 0; burst < 40 && len(rows) < maxMouseRows; burst++ {
		ang := rng.Float64() * 2 * math.Pi
		// 150-450px: a move between neighbouring form fields. The vendor's first movement is 21 samples
		// over 389 ms; longer reaches produced 35-40 samples per burst, twice the reference density.
		reach := 150.0 + rng.Float64()*300.0
		end := cpt{
			math.Max(60, math.Min(1860, cur[0]+math.Cos(ang)*reach)),
			math.Max(60, math.Min(900, cur[1]+math.Sin(ang)*reach)),
		}
		pts, tim := generateCursoryTrajectory(cur, end, 60, 2, rng)
		for i := range pts {
			if burst > 0 && i == 0 {
				continue // the burst starts where the last one stopped; don't repeat the join point
			}
			if len(rows) == maxMouseRows {
				break
			}
			rows = append(rows, mouseRow{
				idx: len(rows),
				t:   t + tim[i],
				x:   clampI(int(pts[i][0]+0.5), 0, 1900),
				y:   clampI(int(pts[i][1]+0.5), 0, 940),
			})
		}
		t = rows[len(rows)-1].t + 1500 + rng.Intn(2500) // typing/reading before the next movement
		cur = end
	}
	return rows
}

// mouseRowsUpTo is what the page has seen by session age tMax: the rows that have already happened.
func mouseRowsUpTo(rows []mouseRow, tMax int) []mouseRow {
	n := 0
	for n < len(rows) && rows[n].t <= tMax {
		n++
	}
	return rows[:n]
}

func (r mouseRow) String() string { return fmt.Sprintf("%d,1,%d,%d,%d", r.idx, r.t, r.x, r.y) }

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

// mevlOf is the accumulator the script reports: 32 plus, for every row, idx + type + t + x + y.
func mevlOf(rows []mouseRow) int {
	s := 32
	for _, r := range rows {
		s += r.idx + 1 + r.t + r.x + r.y
	}
	return s
}
