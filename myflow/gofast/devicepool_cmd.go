package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/akamai/config"
	"gofast/sensor"
)

// devicepool_cmd.go: `gofast devicepool <a.har> [b.har ...] [--out sensor/device_pool.json]` harvests the
// device_pool experiment's machines (sensor/devicepool.go) from provider sessions in HARs.
//
// A post qualifies when its exact sensor_data body was returned by a bypass.fast `mode:sensor` call earlier
// in the same HAR — so only provider-built posts are harvested, never ours. Each is decoded with its
// delivery's transpose key (read statically from the accounts script the same HAR fetched, cached per
// section0), and the device block of the first FULL post of each machine is kept. Machines are
// de-duplicated by their own fields, and the output is sorted so a re-harvest diffs cleanly.
// runGridPool: `gofast gridpool <a.har> [b.har ...] [--out sensor/grid_pool.json]` harvests the grid_clone
// experiment's sessions (sensor/gridclone.go): provider-built accounts sessions that cleared `_abck` on their
// third post, each kept as its three decoded grids plus the plaintext meta and f3 of every post.
//
// A session is the run of posts sharing one cipher seed (the bm_sz token) and section0; a post counts only when
// a provider returned that exact body earlier in the same HAR.
func runGridPool(args []string) error {
	out := "sensor/grid_pool.json"
	var hars []string
	fromWred := false
	fromChrome := false
	dryRun := false
	page, profile := "", ""
	sessions := 5
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--out":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
		case "--from-wred":
			// Self-source the pool from cleared wred sessions we generate, instead of bypass.fast HARs.
			fromWred = true
		case "--from-chrome":
			// Ingest human-driven real-Chrome captures (tools/capturelive): bypass-free, gated on the human clear.
			fromChrome = true
		case "--dry-run":
			// --from-chrome only: decode and report, write nothing.
			dryRun = true
		case "--page":
			i++
			if i < len(args) {
				page = args[i]
			}
		case "--profile":
			i++
			if i < len(args) {
				profile = args[i]
			}
		case "--sessions":
			i++
			if i >= len(args) {
				return fmt.Errorf("--sessions needs a count")
			}
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return fmt.Errorf("--sessions: want a positive integer, got %q", args[i])
			}
			sessions = n
		default:
			hars = append(hars, args[i])
		}
	}

	// --from-chrome ingests human-driven real-Chrome captures; the positional args are capture JSON files.
	if fromChrome {
		return gridPoolFromChrome(hars, out, dryRun)
	}

	// --from-wred self-sources the grid_clone pool from cleared wred sessions (A2): no bypass HARs needed.
	if fromWred {
		pool, err := gridPoolFromWred(page, profile, sessions)
		if err != nil {
			return err
		}
		return mergeGridPool(out, pool)
	}

	if len(hars) == 0 {
		return fmt.Errorf("usage: gofast gridpool <a.har> [b.har ...] [--out sensor/grid_pool.json]\n" +
			"       gofast gridpool --from-wred --page <url> [--profile <id>] [--sessions N] [--out sensor/grid_pool.json]")
	}
	type post struct {
		bundle sensor.PostBundle
		state  string
	}
	keys := map[string]int{}
	var pool []sensor.Progression
	// Directories are `gofast flow --save-sensors` runs: their bypass sessions are harvested too, so every
	// control arm we run grows the pool.
	var files []string
	for _, h := range hars {
		if st, err := os.Stat(h); err == nil && st.IsDir() {
			got, err := gridPoolFromRun(h, keys)
			if err != nil {
				return err
			}
			fmt.Printf("%s: %d bypass sessions cleared exactly at post 3 kept\n", h, len(got))
			pool = append(pool, got...)
			continue
		}
		files = append(files, h)
	}
	hars = files
	for _, h := range hars {
		scripts := map[string]string{}
		provided := map[string]bool{}
		sessions := map[string][]post{}
		var order []string
		err := streamHarEntries(h, func(e *harEntry) {
			u, err := url.Parse(e.Request.URL)
			if err != nil {
				return
			}
			switch {
			case strings.Contains(u.Host, "bypass.fast"):
				var r struct {
					SensorData string `json:"sensor_data"`
				}
				if json.Unmarshal([]byte(harText(e.Response.Content.Text, e.Response.Content.Encoding)), &r) == nil && r.SensorData != "" {
					provided[r.SensorData] = true
				}
			case isAccounts(u.Host) && e.Request.Method == "GET":
				if body := harText(e.Response.Content.Text, e.Response.Content.Encoding); len(body) > 100000 {
					scripts[u.Path] = body
				}
			case isAccounts(u.Host) && e.Request.Method == "POST":
				var p struct {
					SensorData string `json:"sensor_data"`
				}
				if json.Unmarshal([]byte(harBody(e.Request.PostData.Text)), &p) != nil || p.SensorData == "" || !provided[p.SensorData] {
					return
				}
				f := strings.SplitN(p.SensorData, ";", 8)
				d := sensor.DecodeV3(p.SensorData)
				if len(f) < 8 || !d.OK {
					return
				}
				key, ok := keys[d.Section0]
				if !ok {
					if script := scripts[u.Path]; script != "" {
						if ex := sensor.ExtractStatic(script); ex.Confidence.Key && ex.Data.Ver == d.Section0 {
							key = ex.Data.Key
						}
					}
					keys[d.Section0] = key
				}
				if key == 0 {
					return
				}
				grid := sensor.InvTransposeGrid(d.Plain, key)
				if !json.Valid([]byte(grid)) {
					return
				}
				state := ""
				for _, hd := range e.Response.Headers {
					if strings.EqualFold(hd.Name, "set-cookie") && strings.HasPrefix(hd.Value, "_abck=") {
						if parts := strings.SplitN(hd.Value, "~", 3); len(parts) == 3 {
							state = parts[1]
						}
					}
				}
				f3, _ := strconv.Atoi(f[3])
				id := f[4] + "|" + d.Section0
				if _, seen := sessions[id]; !seen {
					order = append(order, id)
				}
				sessions[id] = append(sessions[id], post{sensor.PostBundle{Canon: grid, Meta: f[6], Field3: f3}, state})
			}
		})
		if err != nil {
			return err
		}
		kept := 0
		for _, id := range order {
			ps := sessions[id]
			if len(ps) < 3 || ps[2].state != "0" || ps[0].state == "0" || ps[1].state == "0" {
				continue
			}
			prog := sensor.Progression{Cleared: true}
			for _, p := range ps[:3] {
				prog.Posts = append(prog.Posts, p.bundle)
			}
			pool = append(pool, prog)
			kept++
		}
		fmt.Printf("%s: %d provider sessions, %d cleared exactly at post 3 kept\n", h, len(order), kept)
	}
	return mergeGridPool(out, pool)
}

// mergeGridPool merges newly harvested sessions into the pool file at out, keeping whatever it already holds
// and de-duplicating by the first post's grid. Shared by the HAR path and the --from-wred path so both
// grow the same pool the same way.
func mergeGridPool(out string, pool []sensor.Progression) error {
	if raw, err := os.ReadFile(out); err == nil {
		var old []sensor.Progression
		if json.Unmarshal(raw, &old) == nil {
			pool = append(old, pool...)
		}
	}
	seen := map[string]bool{}
	var merged []sensor.Progression
	for _, p := range pool {
		if len(p.Posts) == 0 || seen[p.Posts[0].Canon] {
			continue
		}
		seen[p.Posts[0].Canon] = true
		merged = append(merged, p)
	}
	b, _ := json.Marshal(merged)
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %d sessions -> %s (rebuild to embed them)\n", len(merged), out)
	return nil
}

// gridPoolFromWred self-sources the grid_clone pool (A2): instead of mining bypass.fast sessions out of a
// HAR, it has wred run Akamai's own script `sessions` times, POSTS each session's payloads to the live
// collection endpoint, and keeps only the sessions whose _abck reached ~0~ — the same clear-verification
// gate the HAR path applies (devicepool_cmd.go runGridPool), read here from the live cookie rather than a
// HAR's set-cookie. Each kept session becomes a Progression of its decoded canonical grids plus meta/f3,
// in the identical shape the HAR path produces, so the existing merge and genGridClone consume it unchanged.
//
// A1 GAP — the Mac-vs-Windows profile problem. wred's built-in sandbox profile is a Mac and its
// `user_agent` config does NOT reach the grid (RE_STATE cont.22, lines 10119-10133): an idle run produces
// s041=Macintosh / s045=MacIntel / macOS / an Apple WebGL renderer. grid_clone keeps the pool post's device
// block verbatim by default (sensor/gridclone.go genGridClone substitutes only identity/derived fields), and
// cont.21 showed a genuine grid's device CANNOT be rewritten after the fact. So without a captured WINDOWS
// profile these harvested entries would post a Mac device under our fixed Windows UA — exactly the mismatch
// that fails the arm. A captured profile is mounted by name out of <cwd>/profiles and written there by
// `wre sandbox capture` (the `wre` CLI is NOT in D:/wre-bin, which ships only wred.exe). We therefore refuse
// to harvest without --profile unless the caller sets GOFAST_GRIDPOOL_WRED_MAC_OK=1 to do it on purpose.
func gridPoolFromWred(page, profile string, sessions int) ([]sensor.Progression, error) {
	if page == "" {
		return nil, fmt.Errorf("gridpool --from-wred: --page <delivery url> is required")
	}
	if sessions <= 0 {
		sessions = 5
	}
	if profile != "" {
		// Pin the captured profile for every session this run opens, so OpenWred mounts <cwd>/profiles.
		sensor.SetWredProfile(profile)
	} else if config.Get("GOFAST_GRIDPOOL_WRED_MAC_OK") != "1" {
		return nil, fmt.Errorf("gridpool --from-wred: no --profile given.\n" +
			"  wred's built-in sandbox profile is a Mac and `user_agent` does not reach the grid (RE_STATE cont.22),\n" +
			"  and grid_clone keeps the pool post's device block verbatim — so these grids would post a Mac device\n" +
			"  under our fixed Windows UA, the mismatch that fails the arm.\n" +
			"  Capture a Windows profile with `wre sandbox capture` (writes <cwd>/profiles) and pass --profile <id>,\n" +
			"  or set GOFAST_GRIDPOOL_WRED_MAC_OK=1 to harvest Mac grids deliberately (A/B or Mac callers only).")
	}

	fmt.Fprintf(os.Stderr, "gridpool --from-wred: %d sessions, page=%s profile=%q (wred=%s)\n",
		sessions, page, profile, sensor.WredPath())
	fmt.Fprintln(os.Stderr, "  NOTE: each session POSTS to the live collection endpoint to verify it clears _abck ~0~")

	var pool []sensor.Progression
	kept := 0
	for s := 0; s < sessions; s++ {
		res, err := sensor.HarvestVendor(sensor.HarvestOptions{
			PageURL:   page,
			Rounds:    3,
			Post:      true, // live clear verification — the gate for keeping a session
			Behaviour: true, // real pointer/key stream so the per-post counters calibrate
			Typed:     "test.user@example.com",
			Profile:   profile,
			Timeout:   5 * time.Minute,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "  session %d/%d: harvest failed: %v\n", s+1, sessions, err)
			continue
		}
		if !res.Cleared {
			fmt.Fprintf(os.Stderr, "  session %d/%d: _abck ~%s~ did NOT clear — skipped\n",
				s+1, sessions, res.Fixture.AbckStatus)
			continue
		}
		prog := sensor.Progression{Cleared: true}
		for _, p := range res.Fixture.Posts {
			if p.Canonical == "" || !json.Valid([]byte(p.Canonical)) {
				continue
			}
			prog.Posts = append(prog.Posts, sensor.PostBundle{Canon: p.Canonical, Meta: p.Meta, Field3: p.F3})
		}
		if len(prog.Posts) < 3 {
			fmt.Fprintf(os.Stderr, "  session %d/%d: cleared but only %d decodable posts — skipped\n",
				s+1, sessions, len(prog.Posts))
			continue
		}
		pool = append(pool, prog)
		kept++
		fmt.Fprintf(os.Stderr, "  session %d/%d: CLEARED, %d posts kept\n", s+1, sessions, len(prog.Posts))
	}
	fmt.Printf("wred harvest: %d/%d sessions cleared and kept\n", kept, sessions)
	return pool, nil
}

// gridPoolFromRun harvests the bypass sessions of one `--save-sensors` run directory.
func gridPoolFromRun(dir string, keys map[string]int) ([]sensor.Progression, error) {
	flows, err := filepath.Glob(filepath.Join(dir, "flow*_bypass"))
	if err != nil {
		return nil, err
	}
	var out []sensor.Progression
	for _, fl := range flows {
		var posts []savedPost
		for i := 0; i < 3; i++ {
			var sp savedPost
			b, err := os.ReadFile(filepath.Join(fl, fmt.Sprintf("p%d.json", i)))
			if err != nil || json.Unmarshal(b, &sp) != nil {
				break
			}
			posts = append(posts, sp)
		}
		if len(posts) != 3 || posts[2].Abck != "0" || posts[0].Abck == "0" || posts[1].Abck == "0" {
			continue
		}
		prog := sensor.Progression{Cleared: true}
		for _, sp := range posts {
			f := strings.SplitN(sp.Wire, ";", 8)
			d := sensor.DecodeV3(sp.Wire)
			if len(f) < 8 || !d.OK {
				break
			}
			key, ok := keys[d.Section0]
			if !ok {
				script, _ := os.ReadFile(filepath.Join(fl, "script.js"))
				if ex := sensor.ExtractStatic(string(script)); ex.Confidence.Key && ex.Data.Ver == d.Section0 {
					key = ex.Data.Key
				} else if len(script) > 0 {
					// Static did not yield the transpose key (newer versions need it): run the saved script
					// under node, as `gofast prime --script` does, so a flow run's openers harvest even when
					// their version is not statically readable. The key is a per-version constant (UA-independent),
					// so a synthetic bm_sz/UA is fine. Done once per version (cached in keys).
					if loc, lerr := sensor.ExtractScriptDataLocal(string(script), "3224898~YAAQxyz~1~ABCDEF", flowUA, ""); lerr == nil && loc.Confidence.Key && loc.Data.Ver == d.Section0 {
						key = loc.Data.Key
					}
				}
				keys[d.Section0] = key
			}
			grid := sensor.InvTransposeGrid(d.Plain, key)
			if key == 0 || !json.Valid([]byte(grid)) {
				break
			}
			f3, _ := strconv.Atoi(f[3])
			prog.Posts = append(prog.Posts, sensor.PostBundle{Canon: grid, Meta: f[6], Field3: f3})
		}
		if len(prog.Posts) == 3 {
			out = append(out, prog)
		}
	}
	return out, nil
}

func runDevicePool(args []string) error {
	out := "sensor/device_pool.json"
	var hars []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--out" && i+1 < len(args) {
			out = args[i+1]
			i++
			continue
		}
		hars = append(hars, args[i])
	}
	if len(hars) == 0 {
		return fmt.Errorf("usage: gofast devicepool <a.har> [b.har ...] [--out sensor/device_pool.json]")
	}
	keys := map[string]int{} // section0 -> transpose key (0 = refused)
	seen := map[string]bool{}
	var pool []sensor.PoolDevice
	for _, h := range hars {
		scripts := map[string]string{} // accounts path -> latest script body fetched on it
		provided := map[string]bool{}  // sensor_data bodies a provider returned
		posts, kept := 0, 0
		err := streamHarEntries(h, func(e *harEntry) {
			u, err := url.Parse(e.Request.URL)
			if err != nil {
				return
			}
			switch {
			case strings.Contains(u.Host, "bypass.fast"):
				var r struct {
					SensorData string `json:"sensor_data"`
				}
				if json.Unmarshal([]byte(harText(e.Response.Content.Text, e.Response.Content.Encoding)), &r) == nil && r.SensorData != "" {
					provided[r.SensorData] = true
				}
			case isAccounts(u.Host) && e.Request.Method == "GET":
				if body := harText(e.Response.Content.Text, e.Response.Content.Encoding); len(body) > 100000 {
					scripts[u.Path] = body
				}
			case isAccounts(u.Host) && e.Request.Method == "POST":
				var p struct {
					SensorData string `json:"sensor_data"`
				}
				if json.Unmarshal([]byte(harBody(e.Request.PostData.Text)), &p) != nil || p.SensorData == "" || !provided[p.SensorData] {
					return
				}
				posts++
				d := sensor.DecodeV3(p.SensorData)
				if !d.OK {
					return
				}
				key, ok := keys[d.Section0]
				if !ok {
					if script := scripts[u.Path]; script != "" {
						if ex := sensor.ExtractStatic(script); ex.Confidence.Key && ex.Data.Ver == d.Section0 {
							key = ex.Data.Key
						}
					}
					keys[d.Section0] = key
				}
				if key == 0 {
					return
				}
				grid := sensor.InvTransposeGrid(d.Plain, key)
				dev, err := sensor.ExtractPoolDevice(grid, "", h)
				if err != nil {
					return
				}
				fp := string(dev.Fields["ssh"]) + string(dev.Fields["wre"]) + string(dev.Fields["swi"]) + string(dev.Fields["she"]) +
					string(dev.Fields["wiw"]) + string(dev.Fields["s035"]) + string(dev.Fields["s037"]) + string(dev.Fields["s059"])
				if seen[fp] {
					return
				}
				seen[fp] = true
				pool = append(pool, dev)
				kept++
			}
		})
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d provider accounts posts, %d new machines\n", h, posts, kept)
	}
	for sec0, k := range keys {
		if k == 0 {
			fmt.Printf("  delivery %s: key not readable statically, its posts were skipped\n", verShort(sec0))
		}
	}
	sort.Slice(pool, func(i, j int) bool { return sensor.PoolDeviceLabel(pool[i]) < sensor.PoolDeviceLabel(pool[j]) })
	for i := range pool {
		pool[i].Name = fmt.Sprintf("pool%02d", i+1)
		fmt.Printf("  %s  %s\n", pool[i].Name, sensor.PoolDeviceLabel(pool[i]))
	}
	b, _ := json.MarshalIndent(pool, "", " ")
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %d machines -> %s (rebuild to embed them)\n", len(pool), out)
	return nil
}
