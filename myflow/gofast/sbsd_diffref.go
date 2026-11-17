package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gofast/sbsd"
)

// `gofast sbsd diffref --har <flow.har> [--learned <dir>] [--all]` — the update-triage command (Part A of the
// 11-12 plan). Given a flow HAR that carries a REFERENCE SBSD body (a browser's post, or a provider's answer — the
// body that the edge accepts), it decodes that body signal by signal and compares it against the body OUR static
// template would produce for the same build and page. Every signal where we differ is printed with a CLASS that
// says what kind of mistake it is, so a human can tell "Akamai changed the encoding" from "one signal is swapped"
// from "this is just a device value and is meant to differ".
//
// It is read-only and needs no node: the reference comes from the HAR, and our side is read straight out of the
// already-learned sbsdstatic/learned/<build>/template.json. Run it on a bypass arm of an A/B flow.
//
// Classes:
//   encoding    the reference encodes the datum (2-char codes, ^/#/%/$/! separators) and we send it plain. The
//               dominant class when Akamai ships a new build format — fix the decoder, not a value.
//   swap        our value for this signal is the reference's value for a DIFFERENT signal (the slots are paired
//               wrong). Points at the template's signal mapping / the weak-match overrule.
//   placeholder we emit "true"/"false"/"undefined"/"e"/"n"/the build ver where a real value belongs — a decoder
//               that did not resolve.
//   device      a value that is meant to differ per device (a hash, a timestamp, a screen size). Hidden unless
//               --all; counted but not a bug.

var (
	reCode2     = regexp.MustCompile(`^[0-9A-Za-z]{2}$`)
	reCodedList = regexp.MustCompile(`[\^#$!]`) // the new builds' list separators (v4+: ^ $ ! ; older: & $ %)
	rePlainNum  = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
)

func runSbsdDiffref(args []string) error {
	usage := fmt.Errorf("usage: gofast sbsd diffref --har <flow.har> [--learned <dir>] [--all]")
	var har, learned string
	all := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--har":
			if i+1 >= len(args) {
				return usage
			}
			har = args[i+1]
			i++
		case "--learned":
			if i+1 >= len(args) {
				return usage
			}
			learned = args[i+1]
			i++
		case "--all":
			all = true
		default:
			return usage
		}
	}
	if har == "" {
		return usage
	}
	if learned == "" {
		learned = filepath.Join(sbsdStaticDir(), "learned")
	}

	builds, err := harSbsdSamples(har)
	if err != nil {
		return err
	}
	if len(builds) == 0 {
		return fmt.Errorf("%s: no SBSD body found", har)
	}
	ids := make([]string, 0, len(builds))
	for id := range builds {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		bs := builds[id]
		// The transpose seed to decode this build's bodies: recovered from the bodies themselves (no node, no
		// store), exactly as `sbsd inspect` falls back to when a build is not in the store.
		lb, err := sbsd.LearnBuild(bs.script, bs.samples, bs.from, time.Now())
		if err != nil {
			fmt.Printf("build %s: cannot recover constants from the reference bodies: %v\n", id, err)
			continue
		}
		seed := lb.Constants.TransposeSeed
		// Reference signals per page host, from the HAR's own bodies (newest wins; they are near-identical).
		refByHost := map[string]map[string]string{}
		for _, s := range bs.samples {
			cs, err := sbsd.CipherSeed(s.ScriptURL)
			if err != nil {
				continue
			}
			plain, err := sbsd.Decode(s.Body, cs, seed)
			if err != nil {
				continue
			}
			fp, err := sbsd.ParseFirstPost(plain)
			if err != nil {
				continue // a later post carries no signals
			}
			host := sbsd.HostOf(s.ScriptURL)
			m := map[string]string{}
			for _, kv := range fp.Signals {
				m[kv.Key] = string(kv.Raw)
			}
			refByHost[host] = m
		}
		if len(refByHost) == 0 {
			fmt.Printf("build %s: no reference first post decoded (learn it first?)\n", id)
			continue
		}

		tmpl, ver, overruled, terr := readLearnedTemplate(learned, id)
		if terr != nil {
			fmt.Printf("build %s: NOT LEARNED here (%v) — Akamai may have shipped a new build; run a flow so serve learns it, then re-run diffref\n", id, terr)
			continue
		}

		hosts := make([]string, 0, len(refByHost))
		for h := range refByHost {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, host := range hosts {
			ref := refByHost[host]
			ours := tmpl[host]
			if ours == nil {
				fmt.Printf("build %s %s: no OUR template for this page\n", id, host)
				continue
			}
			diffBuildHost(id, host, ours, ref, ver, overruled, all)
		}
	}
	return nil
}

// diffBuildHost prints the per-signal diff of our template against the reference body for one build + page.
func diffBuildHost(id, host string, ours, ref map[string]string, ver string, overruled map[string]bool, all bool) {
	// value -> the signals that carry it, on each side, for swap detection.
	refByVal := byValue(ref)
	oursByVal := byValue(ours)

	keys := map[string]bool{}
	for k := range ours {
		keys[k] = true
	}
	for k := range ref {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	class := map[string]int{}
	var rows []string
	for _, k := range sorted {
		o, okO := ours[k]
		r, okR := ref[k]
		if okO && okR && o == r {
			class["ok"]++
			continue
		}
		c := classify(k, o, okO, r, okR, oursByVal, refByVal, ver)
		class[c]++
		if c == "device" && !all {
			continue
		}
		mark := ""
		if overruled[k] {
			mark = " [overruled]"
		}
		rows = append(rows, fmt.Sprintf("  %-7s %-7s ours=%-30s ref=%-30s%s", c, k, short(o, 30), short(r, 30), mark))
	}

	fmt.Printf("build %s  %s  %d signals: %d ok, %d encoding, %d swap, %d placeholder, %d device, %d missing, %d extra\n",
		id, host, len(sorted), class["ok"], class["encoding"], class["swap"], class["placeholder"], class["device"], class["missing"], class["extra"])
	for _, row := range rows {
		fmt.Println(row)
	}
}

// classify labels one differing signal. Order matters: placeholder, swap, encoding, then device.
func classify(key, o string, okO bool, r string, okR bool, oursByVal, refByVal map[string][]string, ver string) string {
	if !okO {
		return "missing" // the reference sends a signal we do not
	}
	if !okR {
		return "extra" // we send a signal the reference does not
	}
	ou := unquote(o)
	ru := unquote(r)

	// placeholder: a value our decoder never resolved.
	switch ou {
	case "true", "false", "undefined", "null", "e", "n", "NaN":
		return "placeholder"
	}
	if ver != "" && ou == ver {
		return "placeholder"
	}
	if strings.HasPrefix(ou, "undefined") {
		return "placeholder"
	}

	// swap: we put a DISTINCTIVE value in a slot where the reference carries it under a different signal — the
	// template paired the slots wrong. "Distinctive" (long, not a run of one character) keeps a chance collision
	// on a generic value like "0" or "000" from counting.
	if distinctive(ou) && otherKey(refByVal[ou], key) {
		return "swap"
	}

	// encoding: the reference encodes the datum where we send it plain.
	if looksCoded(ru) && !looksCoded(ou) {
		return "encoding"
	}

	return "device"
}

// distinctive reports whether a value is specific enough that finding it under another signal means a real
// transposition, not a coincidental collision on a generic value ("0", "000", "1", "true").
func distinctive(v string) bool {
	if len(v) < 5 {
		return false
	}
	allSame := true
	for i := 1; i < len(v); i++ {
		if v[i] != v[0] {
			allSame = false
			break
		}
	}
	return !allSame
}

// otherKey reports whether keys holds a name other than self.
func otherKey(keys []string, self string) bool {
	for _, k := range keys {
		if k != self {
			return true
		}
	}
	return false
}

// looksCoded reports whether a value uses the new builds' encoding: short 2-char tokens, or the ^/#/$/! list
// separators that carry coded tokens.
func looksCoded(v string) bool {
	if reCode2.MatchString(v) {
		return true
	}
	if reCodedList.MatchString(v) {
		return true
	}
	return false
}

// byValue maps each unquoted value to the signals that carry it.
func byValue(m map[string]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range m {
		u := unquote(v)
		out[u] = append(out[u], k)
	}
	return out
}

func unquote(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	return raw
}

// readLearnedTemplate reads sbsdstatic/learned/<id>/template.json into per-host signal maps, plus the ver and the
// set of overruled signal names (the weak-match overrule, a 11-12 suspect).
func readLearnedTemplate(learned, id string) (tmpl map[string]map[string]string, ver string, overruled map[string]bool, err error) {
	raw, err := os.ReadFile(filepath.Join(learned, id, "template.json"))
	if err != nil {
		return nil, "", nil, err
	}
	var res struct {
		Bases     map[string]string `json:"bases"`
		Overruled []string          `json:"overruled"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, "", nil, err
	}
	tmpl = map[string]map[string]string{}
	for host, base := range res.Bases {
		fp, err := sbsd.ParseFirstPost(base)
		if err != nil {
			continue
		}
		ver = fp.Ver
		m := map[string]string{}
		for _, kv := range fp.Signals {
			m[kv.Key] = string(kv.Raw)
		}
		tmpl[host] = m
	}
	overruled = map[string]bool{}
	for _, n := range res.Overruled {
		overruled[n] = true
	}
	return tmpl, ver, overruled, nil
}
