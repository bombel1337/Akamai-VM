package sbsd

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// FirstPost is the first SBSD message, `{"ver","signals","perf","s":"f","tid"}`, with the signals kept in the
// order the script emitted them. Parse then Marshal reproduces a real message byte for byte
// (TestFirstPostRoundTrips), which is what makes a mutation of it a faithful mutation.
type FirstPost struct {
	Ver     string
	Signals []KV
	Perf    json.RawMessage
	S       string
	Tid     string
}

// ParseFirstPost reads a first-post message.
func ParseFirstPost(plain string) (*FirstPost, error) {
	sh, err := CheckShape(plain)
	if err != nil {
		return nil, err
	}
	if !sh.First {
		return nil, errors.New("sbsd: not a first-post message (s != f)")
	}
	kvs, err := ParseOrdered(plain)
	if err != nil {
		return nil, err
	}
	fp := &FirstPost{}
	for _, kv := range kvs {
		switch kv.Key {
		case "ver":
			json.Unmarshal(kv.Raw, &fp.Ver)
		case "signals":
			if fp.Signals, err = ParseOrdered(string(kv.Raw)); err != nil {
				return nil, err
			}
		case "perf":
			fp.Perf = kv.Raw
		case "s":
			json.Unmarshal(kv.Raw, &fp.S)
		case "tid":
			json.Unmarshal(kv.Raw, &fp.Tid)
		}
	}
	return fp, nil
}

// Marshal writes the message in the script's own key order.
func (f *FirstPost) Marshal() string {
	return MarshalOrdered([]KV{
		{"ver", JSString(f.Ver)},
		{"signals", json.RawMessage(MarshalOrdered(f.Signals))},
		{"perf", f.Perf},
		{"s", JSString(f.S)},
		{"tid", JSString(f.Tid)},
	})
}

func (f *FirstPost) clone() *FirstPost {
	c := *f
	c.Signals = append([]KV(nil), f.Signals...)
	return &c
}

// ---- the strictness ladder ----------------------------------------------------------------------------------

// Level names one rung of the strictness ladder: how much a message differs from a real one. The question the
// ladder answers is how much of a message akamai actually checks, because that decides how much of the 120
// signals has to be reproduced faithfully.
type Level int

const (
	// LevelReplay is the real message unchanged — stale timestamps and all. Control for "is a body accepted at
	// all when only the cipher seed is new", and for whether staleness alone is rejected.
	LevelReplay Level = 0
	// LevelFresh has a new tid and every time-shaped value moved to now. What a faithful generator would send.
	LevelFresh Level = 1
	// LevelFewer is LevelFresh with about a third of the signals removed: does akamai require them all?
	LevelFewer Level = 2
	// LevelScrambled keeps every name but replaces each VALUE with a random one of the same shape.
	LevelScrambled Level = 3
	// LevelRenamed keeps the values but gives them another build's names, in order.
	LevelRenamed Level = 4
	// LevelDevice is LevelFresh with a fresh device per call from the store's donors (device.go, BuildBodyDevice).
	LevelDevice Level = 5
	// LevelLiveRetimed is a provider's live body for this page load through LevelFresh's time and tid placement
	// (RetimeLiveBody): tests our time placement alone. Needs a provider call per body; research only.
	LevelLiveRetimed Level = 6
)

func (l Level) String() string {
	names := [...]string{"replay", "fresh", "fewer", "scrambled", "renamed", "device", "live_retimed"}
	if l < 0 || int(l) >= len(names) {
		return "level" + strconv.Itoa(int(l))
	}
	return names[l]
}

// Mutate returns a copy of the message at the given rung. now is the time it should claim; otherKeys are
// another build's signal names (LevelRenamed only). Deterministic for a given rng.
func (f *FirstPost) Mutate(level Level, now time.Time, rng *rand.Rand, otherKeys []string) (*FirstPost, error) {
	m := f.clone()
	if level == LevelReplay {
		return m, nil
	}
	anchor, offset := tidAnchor(f)
	// In a real body arrival - epoch - perf is a constant (age - perf = 27876..27878 ms across 14 bodies in flow.har, 27849..27856
	// in dee.har, the PC's 27.8 s clock error included): perf is how long before the end of the body the epoch was taken. A body
	// stamped "now" with perf=250 claims to be both brand new and 250 ms old. So the epoch is placed perf ms (and the hop to the
	// edge) before now.
	m.Signals = refreshTimes(m.Signals, now.UnixMilli()-perfMs(f)-postLatencyMs, anchor)
	m.Tid = NewTid(now, rng)
	if anchor != "" {
		// the tid's time prefix is the SAME instant as an epoch signal (every real body: 14/14 in flow.har), so after
		// the signals moved the tid must follow that signal, not the wall clock
		for _, kv := range m.Signals {
			var s string
			if kv.Key == anchor && json.Unmarshal(kv.Raw, &s) == nil {
				if v, err := strconv.ParseInt(s, 10, 64); err == nil {
					m.Tid = tidFromEpoch(v+offset, rng)
				}
			}
		}
	}

	switch level {
	case LevelFresh:
	case LevelFewer:
		keep := make([]KV, 0, len(m.Signals))
		for i, kv := range m.Signals {
			if i%3 != 1 { // drop every third one, spread across the whole object
				keep = append(keep, kv)
			}
		}
		m.Signals = keep
	case LevelScrambled:
		for i, kv := range m.Signals {
			if isTimeShaped(kv.Raw) { // the tid and the dates are tied to these; scrambling them would test something else
				continue
			}
			m.Signals[i].Raw = scrambleValue(kv.Raw, rng)
		}
	case LevelRenamed:
		if len(otherKeys) < len(m.Signals) {
			return nil, fmt.Errorf("sbsd: renaming needs %d other names, got %d", len(m.Signals), len(otherKeys))
		}
		for i := range m.Signals {
			m.Signals[i].Key = otherKeys[i]
		}
	default:
		return nil, fmt.Errorf("sbsd: unknown level %d", level)
	}
	return m, nil
}

// setPageURL replaces the one signal whose value is an http(s) URL with the page the script now runs on. With zero or
// several URL-valued signals it does nothing.
func (f *FirstPost) setPageURL(page string) {
	idx := -1
	for i, kv := range f.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) == nil && (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) {
			if idx >= 0 {
				return
			}
			idx = i
		}
	}
	if idx >= 0 {
		f.Signals[idx].Raw = JSString(page)
	}
}

// isTimeShaped reports whether a value is a 13-digit epoch in ms or a JavaScript Date string.
func isTimeShaped(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && (epochMs.MatchString(s) || jsDate.MatchString(s))
}

// tidAnchor finds the epoch signal a message's tid is tied to and the tid's offset from it in ms. The tid opens
// with the base-36 time of its creation; that is the epoch signal exactly in bypass.fast's bodies (14/14 in
// flow.har) and the epoch plus `perf` ms in a real browser (341 ms after it with perf=340). Anything within a few
// seconds counts. Returns "" when no epoch signal is that close.
func tidAnchor(f *FirstPost) (key string, offset int64) {
	if len(f.Tid) < 8 {
		return "", 0
	}
	tidMs, err := strconv.ParseInt(f.Tid[:8], 36, 64)
	if err != nil {
		return "", 0
	}
	best := int64(5001)
	for _, kv := range f.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil || !epochMs.MatchString(s) {
			continue
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			continue
		}
		d := tidMs - v
		if d < 0 {
			d = -d
		}
		if d < best {
			best, key, offset = d, kv.Key, tidMs-v
		}
	}
	return key, offset
}

// tidFromEpoch is NewTid for a given instant in milliseconds.
func tidFromEpoch(ms int64, rng *rand.Rand) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	var b strings.Builder
	b.WriteString(strconv.FormatInt(ms, 36))
	for b.Len() < 19 {
		b.WriteByte(digits[rng.Intn(36)])
	}
	return b.String()
}

// NewTid makes a transaction id in the script's shape: the current time in base 36 followed by random base-36
// digits, 19 characters (`mumqdk4typg2rg7fsvd`, `mumv8yj5x67x6t0bpcv` in the real captures).
func NewTid(now time.Time, rng *rand.Rand) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	t := strconv.FormatInt(now.UnixMilli(), 36)
	var b strings.Builder
	b.WriteString(t)
	for b.Len() < 19 {
		b.WriteByte(digits[rng.Intn(36)])
	}
	return b.String()
}

var (
	epochMs  = regexp.MustCompile(`^1[0-9]{12}$`)
	jsDate   = regexp.MustCompile(`^([A-Z][a-z]{2} [A-Z][a-z]{2} [0-9]{2} [0-9]{4} [0-9]{2}:[0-9]{2}:[0-9]{2}) GMT([+-][0-9]{4})( \(.*\))?$`)
	jsLayout = "Mon Jan 02 2006 15:04:05 -0700"
)

// refreshTimes moves every time-shaped value so that the ANCHOR epoch lands on target (ms), keeping the values' offsets from
// one another. A value is time-shaped by what it LOOKS like — a 13-digit epoch in milliseconds, or a JavaScript Date string —
// because the names that carry them change with every build. The anchor is the epoch signal the tid is tied to, else the
// first epoch signal.
//
// Epochs move by the exact millisecond delta. Date strings have second resolution and in every real body a Date's second is
// the floor of the epoch's (both come from one Date.now()), so they move by the number of WHOLE SECONDS the anchor epoch's
// second moved by — which keeps every such relation (A/B experiment 2026-10-01: a live body through a plain millisecond shift
// of both was rejected where the same body unchanged was accepted).
func refreshTimes(signals []KV, target int64, anchorKey string) []KV {
	str := func(raw json.RawMessage) (string, bool) {
		var s string
		return s, json.Unmarshal(raw, &s) == nil
	}
	var e0 int64
	for _, kv := range signals {
		if s, ok := str(kv.Raw); ok && epochMs.MatchString(s) && (anchorKey == "" || kv.Key == anchorKey) {
			e0, _ = strconv.ParseInt(s, 10, 64)
			break
		}
	}
	if e0 == 0 {
		return signals // no epoch to anchor on: leave the times alone rather than invent a relation
	}
	delta := target - e0
	floorDiv := func(a, b int64) int64 {
		q := a / b
		if a%b != 0 && (a < 0) != (b < 0) {
			q--
		}
		return q
	}
	secShift := floorDiv(e0+delta, 1000) - floorDiv(e0, 1000)
	out := make([]KV, len(signals))
	for i, kv := range signals {
		out[i] = kv
		s, ok := str(kv.Raw)
		if !ok {
			continue
		}
		if epochMs.MatchString(s) {
			n, _ := strconv.ParseInt(s, 10, 64)
			out[i].Raw = JSString(strconv.FormatInt(n+delta, 10))
		} else if moved, ok := moveDate(s, secShift); ok {
			out[i].Raw = JSString(moved)
		} else if k, plain := unshiftDate(s); k != 0 {
			// an encoding build's Date string (static v2): moved as plain text, then encoded again by the same shift
			if moved, ok := moveDate(plain, secShift); ok {
				out[i].Raw = JSString(shiftAlpha(moved, k))
			}
		}
	}
	return out
}

// moveDate moves a JavaScript Date string by secs seconds. A Europe/Warsaw date follows the clock change, so a
// summer donor's "GMT+0200 (… Summer Time)" stamped in winter reads "GMT+0100 (… Standard Time)" as Chrome's does.
func moveDate(s string, secs int64) (string, bool) {
	m := jsDate.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	t, err := time.Parse(jsLayout, m[1]+" "+m[2])
	if err != nil {
		return "", false
	}
	return sensor.DateLike(s, t.Add(time.Duration(secs)*time.Second))
}

// encAlphabet is the alphabet the encoding builds shift device values in (PLAN.md "The value encoding";
// sbsdstatic.js valueEncoders): a character in it moves k places, any other character is unchanged.
const encAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890([.:{'"

// shiftAlpha moves every alphabet character of s k places along encAlphabet.
func shiftAlpha(s string, k int) string {
	n := len(encAlphabet)
	var b strings.Builder
	for _, r := range s {
		if i := strings.IndexRune(encAlphabet, r); i >= 0 {
			b.WriteByte(encAlphabet[((i+k)%n+n)%n])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unshiftDate finds the shift k under which an encoded value is a Date string, and returns k and the plain date
// (0 and "" when there is none). The spaces and the offset's sign are not in the alphabet, so they stay where a
// Date string has them; that rules out almost every value before any decoding is tried.
func unshiftDate(s string) (int, string) {
	if len(s) < 33 || s[3] != ' ' || s[7] != ' ' || s[10] != ' ' || s[15] != ' ' || s[24] != ' ' ||
		(s[28] != '+' && s[28] != '-') {
		return 0, ""
	}
	for k := 1; k < len(encAlphabet); k++ {
		plain := shiftAlpha(s, -k)
		if m := jsDate.FindStringSubmatch(plain); m != nil {
			if _, err := time.Parse(jsLayout, m[1]+" "+m[2]); err == nil {
				return k, plain
			}
		}
	}
	return 0, ""
}

// postLatencyMs is how much older than the instant a body is made the body is when it reaches the edge, beyond perf: in the real
// bodies (flow.har, dee.har) arrival minus the epoch minus perf is a constant 70-100 ms; our own hop from this server through the
// client to the edge takes about 40 ms (apa.har), so the body is made 40 ms before "now".
const postLatencyMs = 40

// perfMs reads the message's perf value, the milliseconds between its epoch and the moment the body was finished.
func perfMs(f *FirstPost) int64 {
	var n float64
	if json.Unmarshal(f.Perf, &n) == nil && n > 0 && n < 5000 {
		return int64(n)
	}
	return 250
}

// scrambleValue replaces a value with a random one of the same JSON type and about the same length, so the
// message keeps its size, its comma layout and its types while carrying no real information.
func scrambleValue(raw json.RawMessage, rng *rand.Rand) json.RawMessage {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	var s string
	if json.Unmarshal(raw, &s) == nil {
		b := make([]byte, len(s))
		for i := range b {
			if s[i] == ',' { // the transpose splits on commas: keep the message's piece count
				b[i] = ','
				continue
			}
			b[i] = digits[rng.Intn(36)]
		}
		return JSString(string(b))
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return raw
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return json.RawMessage(strconv.Itoa(rng.Intn(1000)))
	}
	return raw // arrays / objects / booleans: leave the structure alone
}
