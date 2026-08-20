package sensor

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
)

// Behavior is the coherent human-pointer model for a session. It maintains ONE trajectory and a growing
// event list, so every pointer-derived field (mouse stream, and — TODO — the 2nd stream / click coords)
// can be derived from the SAME source and stay internally consistent. Akamai cross-checks these, so they
// must agree (RE_STATE cont.22): a single fabricated stream is rejected; one coherent trajectory is the
// only viable basis.
//
// Event format (decoded live, cont.20): "seq,type,elapsedMs,x,y[,extra]" joined by ';'.
// types: 1=move, 3=down, 4=up, 2=click. elapsedMs = ms since the session anchor. A click = down→up→click
// triple at the same point.
//
// This is the FIRST piece of the behavior engine (the trajectory + mouse stream). Realism is the live gate
// (cont.21/22) — the model here uses min-jerk paths, Fitts-law timing, bell-velocity sampling and micro-
// tremor as a principled starting point, to be tuned against ~0~ once the forward assembler can place all
// derived fields consistently.
type Behavior struct {
	rng    *rand.Rand
	events []ptrEvent
	x, y   float64 // current pointer position
	tx, ty float64 // current target
	seq    int
	tMs    int // last event elapsed-ms
	w, h   int // viewport bounds
}

type ptrEvent struct {
	seq, typ, t, x, y int
	extra             string
}

// NewBehavior seeds a session's pointer model. seed makes a session deterministic/reproducible; w,h are the
// viewport size (e.g. innerWidth/innerHeight) the trajectory stays within.
func NewBehavior(seed int64, w, h int) *Behavior {
	r := rand.New(rand.NewSource(seed))
	if w <= 0 {
		w = 1920
	}
	if h <= 0 {
		h = 1080
	}
	b := &Behavior{rng: r, w: w, h: h}
	b.x, b.y = float64(r.Intn(w)), float64(r.Intn(h))
	b.tx, b.ty = b.x, b.y
	b.tMs = 30 + r.Intn(60)
	return b
}

// minJerk easing s(p) = 10p^3 - 15p^4 + 6p^5 (zero vel+accel at both ends → bell-shaped velocity).
func minJerk(p float64) float64 { return p * p * p * (10 + p*(-15+6*p)) }

// fittsMs ~ a + b*log2(dist/width + 1): movement time grows with distance, shrinks with target size.
func (b *Behavior) fittsMs(dist float64) int {
	mt := 70.0 + 105.0*math.Log2(dist/48.0+1.0)
	mt *= 0.8 + 0.4*b.rng.Float64() // ±20% human variance
	if mt < 24 {
		mt = 24
	}
	return int(mt)
}

func (b *Behavior) pickTarget() {
	b.tx = 8 + b.rng.Float64()*float64(b.w-16)
	b.ty = 8 + b.rng.Float64()*float64(b.h-16)
}

func clampf(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// moveTo appends move events along a curved min-jerk path from the current point to (tx,ty), sampled at a
// human-ish rate, advancing tMs. Returns when the pointer has arrived.
func (b *Behavior) moveTo(tx, ty float64) {
	x0, y0 := b.x, b.y
	dx, dy := tx-x0, ty-y0
	dist := math.Hypot(dx, dy)
	if dist < 1 {
		return
	}
	mt := b.fittsMs(dist)
	// bezier control point: perpendicular offset for natural curvature
	mx, my := (x0+tx)/2, (y0+ty)/2
	pl := dist
	cx := mx + (-dy/pl)*(b.rng.Float64()-0.5)*0.3*dist
	cy := my + (dx/pl)*(b.rng.Float64()-0.5)*0.3*dist
	n := mt / 13 // ~75Hz sampling
	if n < 2 {
		n = 2
	}
	for i := 1; i <= n; i++ {
		p := float64(i) / float64(n)
		s := minJerk(p)
		// quadratic bezier at parameter s
		bx := (1-s)*(1-s)*x0 + 2*(1-s)*s*cx + s*s*tx
		by := (1-s)*(1-s)*y0 + 2*(1-s)*s*cy + s*s*ty
		bx += b.rng.NormFloat64() * 0.6 // micro-tremor
		by += b.rng.NormFloat64() * 0.6
		bx = clampf(bx, 0, float64(b.w))
		by = clampf(by, 0, float64(b.h))
		b.tMs += int(float64(mt)/float64(n)) + b.rng.Intn(3)
		b.append(1, bx, by, "")
	}
	b.x, b.y = tx, ty
}

// click appends a down→up→click triple at the current point with human press duration.
func (b *Behavior) click() {
	x, y := b.x, b.y
	b.append(3, x, y, "1345")
	b.tMs += 40 + b.rng.Intn(70) // press-hold
	b.append(4, x, y, "1345")
	b.tMs += 1 + b.rng.Intn(3)
	b.append(2, x, y, "1345")
}

func (b *Behavior) append(typ int, x, y float64, extra string) {
	b.events = append(b.events, ptrEvent{seq: b.seq, typ: typ, t: b.tMs, x: int(x + 0.5), y: int(y + 0.5), extra: extra})
	b.seq++
}

// Advance grows the trajectory until the latest event reaches ~toElapsedMs (ms since the session anchor),
// interleaving moves toward fresh targets with occasional clicks + dwell pauses. Call once per POST with
// toElapsedMs = postTime - anchor; the event list accumulates across POSTs (the progression Akamai expects).
func (b *Behavior) Advance(toElapsedMs int) {
	guard := 0
	for b.tMs < toElapsedMs && guard < 4000 {
		guard++
		b.pickTarget()
		b.moveTo(b.tx, b.ty)
		switch {
		case b.rng.Float64() < 0.18:
			b.click()
		case b.rng.Float64() < 0.30:
			b.tMs += 120 + b.rng.Intn(600) // dwell/read pause
		}
	}
}

// MouseStream serializes the accumulated events as "seq,type,t,x,y[,extra];...".
func (b *Behavior) MouseStream() string {
	var sb strings.Builder
	for _, e := range b.events {
		sb.WriteString(strconv.Itoa(e.seq))
		sb.WriteByte(',')
		sb.WriteString(strconv.Itoa(e.typ))
		sb.WriteByte(',')
		sb.WriteString(strconv.Itoa(e.t))
		sb.WriteByte(',')
		sb.WriteString(strconv.Itoa(e.x))
		sb.WriteByte(',')
		sb.WriteString(strconv.Itoa(e.y))
		if e.extra != "" {
			sb.WriteByte(',')
			sb.WriteString(e.extra)
		}
		sb.WriteByte(';')
	}
	return sb.String()
}

// EventCount / Seq expose progression state for counters (mevl length, ext/seq) the context advances.
func (b *Behavior) EventCount() int { return len(b.events) }
func (b *Behavior) Seq() int        { return b.seq }
