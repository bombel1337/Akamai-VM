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
	page, ua := "", ""
	var only []string
	singles := map[string][]string{}
	vendorShift := 0 // 0 = substitute OUR value; N>0 = substitute another VENDOR post's REAL value (post i <- post i+N)
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--page":
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			page = args[i]
		case "--ua":
			i++
			ua = args[i]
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
		return fmt.Errorf("usage: gofast vendor bisect --page <url> [--groups counters,keyboard,...]")
	}
	groups := sensor.BisectGroupNames()
	if len(only) > 0 {
		groups = only
	}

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
		sd, _, err = sensor.DeliveryFromPayload(built[len(built)-1])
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
		group   string
		status  string
		applied []string
	}
	var results []outcome

	// BASELINE: the vendor's payloads, untouched. If this does not clear the run is void.
	session, endpoint, built, sd, _, err := warm()
	if err != nil {
		return fmt.Errorf("bisect baseline: %w (%s)", err, w.Stderr(10))
	}
	fmt.Fprintf(os.Stderr, "baseline: vendor payloads untouched (delivery %s)\n", sd.Ver)
	base := postAll(session, endpoint, built)
	fmt.Fprintf(os.Stderr, "  => _abck ~%s~%s\n\n", base, clearedNote(base))
	_, _ = w.Call("close", map[string]any{}, session, 20*time.Second)
	if base != "0" {
		return fmt.Errorf("bisect: the untouched vendor payloads did not clear (~%s~) — the run is void, retry", base)
	}

	for _, gname := range groups {
		// --fields wins over --groups: "ajr" names both a single field and a group containing ajr+ajt,
		// and asking for the field must not silently test the pair.
		fields, ok := singles[gname]
		if !ok {
			fields, ok = sensor.BisectGroups[gname]
		}
		if !ok {
			fmt.Fprintf(os.Stderr, "skipping unknown group %q\n", gname)
			continue
		}
		session, endpoint, built, sd, cipherSeed, werr := warm()
		if werr != nil {
			return fmt.Errorf("bisect %s: %w", gname, werr)
		}

		// OUR grid for EACH post index, so post i's value goes into vendor post i.
		//
		// Substituting one grid's values into every post is wrong and produces false positives: any field
		// that legitimately varies with the post index (ajt's second field IS the post index; tovl and the
		// counters ramp) would break the carrier's own sequence no matter how correct our generator is.
		// An earlier version of this harness did exactly that and reported ajt as broken purely for it.
		// Anchor our grids to the VENDOR's own sts (== bmak.startTs, hal*2). In the live path serve.go is
		// given the true anchor; feeding a fabricated one here would make sts/hal "differ" for a reason
		// that never occurs in production. Read it from the vendor's first full payload.
		anchor := time.Now().UnixMilli() - 12000
		if len(built) > 1 {
			if d := sensor.DecodeV3(built[len(built)-1]); d.OK {
				g := sensor.InvTransposeGrid(d.Plain, sd.Key)
				if v, ok := sensor.GetGridField(g, "sts"); ok {
					if n := parseInt64(v); n > 0 {
						anchor = n
					}
				}
			}
		}
		ourGrids := make([]string, len(built))
		ourPayloads := make([]string, len(built))
		for i := range built {
			rng := rand.New(rand.NewSource(anchor + int64(i)*7919))
			wire := sensor.GenerateLoginSensor(cipherSeed, sd.Key, sd, sd.Ver, page, endpoint, ua,
				"en-US,en;q=0.9", anchor+int64(i)*2500+1500, anchor, i, rng)
			ourPayloads[i] = wire
			dd := sensor.DecodeV3(wire)
			if !dd.OK {
				return fmt.Errorf("bisect %s: could not decode our own post %d", gname, i)
			}
			ourGrids[i] = sensor.InvTransposeGrid(dd.Plain, sd.Key)
		}

		// PREFIX pseudo-fields: f3 and meta live in the plaintext prefix, not the grid, so they are
		// tested by overriding the re-encoded prefix rather than substituting a grid value.
		prefixField := gname == "f3" || gname == "meta"

		// rebuild the vendor's payloads with this group swapped for ours, INDEX FOR INDEX
		var patched []string
		var applied []string
		for i, vp := range built {
			d := sensor.DecodeV3(vp)
			if !d.OK {
				patched = append(patched, vp)
				continue
			}
			vGrid := sensor.InvTransposeGrid(d.Plain, sd.Key)
			if prefixField {
				// keep the vendor's grid; swap only our f3 or meta from the matching post
				var f3Ov, metaOv string
				if i < len(ourPayloads) {
					if gname == "f3" {
						f3Ov = sensor.PrefixF3(ourPayloads[i])
					} else {
						metaOv = sensor.PayloadMeta(ourPayloads[i])
					}
				}
				applied = []string{gname}
				patched = append(patched, sensor.ReEncodeWith(vp, vGrid, sd.Key, f3Ov, metaOv))
				continue
			}
			// Choose the donor grid: OURS (default), or another VENDOR post (--vendor-shift N) for the
			// coupling diagnostic.
			donor := ourGrids[i]
			if vendorShift != 0 {
				j := (i + vendorShift) % len(built)
				if dj := sensor.DecodeV3(built[j]); dj.OK {
					donor = sensor.InvTransposeGrid(dj.Plain, sd.Key)
				}
			}
			// ajr's tail col3 is coupled to the post's ssts (col3 ~ ssts). Our donor carries OUR ssts, but
			// it lands in the VENDOR grid with the vendor's ssts — a mismatch the substitution creates by
			// construction. Rewrite our ajr's col3 to the target grid's ssts so the coupled field can be
			// tested for its VALUE rather than an artefact of transplanting it. Only when testing ajr from
			// our own generator.
			if vendorShift == 0 && (gname == "ajr" || contains(fields, "ajr")) {
				if vssts, ok := sensor.GetGridField(vGrid, "ssts"); ok {
					donor = sensor.RewriteAjrCol3(donor, vssts)
				}
			}
			newGrid, app := sensor.ApplyGroup(vGrid, donor, fields)
			if len(app) > len(applied) {
				applied = app
			}
			patched = append(patched, sensor.ReEncode(vp, newGrid, sd.Key))
		}

		fmt.Fprintf(os.Stderr, "group %-10s substituted %v\n", gname, applied)
		st := postAll(session, endpoint, patched)
		fmt.Fprintf(os.Stderr, "  => _abck ~%s~%s\n\n", st, clearedNote(st))
		results = append(results, outcome{gname, st, applied})
		_, _ = w.Call("close", map[string]any{}, session, 20*time.Second)
	}

	fmt.Println("\n=== BISECT (vendor grid as carrier, one group of OUR values swapped in) ===")
	fmt.Printf("  %-11s %-8s %s\n", "group", "_abck", "verdict")
	for _, r := range results {
		verdict := "BREAKS THE CLEAR  <-- our values are wrong here"
		if r.status == "0" {
			verdict = "still clears (this group is fine)"
		}
		fmt.Printf("  %-11s ~%-6s %s\n", r.group, r.status+"~", verdict)
	}
	return nil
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

func clearedNote(status string) string {
	if status == "0" {
		return "  CLEARED"
	}
	return "  did not clear"
}
