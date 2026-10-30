package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	"gofast/sbsd"
)

// `gofast sbsd bodies --out <dir> <a.har> [<b.har> ...]` (10-29): every real SBSD first post in the HARs (a browser's
// POST, or a provider's answer to a solver call), decoded under its build's constants, one JSON line each in
// <dir>/bodies.jsonl: {har, via (the solver's host, or "browser"), build, host, scriptUrl, ver, signals}. The build's script goes to
// <dir>/scripts/<build>.js, so its static read (sbsdstatic.js) can say what each signal reads. jsrun/sbsddevices.py
// turns the lines into device profiles. A build the store does not know is learned from the HAR's own bodies, in
// memory only (the store is not written).
func runSbsdBodies(args []string) error {
	usage := errors.New("usage: gofast sbsd bodies --out <dir> [--store sbsd_builds.json] <a.har> [<b.har> ...]")
	var out, storePath string
	var hars []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--out", "--store":
			if i+1 >= len(args) {
				return usage
			}
			if args[i] == "--out" {
				out = args[i+1]
			} else {
				storePath = args[i+1]
			}
			i++
		default:
			hars = append(hars, args[i])
		}
	}
	if out == "" || len(hars) == 0 {
		return usage
	}
	st, err := openSbsdStore(storePath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(out, "scripts"), 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(out, "bodies.jsonl"))
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	total := 0
	for _, har := range hars {
		builds, err := harSbsdSamples(har)
		if err != nil {
			fmt.Printf("%s: %v\n", har, err)
			continue
		}
		ids := make([]string, 0, len(builds))
		for id := range builds {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			bs := builds[id]
			b, ok := st.Get(id)
			if !ok {
				if b, err = sbsd.LearnBuild(bs.script, bs.samples, bs.from, time.Now()); err != nil {
					fmt.Printf("%s build %s: not learned: %v\n", har, id, err)
					continue
				}
			}
			if err := os.WriteFile(filepath.Join(out, "scripts", id+".js"), []byte(bs.script), 0o644); err != nil {
				return err
			}
			n := 0
			for i, s := range bs.samples {
				cs, err := sbsd.CipherSeed(s.ScriptURL)
				if err != nil {
					continue
				}
				plain, err := sbsd.Decode(s.Body, cs, b.Constants.TransposeSeed)
				if err != nil {
					continue
				}
				fp, err := sbsd.ParseFirstPost(plain)
				if err != nil {
					continue // a later post (s=t) carries no signals
				}
				sig := make(map[string]json.RawMessage, len(fp.Signals))
				for _, kv := range fp.Signals {
					sig[kv.Key] = kv.Raw
				}
				host := ""
				if u, err := url.Parse(s.ScriptURL); err == nil {
					host = u.Host
				}
				if err := enc.Encode(map[string]any{"har": har, "via": bs.via[i], "build": id, "host": host,
					"scriptUrl": s.ScriptURL, "ver": fp.Ver, "signals": sig}); err != nil {
					return err
				}
				n++
			}
			fmt.Printf("%s build %s: %d first posts of %d bodies\n", har, id, n, len(bs.samples))
			total += n
		}
	}
	fmt.Printf("%d first posts -> %s\n", total, filepath.Join(out, "bodies.jsonl"))
	return nil
}
