package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gofast/sensor"
)

// gridpool_chrome.go: the `gofast gridpool --from-chrome <capture.json>...` path.
//
// It ingests captures written by tools/capturelive — a HUMAN-driven real Chrome that browsed a page until
// Akamai's _abck cleared to ~0~, recording the delivery script and every posted sensor_data. Unlike the HAR
// and --from-wred paths it does NOT gate on a bypass.fast match: the trust signal here is the human clear
// itself (cleared:true / final _abck state 0), so this produces a BYPASS-FREE grid_clone pool.
//
// Each captured sensor_data is decoded with the delivery's STATICALLY-READ transpose key (sensor.ExtractStatic,
// no Node, no execution — the same reader the HAR/wred paths use), inverse-transposed to its canonical grid,
// and the cleared session is kept as a sensor.Progression in the exact shape genGridClone replays. The merge
// and de-dup are mergeGridPool (devicepool_cmd.go), shared with every other pool source.

// chromeCapture is the on-disk shape tools/capturelive writes.
type chromeCapture struct {
	PageURL   string   `json:"pageUrl"`
	ScriptURL string   `json:"scriptUrl"`
	Script    string   `json:"script"`
	ScopePath string   `json:"scopePath"`
	Posts     []string `json:"posts"`
	Cleared   bool     `json:"cleared"`
	AbckFinal string   `json:"abckFinal"`
}

// gridPoolFromChrome decodes each human capture and merges the cleared sessions into the pool at out. With
// dryRun it decodes and reports but writes nothing.
func gridPoolFromChrome(files []string, out string, dryRun bool) error {
	if len(files) == 0 {
		return fmt.Errorf("usage: gofast gridpool --from-chrome <capture.json> [more.json ...] [--out %s] [--dry-run]", out)
	}
	keys := map[string]int{} // section0 -> transpose key (0 = refused by the static reader)
	var pool []sensor.Progression
	kept := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var capt chromeCapture
		if err := json.Unmarshal(raw, &capt); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		// The ONLY gate: the human session actually cleared _abck. No bypass-match requirement.
		if !capt.Cleared && capt.AbckFinal != "0" {
			fmt.Printf("%s: did NOT clear (cleared=%v abckFinal=%q) — skipped\n", f, capt.Cleared, capt.AbckFinal)
			continue
		}
		if len(capt.Posts) == 0 {
			fmt.Printf("%s: cleared but no sensor_data posts — skipped\n", f)
			continue
		}

		prog := sensor.Progression{Cleared: true}
		section0 := ""
		for _, wire := range capt.Posts {
			fields := strings.SplitN(wire, ";", 8)
			d := sensor.DecodeV3(wire)
			if len(fields) < 8 || !d.OK {
				continue
			}
			if section0 == "" {
				section0 = d.Section0
			}
			key, ok := keys[d.Section0]
			if !ok {
				// Read the transpose key straight from the delivery script bytes — no execution.
				if ex := sensor.ExtractStatic(capt.Script); ex.Confidence.Key && ex.Data.Ver == d.Section0 {
					key = ex.Data.Key
				}
				keys[d.Section0] = key
			}
			if key == 0 {
				continue
			}
			grid := sensor.InvTransposeGrid(d.Plain, key)
			if !json.Valid([]byte(grid)) {
				continue
			}
			f3, _ := strconv.Atoi(fields[3])
			prog.Posts = append(prog.Posts, sensor.PostBundle{Canon: grid, Meta: fields[6], Field3: f3})
		}
		// grid_clone replays posts 0..2 and continues from the last, so a session needs at least 3 decodable
		// posts to be useful — the same floor the --from-wred path applies.
		if len(prog.Posts) < 3 {
			fmt.Printf("%s: cleared but only %d decodable posts (need >=3) — skipped\n", f, len(prog.Posts))
			continue
		}
		pool = append(pool, prog)
		kept++
		fmt.Printf("%s: CLEARED, %d posts decoded (section0 %s)\n", f, len(prog.Posts), verShort(section0))
	}
	for sec0, k := range keys {
		if k == 0 {
			fmt.Printf("  delivery %s: transpose key not readable statically, its posts were skipped\n", verShort(sec0))
		}
	}
	if kept == 0 {
		fmt.Println("no cleared, decodable sessions — nothing to merge")
		return nil
	}
	if dryRun {
		// Report what the merge WOULD do without touching the file.
		existing := 0
		if raw, err := os.ReadFile(out); err == nil {
			var old []sensor.Progression
			if json.Unmarshal(raw, &old) == nil {
				existing = len(old)
			}
		}
		fmt.Printf("dry-run: %d cleared session(s) decoded; would merge into %s (currently %d) — not written\n",
			kept, out, existing)
		return nil
	}
	return mergeGridPool(out, pool)
}
