package sensor

import (
	"encoding/json"
	"math/rand"
	"strings"
)

// mousepool.go is the `mouse_pool` experiment (experiment.go): the default generator with its mouse stream
// taken from a cleared provider session instead of sessionMouseStream.
//
// WHY (PLAN.md, 2026-10-12). grid_clone — a provider session's grids with our identity — cleared 10/10, and
// putting back our meta, our sww key set, our machine or our small constant fields left it at ~100%. Putting
// back OUR generated mouse rows (clone_mouse_ours) dropped it to 0/5 against 5/5 in the same round. The
// generator's trajectories are what the edge scores down, whatever else the grid says.
//
// The rows come from grid_pool.json (the same 38 sessions): the move and click rows of a session's last post,
// as one path. Per session the path is translated, fitted into our window and time-shifted to start after the
// idle opening posts, so two sessions drawing the same source do not post identical rows.

type poolPath struct {
	rows       []mouseRow // times relative to the path's first row; typ 1 = move, 3 = click
	winW, winH int        // the recording session's viewport (din wiw/wih)
}

var mousePool = func() []poolPath {
	var out []poolPath
	for _, prog := range gridPool {
		if len(prog.Posts) == 0 {
			continue
		}
		raw, ok := GetGridField(prog.Posts[len(prog.Posts)-1].Canon, "mev")
		if !ok {
			continue
		}
		var mev string
		if json.Unmarshal([]byte(raw), &mev) != nil || mev == "" {
			continue
		}
		var rows []mouseRow
		for _, row := range strings.Split(strings.TrimSuffix(mev, ";"), ";") {
			f := strings.Split(row, ",")
			if len(f) < 5 {
				continue
			}
			rows = append(rows, mouseRow{typ: atoiOr(f[1], 1), t: atoiOr(f[2], 0), x: atoiOr(f[3], 0), y: atoiOr(f[4], 0)})
		}
		if len(rows) < 10 {
			continue
		}
		t0 := rows[0].t
		for i := range rows {
			rows[i].t -= t0
		}
		last := prog.Posts[len(prog.Posts)-1].Canon
		out = append(out, poolPath{rows: rows, winW: gridInt(last, "wiw"), winH: gridInt(last, "wih")})
	}
	return out
}()

// MousePoolSize is how many recorded paths mouse_pool can draw from.
func MousePoolSize() int { return len(mousePool) }

// poolMouseRowsCentered is mouse_pool_c: the recorded path kept where it was RELATIVE TO THE PAGE. The login
// form is centred, so a point keeps its offset from the viewport's horizontal centre and its y; a click on the
// submit button stays on the button. mouse_pool (random translation) cleared 3/10 against the default's 5/10 on
// 10-12, and its clicks landed wherever the translation put them.
func poolMouseRowsCentered(anchorMs int64, winW, winH, startMs int) ([]mouseRow, int) {
	if len(mousePool) == 0 {
		return nil, 0
	}
	r := rand.New(rand.NewSource(anchorMs ^ 0x6d706f6f6c))
	p := mousePool[r.Intn(len(mousePool))]
	dx := (winW - p.winW) / 2
	out := make([]mouseRow, len(p.rows))
	clicks := 0
	for i, q := range p.rows {
		out[i] = mouseRow{idx: i, typ: q.typ, t: startMs + q.t,
			x: clampI(q.x+dx, 0, winW-20), y: clampI(q.y, 0, winH-20)}
		if q.typ != 1 {
			clicks++
		}
	}
	return out, clicks
}

// poolMouseRows is the session's path: one pool path (chosen from the anchor), fitted inside winW x winH,
// translated by a per-session offset, and starting startMs into the session. Returns the rows with their
// global event indices assigned, and how many of them are clicks.
func poolMouseRows(anchorMs int64, winW, winH, startMs int) ([]mouseRow, int) {
	if len(mousePool) == 0 {
		return nil, 0
	}
	r := rand.New(rand.NewSource(anchorMs ^ 0x6d706f6f6c)) // "mpool"
	src := mousePool[r.Intn(len(mousePool))].rows
	minX, minY, maxX, maxY := src[0].x, src[0].y, src[0].x, src[0].y
	for _, p := range src {
		minX, minY = min(minX, p.x), min(minY, p.y)
		maxX, maxY = max(maxX, p.x), max(maxY, p.y)
	}
	// scale down only when the path does not fit the window (keeps the recorded speeds otherwise)
	scale := 1.0
	if w := float64(maxX - minX); w > float64(winW-80) {
		scale = float64(winW-80) / w
	}
	if h := float64(maxY - minY); h*scale > float64(winH-80) {
		scale = float64(winH-80) / h
	}
	spanX := int(float64(maxX-minX) * scale)
	spanY := int(float64(maxY-minY) * scale)
	ox := 40 + r.Intn(max(1, winW-80-spanX))
	oy := 40 + r.Intn(max(1, winH-80-spanY))
	out := make([]mouseRow, len(src))
	clicks := 0
	for i, p := range src {
		out[i] = mouseRow{
			idx: i,
			typ: p.typ,
			t:   startMs + p.t,
			x:   clampI(ox+int(float64(p.x-minX)*scale+0.5), 0, winW-20),
			y:   clampI(oy+int(float64(p.y-minY)*scale+0.5), 0, winH-20),
		}
		if p.typ != 1 {
			clicks++
		}
	}
	return out, clicks
}
