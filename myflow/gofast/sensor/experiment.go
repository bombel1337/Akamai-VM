package sensor

import (
	"gofast/akamai/config"
	"math/rand"
	"sort"
	"strings"
)

// perfDrawEventDurs is the perf_draw dme/doe pair: dme 32..191, doe equal to it or up to 16 above, from
// its own stream so the default arm's draws are untouched. The band covers every cleared reference and
// bypass's sessions (176/191, 48/48, 85/85, 32/48, 55/55; win_cleared 270/271 is the one outlier).
func perfDrawEventDurs(anchorMs int64) (dmvl, devl int) {
	r := rand.New(rand.NewSource(anchorMs ^ 0x70657266)) // "perf"
	dmvl = 32 + r.Intn(160)
	devl = dmvl
	if r.Intn(2) == 1 {
		devl += 1 + r.Intn(16)
	}
	return dmvl, devl
}

// addClickRow is click_end: one click (type 3) shortly before the first active post — after the last
// move that post shows, so the pointer is where it stopped — kept at the same age on every later post.
// The click is an event in the collector's global counter, so moves after it shift their idx by one and
// mc counts it. Returns the rows, the event count including the click, and whether the click is shown.
func addClickRow(rows []mouseRow, eventTimes []int, offset, moveEvents, ssts int, anchorMs int64, timeline *LoginActivity) ([]mouseRow, int, bool) {
	if len(rows) == 0 {
		return rows, moveEvents, false
	}
	if timeline.ClickMs == 0 {
		r := rand.New(rand.NewSource(anchorMs ^ 0x636c69636b)) // "click"
		lastEv := offset
		if moveEvents > 0 {
			lastEv = offset + eventTimes[moveEvents-1]
		}
		click := ssts - (60 + r.Intn(300))
		if click <= lastEv {
			click = lastEv + 20 + r.Intn(60)
		}
		if click > ssts {
			click = ssts
		}
		if click <= offset {
			return rows, moveEvents, false
		}
		timeline.ClickMs = int64(click)
	}
	click := int(timeline.ClickMs)
	if click > ssts {
		return rows, moveEvents, false
	}
	at := mouseEventsUpTo(eventTimes, click-offset) // moves before the click = its idx
	out := make([]mouseRow, 0, len(rows)+1)
	var where *mouseRow
	inserted := false
	for _, row := range rows {
		if !inserted && row.t > click {
			out = append(out, clickAt(at, click, where, rows[0]))
			inserted = true
		}
		if row.t > click {
			row.idx++
		}
		out = append(out, row)
		if row.t <= click {
			w := row
			where = &w
		}
	}
	if !inserted {
		out = append(out, clickAt(at, click, where, rows[0]))
	}
	return out, moveEvents + 1, true
}

// clickAt is the click row at the pointer's last position (or the stream's first, if it had not moved).
func clickAt(idx, t int, where *mouseRow, first mouseRow) mouseRow {
	p := first
	if where != nil {
		p = *where
	}
	return mouseRow{idx: idx, t: t, x: p.x, y: p.y, typ: 3}
}

// experiment.go: named, opt-in deviations from the default login sensor, for one-variable A/B rounds
// (PLAN.md "Plan v2", A0). A session picks its arm on the FIRST /sensor call — the request's `experiment`
// field, else $GOFAST_EXP — and the arm rides in the context, so every post of the session is built the same
// way and a serve restart or env change cannot switch arms mid-session. Empty = today's default behaviour.
//
// Toggles (each pinned by experiment_test.go, both arms):
//
//	perf_draw   s148/s150/s151/s153 and dme/doe from per-session draws instead of the canonical's fixed values
//	tst_ratio   tst/tovl 0.60-0.79 on the active posts (bypass 0.60-0.78) instead of 0.90-1.14
//	no_type     no keystrokes on any post (bypass's accounts shape)
//	click_end   one click row (type 3) shortly before the first active post, pc 1, kept on later posts
//	sww_s024_0  no-op since 2026-11-26 (0 is now the default on full posts); kept for back-compat
//	sww_s024_300  restore the canonical's baked sww.s024 = 300 on full posts (A/B control; 0 is the default,
//	            the value the cleared recordings + hyper send and that passed username-lookup 5/5)
//	ffs_empty   ffs and inf empty (the bare-page reading; same as GOFAST_INF=empty)
//	device_pool a different real Windows machine per session from device_pool.json (devicepool.go)
//	pool_screen / pool_gpu / pool_hw / pool_perf   one group of that machine only (devicePoolGroups)
//	s017_0      s017 "0,0,0,0" (bypass, every session) instead of the canonical's "0,0,0,1"
//	s171_0      s171 "c:0" (bypass) instead of "c:1|s1:1"
//	short_age   claimed post ages at bypass's spacing: p1 ~1.2-1.6 s, p2 +1.9-3.5 s (ours 1.7-2.8 / +3.9-6.1)
//	ajt_p2_1    ajt "1,2" on the active post (bypass, every session) instead of "10,2"/"11,2"
//	bypass_shape  all of the shape toggles at once (bypassShape) — a large-effect probe to bisect from
//	grid_clone  a cleared provider session's whole grids, our identity substituted (gridclone.go)
//	clone_sww_odd / clone_meta_ours / clone_device_ours   with grid_clone: put our sww key set / our meta+f3 /
//	            our canonical machine back into the clone (bisection)
//	clone_f3_open  with grid_clone: Chrome's f3=2048 on the opening post instead of the recorded value
//	clone_open2048  with grid_clone: draw only from pool donors whose opening post is a COHERENT Chrome f3=2048
//	            opener (body matches the prefix, unlike clone_f3_open's stamp). The wave-gate test: f3=2048 is the
//	            one structural field bypass (clears waves) has and ours+hyper (fail waves) lack
//	            (default off; clone_meta_ours sets f3=2048 on post 0 regardless)
//	clone_mouse_ours / clone_misc_ours   with grid_clone: our generated mouse stream / our small constant fields
//	mouse_pool  the default generator with a recorded mouse path from a cleared session (mousepool.go)
//	mouse_pool_c  the same, kept at its place relative to the centred page instead of translated
//	clone_mouse_shift  with grid_clone: the clone's own path moved as a whole (does page position matter?)
//	age_at_event  claim each active post's age 3-57 ms after its last mouse/key event (bypass: 3-280 ms)
//	clone_age_late  with grid_clone: claim the clone's ages 1.5-2.5 s after its last event (the reverse probe)
//	clone_device_pool  with grid_clone: a different pool machine per session (when the recorded path fits)
//	mouse60     mouse rows at ~60 Hz and no zero-distance moves (bypass: 16-17 ms, 0-3 repeats; ours 8-10 ms, 7-28)
//	type_counters  fill te/pte/tcd/if from the keystrokes (te = sum of tcd counts), as bypass does on the
//	            current delivery. A/B-NEGATIVE (runs\ab-type, 2026-11-05): default 42/48 lookup vs this 37/50 —
//	            filling them HURTS. Kept off as a documented dead end. See keyboard.go / login.go.
//	clone_rich  with grid_clone: draw only recordings whose last post has mc >= 60 (richClones), so the
//	            passcode submit (a quiet continuation of that post) carries a mature session (bypass: mc 95)
//	clone_realtime  with grid_clone: retime recorded events onto the caller's send clock, preserve published
//	            event history, and refresh counters, dates, ajr and dvc; opt-in for controlled acceptance tests.
//	            A recording that cannot be retimed (or a non-rowless ajr) degrades to the generator, so a served
//	            login never fails on it — use clone_realtime_strict when A/B purity must trump serving.
//	clone_realtime_strict  clone_realtime that REFUSES the generator fallback: if the picked recording cannot be
//	            retimed the session errors instead of serving a generator sensor, so a clone_realtime A/B bucket is
//	            never polluted. For controlled experiments only — it can hard-fail a login, so keep it out of serve.
//	clone_intel / clone_discrete  with grid_clone: draw only fast-first-post donors whose WebGL vendor is Intel
//	            integrated / NVIDIA+AMD discrete. The two buckets differ only by GPU, to tell a flagged-discrete-GPU
//	            gate apart from a live-browser wave (2026-12-05: ours cleared the lookup on an Intel donor, was
//	            refused on an NVIDIA one, in the same window Hyper's common Intel machine passed throughout).
//	clone_pin_<n>  grid_clone (implied) replaying pool session n in every session instead of one drawn per
//	            session (Plan v3 S1, replay durability); n must be inside this build's pool. Add
//	            clone_mouse_shift to match the default arm.
var experimentNames = map[string]bool{
	"perf_draw": true, "tst_ratio": true, "no_type": true, "click_end": true, "sww_s024_0": true, "ffs_empty": true,
	"device_pool": true, "pool_screen": true, "pool_gpu": true, "pool_hw": true, "pool_perf": true, "sww_s024_300": true,
	"s017_0": true, "s171_0": true, "short_age": true, "ajt_p2_1": true, "bypass_shape": true,
	"mouse60": true, "grid_clone": true, "clone_sww_odd": true, "clone_meta_ours": true, "clone_device_ours": true,
	"clone_f3_open": true, "clone_open2048": true, "clone_intel": true, "clone_discrete": true,
	"clone_mouse_ours": true, "clone_misc_ours": true, "mouse_pool": true,
	"mouse_pool_c": true, "clone_mouse_shift": true, "age_at_event": true, "clone_age_late": true,
	"clone_device_pool": true, "clone_rich": true, "type_counters": true,
	"clone_realtime": true, "clone_realtime_strict": true,
}

// bypassShape is what bypass_shape switches on: every difference between our posts and bypass's on the same
// delivery that is not the device (RE_STATE / PLAN 2026-10-11, runs ip-1/ip-2). Ours clears 4/10 against
// bypass's 10/10 from fresh IPs, so the first question is whether these together close the gap at all.
var bypassShape = map[string]bool{
	"no_type": true, "click_end": true, "tst_ratio": true, "ffs_empty": true, "sww_s024_0": true,
	"s017_0": true, "s171_0": true, "short_age": true, "ajt_p2_1": true,
}

// ExperimentNames lists every toggle this build knows, sorted (served on /healthz so a client can refuse to run
// an arm against an older server that would reject it).
func ExperimentNames() []string {
	var out []string
	for k := range experimentNames {
		out = append(out, k)
	}
	out = append(out, "clone_pin_<n>") // a family; a client maps clone_pin_7 to this entry
	sort.Strings(out)
	return out
}

// NormalizeExperiment parses a comma-separated toggle list into its canonical form (sorted, deduplicated)
// and reports any names it does not know, so a typo is an error rather than a silent default arm.
func NormalizeExperiment(s string) (string, []string) {
	seen := map[string]bool{}
	var out, unknown []string
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" || f == "none" || seen[f] {
			continue
		}
		seen[f] = true
		if _, pin := clonePinIndex(f); !experimentNames[f] && !pin {
			unknown = append(unknown, f)
			continue
		}
		out = append(out, f)
	}
	sort.Strings(out)
	return strings.Join(out, ","), unknown
}

// DefaultLoginExperiment is the arm a session takes when neither the request nor $GOFAST_EXP names one.
//
// 2026-10-12: a cleared provider session's grids with our identity, its mouse path moved per session, cleared
// 10/10 against bypass's 10/10 on the same deliveries from fresh IPs (lookups 10/10). Our own generator
// clears ~30-50% (PLAN.md). It falls back to the generator by itself when the delivery's ajr is not charsum,
// the pool is empty, or a session posts more times than the recorded session did.
// "none" (request or $GOFAST_EXP) selects the plain generator.
const DefaultLoginExperiment = "clone_mouse_shift,grid_clone"

// sessionExperiment is the arm a NEW session takes: the caller's, else $GOFAST_EXP, else the default.
func sessionExperiment(requested string) string {
	if requested == "" {
		requested = config.Get("GOFAST_EXP")
	}
	if requested == "" {
		requested = DefaultLoginExperiment
	}
	if requested == "none" {
		return ""
	}
	exp, _ := NormalizeExperiment(requested)
	return exp
}

// expOn reports whether the session's arm includes toggle name.
func expOn(activity []*LoginActivity, name string) bool {
	if len(activity) == 0 || activity[0] == nil || activity[0].Exp == "" {
		return false
	}
	for _, f := range strings.Split(activity[0].Exp, ",") {
		// clone_realtime_strict is clone_realtime with the hard-fail: it runs the same retime path (so it implies
		// clone_realtime, and grid_clone) and only session.go reads the "_strict" name itself to refuse the fallback.
		if f == name || f == "bypass_shape" && bypassShape[name] ||
			name == "grid_clone" && (strings.HasPrefix(f, "clone_pin_") || f == "clone_realtime" || f == "clone_realtime_strict") ||
			name == "clone_realtime" && f == "clone_realtime_strict" {
			return true
		}
	}
	return false
}
