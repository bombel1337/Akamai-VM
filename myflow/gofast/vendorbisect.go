package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// vendorBisect finds WHICH of our fields breaks the clear.
//
// The vendor's grid clears; ours does not. Because gofast's encoder reproduces a vendor payload byte for
// byte (sensor/vendor_roundtrip_test.go), we can use the vendor's own CLEARED grid as a carrier: copy in
// ONE group of our values, re-encode, post, and see whether it still clears. A group that breaks it is
// the culprit; a group that does not is exonerated.
//
// That is a direct measurement. Diffing two grids only says what differs, not what MATTERS — and most of
// the differences (device block, counters) are legitimate variation.
//
// Each group runs in its own fresh session because _abck is monotonic.
//
// This POSTS, once per group plus a baseline.
func vendorBisect(args []string) error {
	page, ua, profile := "", "", ""
	var only []string
	singles := map[string][]string{}
	vendorShift := 0    // 0 = substitute OUR value; N>0 = substitute another VENDOR post's REAL value (post i <- post i+N)
	dvcSync := false    // recompute dvc from the PATCHED grid so a substituted dvc input does not desync the hash
	carrier := "vendor" // "vendor" = our group into the vendor's cleared grid; "ours" = the COMPLEMENT
	repeat := 1         // passes per arm; >1 turns a single unreproducible reading into a visible spread
	controlsEvery := 0  // insert a vendorbase arm every N groups, so drift is timestamped inside the sweep
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--page":
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			page = args[i]
		case "--sandbox-profile":
			// NOTE: this is WRED's sandbox profile, not gofast's own DeviceProfile (profiles.json). The two are
			// unrelated and naming them alike invites picking the wrong one.
			// wred mounts a CAPTURED DEVICE PROFILE in its sandbox, and without one on disk it falls back
			// to the profile built into the binary — a Mac. Our canonical grid is a Windows capture, so the
			// oracle and the thing under test describe different machines and every device-fingerprint
			// field disagrees (RE_STATE cont.72). `--ua` cannot fix that: it overrides only the user-agent
			// STRING the profile carries, leaving navigator.platform, the OS fields and the WebGL renderer
			// macOS. Naming a profile is the only lever that changes the machine.
			i++
			if i >= len(args) {
				return fmt.Errorf("--sandbox-profile needs a wred sandbox profile id (see `wre sandbox list`)")
			}
			profile = strings.TrimSpace(args[i])
		case "--ua":
			i++
			ua = args[i]
		case "--controls":
			// Interleave a `vendorbase` arm every N groups. Controls run once at the start only tell you the
			// channel was good THEN; a long sweep can pass into a bad window part-way and every arm after it
			// reads as a failure. Interleaving timestamps the drift, so a run can be salvaged by trusting
			// only the arms that sit between two clean controls.
			i++
			if i >= len(args) {
				return fmt.Errorf("--controls needs a count")
			}
			controlsEvery = atoiOrZero(args[i])
		case "--repeat":
			// Run each arm N times in N fresh sessions. A one-shot _abck reading is a single sample of a
			// noisy channel, and the sweep that motivated this flag showed why: twelve groups each "fixed"
			// the clear while the union of two of them did not, which no payload-dependent mechanism can
			// produce. Repeat the arms and the spread says whether a verdict is a signal at all.
			i++
			if i >= len(args) {
				return fmt.Errorf("--repeat needs a count")
			}
			repeat = atoiOrZero(args[i])
			if repeat < 1 {
				return fmt.Errorf("--repeat: want >= 1, got %q", args[i])
			}
		case "--carrier":
			// "vendor" (default): the vendor's cleared grid carries ONE group of our values — finds which
			// of our values BREAKS a clear. Once every group clears, that direction is exhausted and can
			// say nothing more; the failure is then in a field no group covers.
			// "ours": the exact complement — OUR failing grid carries one group of the VENDOR's values.
			// The group that FIXES the clear is the culprit. This is the direction that can find a fault
			// in fields the group list does not name, via the `everything` group.
			i++
			if i >= len(args) {
				return fmt.Errorf("--carrier needs vendor|ours")
			}
			carrier = args[i]
			if carrier != "vendor" && carrier != "ours" {
				return fmt.Errorf("--carrier: want vendor|ours, got %q", args[i])
			}
		case "--dvc-sync":
			// dvc is an integrity hash over tovl/delt/ajr/ajt[1]/sts/ua, so substituting any ONE of those
			// into the vendor carrier leaves the vendor's dvc hashing values that are no longer in the grid.
			// That desync — not our values — is what the un-synced run measures for those groups. With this
			// flag the dvc PREFIX is re-derived from the patched grid's own fields after substitution (n and
			// the per-delivery permutation are kept), so each arm is internally consistent again.
			dvcSync = true
		case "--vendor-shift":
			// Diagnostic: source the substituted field from vendor post (i+N) instead of our generator.
			// If a REAL-but-wrong-post value breaks the clear, the field is coupled to per-post state and
			// is effectively impossible to reproduce offline. If it clears, only the shape/range matters.
			i++
			vendorShift = atoiOrZero(args[i])
		case "--groups":
			i++
			only = strings.Split(args[i], ",")
		case "--fields":
			// treat each named field as its own group, to narrow inside a group that broke the clear
			i++
			for _, f := range strings.Split(args[i], ",") {
				f = strings.TrimSpace(f)
				if f == "" {
					continue
				}
				singles[f] = []string{f}
				only = append(only, f)
			}
		default:
			return fmt.Errorf("vendor bisect: unknown flag %q", args[i])
		}
	}
	if page == "" {
		return fmt.Errorf("usage: gofast vendor bisect --page <url> [--groups counters,keyboard,a+b,...] " +
			"[--fields dvc,tovl] [--dvc-sync] [--carrier vendor|ours] [--repeat N] [--controls N] [--sandbox-profile <id>]")
	}
	groups := sensor.BisectGroupNames()
	if len(only) > 0 {
		groups = only
	}
	groups = interleaveControls(groups, controlsEvery)

	w, err := sensor.OpenWred()
	if err != nil {
		return err
	}
	defer w.Close()

	// one warm per arm: fresh session, vendor payloads, delivery constants
	warm := func() (session, endpoint string, built []string, sd sensor.ScriptData, cipherSeed int, err error) {
		cfg := map[string]any{
			"page_url": page, "keep_payloads": true, "rounds": 3,
			"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
		}
		if ua != "" {
			cfg["user_agent"] = ua
		}
		if profile != "" {
			cfg["profile"] = profile
			// random_machine defaults TRUE and "puts every session on a different Mac", which would
			// re-randomise the very thing the profile was named to pin. Naming a profile means wanting
			// that machine.
			cfg["random_machine"] = false
		}
		session, err = w.Open("akamai", cfg)
		if err != nil {
			return
		}
		raw, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, session, 5*time.Minute)
		if serr != nil {
			return "", "", nil, sd, 0, serr
		}
		var reply struct {
			Endpoint string `json:"endpoint"`
			Posts    []struct {
				Payload string `json:"payload"`
			} `json:"posts"`
		}
		if jerr := json.Unmarshal(raw, &reply); jerr != nil {
			return "", "", nil, sd, 0, jerr
		}
		for _, p := range reply.Posts {
			if p.Payload != "" {
				built = append(built, p.Payload)
			}
		}
		if len(built) < 3 {
			return "", "", nil, sd, 0, fmt.Errorf("only %d payloads built", len(built))
		}
		sd, _, err = deliveryFromSession(built)
		if err != nil {
			return "", "", nil, sd, 0, err
		}
		cipherSeed = firstNumericToken(jarCookie(w, session, "bm_sz"))
		return session, reply.Endpoint, built, sd, cipherSeed, nil
	}

	postAll := func(session, endpoint string, payloads []string) string {
		for _, p := range payloads {
			_, _ = w.Call("post", map[string]any{"payload": p, "endpoint": endpoint}, session, 90*time.Second)
		}
		return abckStatusOf(jarCookie(w, session, "_abck"))
	}

	type outcome struct {
		group    string
		statuses []string // one per --repeat pass; more than one entry is how flakiness becomes visible
		applied  []string
	}
	var results []outcome

	// BASELINE: the carrier's own payloads, untouched — it establishes the value every arm is measured
	// against, so a run whose baseline does not behave as expected is void rather than merely odd.
	//   carrier=vendor: the vendor's payloads MUST clear (they are the thing we are transplanting into).
	//   carrier=ours:   ours MUST NOT clear (if they already do there is no failure left to localise).
	session, endpoint, built, sd, cipherSeed, err := warm()
	if err != nil {
		return fmt.Errorf("bisect baseline: %w (%s)", err, w.Stderr(10))
	}
	baseName, basePosts := "vendor payloads untouched", built
	if carrier == "ours" {
		ourPayloads, _, berr := buildOurs(page, ua, endpoint, sd, built, cipherSeed)
		if berr != nil {
			return fmt.Errorf("bisect baseline: %w", berr)
		}
		baseName, basePosts = "OUR payloads untouched", ourPayloads
	}
	// Same alignment as vendor accept: without it every arm generates the canonical's baked Chrome major
	// into whatever build the live browser is, adding a constant defect to every measurement in the sweep.
	if ua == "" {
		if aligned := alignedUA(built, sd); aligned != "" {
			ua = aligned
			fmt.Fprintf(os.Stderr, "aligning our UA to the live browser's Chrome major: %s\n", ua)
		}
	}
	warnUAMismatch(built, sd, ua)
	fmt.Fprintf(os.Stderr, "baseline: %s (delivery %s)\n", baseName, sd.Ver)
	base := postAll(session, endpoint, basePosts)
	fmt.Fprintf(os.Stderr, "  => _abck ~%s~%s\n\n", base, clearedNote(base))
	_, _ = w.Call("close", map[string]any{}, session, 20*time.Second)
	if carrier == "vendor" && base != "0" {
		return fmt.Errorf("bisect: the untouched vendor payloads did not clear (~%s~) — the run is void, retry", base)
	}
	if carrier == "ours" && base == "0" {
		return fmt.Errorf("bisect --carrier ours: our untouched payloads CLEARED — there is no failure to localise")
	}

	for _, gname := range groups {
		// --fields wins over --groups: "ajr" names both a single field and a group containing ajr+ajt,
		// and asking for the field must not silently test the pair.
		fields, ok := singles[gname]
		if !ok {
			fields, ok = sensor.BisectGroups[gname]
		}
		if !ok && strings.Contains(gname, "+") {
			// "a+b+c" runs the union of those groups as ONE arm. Needed because a risk SCORE spreads cost:
			// when no single group rescues the clear, the question becomes how many must be replaced before
			// it flips, and that is only answerable by substituting growing unions.
			fields, ok = unionGroups(gname)
		}
		if !ok {
			fmt.Fprintf(os.Stderr, "skipping unknown group %q\n", gname)
			continue
		}
		var statuses []string
		var lastApplied []string
		for rep := 0; rep < repeat; rep++ {
			session, endpoint, built, sd, cipherSeed, werr := warm()
			if werr != nil {
				return fmt.Errorf("bisect %s: %w", gname, werr)
			}

			ourPayloads, ourGrids, berr := buildOurs(page, ua, endpoint, sd, built, cipherSeed)
			if berr != nil {
				return fmt.Errorf("bisect %s: %w", gname, berr)
			}

			// CONTROL ARMS. They substitute nothing and exist only to measure the harness's own noise floor
			// from inside the sweep, in the same burst of sessions as the real arms:
			//   control    — our payloads with the body corrupted. MUST fail. A clear means a clear can happen
			//                for reasons that have nothing to do with the bytes we posted.
			//   vendorbase — the vendor's payloads untouched. MUST clear. A failure means the session, IP or
			//                rate limit has gone bad and every verdict around it is worthless.
			// Without these an arm's ~0~ cannot be told apart from drift, which is exactly the ambiguity that
			// produced a sweep where twelve groups each "fixed" the clear but the union of two of them did not.
			if gname == "control" || gname == "vendorbase" {
				arm := built
				if gname == "control" {
					arm = nil
					for _, p := range ourPayloads {
						if len(p) > 40 {
							p = p[:len(p)-20] + "AAAAAAAAAAAAAAAAAAAA"
						}
						arm = append(arm, p)
					}
				}
				st := postAll(session, endpoint, arm)
				statuses = append(statuses, st)
				fmt.Fprintf(os.Stderr, "group %-10s %s\n  => _abck ~%s~%s\n\n", gname, controlNote(gname), st, clearedNote(st))
				_, _ = w.Call("close", map[string]any{}, session, 20*time.Second)
				continue
			}

			// PREFIX pseudo-fields: f3 and meta live in the plaintext prefix, not the grid, so they are
			// tested by overriding the re-encoded prefix rather than substituting a grid value.
			// "prefix" swaps BOTH at once. f3 and meta are the only plaintext-prefix fields that ever differ
			// between the two sides (the leading "3;0;1" and the cipher seed are shared, and section0 is the
			// delivery's, identical for both), so `prefix` is the whole outside-the-grid surface in one arm —
			// the direct complement of running `everything` on the vendor carrier.
			prefixField := gname == "f3" || gname == "meta" || gname == "prefix"

			// rebuild the vendor's payloads with this group swapped for ours, INDEX FOR INDEX
			var patched []string
			var applied []string
			dvcSynced := 0
			for i, vp := range built {
				// The CARRIER is the payload being edited and re-encoded; the DONOR supplies the group's
				// values. carrier=vendor edits the vendor's post with ours as donor; carrier=ours is the exact
				// complement. Everything downstream is written against carrier/donor, not vendor/ours, so both
				// directions run the same coupling fixups.
				carrierPayload := vp
				if carrier == "ours" {
					carrierPayload = ourPayloads[i]
				}
				d := sensor.DecodeV3(carrierPayload)
				if !d.OK {
					patched = append(patched, carrierPayload)
					continue
				}
				carrierGrid := sensor.InvTransposeGrid(d.Plain, sd.Key)
				if prefixField {
					// keep the carrier's grid; swap only the donor's f3 or meta from the matching post
					donorPayload := ourPayloads[i]
					if carrier == "ours" {
						donorPayload = vp
					}
					var f3Ov, metaOv string
					if gname == "f3" || gname == "prefix" {
						f3Ov = sensor.PrefixF3(donorPayload)
					}
					if gname == "meta" || gname == "prefix" {
						metaOv = sensor.PayloadMeta(donorPayload)
					}
					applied = []string{gname}
					patched = append(patched, sensor.ReEncodeWith(carrierPayload, carrierGrid, sd.Key, f3Ov, metaOv))
					continue
				}
				// Choose the donor grid: OURS (default), the VENDOR's (carrier=ours), or another VENDOR post
				// (--vendor-shift N) for the coupling diagnostic.
				donor := ourGrids[i]
				if carrier == "ours" {
					dv := sensor.DecodeV3(vp)
					if !dv.OK {
						patched = append(patched, carrierPayload)
						continue
					}
					donor = sensor.InvTransposeGrid(dv.Plain, sd.Key)
				}
				if vendorShift != 0 {
					j := (i + vendorShift) % len(built)
					if dj := sensor.DecodeV3(built[j]); dj.OK {
						donor = sensor.InvTransposeGrid(dj.Plain, sd.Key)
					}
				}
				// ajr's tail col3 is coupled to the post's ssts (col3 ~ ssts). The donor carries the donor's
				// ssts, but it lands beside the CARRIER's ssts — a mismatch the substitution creates by
				// construction. Rewrite the donor's ajr col3 to the carrier's ssts so the coupled field can be
				// tested for its VALUE rather than an artefact of transplanting it. Skipped when the group
				// carries ssts itself: then the donor's own ssts moves across too and the pair is already
				// consistent, so forcing col3 to the carrier's ssts would be the thing that desyncs it.
				if vendorShift == 0 && contains(fields, "ajr") && !contains(fields, "ssts") {
					if vssts, ok := sensor.GetGridField(carrierGrid, "ssts"); ok {
						donor = sensor.RewriteAjrCol3(donor, vssts)
						// Rewriting the donor's ajr invalidates the donor's OWN dvc, which hashes ajr. Re-derive it so
						// our grid keeps the self-consistency the generator gave it before the transplant.
						if fixed, ok := sensor.RecomputeDvc(donor); ok {
							donor = fixed
						}
					}
				}
				newGrid, app := sensor.ApplyGroup(carrierGrid, donor, fields)
				if dvcSync {
					if synced, ok := sensor.RecomputeDvc(newGrid); ok {
						newGrid = synced
						dvcSynced++
					}
				}
				if len(app) > len(applied) {
					applied = app
				}
				patched = append(patched, sensor.ReEncode(carrierPayload, newGrid, sd.Key))
			}

			syncNote := ""
			if dvcSync {
				syncNote = fmt.Sprintf("  (dvc re-derived on %d/%d posts)", dvcSynced, len(patched))
			}
			fmt.Fprintf(os.Stderr, "group %-10s substituted %v%s\n", gname, applied, syncNote)
			st := postAll(session, endpoint, patched)
			statuses = append(statuses, st)
			fmt.Fprintf(os.Stderr, "  => _abck ~%s~%s\n\n", st, clearedNote(st))
			lastApplied = applied
			_, _ = w.Call("close", map[string]any{}, session, 20*time.Second)
		}
		results = append(results, outcome{gname, statuses, lastApplied})
	}

	// The two carriers read in OPPOSITE directions and must be reported that way — a "~0~" means "our
	// values survived" in one and "the vendor's values RESCUED us" in the other.
	if carrier == "ours" {
		fmt.Println("\n=== BISECT (OUR failing grid as carrier, one group of the VENDOR's values swapped in) ===")
	} else {
		fmt.Println("\n=== BISECT (vendor grid as carrier, one group of OUR values swapped in) ===")
	}
	fmt.Printf("  %-11s %-10s %s\n", "group", "_abck", "verdict")
	for _, r := range results {
		cleared, failed := 0, 0
		for _, s := range r.statuses {
			if s == "0" {
				cleared++
			} else {
				failed++
			}
		}
		var verdict string
		switch {
		// Control arms are measured against their EXPECTATION, not against the bisect's directions. Run
		// through the ordinary verdict text they read as findings — a clean `vendorbase` came out as
		// "FIXES THE CLEAR <-- our values are wrong here", which is the opposite of what it means.
		case r.group == "vendorbase":
			verdict = "control OK — the vendor's payloads cleared, the channel is good"
			if failed > 0 {
				verdict = "CONTROL VIOLATED — the vendor's own payload failed; verdicts near this are void"
			}
		case r.group == "control":
			verdict = "control OK — corrupted payloads failed, the endpoint discriminates"
			if cleared > 0 {
				verdict = "CONTROL VIOLATED — a CORRUPTED payload cleared; nothing here measures the bytes"
			}
		// A split result is not a weak verdict, it is the absence of one: the same bytes produced both
		// outcomes, so the arm measured the channel rather than the payload. Say so instead of rounding
		// to a majority, which would launder noise into a finding.
		case cleared > 0 && failed > 0:
			verdict = "FLAKY — same bytes both cleared and failed, no verdict"
		case carrier == "ours" && cleared > 0:
			verdict = "FIXES THE CLEAR  <-- our values are wrong here"
		case carrier == "ours":
			verdict = "still fails (the fault is not in this group)"
		case cleared > 0:
			verdict = "still clears (this group is fine)"
		default:
			verdict = "BREAKS THE CLEAR  <-- our values are wrong here"
		}
		fmt.Printf("  %-11s %-10s %s\n", r.group, "~"+strings.Join(r.statuses, ",")+"~", verdict)
	}
	return nil
}

// buildOurs generates OUR payload and canonical grid for each of the vendor's post indices, so post i's
// values line up with vendor post i.
//
// Per-index matters: any field that legitimately varies with the post index (ajt's second field IS the
// post index; tovl and the counters ramp) would break the carrier's own sequence if one grid were reused
// for every post — an earlier version of this harness did exactly that and reported ajt as broken purely
// for it. The grids are anchored to the VENDOR's own sts (== bmak.startTs, hal*2), read from its last
// full payload: in the live path serve.go is given the true anchor, and fabricating one here would make
// sts/hal "differ" for a reason that never occurs in production.
func buildOurs(page, ua, endpoint string, sd sensor.ScriptData, built []string, cipherSeed int) (payloads, grids []string, err error) {
	// Scan BACKWARDS for the anchor for the same reason deliveryFromSession does: the last post can be a
	// reduced sensor with no mst block, and reading only built[len-1] would silently fall back to a
	// fabricated anchor — making our sts/hal "differ" for a reason that never occurs in production.
	anchor := time.Now().UnixMilli() - 12000
	for i := len(built) - 1; i >= 0; i-- {
		d := sensor.DecodeV3(built[i])
		if !d.OK {
			continue
		}
		g := sensor.InvTransposeGrid(d.Plain, sd.Key)
		if v, ok := sensor.GetGridField(g, "sts"); ok {
			if n := parseInt64(v); n > 0 {
				anchor = n
				break
			}
		}
	}
	payloads = make([]string, len(built))
	grids = make([]string, len(built))
	for i := range built {
		rng := rand.New(rand.NewSource(anchor + int64(i)*7919))
		wire := sensor.GenerateLoginSensor(cipherSeed, sd.Key, sd, sd.Ver, page, endpoint, ua,
			"en-US,en;q=0.9", anchor+int64(i)*2500+1500, anchor, i, rng)
		payloads[i] = wire
		dd := sensor.DecodeV3(wire)
		if !dd.OK {
			return nil, nil, fmt.Errorf("could not decode our own post %d", i)
		}
		grids[i] = sensor.InvTransposeGrid(dd.Plain, sd.Key)
	}
	return payloads, grids, nil
}

// interleaveControls returns groups with a `vendorbase` arm inserted before every every-th group, plus one
// at the end so the last real arm is also bracketed. every <= 0 leaves the list untouched.
func interleaveControls(groups []string, every int) []string {
	if every <= 0 {
		return groups
	}
	var out []string
	for i, g := range groups {
		if i%every == 0 {
			out = append(out, "vendorbase")
		}
		out = append(out, g)
	}
	return append(out, "vendorbase")
}

// unionGroups resolves a "a+b+c" group name to the union of those groups' fields, in the order named and
// without duplicates. It reports false if any component is not a known group, so a typo is skipped loudly
// rather than silently testing a smaller set than the caller asked for.
func unionGroups(spec string) ([]string, bool) {
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(spec, "+") {
		part = strings.TrimSpace(part)
		g, ok := sensor.BisectGroups[part]
		if !ok {
			return nil, false
		}
		for _, f := range g {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out, true
}

func parseInt64(s string) int64 {
	var n int64
	fmt.Sscan(strings.TrimSpace(s), &n)
	return n
}

func contains(ss []string, x string) bool {
	for _, s := range ss {
		if s == x {
			return true
		}
	}
	return false
}

func atoiOrZero(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// controlNote describes what a control arm posted and what it is expected to do, so the line is readable
// without cross-referencing the group list.
func controlNote(gname string) string {
	if gname == "control" {
		return "CONTROL: our payloads, body corrupted (MUST fail)"
	}
	return "CONTROL: vendor payloads untouched (MUST clear)"
}

func clearedNote(status string) string {
	if status == "0" {
		return "  CLEARED"
	}
	return "  did not clear"
}
