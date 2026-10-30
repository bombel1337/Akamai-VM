package sbsd

import (
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"
)

func firstPosts(t *testing.T) []struct {
	label string
	plain string
} {
	t.Helper()
	var out []struct{ label, plain string }
	_ = out
	var res []struct {
		label string
		plain string
	}
	for _, s := range loadSamples(t) {
		cs, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, cs, s.c.TransposeSeed)
		if err != nil {
			t.Fatalf("%s: %v", s.label, err)
		}
		if sh, err := CheckShape(plain); err == nil && sh.First {
			res = append(res, struct {
				label string
				plain string
			}{s.label, plain})
		}
	}
	if len(res) < 4 {
		t.Fatalf("%d first posts in the fixtures, want 4 (browser post 0 + 3 bypass calls)", len(res))
	}
	return res
}

// TestFirstPostRoundTrips: parsing and re-serialising a REAL first post reproduces it byte for byte — the
// property every mutation below depends on.
func TestFirstPostRoundTrips(t *testing.T) {
	for _, fp := range firstPosts(t) {
		m, err := ParseFirstPost(fp.plain)
		if err != nil {
			t.Errorf("%s: %v", fp.label, err)
			continue
		}
		if got := m.Marshal(); got != fp.plain {
			t.Errorf("%s: round trip differs (len %d vs %d)", fp.label, len(got), len(fp.plain))
		}
	}
}

// TestLevelsKeepTheMessageWellFormed: every rung still parses as a first post (fewer signals is allowed to
// shrink the count), and rung 0 is the identity.
func TestLevelsKeepTheMessageWellFormed(t *testing.T) {
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	posts := firstPosts(t)
	base, _ := ParseFirstPost(posts[0].plain)
	other, _ := ParseFirstPost(posts[1].plain)
	var otherKeys []string
	for _, kv := range other.Signals {
		otherKeys = append(otherKeys, kv.Key)
	}
	for lvl := LevelReplay; lvl <= LevelRenamed; lvl++ {
		m, err := base.Mutate(lvl, now, rand.New(rand.NewSource(7)), otherKeys)
		if err != nil {
			t.Fatalf("%s: %v", lvl, err)
		}
		text := m.Marshal()
		if !json.Valid([]byte(text)) {
			t.Errorf("%s: not valid JSON", lvl)
		}
		if _, err := ParseFirstPost(text); err != nil {
			t.Errorf("%s: %v", lvl, err)
		}
		switch lvl {
		case LevelReplay:
			if text != posts[0].plain {
				t.Error("replay must be the identity")
			}
		case LevelFewer:
			if len(m.Signals) >= len(base.Signals) || len(m.Signals) < len(base.Signals)/2 {
				t.Errorf("fewer: %d of %d signals kept", len(m.Signals), len(base.Signals))
			}
		case LevelRenamed:
			if m.Signals[0].Key != otherKeys[0] || string(m.Signals[0].Raw) != string(base.Signals[0].Raw) {
				t.Error("renamed must swap the name and keep the value")
			}
		case LevelScrambled:
			same := 0
			for i := range m.Signals {
				if string(m.Signals[i].Raw) == string(base.Signals[i].Raw) {
					same++
				}
			}
			if same > len(m.Signals)/3 {
				t.Errorf("scrambled kept %d of %d values", same, len(m.Signals))
			}
		}
	}
}

// TestFreshMovesTimeShapedValues: the epoch and the Date string of the browser capture (15:47:18 +02:00 on
// 2026-09-29) move to the requested moment together, keeping the local offset and the zone name.
func TestFreshMovesTimeShapedValues(t *testing.T) {
	base, err := ParseFirstPost(firstPosts(t)[0].plain)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 1, 8, 30, 0, 0, time.UTC)
	m, err := base.Mutate(LevelFresh, now, rand.New(rand.NewSource(1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Tid == base.Tid || !strings.HasPrefix(m.Tid, "mun") && !strings.HasPrefix(m.Tid, "muo") && !strings.HasPrefix(m.Tid, "mup") {
		t.Logf("tid %s -> %s", base.Tid, m.Tid)
	}
	if len(m.Tid) != 19 {
		t.Errorf("tid %q is not 19 characters", m.Tid)
	}
	movedEpoch, movedDate := 0, 0
	for i, kv := range m.Signals {
		var a, b string
		json.Unmarshal(base.Signals[i].Raw, &a)
		json.Unmarshal(kv.Raw, &b)
		if a == b {
			continue
		}
		if epochMs.MatchString(a) && epochMs.MatchString(b) {
			movedEpoch++
		}
		if jsDate.MatchString(a) && jsDate.MatchString(b) {
			movedDate++
			if !strings.Contains(b, "Oct 01 2026") || !strings.Contains(b, "GMT+0200") || !strings.Contains(b, "(czas") {
				t.Errorf("date %q lost its day, offset or zone name", b)
			}
		}
	}
	if movedEpoch == 0 || movedDate == 0 {
		t.Errorf("moved %d epoch values and %d date strings; the capture has both", movedEpoch, movedDate)
	}
}

// TestBuildBodyDecodesBackUnderTheBuildsSeeds: the whole pipeline on real data — learn a build from its real
// bodies, build a body at every level for a NEW page load (a different v), and read each back with Decode under
// that page load's cipher seed and the build's transpose seed. Replay must decode to the template itself.
func TestBuildBodyDecodesBackUnderTheBuildsSeeds(t *testing.T) {
	samples := loadSamples(t)
	byBuild := map[int][]Sample{}
	scripts := map[int]string{}
	for _, s := range samples {
		byBuild[s.c.TransposeSeed] = append(byBuild[s.c.TransposeSeed], Sample{s.scriptURL, s.body})
		scripts[s.c.TransposeSeed] = "script-of-build-" + s.c.Ver
	}
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	builds := map[int]Build{}
	for seed, ss := range byBuild {
		b, err := LearnBuild(scripts[seed], ss, "test", now)
		if err != nil {
			t.Fatalf("build %d: %v", seed, err)
		}
		if b.Constants.TransposeSeed != seed {
			t.Fatalf("build %d learned as %d", seed, b.Constants.TransposeSeed)
		}
		builds[seed] = b
	}
	if len(builds) != 2 {
		t.Fatalf("%d builds", len(builds))
	}
	var a, o Build
	for _, b := range builds {
		if a.ID == "" {
			a = b
		} else {
			o = b
		}
	}
	otherKeys, err := KeysOf(o)
	if err != nil {
		t.Fatal(err)
	}
	const newURL = "https://accounts.zalando.com/Oa9BB/6it4/x/y/z?v=11111111-2222-3333-4444-555555555555"
	for lvl := LevelReplay; lvl <= LevelRenamed; lvl++ {
		body, err := BuildBody(a, newURL, lvl, now, rand.New(rand.NewSource(3)), otherKeys)
		if err != nil {
			t.Fatalf("%s: %v", lvl, err)
		}
		cs, _ := CipherSeed(newURL)
		plain, err := Decode(body, cs, a.Constants.TransposeSeed)
		if err != nil {
			t.Errorf("%s: %v", lvl, err)
			continue
		}
		if _, err := CheckShape(plain); err != nil {
			t.Errorf("%s: %v", lvl, err)
		}
		if lvl == LevelReplay && plain != a.Base {
			t.Error("replay did not decode back to the stored template")
		}
		if lvl != LevelReplay && plain == a.Base {
			t.Errorf("%s changed nothing", lvl)
		}
	}
}

// TestTidStaysTiedToTheEpochSignal: in every real first post the tid opens with the base-36 form of one epoch
// signal (14/14 in flow.har, and the fixtures here). A mutation that moves the times must move the tid with
// them; a tid made from the wall clock while the epoch signal lags a few seconds behind is a message no browser
// produces.
func TestTidStaysTiedToTheEpochSignal(t *testing.T) {
	now := time.Date(2026, 10, 1, 15, 0, 0, 0, time.UTC)
	var other []string
	{
		o, _ := ParseFirstPost(firstPosts(t)[1].plain)
		for _, kv := range o.Signals {
			other = append(other, kv.Key)
		}
	}
	for _, fp := range firstPosts(t) {
		base, err := ParseFirstPost(fp.plain)
		if err != nil {
			t.Fatal(err)
		}
		if k, _ := tidAnchor(base); k == "" {
			t.Errorf("%s: the real tid %q is not tied to an epoch signal — the assumption behind tidAnchor is wrong", fp.label, base.Tid)
			continue
		}
		for _, lvl := range []Level{LevelFresh, LevelFewer, LevelScrambled, LevelRenamed} {
			m, err := base.Mutate(lvl, now, rand.New(rand.NewSource(3)), other)
			if err != nil {
				t.Fatal(err)
			}
			if lvl == LevelFewer {
				continue // fewer may drop the anchor signal itself; its tid then follows the wall clock
			}
			if k, _ := tidAnchor(m); k == "" {
				t.Errorf("%s level %s: tid %q no longer opens with an epoch signal", fp.label, lvl, m.Tid)
			}
			if lvl == LevelScrambled {
				for i, kv := range base.Signals {
					if isTimeShaped(kv.Raw) && isTimeShaped(m.Signals[i].Raw) == false {
						t.Errorf("%s: scramble destroyed the time-shaped value %s", fp.label, kv.Key)
					}
				}
			}
		}
	}
}

// TestPageURLFollowsTheRequest: the one URL-valued signal of a template becomes the page the request names.
func TestPageURLFollowsTheRequest(t *testing.T) {
	for _, fp := range firstPosts(t) {
		base, err := ParseFirstPost(fp.plain)
		if err != nil {
			t.Fatal(err)
		}
		urls := 0
		for _, kv := range base.Signals {
			var s string
			if json.Unmarshal(kv.Raw, &s) == nil && strings.HasPrefix(s, "http") {
				urls++
			}
		}
		if urls != 1 {
			t.Logf("%s: %d URL-valued signals; the page URL is left alone", fp.label, urls)
			continue
		}
		m, _ := base.Mutate(LevelFresh, time.Now(), rand.New(rand.NewSource(1)), nil)
		const page = "https://accounts.zalando.com/authenticate?redirect_uri=https://www.zalando.pl/sso/callback"
		m.setPageURL(page)
		if !strings.Contains(m.Marshal(), `"`+page+`"`) {
			t.Errorf("%s: the page URL did not land in the message", fp.label)
		}
	}
}

// TestVariantsChangeOneThing: the A/B experiment's bodies are well-formed, V0 is the live body itself, V1 keeps the tid's
// time, V2 is the template's profile under the live times, and none changes the piece count.
func TestVariantsChangeOneThing(t *testing.T) {
	ps := firstPosts(t)
	live, _ := ParseFirstPost(ps[2].plain) // two bypass calls of the same build
	tmpl, _ := ParseFirstPost(ps[1].plain)
	now := time.Now()
	rng := rand.New(rand.NewSource(5))
	seen := map[int]bool{}
	for _, k := range append(append(append(append([]int{}, VariantOrder[:]...), FirstPostOrder...), BindingOrder...), InputsOrder...) {
		if seen[k] {
			continue
		}
		seen[k] = true
		m, name, err := Variant(k, live, tmpl, "https://www.zalando.pl/nike/", now, rng)
		if err != nil {
			t.Fatalf("variant %d: %v", k, err)
		}
		msg := m.Marshal()
		if _, err := ParseFirstPost(msg); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if pieceCount(msg) != pieceCount(ps[2].plain) && k != 2 && k < 4 {
			t.Errorf("%s changed the piece count", name)
		}
		switch k {
		case 0:
			if msg != ps[2].plain {
				t.Errorf("V0 must be the live body unchanged")
			}
		case 13:
			if m.Tid == live.Tid || m.Tid[:8] != live.Tid[:8] || m.Marshal() == ps[2].plain {
				t.Errorf("F13 must change only the tid tail")
			}
		case 14:
			if m.Marshal() == ps[2].plain {
				t.Errorf("F14 changed nothing")
			}
		case 15:
			if string(m.Perf) == string(live.Perf) {
				t.Errorf("F15 must change perf")
			}
		case 1:
			if m.Tid == live.Tid || m.Tid[:8] != live.Tid[:8] {
				t.Errorf("V1 tid %q vs live %q: want the same time prefix and a new tail", m.Tid, live.Tid)
			}
		case 2:
			if m.Tid != live.Tid {
				t.Errorf("V2 must carry the live tid")
			}
		}
	}
}

// TestFreshKeepsDateAndEpochInStep: in a real body a Date string is the floor-to-the-second of the epoch signal it shares
// an instant with; moving the times must keep that, or the body shows a clock that never existed. (A live body through the
// old millisecond shift was rejected by akamai where the unchanged one was accepted — a2.har, V3 vs V0.)
func TestFreshKeepsDateAndEpochInStep(t *testing.T) {
	now := time.Date(2026, 10, 1, 18, 0, 31, 417_000_000, time.UTC)
	for _, fp := range firstPosts(t) {
		base, _ := ParseFirstPost(fp.plain)
		m, err := base.Mutate(LevelFresh, now, rand.New(rand.NewSource(2)), nil)
		if err != nil {
			t.Fatal(err)
		}
		seconds := func(p *FirstPost) (epochs, dates []int64) {
			for _, kv := range p.Signals {
				var s string
				if json.Unmarshal(kv.Raw, &s) != nil {
					continue
				}
				if epochMs.MatchString(s) {
					n, _ := strconv.ParseInt(s, 10, 64)
					epochs = append(epochs, n)
				} else if mm := jsDate.FindStringSubmatch(s); mm != nil {
					if tt, err := time.Parse(jsLayout, mm[1]+" "+mm[2]); err == nil {
						dates = append(dates, tt.Unix())
					}
				}
			}
			return
		}
		e0, d0 := seconds(base)
		e1, d1 := seconds(m)
		for i := range e0 {
			for j := range d0 {
				same0 := e0[i]/1000 == d0[j]
				same1 := e1[i]/1000 == d1[j]
				if same0 != same1 {
					t.Errorf("%s: epoch %d and date %d were in the same second before the shift (%v) and are not after (%v)", fp.label, i, j, same0, same1)
				}
			}
			if e1[i] > now.UnixMilli() {
				t.Errorf("%s: moved epoch %d is in the future", fp.label, i)
			}
		}
	}
}

// TestFreshAgeFollowsPerf: in every real body the epoch is perf ms (plus a short hop) older than the moment the body is sent
// (arrival - epoch - perf is constant to a few ms across the 37 bodies of flow.har and dee.har). A fresh body must be placed
// the same way, not stamped "now" while claiming perf=250.
func TestFreshAgeFollowsPerf(t *testing.T) {
	now := time.Date(2026, 10, 1, 18, 0, 31, 417_000_000, time.UTC)
	for _, fp := range firstPosts(t) {
		base, _ := ParseFirstPost(fp.plain)
		m, err := base.Mutate(LevelFresh, now, rand.New(rand.NewSource(4)), nil)
		if err != nil {
			t.Fatal(err)
		}
		key, off := tidAnchor(m)
		if key == "" {
			t.Fatalf("%s: no anchor", fp.label)
		}
		for _, kv := range m.Signals {
			var s string
			if kv.Key == key && json.Unmarshal(kv.Raw, &s) == nil {
				e, _ := strconv.ParseInt(s, 10, 64)
				age := now.UnixMilli() - e
				want := perfMs(base) + postLatencyMs
				if age != want {
					t.Errorf("%s: epoch is %d ms older than now, want perf+hop = %d", fp.label, age, want)
				}
				tidMs, _ := strconv.ParseInt(m.Tid[:8], 36, 64)
				if tidMs != e+off {
					t.Errorf("%s: tid time %d is not epoch %d + the template's offset %d", fp.label, tidMs, e, off)
				}
			}
		}
	}
}

// TestProfileGroupsCoverTheVaryingFields: the fields that differ between two real bodies of one build fall into the four
// fingerprint groups (not "other"), so V8-V11 move something each.
func TestProfileGroupsCoverTheVaryingFields(t *testing.T) {
	ps := firstPosts(t)
	a, _ := ParseFirstPost(ps[1].plain)
	b, _ := ParseFirstPost(ps[2].plain)
	counts := map[int]int{}
	for i := range a.Signals {
		if string(a.Signals[i].Raw) != string(b.Signals[i].Raw) && !isTimeShaped(a.Signals[i].Raw) {
			counts[groupOf(a.Signals[i].Raw)]++
		}
	}
	t.Logf("varying fields by group: GPU %d, hash %d, hardware %d, UA %d, other %d", counts[groupGPU], counts[groupHash], counts[groupHardware], counts[groupUA], counts[groupOther])
	for _, g := range []int{groupGPU, groupHash, groupHardware} { // UA values differ only between Chrome builds (flow.har has them, these fixtures do not)
		if counts[g] == 0 {
			t.Errorf("no varying field in group %s", groupName[g])
		}
	}
}

// TestRefreshTimesMovesEncodedDates: an encoding build's Date strings (both copies, page and worker shift) were left
// at the donor's date and summer offset (10-30, build 80be: "Sat Oct 17 … GMT+0200" where Chrome said "Fri Oct 30 …
// GMT+0100"). The worker copy below is bypass.fast's real one of 80be (shift -3).
func TestRefreshTimesMovesEncodedDates(t *testing.T) {
	worker := "Cof L'q Z7 Y7Y3 X7(72(XX DJQ+7X77 8zbkqo:i Brolmb:k Pq:ka:oa Qfjb)"
	k, plain := unshiftDate(worker)
	if plain != "Fri Oct 30 2026 10:05:11 GMT+0100 (Central European Standard Time)" || shiftAlpha(plain, k) != worker {
		t.Fatalf("unshiftDate(80be's worker date) = %d %q", k, plain)
	}
	donor := "Sat Oct 17 2026 10:00:28 GMT+0200 (Central European Summer Time)"
	e0 := time.Date(2026, 10, 17, 8, 0, 28, 500e6, time.UTC).UnixMilli()
	signals := []KV{
		{"a1", JSString(strconv.FormatInt(e0, 10))},
		{"a2", JSString(shiftAlpha(donor, -1))}, // page copy
		{"a3", JSString(shiftAlpha(donor, -3))}, // worker copy
		{"a4", JSString(donor)},
		{"a5", JSString("Vhm21")}, // other encoded device data: untouched
	}
	target := time.Date(2026, 10, 30, 9, 5, 11, 200e6, time.UTC).UnixMilli()
	out := refreshTimes(signals, target, "a1")
	want := "Fri Oct 30 2026 10:05:11 GMT+0100 (Central European Standard Time)"
	for i, sh := range map[int]int{1: -1, 2: -3, 3: 0} {
		var s string
		json.Unmarshal(out[i].Raw, &s)
		if got := shiftAlpha(s, -sh); got != want {
			t.Errorf("%s: %q decodes to %q, want %q", out[i].Key, s, got, want)
		}
	}
	var s string
	json.Unmarshal(out[4].Raw, &s)
	if s != "Vhm21" {
		t.Errorf("a5 changed to %q", s)
	}
}
