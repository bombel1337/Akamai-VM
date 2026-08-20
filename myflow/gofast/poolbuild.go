package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gofast/sensor"
)

// runPoolBuild decodes captured REAL login sensors (from the DevTools __CAP hook) into their pre-transpose
// canonical grids and writes them to sensor/behavior_pool.json — the pool of real trajectories the login generator
// replays. Each input file = one login session; a file whose captures ever show `_abck ~0~` is marked Cleared.
//
//	gofast poolbuild [captures/*.json ...]   (defaults to captures/*.json)
//
// After running, rebuild the binary so the sensor package re-embeds the new pool.
func runPoolBuild(args []string) error {
	files := args
	if len(files) == 0 {
		files, _ = filepath.Glob("captures/*.json")
	}
	if len(files) == 0 {
		return fmt.Errorf("no capture files (pass paths or put __CAP JSON into captures/*.json)")
	}

	var pool []sensor.Progression
	seedCache := map[string]int{} // section0 (per-version constant) -> transpose seed (also per-version constant)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var items []capItem
		if err := json.Unmarshal(raw, &items); err != nil {
			fmt.Fprintf(os.Stderr, "skip %s: not a __CAP JSON array: %v\n", f, err)
			continue
		}
		var prog sensor.Progression
		for i, it := range items {
			sd, ok := extractSensorData(it)
			if !ok {
				continue
			}
			toks := strings.Split(sd, ";")
			if len(toks) < 7 || toks[0] != "3" {
				continue
			}
			field3, _ := strconv.Atoi(toks[3])
			meta := toks[6]
			section0 := toks[5]
			canon, _, tseed, ok := sensor.DecodeWire(sd)
			if !ok {
				fmt.Fprintf(os.Stderr, "  %s post %d: transpose-seed brute miss (skipped)\n", f, i)
				continue
			}
			prog.Posts = append(prog.Posts, sensor.PostBundle{Canon: canon, Meta: meta, Field3: field3})
			seedCache[section0] = tseed // learn this script version's transpose seed
			if strings.Contains(it.Abck, "~0~") {
				prog.Cleared = true
			}
		}
		if len(prog.Posts) > 0 {
			pool = append(pool, prog)
			fmt.Printf("%s: %d posts, cleared=%v\n", f, len(prog.Posts), prog.Cleared)
		}
	}

	// merge with any existing cache so we accumulate seeds across script-version rotations
	if old, e := os.ReadFile("sensor/seed_cache.json"); e == nil {
		var prev map[string]int
		if json.Unmarshal(old, &prev) == nil {
			for k, v := range prev {
				if _, ok := seedCache[k]; !ok {
					seedCache[k] = v
				}
			}
		}
	}
	if sc, e := json.MarshalIndent(seedCache, "", " "); e == nil {
		_ = os.WriteFile("sensor/seed_cache.json", sc, 0644)
		fmt.Printf("wrote sensor/seed_cache.json: %d section0->seed mappings\n", len(seedCache))
	}

	out, err := json.Marshal(pool)
	if err != nil {
		return err
	}
	if err := os.WriteFile("sensor/behavior_pool.json", out, 0644); err != nil {
		return err
	}
	cleared := 0
	for _, p := range pool {
		if p.Cleared {
			cleared++
		}
	}
	fmt.Printf("wrote sensor/behavior_pool.json: %d progressions (%d cleared). Rebuild the binary to re-embed.\n",
		len(pool), cleared)
	return nil
}

// capItem is one entry of the DevTools __CAP array. body is usually a JSON *string* `{"sensor_data":"..."}`, but we
// also tolerate an object body or a top-level sensor_data field.
type capItem struct {
	Body       json.RawMessage `json:"body"`
	Abck       string          `json:"abck"`
	SensorData string          `json:"sensor_data"`
}

func extractSensorData(it capItem) (string, bool) {
	if strings.HasPrefix(it.SensorData, "3;0;1;") {
		return it.SensorData, true
	}
	if len(it.Body) == 0 {
		return "", false
	}
	var inner struct {
		SensorData string `json:"sensor_data"`
	}
	// body as a JSON string containing JSON
	var bodyStr string
	if json.Unmarshal(it.Body, &bodyStr) == nil {
		if json.Unmarshal([]byte(bodyStr), &inner) == nil && strings.HasPrefix(inner.SensorData, "3;0;1;") {
			return inner.SensorData, true
		}
		if strings.HasPrefix(bodyStr, "3;0;1;") {
			return bodyStr, true
		}
		return "", false
	}
	// body as an object
	if json.Unmarshal(it.Body, &inner) == nil && strings.HasPrefix(inner.SensorData, "3;0;1;") {
		return inner.SensorData, true
	}
	return "", false
}
