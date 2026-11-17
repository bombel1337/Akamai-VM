package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gofast/sbsd"
)

// sbsd_wredpool.go — `gofast sbsd wred-pool` (ROADMAP A3): self-source the SBSD donor device pool and the
// per-build templates from OUR OWN wred sessions instead of bypass.fast bodies.
//
// Today both SBSD bypass dependencies are fed by `gofast sbsd devices`, which only reads bodies a run marked
// `sbsd=="bypass"` (sbsd_devices.go:52). This command is its self-sourced twin: it reads SBSD first posts a
// wred session produced (saved as sbsd.har by `gofast flow --save-sensors`, or captured straight from a wred
// run), runs each through NewDonorPoolFrom for the donor pool AND through LearnBuild for the per-build
// template, and MERGES the result into the on-disk pool/store. It never reads a bypass-marked body, never
// deletes a pool, and never overwrites a stored template — so nothing bypass-sourced is lost and the whole
// command is opt-in (the default pipeline is unchanged).
//
//	gofast sbsd wred-pool --out sbsd/device_pool.json [--store sbsd_builds.json]
//	                      [--require-cleared] [--replace] [--dry-run] <wred run dir | sbsd.har>...
//	gofast sbsd wred-pool --out <pool> [--store <builds>] [--replace] [--dry-run] --from-chrome <capturelive.json>...
//
// --from-chrome    read the SBSD script + {"body":...} posts a REAL human Chrome session posted, captured by
//                  tools/capturelive alongside the _abck sensor (sbsdScript/sbsdScriptUrl/sbsdPosts fields).
//                  This is the self-sourced producer the wred path still lacks: one human capture yields BOTH
//                  the _abck donor pool (gofast gridpool --from-chrome) and this SBSD donor pool, bypass-free.
//
// --out            device pool to grow (merged into, not overwritten). Point it at sbsd/device_pool.json to
//                  grow the embedded pool; rebuild the binary afterwards to re-embed it.
// --store          also learn each build's template into this store, adding builds/pages it does not have yet
//                  (an existing template is never overwritten — the bypass-learned control arm stays intact).
// --require-cleared only harvest bodies from a flow whose session reached _abck ~0~ (its p*.json records it).
//                  A raw sbsd.har with no p-records is validated structurally only (see validSbsdFirstPost).
// --replace        write the pool from the harvested devices alone instead of merging (explicit opt-out).
// --dry-run        report what would be harvested and merged, write nothing.
//
// IMPORTANT (honest status): producing the wred sbsd.har itself needs a Windows `wre` profile (ROADMAP A1) AND
// a wred SBSD-body capture step — wred's akamai target solves the SENSOR delivery only (serve_sandbox.go), it
// does not run the SBSD script or capture its POST today. This command is the ingest/merge half, ready and
// tested; see the report / ROADMAP for exactly what the producer still needs.

func runSbsdWredPool(args []string) error {
	usage := errors.New("usage: gofast sbsd wred-pool --out <device_pool.json> [--store <builds.json>] [--require-cleared] [--replace] [--dry-run] <wred run dir | sbsd.har>... | --from-chrome <capturelive.json>...")
	var out, store string
	var requireCleared, replace, dryRun, fromChrome bool
	var inputs []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--out":
			if i+1 >= len(args) {
				return usage
			}
			out, i = args[i+1], i+1
		case "--store":
			if i+1 >= len(args) {
				return usage
			}
			store, i = args[i+1], i+1
		case "--require-cleared":
			requireCleared = true
		case "--replace":
			replace = true
		case "--dry-run":
			dryRun = true
		case "--from-chrome":
			fromChrome = true
		default:
			inputs = append(inputs, args[i])
		}
	}
	if out == "" || len(inputs) == 0 {
		return usage
	}

	// A harvest "source" is one input resolved to its per-build SBSD samples: a wred sbsd.har, or (with
	// --from-chrome) a capturelive JSON carrying the SBSD script + posts off a real human session. Both reduce
	// to the same {build -> script+bodies} shape, so the merge below is identical for either origin.
	type sbsdSrc struct {
		label  string // short provenance tag (the flow dir, or the capture file name)
		prov   string // "wred" or "chrome"
		builds map[string]*sbsdBuildSamples
	}
	var sources []sbsdSrc
	if fromChrome {
		for _, in := range inputs {
			b, err := chromeSbsdSamples(in)
			if err != nil {
				fmt.Printf("skip %s: %v\n", in, err)
				continue
			}
			if len(b) == 0 {
				fmt.Printf("skip %s: no SBSD script+posts in this capture\n", in)
				continue
			}
			sources = append(sources, sbsdSrc{label: filepath.Base(in), prov: "chrome", builds: b})
		}
		if len(sources) == 0 {
			return errors.New("no SBSD samples in any --from-chrome capture (need sbsdScript + sbsdScriptUrl + sbsdPosts)")
		}
	} else {
		hars, err := collectWredSbsdHars(inputs, requireCleared)
		if err != nil {
			return err
		}
		if len(hars) == 0 {
			return errors.New("no wred SBSD har found (looked for sbsd.har not marked sbsd==\"bypass\"" +
				map[bool]string{true: ", from a cleared session", false: ""}[requireCleared] + ")")
		}
		for _, h := range hars {
			b, err := harSbsdSamples(h)
			if err != nil {
				fmt.Printf("skip %s: %v\n", h, err)
				continue
			}
			sources = append(sources, sbsdSrc{label: filepath.Base(filepath.Dir(h)), prov: "wred", builds: b})
		}
		if len(sources) == 0 {
			return errors.New("no readable wred SBSD har among the inputs")
		}
	}

	var st *sbsd.Store
	var err error
	if store != "" {
		if st, err = openSbsdStore(store); err != nil {
			return err
		}
	}

	now := time.Now()
	var posts []*sbsd.FirstPost
	var from []string
	seenBody := map[string]bool{}
	constsByID := map[string]sbsd.Constants{}
	templates := map[string]*sbsd.Build{} // per build: the first valid first post of each page, to add to the store
	var skipped int

	for _, src := range sources {
		builds := src.builds
		ids := make([]string, 0, len(builds))
		for id := range builds {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			bs := builds[id]
			// constants (the transpose seed that decodes this build's bodies): a stored build's when known, else
			// learned from the bodies themselves. A build whose seed cannot be settled just contributes nothing.
			c, ok := constsByID[id]
			if !ok {
				if st != nil {
					if b, got := st.Get(id); got {
						c, ok = b.Constants, true
					}
				}
				if !ok {
					b, err := sbsd.LearnBuild(bs.script, bs.samples, src.prov+" ("+src.label+")", now)
					if err != nil {
						fmt.Printf("skip build %s (%s): %v\n", id[:min(len(id), 8)], src.label, err)
						continue
					}
					c = b.Constants
				}
				constsByID[id] = c
			}
			for _, smp := range bs.samples {
				if seenBody[smp.Body] {
					continue
				}
				seenBody[smp.Body] = true
				fp, why := validSbsdFirstPost(smp, c)
				if fp == nil {
					skipped++
					if why != "" {
						fmt.Printf("  skip body of %s: %s\n", id[:min(len(id), 8)], why)
					}
					continue
				}
				posts = append(posts, fp)
				from = append(from, fmt.Sprintf("%s %s (%s)", id[:min(len(id), 4)], src.label, src.prov))
				// record this page's template for the store. Marshal reproduces the decoded message byte for byte
				// (firstpost.go), so it is exactly the Base a `sbsd learn` would have kept.
				if st != nil {
					recordTemplate(templates, id, c, fp, sbsd.HostOf(smp.ScriptURL), now)
				}
			}
		}
	}

	if len(posts) == 0 {
		return fmt.Errorf("no valid SBSD first post harvested (%d body/ies rejected as invalid)", skipped)
	}

	harvested := sbsd.NewDonorPoolFrom(posts, from)
	final := harvested
	if !replace {
		existing, err := readDonorPool(out)
		if err != nil {
			return err
		}
		final = mergeDonorPools(existing, harvested)
	}

	fmt.Printf("%d valid first post(s) from %d source(s) -> %d device(s), %d constant(s) harvested; %d rejected\n",
		len(posts), len(sources), len(harvested.Devices), len(harvested.Constants), skipped)
	if !replace {
		fmt.Printf("merged into %s -> %d device(s), %d constant(s) total\n", out, len(final.Devices), len(final.Constants))
	}

	if dryRun {
		fmt.Println("--dry-run: nothing written")
	} else {
		b, _ := json.MarshalIndent(final, "", " ")
		if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Printf("wrote %s (rebuild the binary to re-embed if this is sbsd/device_pool.json)\n", out)
	}

	// Templates: add any build the store does not already carry, and fill in missing pages of ones it does.
	// Never overwrite an existing Base — a bypass-learned template (the A/B control) stays as it is.
	if st != nil {
		added, pages := 0, 0
		ids := make([]string, 0, len(templates))
		for id := range templates {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			b := templates[id]
			cur, have := st.Get(id)
			if !have {
				added++
				if !dryRun {
					if err := st.Put(*b); err != nil {
						return err
					}
				}
				continue
			}
			changed := false
			if cur.Bases == nil {
				cur.Bases = map[string]string{}
			}
			for host, base := range b.Bases {
				if _, ok := cur.Bases[host]; !ok {
					cur.Bases[host] = base
					changed = true
					pages++
				}
			}
			if cur.Base == "" && b.Base != "" {
				cur.Base = b.Base
				changed = true
			}
			if changed && !dryRun {
				if err := st.Put(cur); err != nil {
					return err
				}
			}
		}
		fmt.Printf("templates: %d new build(s), %d new page(s) into %s%s\n", added, pages, store,
			map[bool]string{true: " (dry-run, not written)", false: ""}[dryRun])
	}
	return nil
}

// recordTemplate keeps, per build, the first valid first post of each page as its template Base — the material
// a `sbsd learn` keeps. It starts from the stored build (so existing pages are preserved and never overwritten)
// or a fresh Build carrying the learned constants when the build is new.
func recordTemplate(templates map[string]*sbsd.Build, id string, c sbsd.Constants, fp *sbsd.FirstPost, host string, now time.Time) {
	b, ok := templates[id]
	if !ok {
		b = &sbsd.Build{ID: id, Constants: c, Bases: map[string]string{}, LearnedAt: now.UTC().Format(time.RFC3339), From: "wred harvest"}
		templates[id] = b
	}
	plain := fp.Marshal()
	if b.Base == "" {
		b.Base = plain
	}
	if host != "" {
		if _, exists := b.Bases[host]; !exists {
			b.Bases[host] = plain
		}
	}
}

// validSbsdFirstPost decodes one sample under a build's constants and returns its FirstPost only when it is a
// well-formed first post that carries a real device (a renderer and a vendor). Anything that does not decode,
// is not a first post, or has no device to donate is rejected with a reason — so only valid bodies enter the
// pool. The returned string is "" when the body simply duplicates one already taken.
func validSbsdFirstPost(smp sbsd.Sample, c sbsd.Constants) (*sbsd.FirstPost, string) {
	cs, err := sbsd.CipherSeed(smp.ScriptURL)
	if err != nil {
		return nil, "bad script url: " + err.Error()
	}
	plain, err := sbsd.Decode(smp.Body, cs, c.TransposeSeed)
	if err != nil {
		return nil, "does not decode under the build's seed"
	}
	sh, err := sbsd.CheckShape(plain)
	if err != nil {
		return nil, "not a well-formed SBSD message"
	}
	if !sh.First {
		return nil, "" // a later post carries no signals: silently skipped, not an error
	}
	fp, err := sbsd.ParseFirstPost(plain)
	if err != nil {
		return nil, "unparseable first post: " + err.Error()
	}
	if _, ok := sbsd.DeviceOf(fp, nil); !ok {
		return nil, "no device (renderer/vendor) to donate"
	}
	return fp, ""
}

// chromeSbsdSamples reads a capturelive JSON (tools/capturelive) and returns its SBSD script + posts as the
// same per-build sample shape harSbsdSamples yields, so the merge path is identical for a real-Chrome capture.
// The capture carries ONE SBSD scope (its dominant one): the delivery script, the script URL (with ?v=, which
// is where the cipher seed comes from), and the encoded {"body":...} POST bodies — the inner values, already
// unwrapped by the capturer. A capture with no SBSD fields returns an empty map (nothing to harvest), not an
// error, so a mixed batch of captures is fine. Each body is validated downstream by validSbsdFirstPost.
func chromeSbsdSamples(path string) (map[string]*sbsdBuildSamples, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cap struct {
		SbsdScriptURL string   `json:"sbsdScriptUrl"`
		SbsdScript    string   `json:"sbsdScript"`
		SbsdScopePath string   `json:"sbsdScopePath"`
		SbsdPosts     []string `json:"sbsdPosts"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if cap.SbsdScript == "" || cap.SbsdScriptURL == "" || len(cap.SbsdPosts) == 0 {
		return nil, nil // no SBSD captured in this session
	}
	id := sbsd.BuildID(cap.SbsdScript)
	b := &sbsdBuildSamples{script: cap.SbsdScript, from: path + " (chrome sbsd)"}
	for _, body := range cap.SbsdPosts {
		if body == "" {
			continue
		}
		b.samples = append(b.samples, sbsd.Sample{ScriptURL: cap.SbsdScriptURL, Body: body})
		b.via = append(b.via, "chrome")
	}
	if len(b.samples) == 0 {
		return nil, nil
	}
	return map[string]*sbsdBuildSamples{id: b}, nil
}

// collectWredSbsdHars resolves the inputs to sbsd.har paths. A file is taken as-is. A directory is walked for
// sbsd.har files; one whose sibling p0.json marks the SBSD source as bypass is skipped (this pool is
// self-sourced), and with requireCleared one whose session never reached _abck ~0~ is skipped too.
func collectWredSbsdHars(inputs []string, requireCleared bool) ([]string, error) {
	var hars []string
	for _, in := range inputs {
		fi, err := os.Stat(in)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			hars = append(hars, in)
			continue
		}
		filepath.WalkDir(in, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != "sbsd.har" {
				return nil
			}
			dir := filepath.Dir(p)
			if flowSbsdSource(dir) == "bypass" {
				return nil // never harvest a bypass body into the wred pool
			}
			if requireCleared && !flowCleared(dir) {
				return nil
			}
			hars = append(hars, p)
			return nil
		})
	}
	sort.Strings(hars)
	return hars, nil
}

// flowSbsdSource reads the SBSD provider a flow dir recorded (p0.json "sbsd"), or "" when it kept no record
// (a raw wred capture). A folder named after the SENSOR arm still records who made its SBSD in p0.json, so the
// flow's own note decides — exactly as sbsd_devices.go does for the bypass pool.
func flowSbsdSource(dir string) string {
	var sp savedPost
	if raw, err := os.ReadFile(filepath.Join(dir, "p0.json")); err == nil && json.Unmarshal(raw, &sp) == nil {
		return sp.Sbsd
	}
	return ""
}

// flowCleared reports whether any saved post of a flow dir reached _abck ~0~ (the session cleared).
func flowCleared(dir string) bool {
	posts, _ := filepath.Glob(filepath.Join(dir, "p[0-9]*.json"))
	for _, p := range posts {
		if strings.HasSuffix(p, ".grid.json") {
			continue
		}
		var sp savedPost
		if raw, err := os.ReadFile(p); err == nil && json.Unmarshal(raw, &sp) == nil && sp.Abck == "0" {
			return true
		}
	}
	return false
}

// readDonorPool reads an existing device pool file; a missing file is an empty pool (nothing to merge into).
func readDonorPool(path string) (*sbsd.DonorPool, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &sbsd.DonorPool{}, nil
	}
	if err != nil {
		return nil, err
	}
	var p sbsd.DonorPool
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &p, nil
}

// mergeDonorPools returns a pool with base's devices and constants plus every device/constant of add that base
// does not already carry. Devices are deduped by their class identity (the From provenance is ignored), so a
// machine already in the pool is not added twice. Nothing is ever removed.
func mergeDonorPools(base, add *sbsd.DonorPool) *sbsd.DonorPool {
	out := &sbsd.DonorPool{
		Devices:   append([]sbsd.Device(nil), base.Devices...),
		Constants: append([]string(nil), base.Constants...),
	}
	seen := map[string]bool{}
	for _, d := range out.Devices {
		seen[deviceIdentity(d)] = true
	}
	for _, d := range add.Devices {
		if k := deviceIdentity(d); !seen[k] {
			seen[k] = true
			out.Devices = append(out.Devices, d)
		}
	}
	haveConst := map[string]bool{}
	for _, c := range out.Constants {
		haveConst[c] = true
	}
	for _, c := range add.Constants {
		if !haveConst[c] {
			haveConst[c] = true
			out.Constants = append(out.Constants, c)
		}
	}
	sort.Strings(out.Constants)
	return out
}

// deviceIdentity is a device's class identity with its harvest provenance (From) dropped, so two captures of
// one machine dedupe to a single donor — the same identity NewDonorPoolFrom uses.
func deviceIdentity(d sbsd.Device) string {
	d.From = ""
	b, _ := json.Marshal(d)
	return string(b)
}
