package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gofast/akamai/config"
	"gofast/sensor"
)

// runParse fetches a delivery's ScriptData (din order, dvc permutation, transpose key, section0)
// from RooLink's /parse and prints it. One call covers every session on that script delivery, and
// the result is cached to sensor/scriptdata_cache.json, so the serve path never has to call out.
//
//	gofast parse <script-file>              # fetch (or read from cache) + print
//	gofast parse <script-file> --refresh    # ignore the cache and re-fetch
//	gofast parse <script-file> --compare <capture.json>
//	                                        # fetch, then diff against a capture's scriptData
//	gofast parse --import <capture.json>    # seed the cache from a capture that already has both
//	                                        # `script` and `scriptData` (no API call)
//
// The API key comes from $ROOLINK_API_KEY. --compare is the oracle check: point it at a capture
// that carries a known-good scriptData (e.g. sensor/debug.json) and it reports field-by-field
// whether the fetched values agree. That is how a future LOCAL extractor gets validated — swap the
// fetch for the local one and the same comparison tells you if it is right.
func runParse(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: gofast parse <script-file> [--refresh] [--compare <capture.json>]\n" +
			"       gofast parse --import <capture.json>\n" +
			"       gofast parse --harvest <flow --save-sensors dir>   (cache din/dvc/key/ver from bypass arms)")
	}
	if args[0] == "--import" {
		if len(args) < 2 {
			return fmt.Errorf("--import needs a capture file")
		}
		return runParseImport(args[1])
	}
	if args[0] == "--harvest" {
		if len(args) < 2 {
			return fmt.Errorf("--harvest needs a flow save dir (from `flow --save-sensors`)")
		}
		return runParseHarvest(args[1])
	}
	scriptPath := args[0]
	compare := ""
	refresh := false
	local := false
	bmsz, ua := "", ""
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--refresh":
			refresh = true
		case "--local":
			local = true
		case "--bmsz":
			if i+1 >= len(args) {
				return fmt.Errorf("--bmsz needs a value")
			}
			bmsz = args[i+1]
			i++
		case "--ua":
			if i+1 >= len(args) {
				return fmt.Errorf("--ua needs a value")
			}
			ua = args[i+1]
			i++
		case "--compare":
			if i+1 >= len(args) {
				return fmt.Errorf("--compare needs a capture file")
			}
			compare = args[i+1]
			i++
		default:
			return fmt.Errorf("parse: unknown flag %q", args[i])
		}
	}

	if local {
		raw, err := os.ReadFile(scriptPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", scriptPath, err)
		}
		return runParseLocal(string(raw), bmsz, ua, compare)
	}

	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", scriptPath, err)
	}
	script := string(raw)

	if !refresh {
		if sd, ok := sensor.ScriptDataFor(script); ok {
			fmt.Fprintln(os.Stderr, "parse: served from cache (--refresh to re-fetch)")
			return emitScriptData(sd, compare)
		}
	}

	sd, err := sensor.ParseScript(script, config.Get("ROOLINK_API_KEY"))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "parse: fetched + cached (ver=%s key=%d)\n", sd.Ver, sd.Key)
	return emitScriptData(sd, compare)
}

// runParseLocal recovers the delivery constants with NO third-party call and scores the result per
// field. With --compare it diffs against a known-good scriptData, which is how the local extractor gets
// driven to parity with /parse.
//
// STATIC FIRST. Reading the constants out of the script bytes resolves all four on most deliveries in
// seconds, and it cannot be detected because nothing runs. akrun (akamai's own script under a Node mock)
// is kept only to fill what static could not establish: it takes 1-2 minutes, and its Node environment
// computes an env-dependent transpose seed that can disagree with the live server (RE_STATE S11cont2).
func runParseLocal(script, bmsz, ua, comparePath string) error {
	fmt.Fprintln(os.Stderr, "parse --local: static extraction (no JS executed)…")
	res := sensor.ExtractStatic(script)
	if missing := res.MissingConstants(); len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "parse --local: static left %v; running akrun (this takes ~1-2 min)…\n", missing)
		got, err := sensor.ExtractScriptDataLocal(script, bmsz, ua, "")
		if err != nil {
			return err
		}
		res = res.Merge(got.Data)
		res.Notes = append(res.Notes, got.Notes...)
	}

	out, _ := json.MarshalIndent(res.Data, "", "  ")
	fmt.Println(string(out))

	fmt.Fprintf(os.Stderr, "\nper-field confidence:  ver=%v  key=%v  din=%v  dvc=%v\n",
		res.Confidence.Ver, res.Confidence.Key, res.Confidence.Din, res.Confidence.Dvc)
	for _, n := range res.Notes {
		fmt.Fprintf(os.Stderr, "  note: %s\n", n)
	}

	if comparePath == "" {
		return nil
	}
	craw, err := os.ReadFile(comparePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", comparePath, err)
	}
	var cap struct {
		ScriptData sensor.ScriptData `json:"scriptData"`
	}
	if err := json.Unmarshal(craw, &cap); err != nil {
		return fmt.Errorf("parse %s: %w", comparePath, err)
	}
	want := cap.ScriptData
	if err := want.Valid(); err != nil {
		return fmt.Errorf("%s has no usable scriptData: %w", comparePath, err)
	}

	fmt.Fprintf(os.Stderr, "\nlocal extraction vs %s:\n", comparePath)
	score := 0
	check := func(name, got, exp string) {
		if got == exp {
			score++
			fmt.Fprintf(os.Stderr, "  %-4s MATCH  %s\n", name, got)
			return
		}
		fmt.Fprintf(os.Stderr, "  %-4s DIFF\n        got  %s\n        want %s\n", name, got, exp)
	}
	check("ver", res.Data.Ver, want.Ver)
	check("key", fmt.Sprint(res.Data.Key), fmt.Sprint(want.Key))
	check("dvc", res.Data.Dvc, want.Dvc)
	check("din", fmt.Sprint(res.Data.Din), fmt.Sprint(want.Din))
	fmt.Fprintf(os.Stderr, "  => %d/4 fields recovered locally\n", score)
	return nil
}

// runParseImport seeds the ScriptData cache from a capture that already carries both the script and
// its parsed scriptData (the shape sensor/debug.json has), so a delivery you already have data for
// costs no API call.
func runParseImport(capturePath string) error {
	raw, err := os.ReadFile(capturePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", capturePath, err)
	}
	var cap struct {
		Script     string            `json:"script"`
		ScriptData sensor.ScriptData `json:"scriptData"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		return fmt.Errorf("parse %s: %w", capturePath, err)
	}
	if cap.Script == "" {
		return fmt.Errorf("%s has no `script` field to key the cache by", capturePath)
	}
	if err := cap.ScriptData.Valid(); err != nil {
		return fmt.Errorf("%s has no usable scriptData: %w", capturePath, err)
	}
	if err := sensor.ImportScriptData(cap.Script, cap.ScriptData); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "parse: imported scriptData for ver=%s key=%d from %s\n",
		cap.ScriptData.Ver, cap.ScriptData.Key, capturePath)
	return emitScriptData(cap.ScriptData, "")
}

// runParseHarvest recovers the delivery constants (din/dvc/key/ver) for every sensor delivery in a
// `flow --save-sensors` dir and caches them, so `/sensor` can serve a delivery the static extractor could
// not resolve (din/dvc "no ordering lands on an Aq-region value") WITHOUT the wred sandbox. It reads only
// *bypass* arms: those carry a provider's real, accepted sensor, which `DeliveryFromPayloads` decodes to the
// delivery's din/dvc exactly (an `ours` body is our own output, not an oracle for the constants). This is the
// sensor analogue of `sbsd learn --har <dir>` — harvest offline, serve from the cache (11-12 plan, Part 0).
func runParseHarvest(dir string) error {
	flows, _ := filepath.Glob(filepath.Join(dir, "*bypass*"))
	if len(flows) == 0 { // a single flow dir, or dir passed directly
		if _, err := os.Stat(filepath.Join(dir, "script.js")); err == nil {
			flows = []string{dir}
		}
	}
	if len(flows) == 0 {
		return fmt.Errorf("%s: no *bypass* arm with a saved sensor found (flow --save-sensors writes flowNN_bypass/)", dir)
	}
	sort.Strings(flows)
	// POOL all bypass posts by delivery (the saved `ver` = section0) across every arm, so one delivery is
	// recovered from ALL its posts at once: more posts means more `delt` spread, which is what settles the
	// ajr divisors cap (3 posts alone leave it ambiguous — "cap is one of [5 6]"). One script of the ver is
	// kept as the cache key; ScriptDataForSection0 matches by ver, so any script of the delivery serves.
	type pool struct {
		payloads []string
		script   string
	}
	byVer := map[string]*pool{}
	for _, fd := range flows {
		script, _ := os.ReadFile(filepath.Join(fd, "script.js"))
		posts, _ := filepath.Glob(filepath.Join(fd, "p*.json"))
		for _, p := range posts {
			if strings.HasSuffix(p, ".grid.json") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var sp struct {
				Wire string `json:"wire"`
				Ver  string `json:"ver"`
			}
			if json.Unmarshal(b, &sp) != nil || sp.Wire == "" || sp.Ver == "" {
				continue
			}
			pl := byVer[sp.Ver]
			if pl == nil {
				pl = &pool{}
				byVer[sp.Ver] = pl
			}
			pl.payloads = append(pl.payloads, sp.Wire)
			if pl.script == "" && len(script) > 0 {
				pl.script = string(script)
			}
		}
	}
	vers := make([]string, 0, len(byVer))
	for v := range byVer {
		vers = append(vers, v)
	}
	sort.Strings(vers)
	cached, failed := 0, 0
	for _, ver := range vers {
		pl := byVer[ver]
		if pl.script == "" {
			continue
		}
		sd, _, err := sensor.DeliveryFromPayloads(pl.payloads)
		if err != nil {
			fmt.Fprintf(os.Stderr, "parse --harvest: %s: %v\n", ver[:8], err)
			failed++
			continue
		}
		// The ajr HEAD FORMAT from the same pooled payloads: the LOGIN (accounts) sensor needs it and static
		// can't read it on this family. Best-effort — the www sensor does not need it, so a pool that cannot
		// settle ajr still caches din/dvc (serve falls back to one local node read, cached thereafter).
		ajrNote := "unsettled (serve resolves once via node)"
		if sd.Ajr == nil {
			if enc, aerr := sensor.AjrEncodingFromPayloads(pl.payloads, sd.Key, sd.Ver); aerr == nil && enc != nil {
				sd.Ajr = enc
			}
		}
		if sd.Ajr != nil {
			ajrNote = sd.Ajr.Describe()
		}
		if err := sensor.ImportScriptData(pl.script, sd); err != nil {
			fmt.Fprintf(os.Stderr, "parse --harvest: %s: cache: %v\n", ver[:8], err)
			failed++
			continue
		}
		fmt.Printf("cached ver=%s key=%d din=%d dvc=%q posts=%d ajr=%s\n", sd.Ver, sd.Key, len(sd.Din), sd.Dvc, len(pl.payloads), ajrNote)
		cached++
	}
	fmt.Printf("harvested %d sensor deliver%s into the scriptData cache (%d failed)\n",
		cached, map[bool]string{true: "y", false: "ies"}[cached == 1], failed)
	if cached == 0 {
		return fmt.Errorf("no delivery harvested from %s", dir)
	}
	return nil
}

func emitScriptData(sd sensor.ScriptData, comparePath string) error {
	out, err := json.MarshalIndent(sd, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))

	if comparePath == "" {
		return nil
	}
	craw, err := os.ReadFile(comparePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", comparePath, err)
	}
	var cap struct {
		ScriptData sensor.ScriptData `json:"scriptData"`
	}
	if err := json.Unmarshal(craw, &cap); err != nil {
		return fmt.Errorf("parse %s: %w", comparePath, err)
	}
	want := cap.ScriptData
	if err := want.Valid(); err != nil {
		return fmt.Errorf("%s has no usable scriptData: %w", comparePath, err)
	}

	fmt.Fprintf(os.Stderr, "\ncompare vs %s:\n", comparePath)
	mismatch := 0
	check := func(name, got, exp string) {
		if got == exp {
			fmt.Fprintf(os.Stderr, "  %-4s MATCH  %s\n", name, got)
			return
		}
		mismatch++
		fmt.Fprintf(os.Stderr, "  %-4s DIFF\n        got  %s\n        want %s\n", name, got, exp)
	}
	check("ver", sd.Ver, want.Ver)
	check("key", fmt.Sprint(sd.Key), fmt.Sprint(want.Key))
	check("dvc", sd.Dvc, want.Dvc)
	check("din", fmt.Sprint(sd.Din), fmt.Sprint(want.Din))

	if mismatch > 0 {
		return fmt.Errorf("%d of 4 scriptData fields differ", mismatch)
	}
	fmt.Fprintln(os.Stderr, "  all 4 fields match")
	return nil
}
