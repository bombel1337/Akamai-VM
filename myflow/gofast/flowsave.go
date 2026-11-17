package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// flowsave.go: `gofast flow --save-sensors <dir>` keeps every accounts sensor post of a run, and
// `gofast decodeposts <dir>` decodes them and prints the per-session behaviour table that RE_STATE
// 2026-10-10 cont. was built from by hand. A run then needs no HAR to be diffed (PLAN.md Plan v2, A0).
//
// Layout: <dir>/flowNN_<arm>/script.js plus pN.json per post — the wire, the `_abck` state the post earned,
// the transpose key when ours built it (bypass's is read from script.js on decode), and the run's labels.

type savedPost struct {
	Flow int    `json:"flow"`
	Post int    `json:"post"`
	Arm  string `json:"arm"`
	Exp  string `json:"exp,omitempty"`
	Sbsd string `json:"sbsd"`
	Abck string `json:"abck"`
	At   string `json:"at"`
	Key  int    `json:"key,omitempty"`
	// Clone is the grid_pool index this session's posts replay (-1 = not a clone), for Plan v3 S1.
	Clone int    `json:"clone"`
	Ver   string `json:"ver,omitempty"`
	Wire  string `json:"wire"`
}

func (r *flowRun) savePost(wire, state string, at time.Time) {
	if r.cfg.saveDir == "" {
		return
	}
	arm := r.sensorProv
	if r.sensorProv == "ours" && r.expServed != "" {
		arm += "-" + strings.ReplaceAll(r.expServed, ",", "+")
	}
	dir := filepath.Join(r.cfg.saveDir, fmt.Sprintf("flow%02d_%s", r.n, arm))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.logf("save-sensors: %v", err)
		return
	}
	idx := len(r.abck) - 1
	if idx == 0 {
		_ = os.WriteFile(filepath.Join(dir, "script.js"), []byte(r.sensorScript), 0o644)
	}
	p := savedPost{Flow: r.n, Post: idx, Arm: r.sensorProv, Exp: r.expServed, Sbsd: r.sbsdProv, Abck: state,
		At: at.Format(time.RFC3339Nano), Ver: r.ver, Wire: wire, Clone: r.clone - 1}
	if r.sensorProv == "ours" {
		p.Key = r.sensorKey
	}
	b, _ := json.MarshalIndent(p, "", " ")
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("p%d.json", idx)), b, 0o644); err != nil {
		r.logf("save-sensors: %v", err)
	}
}

// harEntryOut is one entry of the minimal HAR saveSbsd writes: enough for harSbsdSamples (a GET of the script
// with v=, then the page's POST {"body": …} to the same path).
type harEntryOut struct {
	StartedDateTime string `json:"startedDateTime"`
	Request         struct {
		Method   string `json:"method"`
		URL      string `json:"url"`
		PostData struct {
			Text string `json:"text,omitempty"`
		} `json:"postData"`
	} `json:"request"`
	Response struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"response"`
}

// saveSbsd keeps an SBSD POST (and, before the first one of a script, the script itself) in
// <dir>/flowNN_<arm>/sbsd.har, so `gofast sbsd bodies --out <x> <dir>/*/sbsd.har` decodes ours and bypass's alike.
// scriptURL is the EXACT url the body was made from — `?v=<v>` for a passive post, `?v=<v>&t=<t>` for a www hard
// challenge. It must be the real one: the cipher seed is derived from it, so pairing a challenge POST (`?t=`) with
// the plain `?v=` script would make the saved body undecodable, which is why the challenge evidence used to be
// unreadable (11-12 plan, Part A#3).
func (r *flowRun) saveSbsd(scriptURL, postURL, reqBody string) {
	if r.cfg.saveDir == "" {
		return
	}
	add := func(method, u, post, resp string) {
		var e harEntryOut
		e.StartedDateTime = time.Now().UTC().Format(time.RFC3339Nano)
		e.Request.Method, e.Request.URL, e.Request.PostData.Text, e.Response.Content.Text = method, u, post, resp
		r.sbsdSaved = append(r.sbsdSaved, e)
	}
	lastGet := ""
	for _, e := range r.sbsdSaved {
		if e.Request.Method == "GET" {
			lastGet = e.Request.URL
		}
	}
	if lastGet != scriptURL {
		add("GET", scriptURL, "", r.sbsdScript)
	}
	add("POST", postURL, reqBody, "")
	dir := filepath.Join(r.cfg.saveDir, fmt.Sprintf("flow%02d_%s", r.n, r.sensorProv))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.logf("save-sensors: %v", err)
		return
	}
	b, _ := json.Marshal(map[string]any{"log": map[string]any{"entries": r.sbsdSaved}})
	if err := os.WriteFile(filepath.Join(dir, "sbsd.har"), b, 0o644); err != nil {
		r.logf("save-sensors: %v", err)
	}
}

// runDecodePosts: gofast decodeposts <dir> — decode every saved post, write pN.grid.json beside it, and
// print one row per session (its last post) with the fields the 10-10 diff turned on.
func runDecodePosts(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: gofast decodeposts <dir written by flow --save-sensors>")
	}
	flows, err := filepath.Glob(filepath.Join(args[0], "flow*"))
	if err != nil || len(flows) == 0 {
		return fmt.Errorf("decodeposts: no flow* directories in %s", args[0])
	}
	sort.Strings(flows)
	keys := map[string]int{} // script hash -> key, so one delivery is extracted once
	fmt.Printf("%-24s %-6s %-6s %6s %4s %4s %3s %5s %5s %6s %8s %8s %6s %-10s\n",
		"session", "abck", "clear", "delt", "mc", "kc", "pc", "rows", "click", "tst/to", "dme/doe", "s150", "screen", "ajt")
	for _, dir := range flows {
		posts, _ := filepath.Glob(filepath.Join(dir, "p[0-9]*.json"))
		var list []savedPost
		for _, p := range posts {
			if strings.HasSuffix(p, ".grid.json") {
				continue
			}
			var sp savedPost
			if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &sp) == nil {
				list = append(list, sp)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Post < list[j].Post })
		if len(list) == 0 {
			continue
		}
		key := list[0].Key
		if key == 0 {
			script, _ := os.ReadFile(filepath.Join(dir, "script.js"))
			h := fmt.Sprintf("%x", len(script)) + string(script[:min(len(script), 4096)])
			if k, ok := keys[h]; ok {
				key = k
			} else if ex := sensor.ExtractStatic(string(script)); ex.Confidence.Key {
				key = ex.Data.Key
				keys[h] = key
			}
		}
		if key == 0 {
			fmt.Printf("%-24s no transpose key (not ours, and static extraction refused the script)\n", filepath.Base(dir))
			continue
		}
		var states []string
		var last map[string]string
		for _, sp := range list {
			states = append(states, sp.Abck)
			d := sensor.DecodeV3(sp.Wire)
			if !d.OK {
				continue
			}
			grid := sensor.InvTransposeGrid(d.Plain, key)
			flat, err := sensor.FlattenGrid(grid)
			if err != nil {
				continue
			}
			b, _ := json.MarshalIndent(flat, "", " ")
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("p%d.grid.json", sp.Post)), b, 0o644)
			last = flat
		}
		cleared := "never"
		for i, s := range states {
			if s == "0" {
				cleared = fmt.Sprintf("p%d", i+1)
				break
			}
		}
		if last == nil {
			fmt.Printf("%-24s %-6s %-6s (undecodable with key %d)\n", filepath.Base(dir), strings.Join(states, ""), cleared, key)
			continue
		}
		num := func(k string) int { n, _ := strconv.Atoi(strings.Trim(last[k], `"`)); return n }
		str := func(k string) string { return strings.Trim(last[k], `"`) }
		rows, clicks := 0, 0
		for _, row := range strings.Split(str("mev"), ";") {
			if f := strings.Split(row, ","); len(f) >= 5 {
				rows++
				if f[1] == "3" {
					clicks++
				}
			}
		}
		ratio := 0.0
		if t := num("mst.tovl"); t > 0 {
			ratio = float64(num("mst.tst")) / float64(t)
		}
		dme := strings.Split(str("dme"), ",")
		doe := strings.Split(str("doe"), ",")
		pair := "-"
		if len(dme) > 1 && len(doe) > 1 {
			pair = dme[1] + "/" + doe[1]
		}
		fmt.Printf("%-24s %-6s %-6s %6d %4d %4d %3d %5d %5d %6.2f %8s %8s %6s %-10s\n",
			filepath.Base(dir), strings.Join(states, ""), cleared, num("mst.delt"), num("mst.mc"), num("mst.kc"),
			num("mst.pc"), rows, clicks, ratio, pair, str("s150"), str("din.swi")+"x"+str("din.she"), str("ajt"))
	}
	return nil
}
