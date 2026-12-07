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
)

// device.go — the "device" rung (Plan v4, gap 1): a level-1 body whose device is drawn fresh for every session, the way
// bypass.fast's bodies are (14 different GPUs in 14 bodies, flow.har), instead of the one device of the stored template
// that every level-1 session repeats. Hypothesis under test: the edge refuses a hard-challenge body whose device it has
// already seen in another session (every refused case so far reused one: level 1, X1, V2, V9).
//
// Several values sit in more than one signal of a body (flow.har, all 14 bodies: GPU renderer x4, GPU vendor x4, the
// Chrome full version x2 plus inside the brand lists, cores x2, memory x2, OS version x2, Date x2). A value is therefore
// replaced EVERYWHERE it occurs — the 10-01 lab's "one hardware value +1" broke such a pair and was refused.
//
// Donors are the real first posts the store holds (every build's per-page templates are bypass bodies). Names differ per
// build, so values are recognised by shape, as in variants.go. Changed per session:
//   - the GPU: renderer, vendor and the 64-hex signal that goes with them (KV506 in f2cc), from ONE donor;
//   - the 64-hex-NN-NN signal (KV141), from another donor (it repeats across GPUs in bypass's bodies);
//   - the JS heap string (KV165, "limit,total,used,n"), from another donor;
//   - the pipe list of 6-digit numbers (KV179): fresh random, 2..15 entries, like bypass's;
//   - the Chrome full version (patch level), from a donor of the same major, in every signal that carries it.
// Kept from the template: screen, cores, memory, OS version (no shape tells them apart across builds yet) and the two
// signals that are NaN under the node oracle (KV255/KV650; which ones they are in another build is not known).

var (
	reANGLE    = regexp.MustCompile(`^ANGLE \(`)
	reVendor   = regexp.MustCompile(`^Google Inc\. \(`)
	reHex64    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reHex64NN  = regexp.MustCompile(`^[0-9a-f]{64}-[0-9]+-[0-9]+$`)
	reHeap     = regexp.MustCompile(`^[0-9]{9,11},[0-9]+,[0-9]+,[0-9]+$`)
	rePipe6    = regexp.MustCompile(`^[0-9]{6}(\|[0-9]{6})+$`)
	reFullVer  = regexp.MustCompile(`^([0-9]{2,3})\.0\.[0-9]+\.[0-9]+$`)
	errNoDonor = errors.New("sbsd: no donor device in the store")
	// ErrEncodedDevice: the device rung recognises values by shape, and an encoding build (d7b9 on) sends its device
	// values shifted, so none has a shape it knows (73b9: 0 renderers, 0 vendors). Level 1 serves such builds.
	ErrEncodedDevice = errors.New("sbsd: the device rung does not read an encoding build's values")
)

// EncodesValues reports whether the message's device values are encoded: its user agent reads as one only under a
// shift of encAlphabet.
func (f *FirstPost) EncodesValues() bool {
	for _, kv := range f.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil || len(s) < 40 {
			continue
		}
		if strings.HasPrefix(s, "Mozilla/5.0 (") {
			return false
		}
		for k := 1; k < len(encAlphabet); k++ {
			if strings.HasPrefix(shiftAlpha(s, -k), "Mozilla/5.0 (") {
				return true
			}
		}
	}
	return false
}

// gpuDonor is one real GPU: the three values travel together.
type gpuDonor struct{ renderer, vendor, hex string }

// DevicePool holds the device values of real first posts, by shape.
type DevicePool struct {
	gpus     []gpuDonor
	hexNN    []string
	heaps    []string
	fullVers []string
}

// NewDevicePool collects donor values from decoded first posts (a build's Base / Bases). A post contributes a GPU only
// when it has exactly one renderer, one vendor and one 64-hex value, so the three are known to belong together.
func NewDevicePool(plains []string) *DevicePool {
	p := &DevicePool{}
	seen := map[string]bool{}
	add := func(list *[]string, kind, v string) {
		if v != "" && !seen[kind+v] {
			seen[kind+v] = true
			*list = append(*list, v)
		}
	}
	for _, plain := range plains {
		fp, err := ParseFirstPost(plain)
		if err != nil {
			continue
		}
		vals := distinctByShape(fp)
		if len(vals[reANGLE]) == 1 && len(vals[reVendor]) == 1 && len(vals[reHex64]) == 1 {
			g := gpuDonor{vals[reANGLE][0], vals[reVendor][0], vals[reHex64][0]}
			if k := "gpu" + g.renderer + g.hex; !seen[k] {
				seen[k] = true
				p.gpus = append(p.gpus, g)
			}
		}
		for _, v := range vals[reHex64NN] {
			add(&p.hexNN, "nn", v)
		}
		for _, v := range vals[reHeap] {
			add(&p.heaps, "heap", v)
		}
		for _, v := range vals[reFullVer] {
			add(&p.fullVers, "ver", v)
		}
	}
	return p
}

// Size reports the number of distinct GPUs, the pool's main dimension.
func (p *DevicePool) Size() int { return len(p.gpus) }

// distinctByShape lists the distinct string values of a post's signals per shape.
func distinctByShape(fp *FirstPost) map[*regexp.Regexp][]string {
	out := map[*regexp.Regexp][]string{}
	for _, kv := range fp.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil {
			continue
		}
		for _, re := range []*regexp.Regexp{reANGLE, reVendor, reHex64, reHex64NN, reHeap, rePipe6, reFullVer} {
			if re.MatchString(s) && !containsStr(out[re], s) {
				out[re] = append(out[re], s)
			}
		}
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// pickOther draws a value from list that differs from not, when one exists.
func pickOther(list []string, not string, rng *rand.Rand) string {
	var cands []string
	for _, v := range list {
		if v != not {
			cands = append(cands, v)
		}
	}
	if len(cands) == 0 {
		return ""
	}
	return cands[rng.Intn(len(cands))]
}

// WithFreshDevice returns a copy of the post with its device values replaced by donors' (see the file comment). It
// fails when the template's GPU values are not one renderer + one vendor + one 64-hex, since then which values go
// together is not known.
func (f *FirstPost) WithFreshDevice(pool *DevicePool, rng *rand.Rand) (*FirstPost, error) {
	if pool == nil || len(pool.gpus) == 0 {
		return nil, errNoDonor
	}
	if f.EncodesValues() {
		return nil, ErrEncodedDevice
	}
	vals := distinctByShape(f)
	if len(vals[reANGLE]) != 1 || len(vals[reVendor]) != 1 || len(vals[reHex64]) != 1 {
		return nil, fmt.Errorf("sbsd: template GPU values are not one renderer/vendor/hash (%d/%d/%d)",
			len(vals[reANGLE]), len(vals[reVendor]), len(vals[reHex64]))
	}
	repl := map[string]string{} // whole-value replacements
	var gs []gpuDonor
	for _, g := range pool.gpus {
		if g.renderer != vals[reANGLE][0] && g.hex != vals[reHex64][0] {
			gs = append(gs, g)
		}
	}
	if len(gs) == 0 {
		return nil, errNoDonor
	}
	g := gs[rng.Intn(len(gs))]
	repl[vals[reANGLE][0]] = g.renderer
	repl[vals[reVendor][0]] = g.vendor
	repl[vals[reHex64][0]] = g.hex
	for _, v := range vals[reHex64NN] {
		if d := pickOther(pool.hexNN, v, rng); d != "" {
			repl[v] = d
		}
	}
	for _, v := range vals[reHeap] {
		if d := pickOther(pool.heaps, v, rng); d != "" {
			repl[v] = d
		}
	}
	for _, v := range vals[rePipe6] {
		n := 2 + rng.Intn(14)
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf("%06d", rng.Intn(1000000))
		}
		repl[v] = strings.Join(parts, "|")
	}
	// the Chrome full version: same major (it must agree with the UA), another patch; replaced inside every value
	var verFrom, verTo string
	if len(vals[reFullVer]) == 1 {
		verFrom = vals[reFullVer][0]
		major := reFullVer.FindStringSubmatch(verFrom)[1]
		var same []string
		for _, v := range pool.fullVers {
			if v != verFrom && reFullVer.FindStringSubmatch(v)[1] == major {
				same = append(same, v)
			}
		}
		if len(same) > 0 {
			verTo = same[rng.Intn(len(same))]
		}
	}

	m := f.clone()
	for i, kv := range m.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil {
			continue
		}
		if to, ok := repl[s]; ok {
			m.Signals[i].Raw = JSString(to)
			continue
		}
		if verTo != "" && strings.Contains(s, verFrom) {
			m.Signals[i].Raw = JSString(strings.ReplaceAll(s, verFrom, verTo))
		}
	}
	return m, nil
}

// BuildBodyDevice is BuildBodyFor at level 1 with a fresh device per call (LevelDevice).
func BuildBodyDevice(b Build, scriptURL, pageURL, ua, acceptLanguage string, now time.Time, rng *rand.Rand, pool *DevicePool) (string, error) {
	return buildBody(b, scriptURL, pageURL, ua, acceptLanguage, func(base *FirstPost) (*FirstPost, error) {
		m, err := base.Mutate(LevelFresh, now, rng, nil)
		if err != nil {
			return nil, err
		}
		return m.WithFreshDevice(pool, rng)
	})
}

// RetimeLiveBody takes a live body of THIS page load (a provider's or a browser's), decodes it under the build's
// constants and puts it through level 1's time and tid placement (LevelLiveRetimed). Its device is untouched, so a
// refusal of it blames our time placement, and an acceptance clears it (the 10-01 test of this, V3, ran with the times
// taken ~1 s before arrival: a defect fixed since).
//
// shiftMs, when not nil, replaces the placement with a fixed move of every time by that many ms (Date strings by the
// seconds the epoch's second moves, the tid's time prefix with the epoch): 0 re-encodes the live body untouched (the
// control), a negative value makes it older. moved reports how far the epoch moved, for the log.
func RetimeLiveBody(b Build, scriptURL, liveBody string, now time.Time, rng *rand.Rand, shiftMs *int64) (body string, moved int64, err error) {
	cs, err := CipherSeed(scriptURL)
	if err != nil {
		return "", 0, err
	}
	plain, err := Decode(liveBody, cs, b.Constants.TransposeSeed)
	if err != nil {
		return "", 0, fmt.Errorf("sbsd: the live body does not decode under build %s: %w", b.ID, err)
	}
	live, err := ParseFirstPost(plain)
	if err != nil {
		return "", 0, err
	}
	anchor, offset := tidAnchor(live)
	epochOf := func(f *FirstPost) int64 {
		for _, kv := range f.Signals {
			var s string
			if (anchor == "" || kv.Key == anchor) && json.Unmarshal(kv.Raw, &s) == nil && epochMs.MatchString(s) {
				n, _ := strconv.ParseInt(s, 10, 64)
				return n
			}
		}
		return 0
	}
	var m *FirstPost
	switch {
	case shiftMs != nil && *shiftMs == 0:
		m = live
	case shiftMs != nil:
		m = live.clone()
		target := epochOf(live) + *shiftMs
		m.Signals = refreshTimes(m.Signals, target, anchor)
		if anchor != "" {
			m.Tid = tidFromEpoch(target+offset, rng)
		}
	default:
		if m, err = live.Mutate(LevelFresh, now, rng, nil); err != nil {
			return "", 0, err
		}
	}
	msg := m.Marshal()
	if !b.Settled() && pieceCount(msg) != pieceCount(plain) {
		return "", 0, &AmbiguousSeedError{Build: b.ID}
	}
	return Encode(msg, cs, b.Constants.TransposeSeed), epochOf(m) - epochOf(live), nil
}

// PoolFromStore gathers donors from every template the store holds.
func PoolFromStore(st *Store) *DevicePool {
	st.mu.Lock()
	var plains []string
	for _, b := range st.m {
		if b.Base != "" {
			plains = append(plains, b.Base)
		}
		for _, p := range b.Bases {
			plains = append(plains, p)
		}
	}
	st.mu.Unlock()
	return NewDevicePool(plains)
}
