package sensor

import (
	_ "embed"
	"encoding/json"
	"gofast/akamai/config"
	"math/rand"
	"strconv"
	"strings"
)

// gridclone.go is the `grid_clone` experiment (experiment.go): post a real provider session's grids, with only
// our session's identity and the values derived from it substituted.
//
// WHY. After the clock/ucs fixes, bypass_shape, mouse60 and the device pool, ours still clears ~30-40% against
// bypass's 100% from the same client, fresh IPs and the same deliveries (PLAN.md, 10-11/10-12). Every single
// difference we could name has been tried. This asks the question the other way round: if the whole grid is
// bypass's — device, behaviour, field set and order, meta, f3 — does ours clear like bypass?
//
//   - yes: the gap is in grid content; bisect by putting our blocks back one at a time;
//   - no:  the gap is outside the grid content (the wire framing, the per-session derived values below, or
//     how the flow uses our API), and grid A/B testing has been looking in the wrong place.
//
// Substituted (session-bound or derived): ver, pur, ffl, the din order and dvc permutation (ApplyScriptData),
// the UA build and locale, tid, sts/hal, the Date strings, hz1/dd2/ww8, ucs, jsrf1/jsrf2, ajr (charsum over
// the clone's own delt and our UA) and the dvc prefix (over the clone's tovl/delt and our ajr/sts/UA).
// Kept from the provider post: everything else, including mev/kev, the counters and ages, the device, meta
// and f3.

// gridPool holds cleared provider sessions, harvested by `gofast gridpool <hars>`.
//
//go:embed grid_pool.json
var gridPoolRaw []byte

var gridPool = func() []Progression {
	var p []Progression
	if err := json.Unmarshal(gridPoolRaw, &p); err != nil {
		panic("sensor: bad embedded grid_pool.json: " + err.Error())
	}
	return p
}()

// GridPoolSize is the number of provider sessions grid_clone can draw from.
func GridPoolSize() int { return len(gridPool) }

// clonePick is the pool session a grid_clone session replays: `clone_pin_<n>` pins pool session n for every
// session (PLAN.md Plan v3 S1: how many times can one recording be replayed?), otherwise one is drawn per
// session from the anchor.
func clonePick(anchorMs int64, activity []*LoginActivity) int {
	if len(activity) > 0 && activity[0] != nil {
		for _, f := range strings.Split(activity[0].Exp, ",") {
			if n, ok := clonePinIndex(f); ok {
				return n
			}
		}
	}
	r := rand.New(rand.NewSource(anchorMs ^ 0x636c6f6e65)) // "clone"
	// clone_open2048: draw only from the real-Chrome f3=2048 openers (the one structural field that differs
	// between bypass, which clears the lookup wave, and ours+hyper, which do not). Opt-in; empty subset falls
	// through to the normal pick, so turning it on with no opener donor is a no-op rather than an error.
	if expOn(activity, "clone_open2048") && len(openClones) > 0 {
		return openClones[r.Intn(len(openClones))]
	}
	if expOn(activity, "clone_rich") && len(richClones) > 0 {
		return richClones[r.Intn(len(richClones))]
	}
	// clone_intel / clone_discrete: draw only from the fast-first-post donors (goodClones) whose WebGL vendor is
	// Intel integrated / NVIDIA+AMD discrete. These two arms isolate the GPU vendor across MANY donors (the only
	// thing differing between the buckets), to tell "discrete GPU is flagged" apart from a live-browser wave
	// (under which both buckets track together). A-B-NEGATIVE (2026-12-05, local serve, `--exp-alt
	// "clone_intel...|clone_discrete..."`, 20 flows same window): clone_intel username-lookup 5/10 == clone_discrete
	// 5/10 — identical, and the failures split by DELIVERY (Yh6uyPKH 9/9 both, the `?` delivery 0/5 both), not by
	// GPU. So GPU vendor is NOT the lookup gate; the earlier one-pair Intel-pass/NVIDIA-fail was coincidence. Kept
	// as a documented negative-result diagnostic (default draw unchanged; do not curate the pool by GPU). Opt-in;
	// an empty subset falls through to the normal pick, so turning one on with no matching donor is a no-op.
	if expOn(activity, "clone_intel") && len(intelClones) > 0 {
		return intelClones[r.Intn(len(intelClones))]
	}
	if expOn(activity, "clone_discrete") && len(discreteClones) > 0 {
		return discreteClones[r.Intn(len(discreteClones))]
	}
	// Default to the fast-first-post recordings (goodClones). On the 2026-10-31 cold A/B every ours session that
	// drew a slow-first-post recording (p0 delt 37-61 ms, the older fpc-4533 captures) was refused, while the
	// <=10 ms ones cleared 6/6 — bypass's own first posts go out within a few ms. clone_slowp0 keeps the old
	// behaviour (draw from the whole pool) for A/B.
	if len(goodClones) > 0 && !expOn(activity, "clone_slowp0") {
		return goodClones[r.Intn(len(goodClones))]
	}
	return r.Intn(len(gridPool))
}

// goodCloneMaxP0Delt is the most ms a recording's FIRST sensor post may sit after the session anchor to be drawn
// by default. Bypass's real first posts are within a few ms; the older captures (fpc 4533) sat 37-61 ms and failed
// every time on the 10-31 cold run, so they are kept in the pool but not drawn unless clone_slowp0 asks for them.
const goodCloneMaxP0Delt = 10

// goodClones are the pool indices whose first post goes out within goodCloneMaxP0Delt ms.
var goodClones = func() []int {
	var out []int
	for i, p := range gridPool {
		// f3=2048 openers are kept OUT of the default draw: they are the real-Chrome-opener donors reserved for
		// clone_open2048 (below), so adding one never shifts the default clone pick (golden stays byte-identical).
		if len(p.Posts) > 0 && p.Posts[0].Field3 != 2048 && gridInt(p.Posts[0].Canon, "delt") <= goodCloneMaxP0Delt {
			out = append(out, i)
		}
	}
	return out
}()

// openClones are the cleared pool sessions whose opening post carries Chrome's real f3=2048 (every other recording
// opens with 0 — our pool was not harvested from real login-page openers; gridclone.go:276). clone_open2048 draws
// only from these: the hypothesis that the username-lookup WAVE gate reads the opener's f3 (bypass, which clears
// waves, opens with 2048; ours+hyper, which fail waves, open with 0). A coherent 2048 opener (its body matches the
// prefix, unlike the clone_f3_open prefix stamp) is the clean test — and, if it clears the wave, the fix direction.
var openClones = func() []int {
	var out []int
	for i, p := range gridPool {
		if p.Cleared && len(p.Posts) > 0 && p.Posts[0].Field3 == 2048 {
			out = append(out, i)
		}
	}
	return out
}()

// richCloneMc is the mouse-event count a recording's last post needs for clone_rich. The app's passcode submit
// is a quiet continuation of that post, so its mc/mevl/tovl/tst are what Account Protector sees: bypass's
// cleared passcode carried mc 95 / tst 193 s, ours (a thin draw) mc 21 / tst 79 s and was halted.
const richCloneMc = 60

// richClones are the pool sessions whose last post has at least richCloneMc mouse events.
var richClones = func() []int {
	var out []int
	for i, p := range gridPool {
		if n := len(p.Posts); n > 0 && gridInt(p.Posts[n-1].Canon, "mc") >= richCloneMc {
			out = append(out, i)
		}
	}
	return out
}()

// cloneGpuVendor reports a donor's WebGL vendor ("intel"/"nvidia"/"amd"/""), read from the first post that
// carries a dsi.wev field (the opening post usually has none). It is the axis clone_intel / clone_discrete
// split on.
func cloneGpuVendor(p Progression) string {
	for _, post := range p.Posts {
		v, ok := GetGridField(post.Canon, "wev")
		if !ok {
			continue
		}
		s := strings.ToLower(v)
		switch {
		case strings.Contains(s, "(intel"):
			return "intel"
		case strings.Contains(s, "(nvidia"):
			return "nvidia"
		case strings.Contains(s, "(amd"), strings.Contains(s, "radeon"):
			return "amd"
		}
	}
	return ""
}

// cloneVendorSubset is the goodClones (fast-first-post) indices whose GPU vendor is one of want — so an A/B
// between two subsets differs only by GPU, not by first-post speed.
func cloneVendorSubset(want ...string) []int {
	set := map[string]bool{}
	for _, w := range want {
		set[w] = true
	}
	var out []int
	for _, i := range goodClones {
		if set[cloneGpuVendor(gridPool[i])] {
			out = append(out, i)
		}
	}
	return out
}

// intelClones / discreteClones are the clone_intel / clone_discrete draw subsets (see clonePick).
var intelClones = cloneVendorSubset("intel")
var discreteClones = cloneVendorSubset("nvidia", "amd")

// clonePinIndex reads a `clone_pin_<n>` toggle; ok only for an index inside this build's pool.
func clonePinIndex(toggle string) (int, bool) {
	s, found := strings.CutPrefix(toggle, "clone_pin_")
	if !found {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n >= len(gridPool) || strconv.Itoa(n) != s {
		return 0, false
	}
	return n, true
}

// genGridClone builds post postIdx from one pool session, chosen per session from the anchor. ok is false
// when the pool is empty, the session has no post postIdx, or the delivery's ajr is row-based (only the
// rowless heads — charsum, digitops — are rebuilt here) — the caller then falls back to the default generator.
func genGridClone(cipherSeed, transposeSeed int, sd ScriptData, section0, pageURL, scriptURL, ua, acceptLanguage string,
	sendMs, anchorMs int64, postIdx int, rng *rand.Rand, activity ...*LoginActivity) (string, bool) {
	if len(gridPool) == 0 || !sd.Ajr.Rowless() {
		return "", false
	}
	pick := clonePick(anchorMs, activity)
	prog := gridPool[pick]
	if len(prog.Posts) == 0 {
		return "", false
	}
	if len(activity) > 0 && activity[0] != nil {
		activity[0].Clone = pick + 1
	}
	// A post past the recording's last (the app's sensor before the passcode / credentials POST is post 3, and
	// every recording has 3) CONTINUES the recording instead of handing over to the generator. The generator is
	// another machine: on 10-28 its post 3 changed the device (dme, devl/dmvl 87 -> 271, the perf and capability
	// blocks), the session constants in meta (B 130 -> 4, F 211 -> 223) and jumped the counters (mc 21 -> 326,
	// tovl, tst), mid-session — where Chrome keeps all of them and only moves time and counters (lock.har posts
	// 4-5: kevl 1, kc 0, no kev/oev/if, delt +10 ms, ajt "1,<post>").
	extra := 0
	if postIdx >= len(prog.Posts) {
		extra = postIdx - (len(prog.Posts) - 1)
	}
	b := prog.Posts[postIdx-extra]
	g := b.Canon
	if extra > 0 {
		g = quietContinuation(g, postIdx, extra, rng)
	}
	if sd.Valid() == nil {
		if applied, err := ApplyScriptData(g, sd); err == nil {
			g = applied
		}
	}
	if section0 != "" {
		g = SetGridField(g, "ver", strconv.Quote(section0))
	}
	if pageURL != "" {
		g = SetGridField(g, "pur", strconv.Quote(pageURL))
	}
	if seg := fflToken(scriptURL); seg != "" {
		g = SetGridField(g, "ffl", strconv.Quote(seg))
	}
	g = normalizeUAVersion(g, ua)
	g = applyLoginLocale(g, acceptLanguage)

	sc := drawSessionConstants(rand.New(rand.NewSource(anchorMs)))
	stsMs := anchorMs
	g = SetGridField(g, "tid", strconv.Quote(sc.Tid))
	g = SetGridField(g, "sts", strconv.FormatInt(stsMs, 10))
	g = SetGridField(g, "hal", halfEpoch(stsMs))
	g = refreshZone(g, anchorMs) // s025/s026 and fpt's timezone offset, in the clock change's zone at anchorMs
	hz1 := stsMs / 4064256
	g = SetGridField(g, "hz1", strconv.FormatInt(hz1, 10))
	g = SetGridField(g, "dd2", strconv.FormatInt(hz1/23, 10))
	if w, ok := GetGridField(g, "ww8"); ok && strings.TrimSpace(w) != "0" {
		g = SetGridField(g, "ww8", strconv.FormatInt(hz1/23/6, 10))
	}
	if ua != "" {
		g = SetGridField(g, "ucs", strconv.Quote(strconv.Itoa(uaCharSum(ua))))
	}
	if _, ok := GetGridField(g, "jsrf1"); ok {
		j1, j2 := jsrfPair(rng, stsMs)
		g = SetGridField(g, "jsrf1", strconv.Itoa(j1))
		g = SetGridField(g, "jsrf2", strconv.Itoa(j2))
	}

	// clone_mouse_ours: OUR generated mouse stream in place of the provider's move rows, over the same span
	// (from the clone's first move to its claimed age) and inside the clone's window; the provider's click rows
	// stay. mc, mevl, tovl and tst follow, so the clone stays self-consistent. Applied before ajr/dvc, which
	// hash tovl.
	if expOn(activity, "clone_mouse_ours") {
		g = cloneWithOurMouse(g, anchorMs, expOn(activity, "mouse60"))
	}
	// clone_mouse_shift: the clone's OWN path, moved as a whole by a per-session offset (120-300 px across,
	// 80-200 px down/up) — same speeds and timing, different place on the page. Does position matter?
	// clone_device_pool: a different machine from device_pool.json in the clone, on every post (the opening
	// post keeps its empty dme/doe), the even sww keys dropped so no GPU string is left behind. Kept only when the
	// session's whole recorded path fits the new window; otherwise the clone keeps its own machine.
	if expOn(activity, "clone_device_pool") {
		if ng := cloneWithPoolDevice(g, anchorMs, postIdx); cloneMouseFits(ng, anchorMs, prog) {
			g = ng
		}
	}
	if expOn(activity, "clone_realtime") {
		var ok bool
		g, ok = retimeCloneGrid(g, gridInt(b.Canon, "ssts"), sendMs, anchorMs, activity[0])
		if !ok {
			return "", false
		}
	}
	if expOn(activity, "clone_mouse_shift") {
		g = cloneShiftMouse(g, anchorMs, expOn(activity, "clone_realtime"))
	}
	// clone_age_late: the clone's active posts claim to have been sent 1.5-2.5 s after their last event
	// (the provider's go out 3-280 ms after it). Same late-by per session, so the ages stay ordered.
	if expOn(activity, "clone_age_late") && !expOn(activity, "clone_realtime") && postIdx > 0 {
		late := 1500 + int(anchorMs%1001)
		g = SetGridField(g, "delt", strconv.Itoa(gridInt(g, "delt")+late))
		g = SetGridField(g, "ssts", strconv.Itoa(gridInt(g, "ssts")+late))
	}
	//   clone_misc_ours: the canonical's values for the small constant fields our generator never varies
	//   (form frames, capability blocks, fct, …) in place of the provider's.
	if expOn(activity, "clone_misc_ours") && postIdx > 0 {
		for _, k := range cloneMiscKeys {
			if v, ok := GetGridField(loginCanonRaw, k); ok && strings.Count(g, `"`+k+`":`) == 1 {
				g = SetGridField(g, k, v)
			}
		}
	}

	delt := gridInt(g, "delt")
	tovl := gridInt(g, "tovl")
	ajrVal, _ := RowlessAjr(sd.Ajr, rng, delt, ua, gridInt64(g, "sts")) // Rowless() was checked on entry
	g = SetGridField(g, "ajr", strconv.Quote(ajrVal))
	if v, ok := dvcPermFromCanonical(g); ok {
		post := postIdx
		if ajt, ok := GetGridField(g, "ajt"); ok {
			if f := strings.Split(strings.Trim(ajt, `"`), ","); len(f) == 2 {
				post = atoiOr(f[1], postIdx)
			}
		}
		prefix, n := synthDvcPrefix(tovl, post, delt, ajrVal, stsMs, ua)
		g = replaceBetween(g, `"dvc":"`, `"`, prefix+","+strconv.Itoa(n)+","+v)
	}

	// Bisection toggles (grid_clone cleared 10/10 on 10-12): put one of OUR blocks back into the clone.
	//   clone_sww_odd    the clone's sww without the even keys, as our generator and the real browser send it
	//   clone_meta_ours  our plaintext meta pattern and f3 instead of the provider post's
	// The even keys are dropped on EVERY clone since 2026-11-16, toggle or not: real Chrome sends 28 sww keys
	// (s024 swrt wrt + the odd s025..s073), the recordings carry 53-54. clone_sww_odd is kept as a name so old
	// arms still parse. GOFAST_SWW=legacy replays the recording's sww as it was (the pre-11-16 default), for A/B.
	swwAsChrome := config.Get("GOFAST_SWW") != "legacy"
	gen1205 := gen1205For(sd) // PER-DELIVERY, detected in the sandbox and cached on ScriptData; env is debug-only
	// A GEN1205 delivery sends the FULL doubled sww (every even member s026..s074 repeats its odd twin), NOT
	// the reduced odd-only shape the non-GEN1205 deliveries use. So strip to odds only when the delivery is
	// NOT GEN1205; for a GEN1205 one keep the donor's pairs (expandSwwPairs below mirrors each patched odd
	// value into its even twin after identity patching). Confirmed 2026-12-09 on delivery 9nf: Hyper passed
	// username-lookup 8/8 with the doubled sww + GEN1205 block; ours, which stripped BOTH, cleared _abck but
	// failed lookup 2/9 — the same "clears abck, fails lookup" signature a shape mismatch always leaves.
	if !gen1205 && (swwAsChrome || expOn(activity, "clone_sww_odd")) && postIdx > 0 {
		g = adaptSwwOnly(g)
	}
	// fwd.fmz: the pool recordings (and our canonical) carry a STALE "1" on full posts, but real Chrome 158 —
	// and Hyper's passing same-delivery sensor — send "2" (the single systematic ours-vs-Hyper body-value diff
	// isolated 2026-12-06: ours==our-old-capture=="1" across two different devices, Hyper=="2"). The opening
	// post is "" on both sides and the donor already carries it, so only the full posts are corrected.
	if postIdx > 0 {
		g = SetGridField(g, "fmz", loginFullPostFmz)
	}
	// sww.s024: the cleared recordings AND Hyper say 0; our canonical (one real-Chrome capture) says 300. We used
	// to override the recording's 0 with 300 by default. A same-delivery A/B (2026-11-26) measured ours (300)
	// failing username-lookup 4/5 while Hyper (0) + the cleared recordings passed, and a re-run with s024=0
	// brought ours to 5/5 and www-sbsd=accepted — so 0 is now the default (the recording's value stands). The
	// 300 override is opt-in via sww_s024_300 for A/B. (sww_s024_0 kept as a no-op name for back-compat.)
	if swwAsChrome && postIdx > 0 && expOn(activity, "sww_s024_300") {
		if sww, ok := GetGridField(g, "sww"); ok && strings.Contains(sww, `"swrt":`) && strings.Count(g, `"s024":`) == 1 {
			if v, ok := GetGridField(loginCanonRaw, "s024"); ok {
				g = SetGridField(g, "s024", v)
			}
		}
	}
	//   clone_device_ours  our canonical machine's values for every device-pool key (screen, GPU, ssh, memory,
	//                      perf, dme/doe, wsl) in place of the provider's — the mirror image of device_pool
	if expOn(activity, "clone_device_ours") && postIdx > 0 {
		for _, k := range devicePoolKeys {
			if v, ok := GetGridField(loginCanonRaw, k); ok && strings.Count(g, `"`+k+`":`) == 1 {
				g = SetGridField(g, k, v)
			}
		}
	}
	meta, f3 := b.Meta, b.Field3
	// Chrome's opening post carries 2048 here and 0 on every later one (vendor fixture, Windows harvest,
	// RE_STATE.md "2048"); every recording in the pool has 0 on all posts. clone_f3_open puts Chrome's 2048
	// back on the opening post for A/B (default off: the recorded value, the body that cleared 10/10).
	// clone_meta_ours (below) sets it too, as part of swapping in our whole meta pattern.
	if postIdx == 0 && expOn(activity, "clone_f3_open") {
		f3 = 2048
	}
	if extra > 0 {
		meta = quietMeta(b.Meta)
	}
	if expOn(activity, "clone_meta_ours") {
		sc2 := drawSessionConstants(rand.New(rand.NewSource(anchorMs)))
		meta, f3 = loginMeta(postIdx, sc2.MetaB, sc2.MetaF), 0
		if postIdx == 0 {
			f3 = 2048
		}
	}

	if gen1205 && postIdx > 0 {
		g = expandSwwPairs(g) // even sww members (s026..s074) := their odd twins, after all identity patching
	}
	g = addCurrentGenFields(g, gen1205) // oed, rext always (the current script emits them); sww.ext only when GEN1205
	// The top-level s219..s240 block is a SEPARATE per-delivery feature from the doubled sww — some GEN1205
	// deliveries carry it, ECdASLc2 (2026-12-10) does not. Gate it on its OWN signal (scriptGenV2), not on
	// gen1205: the ECdASLc2 A/B showed the doubled sww clears _abck while that delivery ships NO s219 block, so
	// adding s219 off the gen1205 verdict made the body structurally wrong (cleared _abck but failed lookup).
	// Otherwise STRIP it, which also removes any copy a grid_clone donor brought from its own (s219) capture.
	if scriptGenV2For(sd) {
		g = addScriptGenV2Fields(g, true)
	} else {
		g = stripScriptGenV2Fields(g)
	}
	// fct == 1 on ALL posts of a cleared session (login.go: the generator hard-codes 1; gofast once emitted
	// 61-116, a bug). The grid_clone donor can carry its own fct (e.g. 3) — a stale value that does NOT match
	// a current cleared session. A same-delivery A/B (2026-11-26, runs/ab-hyper) measured ours fct=3 failing
	// username-lookup 4/5 while Hyper's fct=1 passed 5/5 on the identical delivery/IP, so normalise it to the
	// cleared invariant here too (clone_misc_ours already did this as part of a larger swap; this makes it the
	// default for the one field the A/B implicates).
	if _, ok := GetGridField(g, "fct"); ok {
		g = SetGridField(g, "fct", "1")
	}
	transposed := transpose(g, ":", transposeSeed)
	return "3;0;1;" + strconv.Itoa(f3) + ";" + strconv.Itoa(cipherSeed) + ";" +
		encodeV3(section0, meta, cipherSeed, transposed), true
}

// quietContinuation turns a recording's last grid into the post `extra` posts after it, sent with nothing new
// happening on the page: the events of the last post are not sent again (kev, oev, if empty; kevl 1, kc 0), the
// post counters move on (pc, ajt "1,<post>"), and the age moves by the few ms Chrome's quiet posts show (lock.har
// post 4 -> 5: delt and ssts +10). Device, behaviour totals (mevl, mc, tovl, tst) and every constant stay.
func quietContinuation(g string, postIdx, extra int, rng *rand.Rand) string {
	for _, k := range []string{"kev", "oev", "if"} {
		if _, ok := GetGridField(g, k); ok {
			g = SetGridField(g, k, `""`)
		}
	}
	g = SetGridField(g, "kevl", "1")
	g = SetGridField(g, "kc", "0")
	g = SetGridField(g, "pc", strconv.Itoa(gridInt(g, "pc")+extra))
	age := gridInt(g, "delt")
	for i := 0; i < extra; i++ {
		age += 8 + rng.Intn(60)
	}
	g = SetGridField(g, "delt", strconv.Itoa(age))
	g = SetGridField(g, "ssts", strconv.Itoa(age))
	if _, ok := GetGridField(g, "ajt"); ok {
		g = SetGridField(g, "ajt", strconv.Quote("1,"+strconv.Itoa(postIdx)))
	}
	return g
}

// quietMeta is the plaintext meta `A,B,C,D,E,F` of a quiet post: the session constants B and F kept, C 0, D 0,
// E 1, A small (lock.har posts 4-5: "4,28,0,0,1,88" after "6,28,0,0,3,88").
func quietMeta(m string) string {
	f := strings.Split(m, ",")
	if len(f) != 6 {
		return m
	}
	return "4," + f[1] + ",0,0,1," + f[5]
}

// cloneMiscKeys are the constant non-device, non-behaviour fields where our canonical and the provider differ
// (PLAN.md 10-11): the form-frame lists, s017/s171, fct, and the capability blocks s170/s177/s183.
var cloneMiscKeys = []string{"ffs", "inf", "s017", "s171", "fct", "s170", "s177", "s183"}

// cloneWithOurMouse swaps the clone's move rows for our generator's (see clone_mouse_ours).
func cloneWithOurMouse(g string, anchorMs int64, sixty bool) string {
	raw, ok := GetGridField(g, "mev")
	if !ok {
		return g
	}
	var mev string
	if json.Unmarshal([]byte(raw), &mev) != nil || mev == "" {
		return g
	}
	var clicks []mouseRow
	first := -1
	for _, row := range strings.Split(strings.TrimSuffix(mev, ";"), ";") {
		f := strings.Split(row, ",")
		if len(f) < 5 {
			continue
		}
		r := mouseRow{idx: atoiOr(f[0], 0), typ: atoiOr(f[1], 1), t: atoiOr(f[2], 0), x: atoiOr(f[3], 0), y: atoiOr(f[4], 0)}
		if r.typ == 1 {
			if first < 0 {
				first = r.t
			}
			continue
		}
		clicks = append(clicks, r)
	}
	if first < 0 {
		return g
	}
	age := gridInt(g, "delt")
	ours, times := sessionMouseStreamOpt(anchorMs, gridInt(g, "wiw"), gridInt(g, "wih"), sixty)
	// our stream starts ~350-500 ms after its origin; place that origin so our first move lands on the clone's
	offset := first
	if len(ours) > 0 {
		offset = first - ours[0].t
	}
	for i := range ours {
		ours[i].t += offset
	}
	ours = mouseRowsUpTo(ours, age)
	moves := mouseEventsUpTo(times, age-offset)
	// merge the provider's clicks back in by time; each click is one more event in the global counter
	var rows []mouseRow
	ci := 0
	extra := 0
	for _, r := range ours {
		for ci < len(clicks) && clicks[ci].t <= r.t {
			c := clicks[ci]
			c.idx = r.idx + extra
			rows = append(rows, c)
			extra++
			ci++
		}
		r.idx += extra
		rows = append(rows, r)
	}
	for ; ci < len(clicks); ci++ {
		c := clicks[ci]
		c.idx = moves + extra
		rows = append(rows, c)
		extra++
	}
	oldMevl := gridInt(g, "mevl")
	newMevl := mevlOf(rows)
	mc := moves + extra
	if len(rows) > mc {
		mc = len(rows)
	}
	tovl := gridInt(g, "tovl") - oldMevl + newMevl
	tst := gridInt(g, "tst")
	if old := gridInt(g, "tovl"); old > 0 {
		tst = int(int64(tst) * int64(tovl) / int64(old))
	}
	g = SetGridField(g, "mev", strconv.Quote(formatMev(rows)))
	g = SetGridField(g, "mc", strconv.Itoa(mc))
	g = SetGridField(g, "mevl", strconv.Itoa(newMevl))
	g = SetGridField(g, "tovl", strconv.Itoa(tovl))
	g = SetGridField(g, "tst", strconv.Itoa(tst))
	return g
}

// cloneWithPoolDevice puts the session's pool machine into one clone post (see clone_device_pool).
func cloneWithPoolDevice(g string, anchorMs int64, postIdx int) string {
	keys := devicePoolKeys
	if postIdx == 0 {
		keys = nil
		for _, k := range devicePoolKeys {
			if k != "dme" && k != "doe" {
				keys = append(keys, k)
			}
		}
	}
	oldDm, oldDe := gridInt(g, "dmvl"), gridInt(g, "devl")
	g, _ = applyPoolDevice(g, anchorMs, keys...)
	if postIdx > 0 {
		g = adaptSwwOnly(g)
		// dmvl/devl are the dme/doe durations and tovl sums them: keep all three in step with the new machine
		dm, de := oldDm, oldDe
		if v, ok := fieldValue(g, "dme"); ok {
			if f := strings.Split(v, ","); len(f) > 1 {
				dm = atoiOr(f[1], dm)
			}
		}
		if v, ok := fieldValue(g, "doe"); ok {
			if f := strings.Split(v, ","); len(f) > 1 {
				de = atoiOr(f[1], de)
			}
		}
		g = SetGridField(g, "dmvl", strconv.Itoa(dm))
		g = SetGridField(g, "devl", strconv.Itoa(de))
		g = SetGridField(g, "tovl", strconv.Itoa(gridInt(g, "tovl")-oldDm-oldDe+dm+de))
	}
	return g
}

// cloneMouseFits reports whether the session's recorded path (its last post, the longest) fits inside the
// window this grid now reports — the condition for swapping the machine without pushing rows off-screen.
func cloneMouseFits(g string, anchorMs int64, prog Progression) bool {
	w, h := gridInt(g, "wiw"), gridInt(g, "wih")
	if w == 0 || h == 0 || len(prog.Posts) == 0 {
		return false
	}
	raw, ok := GetGridField(prog.Posts[len(prog.Posts)-1].Canon, "mev")
	if !ok {
		return true
	}
	var mev string
	if json.Unmarshal([]byte(raw), &mev) != nil {
		return true
	}
	minX, minY, maxX, maxY := 1<<30, 1<<30, -1, -1
	for _, row := range strings.Split(strings.TrimSuffix(mev, ";"), ";") {
		if f := strings.Split(row, ","); len(f) >= 5 {
			x, y := atoiOr(f[3], 0), atoiOr(f[4], 0)
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
		}
	}
	return maxX < 0 || (maxX < w-20 && maxY < h-20) || (maxX-minX < w-41 && maxY-minY < h-41)
}

// cloneShiftMouse translates every mev row of the clone (see clone_mouse_shift), keeping the counters
// consistent. The offset is chosen so the whole path stays inside the window.
func cloneShiftMouse(g string, anchorMs int64, preserveTime bool) string {
	raw, ok := GetGridField(g, "mev")
	if !ok {
		return g
	}
	var mev string
	if json.Unmarshal([]byte(raw), &mev) != nil || mev == "" {
		return g
	}
	var rows []mouseRow
	minX, minY, maxX, maxY := 1<<30, 1<<30, -1, -1
	for _, row := range strings.Split(strings.TrimSuffix(mev, ";"), ";") {
		f := strings.Split(row, ",")
		if len(f) < 5 {
			continue
		}
		r := mouseRow{idx: atoiOr(f[0], 0), typ: atoiOr(f[1], 1), t: atoiOr(f[2], 0), x: atoiOr(f[3], 0), y: atoiOr(f[4], 0)}
		rows = append(rows, r)
		minX, minY, maxX, maxY = min(minX, r.x), min(minY, r.y), max(maxX, r.x), max(maxY, r.y)
	}
	if len(rows) == 0 {
		return g
	}
	w, h := gridInt(g, "wiw"), gridInt(g, "wih")
	rr := rand.New(rand.NewSource(anchorMs ^ 0x7368696674)) // "shift"
	dx := 120 + rr.Intn(181)
	if rr.Intn(2) == 0 {
		dx = -dx
	}
	dy := 80 + rr.Intn(121)
	if rr.Intn(2) == 0 {
		dy = -dy
	}
	// keep inside the window: pull the offset back toward zero where it would leave it
	dx = max(min(dx, w-21-maxX), -minX)
	dy = max(min(dy, h-21-maxY), -minY)
	for i := range rows {
		rows[i].x += dx
		rows[i].y += dy
	}
	oldMevl, newMevl := gridInt(g, "mevl"), mevlOf(rows)
	tovl := gridInt(g, "tovl") - oldMevl + newMevl
	tst := gridInt(g, "tst")
	if old := gridInt(g, "tovl"); old > 0 && !preserveTime {
		tst = int(int64(tst) * int64(tovl) / int64(old))
	}
	g = SetGridField(g, "mev", strconv.Quote(formatMev(rows)))
	g = SetGridField(g, "mevl", strconv.Itoa(newMevl))
	g = SetGridField(g, "tovl", strconv.Itoa(tovl))
	g = SetGridField(g, "tst", strconv.Itoa(tst))
	return g
}

// expandSwwPairs is the inverse of adaptSwwOnly for a GEN1205 delivery: it keeps every even sww member
// (s026..s074) and sets it to the SAME value as its odd twin (s025..s073). That is exactly the shape the
// live GEN1205 delivery and Hyper send — the pairs are byte-identical (verified 2026-12-09 on delivery 9nf:
// Hyper's sww carried s025==s026, s069==s070, ... s073==s074). The donor already holds the even keys in the
// right order, but identity patching only touches the odd members, so mirroring the odd value into the even
// twin here keeps the device identity internally consistent (e.g. s069 and s070 the same rotated GPU). It
// runs after all patching, so it is a value overwrite, not an insert; a key the donor lacks is left absent.
func expandSwwPairs(g string) string {
	sww, ok := GetGridField(g, "sww")
	if !ok {
		return g
	}
	orig := sww
	for _, even := range legacySwwKeys { // s026, s028, ... s074
		n, err := strconv.Atoi(strings.TrimPrefix(even, "s"))
		if err != nil {
			continue
		}
		odd := "s0" + strconv.Itoa(n-1) // n-1 is 25..73 (two digits): s026 -> s025, s074 -> s073
		if v, ok := GetGridField(sww, odd); ok {
			if _, has := GetGridField(sww, even); has {
				sww = SetGridField(sww, even, v)
			}
		}
	}
	if sww != orig {
		g = SetGridField(g, "sww", sww)
	}
	return g
}

// adaptSwwOnly drops the legacy (even) sww keys, as adaptToCurrentScriptGen does for our grid, without adding
// the s1xx fields (the clone already carries its own).
func adaptSwwOnly(g string) string {
	sww, ok := GetGridField(g, "sww")
	if !ok {
		return g
	}
	trimmed := sww
	for _, k := range legacySww() {
		trimmed = deleteObjectKey(trimmed, k)
	}
	if trimmed != sww {
		g = SetGridField(g, "sww", trimmed)
	}
	return g
}
