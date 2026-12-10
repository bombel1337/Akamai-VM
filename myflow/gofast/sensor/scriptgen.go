package sensor

import (
	"fmt"
	"math/rand"
	"strings"

	"gofast/akamai/config"
)

// scriptgen.go brings the canonical's FIELD SET up to the generation of script akamai is currently
// serving. It is not about values — it is about which keys exist at all.
//
// WHY. login_canonical.json was captured in August 2026 and agrees key-for-key with sensor/vendor/, the
// 2026-08-19 fixture that CLEARED. Against a delivery served on 2026-09-10, `vendor accept --dump` put
// the vendor's payloads and ours side by side in ONE session — same delivery, same transport, same
// second — and the field sets no longer match:
//
//	post2   ours 120 fields / 4791 B      vendor 129 fields / 3878 B     (+913 bytes)
//	          sww    ours 54 keys 2190 B     vendor 28 keys 1104 B          +1086
//	          keys ONLY in vendor: s166 s170 s171 s172 s177 s180 s181 s183 s184
//
// Both differences are systematic, not incidental:
//
//   - The 26 sww keys we carry and the vendor does not are exactly the EVEN ones, s026 through s074,
//     plus `ext`. The vendor's sww is `s024 swrt wrt` followed by every ODD key s025..s073 and nothing
//     else. That is a rule, not a coincidence, and it accounts for the whole size gap on its own.
//   - The nine top-level fields appear in one contiguous run in the trailing s-block, between s163 and
//     fwd — slots we currently skip straight over. No capture anywhere in this repo contains them.
//
// The two field sets are otherwise IDENTICAL, in the same order, for all 52 keys they share. That is
// what makes this a version drift rather than a device difference: a Mac and a Windows machine disagree
// about VALUES, never about which keys the script collects.
//
// This also fits the history. gofast cleared 3/3 in Session 13 cont.36 and clears ~1/3 today with no
// change in between that touches the field set — the script moved, not us.
//
// Escape hatches, for measuring each half against a live run:
//
//	GOFAST_SWW=legacy   keep the even sww keys (pre-September field set)
//	GOFAST_S1XX=off     do not add the nine new top-level fields

// legacySwwKeys are the sww members the current script no longer emits: `ext` and every even-numbered
// key. Listed explicitly rather than computed from parity so that a future capture showing one of them
// alive again is a one-line edit with a visible diff.
//
// `ext` came back on 2026-10-30 (addCurrentGenFields), so it is dropped only with GOFAST_GEN1030=off.
var legacySwwKeys = []string{
	"s026", "s028", "s030", "s032", "s034", "s036", "s038", "s040", "s042", "s044", "s046", "s048",
	"s050", "s052", "s054", "s056", "s058", "s060", "s062", "s064", "s066", "s068", "s070", "s072",
	"s074",
}

// legacySww is legacySwwKeys plus `ext` when the 2026-10-30 field set is switched off.
func legacySww() []string {
	if config.Get("GOFAST_GEN1030") == "off" {
		return append([]string{"ext"}, legacySwwKeys...)
	}
	return legacySwwKeys
}

// newTopLevelField is one field the current script emits that our canonical predates. `before` names the
// key it must be inserted ahead of, so the emitted key ORDER matches the vendor's exactly.
type newTopLevelField struct {
	name   string
	before string
	value  string
}

// currentGenFields are the nine fields, with the values observed on the live vendor payload.
//
// HONEST CAVEAT on the values. The field SET here is measured and certain; these VALUES are copied from
// a vendor payload produced on the sandbox's Mac profile, and I cannot read their semantics out of the
// script (the script builds these key names dynamically, so they do not appear as literals to grep).
// Most are plainly environment-neutral — a bare "0"/"1"/"e"/"false", or a uniform run of zeros — but
// s177 and s170 carry what look like device measurements, and s183 opens with a hash. If a live run
// shows the set helping while these two hurt, they are the first place to look.
var currentGenFields = []newTopLevelField{
	{"s166", "s173", `"false"`},
	{"s170", "s173", `"c:89|s3:37,296|s4:51,408|s5:1,8"`},
	{"s171", "s173", `"c:18|s1:8|s2:8|s3:8|s4:8|s5:8|s6:8|s7:8|s8:8|s9:8|s10:8|s11:8|s12:8|s14:8|s15:8|s16:8|s17:8|s18:8|s19:8"`},
	{"s172", "s173", `"0"`},
	{"s177", "fwd", `"s1:-90|s2:discrete|s3:undefined,undefined,undefined,undefined|s4:undefined|s5:2048,1024"`},
	{"s180", "fwd", `"e"`},
	{"s181", "fwd", `"1"`},
	{"s183", "fwd", `"d22063e6|s1:0|s2:0|s3:0|s4:0|s5:0|s6:0|s7:0|s8:0|s9:0|s10:0"`},
	{"s184", "fwd", `"1,0"`},
}

// adaptToCurrentScriptGen rewrites a canonical grid's field set to match the script generation now being
// served. Returns the grid unchanged for any field it cannot place unambiguously.
func adaptToCurrentScriptGen(canon string) string {
	if config.Get("GOFAST_SWW") != "legacy" {
		if sww, ok := GetGridField(canon, "sww"); ok {
			trimmed := sww
			for _, k := range legacySww() {
				trimmed = deleteObjectKey(trimmed, k)
			}
			if trimmed != sww {
				canon = SetGridField(canon, "sww", trimmed)
			}
		}
	}
	if config.Get("GOFAST_S1XX") != "off" {
		// Forward order. Each insertion lands immediately before the anchor, so fields sharing one anchor
		// accumulate in front of it in the order inserted — s177, s180, s181, s183, s184, fwd.
		for _, f := range currentGenFields {
			canon = insertGridFieldBefore(canon, f.before, f.name, f.value)
		}
	}
	return canon
}

// addCurrentGenFields adds the fields the script served on 2026-10-30 emits and our grids (login_canonical,
// grid_pool) predate. Measured on bypass.fast's posts of that day (their.har; runs\ab-1030 has them too),
// www and accounts alike, every post the same value:
//
//	oed       [0,0,0,0,0]   every post, between pmte and tab
//	rext      "0"           the full posts (those with the s1xx block), between s184 and fwd
//	sww.ext   "1|0,0,0"     the full sww (not the opening post's reduced {"s024":-1}), between s024 and swrt
//
// Ours had none of the three (129 fields against 131 on a full post). Fields already present are left
// alone. GOFAST_GEN1030=off leaves the grid as it was.
func addCurrentGenFields(g string, gen1205 bool) string {
	if config.Get("GOFAST_GEN1030") == "off" {
		return g
	}
	g = insertGridFieldBefore(g, "tab", "oed", "[0,0,0,0,0]")
	if strings.Contains(g, `"s184":`) {
		g = insertGridFieldBefore(g, "fwd", "rext", `"0"`)
	}
	// sww.ext is NOT part of GEN1030 proper and belongs to the DOUBLED-SWW (gen1205) feature, NOT the s219 block:
	// the 2026-12-07/08 non-GEN1205 deliveries (realbrows.har, CE8 sandbox) emit oed+rext but NO sww.ext, while
	// the doubled-sww deliveries (2026-12-05/06 and ECdASLc2 12-10) do. So own ext entirely here, keyed on
	// gen1205: add it when the delivery doubles sww, else strip any a grid_clone donor carried from its own
	// (doubled-sww) capture. stripScriptGenV2Fields no longer touches ext — that was the 12-10 coupling bug that,
	// after the gen1205/scriptGenV2 split, let a doubled-sww-but-no-s219 delivery lose the ext it needs.
	if gen1205 {
		if sww, ok := GetGridField(g, "sww"); ok && strings.Contains(sww, `"swrt":`) {
			if nw := insertGridFieldBefore(sww, "swrt", "ext", `"1|0,0,0"`); nw != sww {
				g = SetGridField(g, "sww", nw)
			}
		}
	} else if sww, ok := GetGridField(g, "sww"); ok {
		if nw := deleteObjectKey(sww, "ext"); nw != sww {
			g = SetGridField(g, "sww", nw)
		}
	}
	return g
}

// scriptGenV2SBlock is the contiguous s2xx run a 2026-12-05 accounts script (delivery Y9GcWPs4)
// collects that our canonical AND the grid_pool donors predate — it sits immediately before `sde`.
// Measured on the live Hyper payload (myflow/gofast/runs/abdiff/flow0*_hyper): ours omitted every one
// of these and FAILED the zalando-solutions app 10/10, while Hyper sent them all and PASSED 10/10 in
// the same window (not a wave — a wave halts Hyper too). So the field SET is the deficiency.
//
// VALUES — honest caveat (same spirit as currentGenFields; this file is about which keys EXIST):
//   - s225 is Zalando's computed theme colors ("rgb(0, 117, 255)|rgb(16, 16, 16)") — page-level,
//     device- and delivery-neutral, safe to replay.
//   - s227/s231..s235/s236/s239/s240 are bare constants ("0"/"0,0"/""/"1") — environment-neutral.
//   - s219 ("9802161a-45") is a SCRIPT/DELIVERY constant: it is byte-identical across two same-delivery
//     (K6wHhVCc) sensors captured on DIFFERENT physical devices (Intel Arc vs AMD Radeon), so replaying
//     it is correct for that delivery.
//   - s222 is a DEVICE-FINGERPRINT hash, NOT delivery-keyed (2026-12-07 finding): the two same-delivery
//     K6wHhVCc sensors above carry DIFFERENT s222 — Hyper's Intel device "24b9f740" vs our AMD device
//     "e215b759" — so this hardcoded "e215b759" (from the Y9GcWPs4 device) is wrong on every device but
//     that one, and on the grid_clone path it is bolted onto the donor's OWN (different) din/dsi, an
//     internal inconsistency. It is NOT a hard gate (the 2026-12-05 live A/B passed ours 10/10 WITH this
//     block, stale s222 included). Reversal is blocked offline: it is not a simple 32-bit hash
//     (crc32/fnv/djb2/sdbm/murmur3/md5|sha-prefix) of any single device field (dsi.wre/wev, wsl, din,
//     s148..s153) nor obvious concatenations — verified against BOTH ground-truth (device->s222) pairs.
//     A true fix needs the VM decompiler on the s222 computation or a non-corrupting full-post akrun
//     capture; deferred because it is not gating. Replayed as observed so the field set stays complete.
//     (perf, which VARIES per session, is generated separately in addScriptGenV2Fields.)
var scriptGenV2SBlock = []newTopLevelField{
	{"s219", "sde", `"9802161a-45"`},
	{"s222", "sde", `"e215b759"`},
	{"s225", "sde", `"rgb(0, 117, 255)|rgb(16, 16, 16)"`},
	{"s227", "sde", `"0,0"`},
	{"s231", "sde", `"0"`},
	{"s232", "sde", `"0"`},
	{"s233", "sde", `"0"`},
	{"s234", "sde", `"0"`},
	{"s235", "sde", `"0"`},
	{"s236", "sde", `""`},
	{"s239", "sde", `""`},
	{"s240", "sde", `"1"`},
}

// perfSteps are the quantised ratios the live `perf` object's three members were observed to take
// (0.00..0.40 in 0.1 steps, varying per session across the 5 sampled Hyper posts).
var perfSteps = []string{"0.00", "0.10", "0.20", "0.30", "0.40"}

// addScriptGenV2Fields brings a grid up to the 2026-12-05 script generation: the nested `perf` object
// (before `pev`) and the s2xx block (before `sde`). Both the grid_clone path (donors predate these) and
// the fresh generator need it. DEFAULT ON since the 2026-12-05 live ours-vs-Hyper A/B (ours 10/10 with the
// block vs 7/10 without); GOFAST_GEN1205=off reverts. `insertGridFieldBefore` no-ops on any field already
// present or any anchor missing/ambiguous, so it can never corrupt a grid.
func addScriptGenV2Fields(g string, gen1205 bool) string {
	// PER-DELIVERY, default OFF. akamai serves MIXED script generations concurrently: the 2026-12-05/06
	// deliveries (Y9GcWPs4; runs/abdiff + runs/confirm hyper) DID emit this block and GEN1205-on cleared the
	// app 10/10 then — but the 2026-12-07 (CE8… sandbox) and 2026-12-08 (realbrows.har, Chrome 158) deliveries
	// DO NOT emit perf/s219..s240/sww.ext at all (37-field full post, not 50). Blanket-adding them made our
	// body structurally wrong for a non-GEN1205 delivery: it cleared _abck but FAILED username-lookup, while a
	// request-based bypass passed on the same delivery. So add this block only when the caller KNOWS the live
	// delivery is a GEN1205 one (GOFAST_GEN1205=on); otherwise ours tracks the current script, which omits it.
	// stripScriptGenV2Fields drops any copy a grid_clone donor carried from its own (GEN1205) capture.
	if !gen1205 {
		return g
	}
	// Full posts only. The opening post is REDUCED — the device/perf sweep has not run, so the live
	// Hyper p0 carries none of this block (runs/abdiff/flow01_hyper/p0). s184 (the s1xx block) is present
	// only on full posts, so its presence is the full-post marker — the signal addCurrentGenFields uses
	// to gate `rext`.
	if !strings.Contains(g, `"s184":`) {
		return g
	}
	// The s2xx block first: the top-level s236/s239/s240 must be inserted BEFORE the perf object, because
	// perf nests its own s236/s239/s240 and insertGridFieldBefore no-ops on any name already present.
	// Forward order: each insert lands immediately before `sde`, so they accumulate s219..s240 in order.
	for _, f := range scriptGenV2SBlock {
		g = insertGridFieldBefore(g, f.before, f.name, f.value)
	}
	// perf: three small per-session ratios. Seed from the grid text so it is stable within a post but
	// varies across sessions (no signature change to thread anchorMs through both call sites).
	r := rand.New(rand.NewSource(djb2Signals(g)))
	step := func() string { return perfSteps[r.Intn(len(perfSteps))] }
	perf := fmt.Sprintf(`{"s236":%q,"s239":%q,"s240":%q}`, step(), step(), step())
	g = insertGridFieldBefore(g, "pev", "perf", perf)
	return g
}

// stripScriptGenV2Fields removes the s219..s240 block (perf + the s2xx run) from a grid, so a body built for a
// delivery WITHOUT that block carries none of it — even when a grid_clone donor was itself recorded on a delivery
// that had it and brought these fields along. It is the inverse of addScriptGenV2Fields; called whenever
// scriptGenV2 is off. It does NOT touch sww.ext — that belongs to the doubled-sww (gen1205) feature and is owned
// by addCurrentGenFields (12-10 split). deleteObjectKey no-ops on an absent key, so this is safe on any grid.
func stripScriptGenV2Fields(g string) string {
	g = deleteObjectKey(g, "perf")
	for _, f := range scriptGenV2SBlock {
		g = deleteObjectKey(g, f.name)
	}
	return g
}

// deleteObjectKey removes `"key":<value>` from a JSON object's TEXT, together with exactly one adjoining
// comma, leaving the rest byte-identical. Returns obj unchanged when the key is absent or appears more
// than once (ambiguous target — never guess which one was meant).
func deleteObjectKey(obj, key string) string {
	marker := `"` + key + `":`
	i := strings.Index(obj, marker)
	if i < 0 || strings.Count(obj, marker) != 1 {
		return obj
	}
	end := scanJSONValue(obj, i+len(marker))
	if end < 0 {
		return obj
	}
	switch {
	case end < len(obj) && obj[end] == ',':
		end++ // a member with something after it: take the comma that follows
	case i > 0 && obj[i-1] == ',':
		i-- // the last member: take the comma before it instead
	}
	return obj[:i] + obj[end:]
}

// insertGridFieldBefore inserts `"name":value,` immediately ahead of the `before` key, so the resulting
// key order matches the vendor's. Returns canon unchanged when `name` is already present, or when
// `before` is absent or ambiguous.
func insertGridFieldBefore(canon, before, name, value string) string {
	if strings.Contains(canon, `"`+name+`":`) {
		return canon
	}
	marker := `"` + before + `":`
	if strings.Count(canon, marker) != 1 {
		return canon
	}
	i := strings.Index(canon, marker)
	return canon[:i] + `"` + name + `":` + value + `,` + canon[i:]
}
