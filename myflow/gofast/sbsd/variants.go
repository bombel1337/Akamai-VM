package sbsd

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Variants are the diagnostic bodies of the A/B experiment that finds WHAT akamai rejects in a body made from a stored
// template. Each starts from B, a live body bypass.fast just made for the very request, and changes one thing. bm_s is
// the per-POST verdict: its length is 1128 (www) / 1132 (accounts) after an accepted body and 1120 / 1124 — with no
// bm_s at all on the `?t=` POST and `bm_sc=3` — after a rejected one (flow/daa/dee.har vs pa/aap/apa/aad.har).
//
//	V0  B unchanged                                      control: must be accepted, or the experiment is broken
//	V1  B with the tid's random tail replaced            is the tid a one-time token?
//	V2  the TEMPLATE's signals, B's times, tid and perf  does the profile (values) have to come from this very call?
//	V3  B passed through the time/tid mutation (Fresh)   does our time handling by itself break an accepted body?
//	V4  V2 + the request's page URL in the page-URL signal   is it the page URL?
//	V5  V2 with the TEMPLATE's perf (live times kept)        must perf agree with the times?
//	V6  V2 with a tid whose time prefix is "now"             must the tid time agree with the epoch?
//	V7  V2 with OUR epoch/Date placement (perf-aware)        is our time placement itself what fails?
//
// 22a.har (V0..V7, one flow pair): every body built on a LIVE profile was accepted (V0, V1, V3 — V3 is the live body through the
// new perf-aware time placement, so the time handling is fine), while four of five built on the stored TEMPLATE's profile were
// not (V2, V5, V6, V7; V4 was). Same content class, different outcome: the template's profile itself — used again and again from
// one IP — looks like what gets refused. V8-V12 find which part of it:
//
//	V8   live body with the template's HASH fields (canvas/audio-like digests and number lists)
//	V9   live body with the template's GPU strings
//	V10  live body with the template's HARDWARE values (cores, memory, screen, pixel ratio)
//	V11  live body with the template's UA / version / brand values
//	V12  V2 with the hash fields replaced by fresh random ones of the same shape
const VariantCount = 10 // entries of VariantOrder (level 10); the lab (level 11) uses FirstPostOrder

// VariantOrder is the order a server cycles through the variants in: the informative ones first, since a flow has only 4-5 SBSD posts.
var VariantOrder = [VariantCount]int{0, 2, 8, 9, 10, 11, 12, 2, 3, 0}

// Variant builds variant k of B (a decoded first post) against a template.
func Variant(k int, live, template *FirstPost, pageURL string, now time.Time, rng *rand.Rand) (*FirstPost, string, error) {
	v2 := func() *FirstPost {
		m := template.clone()
		byKey := map[string]json.RawMessage{}
		for _, kv := range live.Signals {
			byKey[kv.Key] = kv.Raw
		}
		for i, kv := range m.Signals {
			if lv, ok := byKey[kv.Key]; ok && (isTimeShaped(lv) || isTimeShaped(kv.Raw)) {
				m.Signals[i].Raw = lv
			}
		}
		m.Tid, m.Perf, m.Ver = live.Tid, live.Perf, live.Ver
		return m
	}
	switch k {
	case 0:
		return live.clone(), "V0 live bypass body unchanged", nil
	case 1:
		m := live.clone()
		m.Tid = tidFromEpochPrefix(live.Tid, rng)
		return m, "V1 live body, tid tail replaced", nil
	case 2:
		return v2(), "V2 template signals + live times/tid/perf", nil
	case 3:
		m, err := live.Mutate(LevelFresh, now, rng, nil)
		return m, "V3 live body through our time/tid mutation", err
	case 4:
		m := v2()
		m.setPageURL(pageURL)
		return m, "V4 V2 + request page URL", nil
	case 5:
		m := v2()
		m.Perf = template.Perf
		return m, "V5 V2 with template perf", nil
	case 6:
		m := v2()
		m.Tid = NewTid(now, rng)
		return m, "V6 V2 with tid time = now", nil
	case 8, 9, 10, 11:
		m := live.clone()
		want := map[int]int{8: groupHash, 9: groupGPU, 10: groupHardware, 11: groupUA}[k]
		tv := map[string]json.RawMessage{}
		for _, kv := range template.Signals {
			tv[kv.Key] = kv.Raw
		}
		n := 0
		for i, kv := range m.Signals {
			if t, ok := tv[kv.Key]; ok && string(t) != string(kv.Raw) && groupOf(t) == want {
				m.Signals[i].Raw = t
				n++
			}
		}
		return m, fmt.Sprintf("V%d live body + template %s fields (%d)", k, groupName[want], n), nil
	case 12:
		m := v2()
		n := 0
		for i, kv := range m.Signals {
			if groupOf(kv.Raw) == groupHash && !isTimeShaped(kv.Raw) {
				m.Signals[i].Raw = randomLike(kv.Raw, rng)
				n++
			}
		}
		return m, fmt.Sprintf("V12 V2 with %d hash fields randomised", n), nil
	case 17: // a live body that bypass made for ANOTHER session of the same page type (the caller swaps live), page URL set to this page
		m := live.clone()
		m.setPageURL(pageURL)
		return m, "X1 live body made for the PREVIOUS session, re-encoded for this one", nil
	case 19:
		return live.clone(), "X6 live body made with THIS session's inputs except sbsd_o = the previous session's", nil
	case 20:
		return live.clone(), "X7 live body made with THIS session's inputs except v = the previous session's", nil
	case 18: // the caller delays the answer; the body is the live one
		return live.clone(), "X3 live body of this session, answered 3 s late", nil
	case 13: // tid tail only
		m := live.clone()
		m.Tid = tidFromEpochPrefix(live.Tid, rng)
		return m, "F13 live body, only the tid tail replaced", nil
	case 14: // times shifted by exactly 2 s, every relation kept
		m := live.clone()
		m.Signals = shiftTimes(live.Signals, 2000)
		if tidMs, err := strconv.ParseInt(live.Tid[:8], 36, 64); err == nil {
			m.Tid = strconv.FormatInt(tidMs+2000, 36) + live.Tid[8:]
		}
		return m, "F14 live body, all times +2 s", nil
	case 15: // one tiny content change
		m := live.clone()
		if p, err := strconv.Atoi(string(live.Perf)); err == nil {
			m.Perf = json.RawMessage(strconv.Itoa(p + 1))
		}
		return m, "F15 live body, perf + 1 ms", nil
	case 16: // one benign hardware-like value
		m := live.clone()
		for i, kv := range m.Signals {
			if groupOf(kv.Raw) == groupHardware {
				var s string
				if json.Unmarshal(kv.Raw, &s) == nil {
					if n, err := strconv.Atoi(s); err == nil {
						m.Signals[i].Raw = JSString(strconv.Itoa(n + 1))
						return m, "F16 live body, one hardware value " + kv.Key + " +1", nil
					}
				}
			}
		}
		return m, "F16 live body (no hardware value found)", nil
	case 7:
		m := v2()
		anchor, off := tidAnchor(live)
		m.Signals = refreshTimes(m.Signals, now.UnixMilli()-perfMs(m)-postLatencyMs, anchor)
		for _, kv := range m.Signals {
			var s string
			if kv.Key == anchor && json.Unmarshal(kv.Raw, &s) == nil {
				if e, err := strconv.ParseInt(s, 10, 64); err == nil {
					m.Tid = tidFromEpoch(e+off, rng)
				}
			}
		}
		return m, "V7 V2 with our epoch/Date placement", nil
	}
	return nil, "", fmt.Errorf("sbsd: no variant %d", k)
}

// shiftTimes moves every epoch by ms and every Date string by the whole seconds that moves the anchor second by, keeping each
// epoch-to-Date relation (ms must be a multiple of 1000 for that to be exact).
func shiftTimes(signals []KV, ms int64) []KV {
	out := make([]KV, len(signals))
	for i, kv := range signals {
		out[i] = kv
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil {
			continue
		}
		if epochMs.MatchString(s) {
			n, _ := strconv.ParseInt(s, 10, 64)
			out[i].Raw = JSString(strconv.FormatInt(n+ms, 10))
		} else if m := jsDate.FindStringSubmatch(s); m != nil {
			if t, err := time.Parse(jsLayout, m[1]+" "+m[2]); err == nil {
				moved := t.Add(time.Duration(ms) * time.Millisecond)
				out[i].Raw = JSString(moved.Format(jsLayout[:len(jsLayout)-len(" -0700")]) + " GMT" + m[2] + m[3])
			}
		}
	}
	return out
}

// FirstPostOrder is the order the "first post lab" (level 11) tries variants in: one per NEW session, since only the first POST of a
// session is judged (a3.har, 22a.har: every unmodified live first post was accepted, every modified one refused; later posts follow the
// first, except a live body, which is accepted whatever came before).
var FirstPostOrder = []int{0, 15, 16, 13, 14, 2}

// BindingOrder is the order of the binding lab (level 12), again one variant per new session: V0 twice (and it records the session
// inputs), then X1 (a live body made for the previous session of the page type) twice, then X3 (the live body, 3 s late) twice.
var BindingOrder = []int{0, 0, 17, 17, 18, 18}

// InputsOrder is the order of the inputs lab (level 13): which of the provider's inputs binds a body to its session — sbsd_o (X6) or the
// script URL's v (X7)? Each is the live body of THIS session made with that one input taken from the previous session of the page type.
var InputsOrder = []int{0, 0, 19, 19, 20, 20}

// tidFromEpochPrefix keeps the first 8 characters (the time) of a tid and draws a new random tail.
func tidFromEpochPrefix(tid string, rng *rand.Rand) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	if len(tid) < 8 {
		return tid
	}
	b := []byte(tid[:8])
	for len(b) < len(tid) {
		b = append(b, digits[rng.Intn(36)])
	}
	return string(b)
}

const (
	groupOther = iota
	groupGPU
	groupHash
	groupHardware
	groupUA
)

var groupName = map[int]string{groupGPU: "GPU", groupHash: "hash", groupHardware: "hardware", groupUA: "UA"}

var (
	reHexLong = regexp.MustCompile(`^[0-9a-f]{24,}$`)
	reBigInt  = regexp.MustCompile(`^-?[0-9]{5,}$`)
	reNumList = regexp.MustCompile(`^-?[0-9]+([|,]-?[0-9]+){2,}$`)
	reSmall   = regexp.MustCompile(`^[0-9]{1,4}(.[0-9]+)?$`)
	reShortCS = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{1,2}){1,3}$`)
)

// groupOf sorts a signal value by what kind of fingerprint datum it looks like; the names change every build, the shapes do not.
func groupOf(raw json.RawMessage) int {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return groupOther
	}
	switch {
	case strings.Contains(s, "ANGLE (") || strings.Contains(s, "Google Inc. ("):
		return groupGPU
	case strings.Contains(s, "154.") || strings.Contains(s, "brand"):
		return groupUA
	case reHexLong.MatchString(s) || reBigInt.MatchString(s) || reNumList.MatchString(s):
		return groupHash
	case reSmall.MatchString(s) || reShortCS.MatchString(s):
		return groupHardware
	}
	return groupOther
}

// randomLike makes a value of the same shape: digits stay digits, hex letters stay hex letters, separators stay.
func randomLike(raw json.RawMessage, rng *rand.Rand) json.RawMessage {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return raw
	}
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= '0' && c <= '9':
			b[i] = byte('0' + rng.Intn(10))
		case c >= 'a' && c <= 'f':
			b[i] = byte('a' + rng.Intn(6))
		}
	}
	if len(b) > 0 && b[0] == '0' && len(b) > 1 && reBigInt.MatchString(string(b)) {
		b[0] = '1'
	}
	return JSString(string(b))
}
