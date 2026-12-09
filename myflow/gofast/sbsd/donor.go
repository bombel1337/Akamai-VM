package sbsd

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// donor.go — a real device on every body (10-31). Every level-1 body of a build carried its template's ONE device on
// every session: runs\vt-ab1031, 10 sessions, accounts all "RTX 5060 Ti" with the same heap string, hash and 6-digit
// list, www all "Intel UHD 0x4628" with a 2-entry list — while bypass.fast's bodies drew a new device on every post
// (even two posts of one page load differ). BuildBodyRotated copies, per body, the device of one real bypass body
// (device_pool.json, harvested with `gofast sbsd devices`), draws a Chrome patch build, and sends the connection's
// rtt as Chrome and our own sensor do (-1; the templates carried their donor's 0).
//
// Names differ per build, so a value's role is recognised by its shape, as in device.go; unlike device.go this also
// reads an encoding build (d7b9 on), whose values are shifted in encAlphabet (the page's copy at one shift, the
// worker's at another): a value is read under every shift, and a role is taken only when exactly one shift gives
// its shape. The replacement goes back under that same shift, with the template's own list separator.
//
// Roles (one value each per real body; values of a role that most bodies share are script constants, not device,
// and are never touched — e.g. the 4-entry 6-digit list "610944|954069|423737|123551" every body of 5a5e sends):
//   - the GPU: WebGL renderer ("ANGLE (…"), vendor ("Google Inc. (…"), and the 64-hex hash that goes with them;
//   - the 64-hex-NN-NN hash; the JS heap ("limit,total,used,n"); the list of 6-digit numbers;
//   - the media-device kinds ("audioinput,videoinput,audiooutput"); the platform version ("19.0.0").
// Screen, cores, memory and dpr are bare numbers with no shape to tell them apart across builds: kept.

//go:embed device_pool.json
var donorPoolRaw []byte

// Device is the device of one real body, plain text, lists split.
type Device struct {
	Renderer string   `json:"renderer"`
	Vendor   string   `json:"vendor"`
	Hash     string   `json:"hash,omitempty"`
	HashNN   string   `json:"hashNN,omitempty"`
	Heap     []string `json:"heap,omitempty"`
	List     []string `json:"list,omitempty"`
	Media    []string `json:"media,omitempty"`
	Platform string   `json:"platform,omitempty"`
	From     string   `json:"from,omitempty"`
}

// DonorPool is the harvested devices plus the role values that are script constants.
type DonorPool struct {
	Devices   []Device `json:"devices"`
	Constants []string `json:"constants,omitempty"` // "<role>=<normalised value>"
}

var embeddedDonors = func() *DonorPool {
	var p DonorPool
	if len(donorPoolRaw) > 0 && json.Unmarshal(donorPoolRaw, &p) == nil {
		return &p
	}
	return &DonorPool{}
}()

// EmbeddedDonors is the pool built into the binary.
func EmbeddedDonors() *DonorPool { return embeddedDonors }

type role string

const (
	roleRenderer role = "renderer"
	roleVendor   role = "vendor"
	roleHash     role = "hash"
	roleHashNN   role = "hashNN"
	roleHeap     role = "heap"
	roleList     role = "list"
	roleMedia    role = "media"
	rolePlatform role = "platform"
	roleNet      role = "net"
)

var (
	reHexLetter = regexp.MustCompile(`[a-f]`)
	rePlatform  = regexp.MustCompile(`^[0-9]{1,2}\.0\.0$`)
	reDigits    = regexp.MustCompile(`^[0-9]+$`)
	mediaKinds  = map[string]bool{"audioinput": true, "audiooutput": true, "videoinput": true}
)

// shaped is one value read in a role: its parts (one for a scalar role), the list separator, the shift it was
// read under.
type shaped struct {
	role  role
	parts []string
	sep   string
	shift int
}

// splitOne splits s on its one separator: a single character outside [0-9a-z] that is the only such character.
// ok is false when s has two different ones. A value with no separator is one part, sep "".
func splitOne(s string, isPart func(string) bool) (parts []string, sep string, ok bool) {
	for _, r := range s {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' {
			continue
		}
		if sep == "" {
			sep = string(r)
		} else if sep != string(r) {
			return nil, "", false
		}
	}
	if sep == "" {
		parts = []string{s}
	} else {
		parts = strings.Split(s, sep)
	}
	for _, p := range parts {
		if !isPart(p) {
			return nil, "", false
		}
	}
	return parts, sep, true
}

// readRole is the role of a plain value, if it has one.
func readRole(p string) (role, []string, string, bool) {
	switch {
	case strings.HasPrefix(p, "ANGLE ("):
		return roleRenderer, []string{p}, "", true
	case strings.HasPrefix(p, "Google Inc. ("):
		return roleVendor, []string{p}, "", true
	case reHex64.MatchString(p) && reHexLetter.MatchString(p):
		return roleHash, []string{p}, "", true
	case reHex64NN.MatchString(p):
		return roleHashNN, []string{p}, "", true
	case rePlatform.MatchString(p):
		return rolePlatform, []string{p}, "", true
	}
	if parts, sep, ok := splitOne(p, func(x string) bool { return reDigits.MatchString(x) }); ok && sep != "" {
		if len(parts) == 4 && len(parts[0]) >= 9 && len(parts[0]) <= 11 {
			return roleHeap, parts, sep, true
		}
		six := true
		for _, x := range parts {
			six = six && len(x) == 6
		}
		if six && len(parts) >= 2 {
			return roleList, parts, sep, true
		}
	}
	if parts, sep, ok := splitOne(p, func(x string) bool { return mediaKinds[x] }); ok {
		return roleMedia, parts, sep, true
	}
	if parts, ok := readNet(p); ok {
		return roleNet, parts, "", true
	}
	return "", nil, "", false
}

// readNet reads the connection signal `["4g",0,"null"]` (the three items in the build's separator).
func readNet(p string) ([]string, bool) {
	if !strings.HasPrefix(p, `["`) || !strings.HasSuffix(p, `"null"]`) {
		return nil, false
	}
	inner := p[2 : len(p)-len(`"null"]`)] // 4g",0,
	q := strings.IndexByte(inner, '"')
	if q < 1 || len(inner) < q+3 {
		return nil, false
	}
	sep := inner[q+1 : q+2]
	if !strings.HasSuffix(inner, sep) {
		return nil, false
	}
	rtt := inner[q+2 : len(inner)-1]
	if rtt == "" || strings.Trim(rtt, "-0123456789") != "" {
		return nil, false
	}
	return []string{inner[:q], sep, rtt}, true
}

// shapeOf reads a signal value in plain text, or (enc: the post is of an encoding build) under every shift; it has
// a role when exactly one shift gives one. A plain build is read unshifted only: a digit list without a 0 or a 1
// ("144853|485235") is digits under a neighbouring shift too.
func shapeOf(raw json.RawMessage, enc bool) (shaped, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" {
		return shaped{}, false
	}
	shifts := 1
	if enc {
		shifts = len(encAlphabet)
	}
	var found []shaped
	for k := 0; k < shifts; k++ {
		if r, parts, sep, ok := readRole(shiftAlpha(s, -k)); ok {
			found = append(found, shaped{r, parts, sep, k})
		}
	}
	if len(found) != 1 {
		return shaped{}, false
	}
	return found[0], true
}

func constKey(r role, parts []string) string { return string(r) + "=" + strings.Join(parts, "|") }

// DeviceOf reads the device of a real first post: each role's value when the post has exactly one (lists
// normalised), skipping values listed in constants. ok is false without a renderer.
func DeviceOf(f *FirstPost, constants map[string]bool) (Device, bool) {
	vals := map[role][][]string{}
	enc := f.EncodesValues()
	for _, kv := range f.Signals {
		sh, ok := shapeOf(kv.Raw, enc)
		if !ok || sh.role == roleNet || constants[constKey(sh.role, sh.parts)] {
			continue
		}
		dup := false
		for _, v := range vals[sh.role] {
			dup = dup || strings.Join(v, "|") == strings.Join(sh.parts, "|")
		}
		if !dup {
			vals[sh.role] = append(vals[sh.role], sh.parts)
		}
	}
	one := func(r role) []string {
		if len(vals[r]) == 1 {
			return vals[r][0]
		}
		return nil
	}
	d := Device{Heap: one(roleHeap), List: one(roleList), Media: one(roleMedia)}
	if v := one(roleRenderer); v != nil {
		d.Renderer = v[0]
	}
	if v := one(roleVendor); v != nil {
		d.Vendor = v[0]
	}
	if v := one(roleHash); v != nil {
		d.Hash = v[0]
	}
	if v := one(roleHashNN); v != nil {
		d.HashNN = v[0]
	}
	if v := one(rolePlatform); v != nil {
		d.Platform = v[0]
	}
	return d, d.Renderer != "" && d.Vendor != ""
}

// RoleValues lists a post's role values as constant keys, one per distinct value, for constant detection.
func RoleValues(f *FirstPost) []string {
	seen := map[string]bool{}
	var out []string
	enc := f.EncodesValues()
	for _, kv := range f.Signals {
		if sh, ok := shapeOf(kv.Raw, enc); ok && sh.role != roleNet {
			if k := constKey(sh.role, sh.parts); !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// NewDonorPoolFrom builds a pool from real first posts: a role value carried by at least half of the posts (and
// by 3 or more) is a constant of the script, the rest is device.
func NewDonorPoolFrom(posts []*FirstPost, from []string) *DonorPool {
	count := map[string]int{}
	for _, f := range posts {
		for _, k := range RoleValues(f) {
			count[k]++
		}
	}
	consts := map[string]bool{}
	p := &DonorPool{}
	for k, n := range count {
		// GPU strings, media kinds and the platform version are device values however common one is (19.0.0 is
		// most Windows 11 machines); a script constant only hides in a hash or number shape
		if r, _, _ := strings.Cut(k, "="); r == string(roleRenderer) || r == string(roleVendor) || r == string(roleMedia) || r == string(rolePlatform) {
			continue
		}
		if n >= 3 && 2*n >= len(posts) {
			consts[k] = true
			p.Constants = append(p.Constants, k)
		}
	}
	sort.Strings(p.Constants)
	seen := map[string]bool{}
	for i, f := range posts {
		d, ok := DeviceOf(f, consts)
		if !ok {
			continue
		}
		if i < len(from) {
			d.From = from[i]
		}
		b, _ := json.Marshal(Device{d.Renderer, d.Vendor, d.Hash, d.HashNN, d.Heap, d.List, d.Media, d.Platform, ""})
		if !seen[string(b)] {
			seen[string(b)] = true
			p.Devices = append(p.Devices, d)
		}
	}
	return p
}

func (p *DonorPool) constSet() map[string]bool {
	m := map[string]bool{}
	for _, k := range p.Constants {
		m[k] = true
	}
	return m
}

// genHeap keeps the device-class memory limit (heap[0], it tracks deviceMemory) and GENERATES the session's
// JS-heap figures fresh: a total, a used below it, and the trailing counter as a multiple of 50 — the shape and
// ranges real Chrome sends (device_pool.json totals ~16-34M, used ~13-28M, n in {0,50,100,…}). Generated, never
// copied, so no real session's heap snapshot is ever replayed.
func genHeap(limit string, rng *rand.Rand) []string {
	total := 15_000_000 + rng.Intn(20_000_000)
	used := int(float64(total) * (0.60 + rng.Float64()*0.30))
	return []string{limit, strconv.Itoa(total), strconv.Itoa(used), strconv.Itoa(50 * rng.Intn(7))}
}

// genList is n fresh 6-digit numbers — the session-unique pipe list bypass sends anew on every body.
func genList(n int, rng *rand.Rand) []string {
	if n < 2 {
		n = 2
	}
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%06d", rng.Intn(1_000_000))
	}
	return out
}

// gen64Hex is a fresh 64-char lowercase hex string carrying at least one letter, so it reads back as a hash.
func gen64Hex(rng *rand.Rand) string {
	const hexd = "0123456789abcdef"
	b := make([]byte, 64)
	for i := range b {
		b[i] = hexd[rng.Intn(16)]
	}
	b[rng.Intn(64)] = "abcdef"[rng.Intn(6)]
	return string(b)
}

// WithDonor returns a copy of the post wearing a DIFFERENT real machine: the device-class identity (GPU
// renderer/vendor, media kinds, OS version, memory limit) is rotated in from a pool donor, while every
// session-unique value (the JS heap figures, the 6-digit list, the two hashes) is GENERATED fresh. Copying those
// verbatim — as the first rotation did — replayed identifiers akamai had already seen on other sessions and
// penalty-boxed the accounts/IPs (serve_sbsd.go); generating them is what makes per-session rotation safe. Every
// signal carrying a rotated role gets the new value under its own shift and separator; the GPU strings come
// together or not at all. Reports the donor drawn (nil: nothing to replace, the post is returned as it was).
// WithDonor rotates in a donor device. pickRng selects WHICH donor (the device identity: GPU/vendor/media/
// platform) and should be seeded PER SESSION by the caller so every /sbsd call of one session lands on the
// same device; rng generates the per-call session-unique values (heap, list, hashes) and stays per-call.
func (f *FirstPost) WithDonor(pool *DonorPool, rng, pickRng *rand.Rand) (*FirstPost, *Device) {
	if pool == nil || len(pool.Devices) == 0 {
		return f, nil
	}
	consts := pool.constSet()
	tpl, _ := DeviceOf(f, consts) // the template's own device: which roles it has exactly one value of
	has := func(r role) bool {
		switch r {
		case roleRenderer:
			return tpl.Renderer != ""
		case roleVendor:
			return tpl.Vendor != ""
		case roleHash:
			return tpl.Hash != ""
		case roleHashNN:
			return tpl.HashNN != ""
		case roleHeap:
			return tpl.Heap != nil
		case roleList:
			return tpl.List != nil
		case roleMedia:
			return tpl.Media != nil
		case rolePlatform:
			return tpl.Platform != ""
		}
		return false
	}
	// donors whose GPU differs from the template's (renderer + vendor); the hashes are generated, so a donor
	// need not carry one
	var cands []int
	for i, d := range pool.Devices {
		if d.Renderer == "" || d.Vendor == "" || d.Renderer == tpl.Renderer {
			continue
		}
		cands = append(cands, i)
	}
	if len(cands) == 0 || !has(roleRenderer) || !has(roleVendor) {
		return f, nil
	}
	d := pool.Devices[cands[pickRng.Intn(len(cands))]] // device identity: per-session (caller-seeded)
	// the memory limit tracks the machine, so take the donor's when it has one (else keep the template's, which
	// stays coherent with its own deviceMemory signal)
	limit := ""
	if len(tpl.Heap) == 4 {
		limit = tpl.Heap[0]
	}
	if len(d.Heap) == 4 {
		limit = d.Heap[0]
	}
	listN := len(tpl.List)
	if listN == 0 {
		listN = len(d.List)
	}
	nnSuffix := "-0-0"
	if len(d.HashNN) > 64 {
		nnSuffix = d.HashNN[64:]
	} else if len(tpl.HashNN) > 64 {
		nnSuffix = tpl.HashNN[64:]
	}
	// device-class rotated from the donor; session-unique generated fresh
	newParts := map[role][]string{
		roleRenderer: {d.Renderer}, roleVendor: {d.Vendor}, roleMedia: d.Media, rolePlatform: {d.Platform},
		roleHeap: genHeap(limit, rng), roleList: genList(listN, rng),
		roleHash: {gen64Hex(rng)}, roleHashNN: {gen64Hex(rng) + nnSuffix},
	}
	m := f.clone()
	enc := f.EncodesValues()
	for i, kv := range m.Signals {
		sh, ok := shapeOf(kv.Raw, enc)
		if !ok || sh.role == roleNet || constants(consts, sh) {
			continue
		}
		// Never let device rotation touch a time signal. A bare 13-digit ms epoch (or a JS Date string) can
		// shape-collide with a device role, and shapeOf then reports that role's shift — NOT the shift that
		// decodes the time value (at this pipeline stage Mutate/refreshTimes has just written the epoch PLAIN,
		// so it decodes at shift 0; an encoding build sends it at some encAlphabet shift). Checking only
		// sh.shift therefore misses it and the epoch gets overwritten with generated device data (2026-12-09:
		// aI028 came out "347917088Z636"/"" for some donor+now draws, which serve's CFI check rejects with
		// "no epoch signal in the body" -> 422). Scan every candidate shift and skip if ANY yields a time value.
		if sv := ""; json.Unmarshal(kv.Raw, &sv) == nil {
			shifts := 1
			if enc {
				shifts = len(encAlphabet)
			}
			isTime := false
			for k := 0; k < shifts; k++ {
				if plain := shiftAlpha(sv, -k); epochMs.MatchString(plain) || jsDate.MatchString(plain) {
					isTime = true
					break
				}
			}
			if isTime {
				continue
			}
		}
		to := newParts[sh.role]
		if sh.role == roleList {
			// The 6-digit list is session-unique random (device.go), and a template may carry MORE THAN ONE
			// list signal. DeviceOf collapses a role to a single value, so has(roleList) is false for such a
			// template and the list would be left at its static value — repeating every session, which is
			// exactly what penalty-boxed the first rotation. Regenerate THIS signal fresh at its own length,
			// independent of has()/newParts, so every list signal rotates per session.
			to = genList(len(sh.parts), rng)
		} else if !has(sh.role) {
			continue
		}
		if len(to) == 0 || to[0] == "" {
			continue
		}
		sep := sh.sep
		if len(to) > 1 && sep == "" {
			continue // a multi-item value whose separator the shape reader could not name
		}
		m.Signals[i].Raw = JSString(shiftAlpha(strings.Join(to, sep), sh.shift))
	}
	return m, &d
}

func constants(consts map[string]bool, sh shaped) bool { return consts[constKey(sh.role, sh.parts)] }

// FixNetRTT sets the connection signal's rtt to -1 wherever it is 0. Chrome reports -1 here (bypass.fast: 10/10
// sessions of vt-ab1031; our own sensor's sww s039 in the same flows); the static templates carried their donor's 0.
func (f *FirstPost) FixNetRTT() int {
	n := 0
	enc := f.EncodesValues()
	for i, kv := range f.Signals {
		sh, ok := shapeOf(kv.Raw, enc)
		if !ok || sh.role != roleNet || sh.parts[2] != "0" {
			continue
		}
		plain := `["` + sh.parts[0] + `"` + sh.parts[1] + `-1` + sh.parts[1] + `"null"]`
		f.Signals[i].Raw = JSString(shiftAlpha(plain, sh.shift))
		n++
	}
	return n
}

// BuildBodyRotated is level 1 (LevelFresh) with a donor device, a drawn Chrome patch build of the client's major,
// and the rtt fix, per body. ua "" keeps the template's Chrome.
// BuildBodyRotated builds a level-1 body with a rotated donor device. rng drives the per-call session-unique
// values; deviceRng selects the DEVICE identity (donor + Chrome full version) and must be seeded PER SESSION so
// every /sbsd call of one session (www then accounts) lands on the SAME device — seeding it per-call made the
// device jump mid-session (a consistency signal the protected lookup reads).
func BuildBodyRotated(b Build, scriptURL, pageURL, ua, acceptLanguage string, now time.Time, rng, deviceRng *rand.Rand, pool *DonorPool) (string, error) {
	return buildBody(b, scriptURL, pageURL, ua, acceptLanguage, func(base *FirstPost) (*FirstPost, error) {
		m, err := base.Mutate(LevelFresh, now, rng, nil)
		if err != nil {
			return nil, err
		}
		m, _ = m.WithDonor(pool, rng, deviceRng)
		m.FixNetRTT()
		if major := sensor.ChromeMajorOf(ua); major != "" {
			if full := sensor.PickChromeFullVersion(major, deviceRng); full != "" {
				if _, err := m.SetChromeFull(major, full); err != nil {
					return nil, fmt.Errorf("sbsd: chrome %s: %w", full, err)
				}
			}
		}
		return m, nil
	})
}
