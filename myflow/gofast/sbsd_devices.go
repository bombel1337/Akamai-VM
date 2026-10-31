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

// sbsd_devices.go: `gofast sbsd devices --out sbsd\device_pool.json <dir|har>...` — the donor devices of the SBSD
// bodies (sbsd/donor.go). Every first post in the given HARs is decoded under its build's constants and its device
// read by shape; a folder stands for the sbsd.har of every flowNN_bypass* below it (`flow --save-sensors`), so only
// bypass.fast's bodies are taken from a run. Rebuild the binary after writing the pool: it is embedded.

func runSbsdDevices(args []string) error {
	usage := errors.New("usage: gofast sbsd devices --out <device_pool.json> <run dir | har>...")
	out := ""
	var inputs []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--out" && i+1 < len(args) {
			out, i = args[i+1], i+1
			continue
		}
		inputs = append(inputs, args[i])
	}
	if out == "" || len(inputs) == 0 {
		return usage
	}
	var hars []string
	for _, in := range inputs {
		fi, err := os.Stat(in)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			hars = append(hars, in)
			continue
		}
		filepath.WalkDir(in, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != "sbsd.har" || !strings.Contains(filepath.Base(filepath.Dir(p)), "_bypass") {
				return nil
			}
			// the folder is named after the SENSOR arm: a run that alternated only the sensor has our SBSD bodies
			// in flowNN_bypass too, so the flow's own record of who made its SBSD decides
			var sp savedPost
			if raw, err := os.ReadFile(filepath.Join(filepath.Dir(p), "p0.json")); err == nil && json.Unmarshal(raw, &sp) == nil && sp.Sbsd == "bypass" {
				hars = append(hars, p)
			}
			return nil
		})
	}
	sort.Strings(hars)
	st, err := openSbsdStore("")
	if err != nil {
		return err
	}
	var posts []*sbsd.FirstPost
	var from []string
	seen := map[string]bool{}
	learned := map[string]sbsd.Build{}
	for _, h := range hars {
		builds, err := harSbsdSamples(h)
		if err != nil {
			fmt.Printf("skip %s: %v\n", h, err)
			continue
		}
		for id, bs := range builds {
			b, ok := learned[id]
			if !ok {
				if b, ok = st.Get(id); !ok {
					if b, err = sbsd.LearnBuild(bs.script, bs.samples, bs.from, time.Now()); err != nil {
						fmt.Printf("skip build %s (%s): %v\n", id, h, err)
						continue
					}
				}
				learned[id] = b
			}
			for _, smp := range bs.samples {
				if seen[smp.Body] {
					continue
				}
				seen[smp.Body] = true
				cs, err := sbsd.CipherSeed(smp.ScriptURL)
				if err != nil {
					continue
				}
				plain, err := sbsd.Decode(smp.Body, cs, b.Constants.TransposeSeed)
				if err != nil {
					continue
				}
				fp, err := sbsd.ParseFirstPost(plain)
				if err != nil {
					continue // a later post carries no signals
				}
				posts = append(posts, fp)
				from = append(from, fmt.Sprintf("%s %s", id[:min(len(id), 4)], filepath.Base(filepath.Dir(h))))
			}
		}
	}
	if len(posts) == 0 {
		return errors.New("no SBSD first post decoded")
	}
	pool := sbsd.NewDonorPoolFrom(posts, from)
	b, _ := json.MarshalIndent(pool, "", " ")
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("%d first posts from %d HARs -> %d devices, %d constants -> %s (rebuild to embed)\n",
		len(posts), len(hars), len(pool.Devices), len(pool.Constants), out)
	for _, c := range pool.Constants {
		fmt.Println("  constant:", c)
	}
	return nil
}
