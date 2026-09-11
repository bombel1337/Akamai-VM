package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"gofast/sensor"
)

// vendorFieldDiff prints, field by field, what OUR generator emits against what the vendor's script
// emitted — for the same delivery, session and transport, out of a `vendor accept --dump` file.
//
// It exists because the live bisect can only ever name a GROUP. `vendor bisect --dvc-sync --carrier ours
// --repeat 3 --controls 3` established (cont.29) that substituting the vendor's ajr, streams, devmotion or
// perf into our grid rescues the clear 3/3 while identity/device/sww/dsi/fwd/mstrest never do — so the cost
// is in four groups of values we SYNTHESIZE. Turning that into an edit needs the actual numbers side by
// side, and reading them offline costs nothing, unlike another sweep of live posts.
//
// This does NOT post. It reads a dump written earlier by `vendor accept --dump`.
func vendorFieldDiff(args []string) error {
	dumpPath := ""
	groups := []string{"ajr", "streams", "devmotion", "perf"}
	showSame := false
	structural := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--dump":
			i++
			if i >= len(args) {
				return fmt.Errorf("--dump needs a path")
			}
			dumpPath = args[i]
		case "--groups":
			i++
			if i >= len(args) {
				return fmt.Errorf("--groups needs a list")
			}
			groups = strings.Split(args[i], ",")
		case "--clip":
			i++
			if i >= len(args) {
				return fmt.Errorf("--clip needs a length")
			}
			clipLen, _ = strconv.Atoi(strings.TrimSpace(args[i]))
			if clipLen < 1 {
				return fmt.Errorf("--clip: want >= 1, got %q", args[i])
			}
		case "--all":
			// also print fields that already agree, to see how much of a group is actually in dispute
			showSame = true
		case "--struct":
			// STRUCTURE rather than values: which keys each side has that the other does not, and which
			// fields differ most in SIZE. The bisect harness is blind to both — it substitutes values into
			// a carrier and never compares the field set — so a grid carrying extra keys or oversized
			// streams sweeps clean while the real payload is kilobytes heavier than the vendor's.
			structural = true
		default:
			return fmt.Errorf("vendor fielddiff: unknown flag %q", args[i])
		}
	}
	if dumpPath == "" {
		return fmt.Errorf("usage: gofast vendor fielddiff --dump <accept-dump.json> [--groups ajr,perf] [--all]\n" +
			"  produce the dump with: gofast vendor accept --only vendor,gofast --dump both.json --page <url>")
	}

	body, err := os.ReadFile(dumpPath)
	if err != nil {
		return err
	}
	var dump struct {
		TransposeSeed int      `json:"transposeSeed"`
		Vendor        []string `json:"vendor"`
		Gofast        []string `json:"gofast"`
	}
	if jerr := json.Unmarshal(body, &dump); jerr != nil {
		return fmt.Errorf("reading %s: %w", dumpPath, jerr)
	}
	if len(dump.Vendor) == 0 || len(dump.Gofast) == 0 {
		return fmt.Errorf("%s carries %d vendor and %d gofast payloads — need at least one of each",
			dumpPath, len(dump.Vendor), len(dump.Gofast))
	}

	// Validate the recorded seed against each payload's JSON before doing expensive recovery. A session
	// can span deliveries, so a failed decode still recovers that payload's own seed. Cache successful
	// flattening: field/group loops repeatedly inspect the same payloads.
	flatCache := map[string]map[string]string{}
	flatten := func(wire string) (map[string]string, error) {
		if flat, ok := flatCache[wire]; ok {
			return flat, nil
		}
		d := sensor.DecodeV3(wire)
		if !d.OK {
			return nil, fmt.Errorf("payload did not decode")
		}
		if flat, ferr := sensor.FlattenGrid(sensor.InvTransposeGrid(d.Plain, dump.TransposeSeed)); ferr == nil && flat["ver"] == strconv.Quote(d.Section0) {
			flatCache[wire] = flat
			return flat, nil
		}
		var seeds []int
		if sd, _, derr := sensor.DeliveryFromPayload(wire); derr == nil {
			seeds = append(seeds, sd.Key)
		}
		if len(seeds) == 0 || seeds[0] != dump.TransposeSeed {
			seeds = append(seeds, dump.TransposeSeed)
		}
		var lastErr error
		for _, seed := range seeds {
			flat, ferr := sensor.FlattenGrid(sensor.InvTransposeGrid(d.Plain, seed))
			if ferr == nil && flat["ver"] == strconv.Quote(d.Section0) {
				flatCache[wire] = flat
				return flat, nil
			}
			if ferr == nil {
				ferr = fmt.Errorf("decoded grid ver does not match the payload's section0")
			}
			lastErr = ferr
		}
		return nil, fmt.Errorf("no transpose seed of %v yields JSON: %w", seeds, lastErr)
	}

	// Compare post-for-post over the indices both sides have. The vendor usually posts more times than we
	// generate, and comparing our post 0 against its post 4 would report ramped counters as disagreements.
	n := len(dump.Vendor)
	if len(dump.Gofast) < n {
		n = len(dump.Gofast)
	}
	if structural {
		return structDiff(flatten, dump.Gofast, dump.Vendor, n)
	}

	fmt.Printf("=== FIELD DIFF (ours vs vendor, %d post%s, same delivery/session) ===\n", n, plural(n))

	for _, gname := range groups {
		gname = strings.TrimSpace(gname)
		// A name that is not a group is treated as a single FIELD. The interesting residue after the bulk
		// fixes is individual keys with small constant deltas (din.ua, dsi.wev), and forcing those into a
		// group definition just to look at them is friction with no purpose.
		fields, ok := sensor.BisectGroups[gname]
		if !ok {
			fields = []string{gname}
		}
		fmt.Printf("\n[%s]\n", gname)
		for post := 0; post < n; post++ {
			vf, verr := flatten(dump.Vendor[post])
			gf, gerr := flatten(dump.Gofast[post])
			if verr != nil || gerr != nil {
				fmt.Printf("  post%d: could not decode (vendor: %v) (ours: %v)\n", post, verr, gerr)
				continue
			}
			for _, f := range fields {
				vk, vv := lookupFlat(vf, f)
				gk, gv := lookupFlat(gf, f)
				if vk == "" && gk == "" {
					continue
				}
				if vv == gv && !showSame {
					continue
				}
				mark := "  "
				if vv != gv {
					mark = "≠ "
				}
				fmt.Printf("  %spost%d %-10s ours=%s\n  %s          %-10s vend=%s\n",
					mark, post, f, clip(gv), strings.Repeat(" ", len(mark)), "", clip(vv))
			}
		}
	}
	return nil
}

// structDiff reports what the value-level sweeps structurally cannot: keys present on one side only, and
// the fields whose SIZE differs most. `vendor accept` showed our posts running 1.3-1.9 KB heavier than the
// vendor's on every post of a full session (post0: 4580 vs 2715), and no amount of substituting values
// into a carrier can surface that — the carrier defines the field set, so an extra key of ours is dropped
// on the way in and a missing one is silently inherited from the carrier.
func structDiff(flatten func(string) (map[string]string, error), ours, vendor []string, n int) error {
	fmt.Printf("=== STRUCTURAL DIFF (ours vs vendor, %d post%s) ===\n", n, plural(n))
	for post := 0; post < n; post++ {
		gf, gerr := flatten(ours[post])
		vf, verr := flatten(vendor[post])
		if gerr != nil || verr != nil {
			fmt.Printf("\npost%d: could not decode (vendor: %v) (ours: %v)\n", post, verr, gerr)
			continue
		}
		gTotal, vTotal := totalBytes(gf), totalBytes(vf)
		fmt.Printf("\npost%d  ours %d fields / %d bytes   vendor %d fields / %d bytes   (%+d bytes)\n",
			post, len(gf), gTotal, len(vf), vTotal, gTotal-vTotal)

		var onlyOurs, onlyVendor []string
		for k := range gf {
			if _, ok := vf[k]; !ok {
				onlyOurs = append(onlyOurs, k)
			}
		}
		for k := range vf {
			if _, ok := gf[k]; !ok {
				onlyVendor = append(onlyVendor, k)
			}
		}
		sort.Strings(onlyOurs)
		sort.Strings(onlyVendor)
		if len(onlyOurs) > 0 {
			fmt.Printf("  keys ONLY in ours   (%d): %s\n", len(onlyOurs), strings.Join(onlyOurs, " "))
		}
		if len(onlyVendor) > 0 {
			fmt.Printf("  keys ONLY in vendor (%d): %s\n", len(onlyVendor), strings.Join(onlyVendor, " "))
		}

		// Biggest size gaps, shared keys only — that is where the kilobytes actually are.
		type gap struct {
			key        string
			ours, vend int
		}
		var gaps []gap
		for k, gv := range gf {
			if vv, ok := vf[k]; ok && len(gv) != len(vv) {
				gaps = append(gaps, gap{k, len(gv), len(vv)})
			}
		}
		sort.Slice(gaps, func(a, b int) bool {
			return abs(gaps[a].ours-gaps[a].vend) > abs(gaps[b].ours-gaps[b].vend)
		})
		if len(gaps) > 12 {
			gaps = gaps[:12]
		}
		for _, g := range gaps {
			fmt.Printf("    %-14s ours %6d B   vendor %6d B   %+d\n", g.key, g.ours, g.vend, g.ours-g.vend)
		}
	}
	return nil
}

func totalBytes(flat map[string]string) int {
	n := 0
	for k, v := range flat {
		n += len(k) + len(v)
	}
	return n
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// lookupFlat finds a field in a flattened grid whether it sits at the top level or inside one of the
// expanded blocks (din.ua, mst.tovl, …), so callers can name fields the way BisectGroups does.
func lookupFlat(flat map[string]string, field string) (string, string) {
	if v, ok := flat[field]; ok {
		return field, v
	}
	var keys []string
	for k := range flat {
		if strings.HasSuffix(k, "."+field) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return "", ""
	}
	sort.Strings(keys)
	return keys[0], flat[keys[0]]
}

// clipLen is how much of a long value to show. The default keeps a stream field (mev, ffs) on one line;
// --clip raises it when the interesting part is buried deep in a block, as the userAgentData brands are
// inside sww.
var clipLen = 110

// clip keeps a long stream field readable on one line while still showing its length, which is often the
// thing that differs.
func clip(s string) string {
	if len(s) <= clipLen {
		return s
	}
	return s[:clipLen] + fmt.Sprintf("… (%d chars)", len(s))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
