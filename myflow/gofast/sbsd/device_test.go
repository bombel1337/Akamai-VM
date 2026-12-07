package sbsd

import (
	"encoding/json"
	"errors"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"
)

// realFirstPosts decodes every first post in the fixtures (browser_here + bypass_check).
func realFirstPosts(t *testing.T) []sample {
	t.Helper()
	var out []sample
	for _, s := range loadSamples(t) {
		cs, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, cs, s.c.TransposeSeed)
		if err != nil {
			continue
		}
		if sh, err := CheckShape(plain); err == nil && sh.First {
			s.body = plain // decoded
			out = append(out, s)
		}
	}
	if len(out) < 2 {
		t.Skipf("need 2 real first posts, have %d", len(out))
	}
	return out
}

// valueSites maps each string value of a post to the signal positions that carry it.
func valueSites(fp *FirstPost) map[string][]int {
	m := map[string][]int{}
	for i, kv := range fp.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) == nil {
			m[s] = append(m[s], i)
		}
	}
	return m
}

// TestFreshDeviceKeepsTheBodyConsistent (Plan v4, gap 1): the device rung swaps the GPU (renderer, vendor and its hash
// from ONE donor), the hash-NN, heap, pipe list and Chrome patch — and every value that sat in several signals still sits
// in all of them, with nothing else touched and the piece count kept.
func TestFreshDeviceKeepsTheBodyConsistent(t *testing.T) {
	posts := realFirstPosts(t)
	var plains []string
	for _, p := range posts {
		plains = append(plains, p.body)
	}
	pool := NewDevicePool(plains)
	if pool.Size() < 2 {
		t.Skipf("fixtures give %d distinct GPUs; need 2", pool.Size())
	}
	tpl, err := ParseFirstPost(posts[len(posts)-1].body)
	if err != nil {
		t.Fatal(err)
	}
	for seed := int64(1); seed <= 20; seed++ {
		m, err := tpl.WithFreshDevice(pool, rand.New(rand.NewSource(seed)))
		if err != nil {
			t.Fatal(err)
		}
		if pieceCount(m.Marshal()) != pieceCount(tpl.Marshal()) {
			t.Fatalf("seed %d: piece count %d -> %d", seed, pieceCount(tpl.Marshal()), pieceCount(m.Marshal()))
		}
		before := valueSites(tpl)
		// every multi-site value of the template maps to ONE value at the same sites afterwards
		for v, sites := range before {
			if len(sites) < 2 {
				continue
			}
			var got string
			for i, at := range sites {
				var s string
				json.Unmarshal(m.Signals[at].Raw, &s)
				if i == 0 {
					got = s
				} else if s != got {
					t.Errorf("seed %d: %q sat at %v; now they differ (%q vs %q)", seed, v, sites, got, s)
				}
			}
		}
		vals := distinctByShape(m)
		if len(vals[reANGLE]) != 1 || len(vals[reVendor]) != 1 || len(vals[reHex64]) != 1 {
			t.Fatalf("seed %d: GPU values not one each: %v", seed, vals)
		}
		g := gpuDonor{vals[reANGLE][0], vals[reVendor][0], vals[reHex64][0]}
		found := false
		for _, d := range pool.gpus {
			if d == g {
				found = true
			}
		}
		if !found {
			t.Errorf("seed %d: GPU triple %v is not one donor's", seed, g)
		}
		if old := distinctByShape(tpl)[reANGLE][0]; g.renderer == old {
			t.Errorf("seed %d: GPU not changed", seed)
		}
		// nothing outside the device shapes moved (times are not touched by WithFreshDevice)
		for i, kv := range tpl.Signals {
			var s string
			if json.Unmarshal(kv.Raw, &s) != nil {
				continue
			}
			changed := string(m.Signals[i].Raw) != string(kv.Raw)
			device := false
			for _, re := range []*regexp.Regexp{reANGLE, reVendor, reHex64, reHex64NN, reHeap, rePipe6} {
				if re.MatchString(s) {
					device = true
				}
			}
			if strings.Contains(s, ".0.") { // carries the Chrome full version
				device = true
			}
			if changed && !device {
				t.Errorf("seed %d: %s changed but is not a device value: %.60s -> %.60s", seed, kv.Key, kv.Raw, m.Signals[i].Raw)
			}
		}
	}
}

// TestFreshDeviceOnEveryStoredTemplate: every template the store holds takes a fresh device (one GPU triple each, so
// the rung never 422s on a learned build), and the swap changes the GPU, the hash-NN, the heap and the pipe list.
func TestFreshDeviceOnEveryStoredTemplate(t *testing.T) {
	st, err := OpenStore("../sbsd_builds.json")
	if err != nil || len(st.m) == 0 {
		t.Skip("no ../sbsd_builds.json")
	}
	pool := PoolFromStore(st)
	t.Logf("pool: %d GPUs, %d hash-NN, %d heaps, %d full versions", len(pool.gpus), len(pool.hexNN), len(pool.heaps), len(pool.fullVers))
	rng := rand.New(rand.NewSource(1))
	for id, b := range st.m {
		bases := b.Bases
		if len(bases) == 0 {
			bases = map[string]string{"any": b.Base}
		}
		for host, plain := range bases {
			tpl, err := ParseFirstPost(plain)
			if err != nil {
				t.Errorf("%s %s: %v", id, host, err)
				continue
			}
			m, err := tpl.WithFreshDevice(pool, rng)
			if errors.Is(err, ErrEncodedDevice) {
				t.Logf("%s %s: encoding build, not a device-rung template", id, host)
				continue
			}
			if err != nil {
				t.Errorf("%s %s: %v", id, host, err)
				continue
			}
			changed := 0
			for i := range tpl.Signals {
				if string(tpl.Signals[i].Raw) != string(m.Signals[i].Raw) {
					changed++
				}
			}
			if changed < 8 { // 4 renderer + 4 vendor at least
				t.Errorf("%s %s: only %d signals changed", id, host, changed)
			}
		}
	}
}

// TestBuildBodyDeviceDecodesUnderTheBuild: the device body is a valid first post of the build, with fresh times.
func TestBuildBodyDeviceDecodesUnderTheBuild(t *testing.T) {
	posts := realFirstPosts(t)
	var plains []string
	for _, p := range posts {
		plains = append(plains, p.body)
	}
	s := posts[len(posts)-1]
	b := Build{ID: "x", Constants: Constants{TransposeSeed: s.c.TransposeSeed, Ver: s.c.Ver}, Base: s.body}
	now := time.Now()
	body, err := BuildBodyDevice(b, s.scriptURL, "", "", "", now, rand.New(rand.NewSource(7)), NewDevicePool(plains))
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := CipherSeed(s.scriptURL)
	plain, err := Decode(body, cs, s.c.TransposeSeed)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := ParseFirstPost(plain)
	if err != nil {
		t.Fatal(err)
	}
	if fp.Tid[:6] != NewTid(now, rand.New(rand.NewSource(1)))[:6] {
		t.Errorf("tid %q does not carry the current time", fp.Tid)
	}
}

// TestRetimeLiveBody: a live body keeps its device and gets level 1's times.
func TestRetimeLiveBody(t *testing.T) {
	var s sample
	var origPlain string
	for _, x := range loadSamples(t) {
		cs, _ := CipherSeed(x.scriptURL)
		if plain, err := Decode(x.body, cs, x.c.TransposeSeed); err == nil {
			if sh, err := CheckShape(plain); err == nil && sh.First {
				s, origPlain = x, plain
				break
			}
		}
	}
	if origPlain == "" {
		t.Skip("no encoded first post in the fixtures")
	}
	b := Build{ID: "x", Constants: Constants{TransposeSeed: s.c.TransposeSeed, Ver: s.c.Ver}}
	now := time.Now()
	body, _, err := RetimeLiveBody(b, s.scriptURL, s.body, now, rand.New(rand.NewSource(3)), nil)
	if err != nil {
		t.Fatal(err)
	}
	// shift 0 is the live body re-encoded unchanged; -1500 moves the epoch, the Date seconds and the tid together
	zero, minus := int64(0), int64(-1500)
	same, moved, err := RetimeLiveBody(b, s.scriptURL, s.body, now, rand.New(rand.NewSource(3)), &zero)
	if err != nil || same != s.body || moved != 0 {
		t.Errorf("shift 0: err %v, moved %d, body unchanged %v", err, moved, same == s.body)
	}
	older, moved, err := RetimeLiveBody(b, s.scriptURL, s.body, now, rand.New(rand.NewSource(3)), &minus)
	if err != nil || moved != -1500 {
		t.Fatalf("shift -1500: err %v, moved %d", err, moved)
	}
	cs0, _ := CipherSeed(s.scriptURL)
	op, _ := Decode(older, cs0, s.c.TransposeSeed)
	of, _ := ParseFirstPost(op)
	lf, _ := ParseFirstPost(origPlain)
	k0, off0 := tidAnchor(lf)
	if k, off := tidAnchor(of); k != k0 || off != off0 {
		t.Errorf("shifted tid lost its tie to the epoch: %q %d, was %q %d", k, off, k0, off0)
	}
	cs, _ := CipherSeed(s.scriptURL)
	plain, _ := Decode(body, cs, s.c.TransposeSeed)
	got, err := ParseFirstPost(plain)
	if err != nil {
		t.Fatal(err)
	}
	orig, _ := ParseFirstPost(origPlain)
	if distinctByShape(got)[reANGLE][0] != distinctByShape(orig)[reANGLE][0] {
		t.Error("the live device changed")
	}
	if got.Tid == orig.Tid {
		t.Error("tid not refreshed")
	}
}
