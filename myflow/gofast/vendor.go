package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// runVendor drives the vendor oracle: Akamai's own script running in the web-re-toolkit sandbox.
//
//	gofast vendor harvest --page <url> [--post] [--behaviour] [--typed <s>] [--rounds N] [--ua <s>]
//	gofast vendor list
//	gofast vendor show <fixture>
//	gofast vendor eval --page <url> <expression>
//
// harvest is the only op that needs the wred binary (GOFAST_WRED, default D:/wre-bin/wred.exe);
// everything else reads committed fixtures and works offline.
//
// WHY: gofast used to be calibrated against another solver's output, which was wrong about what the
// script does. A fixture captured from the script itself is the reference the conformance tests score
// against — see sensor/vendor_conformance_test.go.
func runVendor(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: gofast vendor <harvest|list|show|eval> [flags]")
	}
	switch args[0] {
	case "harvest":
		return vendorHarvest(args[1:])
	case "list":
		return vendorList()
	case "show":
		if len(args) < 2 {
			return fmt.Errorf("usage: gofast vendor show <fixture.json>")
		}
		return vendorShow(args[1])
	case "eval":
		return vendorEval(args[1:])
	case "bisect":
		return vendorBisect(args[1:])
	case "accept":
		return vendorAccept(args[1:])
	default:
		return fmt.Errorf("vendor: unknown subcommand %q", args[0])
	}
}

func vendorHarvest(args []string) error {
	opts := sensor.HarvestOptions{Rounds: 3, Timeout: 5 * time.Minute}
	outDir := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--page":
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			opts.PageURL = args[i]
		case "--ua":
			i++
			if i >= len(args) {
				return fmt.Errorf("--ua needs a value")
			}
			opts.UserAgent = args[i]
		case "--typed":
			i++
			if i >= len(args) {
				return fmt.Errorf("--typed needs a value")
			}
			opts.Typed = args[i]
			opts.Behaviour = true
		case "--rounds":
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("--rounds: %w", err)
			}
			opts.Rounds = n
		case "--wait":
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("--wait: %w", err)
			}
			opts.WaitMs = n
		case "--out":
			i++
			outDir = args[i]
		case "--behaviour", "--behavior":
			opts.Behaviour = true
		case "--post":
			// POSTS the payloads to the live collection endpoint and mutates the session's cookies.
			opts.Post = true
		default:
			return fmt.Errorf("vendor harvest: unknown flag %q", args[i])
		}
	}
	if opts.PageURL == "" {
		return fmt.Errorf("vendor harvest: --page is required")
	}

	fmt.Fprintf(os.Stderr, "vendor harvest: %s\n", opts.PageURL)
	fmt.Fprintf(os.Stderr, "  rounds=%d behaviour=%v post=%v (wred=%s)\n",
		opts.Rounds, opts.Behaviour, opts.Post, sensor.WredPath())
	if opts.Post {
		fmt.Fprintln(os.Stderr, "  NOTE: --post submits to the live endpoint and mutates the session cookies")
	}

	res, err := sensor.HarvestVendor(opts)
	if err != nil {
		return err
	}
	path, err := sensor.SaveFixture(res.Fixture, outDir)
	if err != nil {
		return err
	}
	fx := res.Fixture
	fmt.Fprintf(os.Stderr, "\nharvested %d posts, section0=%s, transposeSeed=%d\n",
		len(fx.Posts), fx.Section0, fx.TransposeSeed)
	for _, p := range fx.Posts {
		fmt.Fprintf(os.Stderr, "  post%-2d f3=%-6d keys=%-3d meta=%-16s status=%d\n",
			p.Index, p.F3, p.KeyCount, p.Meta, p.Status)
	}
	fmt.Fprintf(os.Stderr, "field classes: %d session-constant, %d per-post, %d omitted on the first post\n",
		len(fx.FieldClass.SessionConst), len(fx.FieldClass.PerPost), len(fx.FieldClass.OmittedOnFirstPost))
	if opts.Post {
		verdict := "NOT cleared"
		if res.Cleared {
			verdict = "CLEARED"
		}
		fmt.Fprintf(os.Stderr, "_abck: ~%s~  -> %s\n", strings.Split(res.Abck, "~")[safeIdx(res.Abck)], verdict)
	}
	fmt.Println(path)
	return nil
}

func safeIdx(abck string) int {
	if len(strings.Split(abck, "~")) > 1 {
		return 1
	}
	return 0
}

func vendorList() error {
	fixtures, err := sensor.VendorFixtures("")
	if err != nil {
		return fmt.Errorf("vendor list: %w", err)
	}
	if len(fixtures) == 0 {
		fmt.Println("(no fixtures)")
		return nil
	}
	for _, fx := range fixtures {
		cleared := "-"
		if fx.Cleared {
			cleared = "CLEARED"
		}
		fmt.Printf("%-46s %s  posts=%d  key=%d  %s\n",
			fx.Section0, fx.CapturedAt, len(fx.Posts), fx.TransposeSeed, cleared)
	}
	return nil
}

func vendorShow(path string) error {
	fx, err := sensor.LoadVendorFixture(path)
	if err != nil {
		return err
	}
	fmt.Printf("section0      : %s\n", fx.Section0)
	fmt.Printf("captured      : %s   cleared: %v (~%s~)\n", fx.CapturedAt, fx.Cleared, fx.AbckStatus)
	fmt.Printf("transposeSeed : %d\n", fx.TransposeSeed)
	fmt.Printf("endpoint      : %s\n", fx.Endpoint)
	for _, c := range fx.Caveats {
		fmt.Printf("caveat        : %s\n", c)
	}
	fmt.Printf("\nposts:\n")
	for _, p := range fx.Posts {
		fmt.Printf("  post%-2d f3=%-6d keys=%-3d meta=%-16s len=%d\n", p.Index, p.F3, p.KeyCount, p.Meta, len(p.SensorData))
	}
	sd, err := fx.ScriptData()
	if err == nil {
		fmt.Printf("\nscriptData: key=%d dvc=%s\n  din=%v\n", sd.Key, sd.Dvc, sd.Din)
	}
	fmt.Printf("\nfield classes: %d session-constant, %d per-post, %d omitted on the first post\n",
		len(fx.FieldClass.SessionConst), len(fx.FieldClass.PerPost), len(fx.FieldClass.OmittedOnFirstPost))
	pp := append([]string(nil), fx.FieldClass.PerPost...)
	sort.Strings(pp)
	fmt.Printf("per-post: %s\n", strings.Join(pp, " "))
	return nil
}

func vendorEval(args []string) error {
	page, expr := "", ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--page" {
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			page = args[i]
			continue
		}
		expr = args[i]
	}
	if page == "" || expr == "" {
		return fmt.Errorf("usage: gofast vendor eval --page <url> <expression>")
	}
	w, err := sensor.OpenWred()
	if err != nil {
		return err
	}
	defer w.Close()
	session, err := w.Open("akamai", map[string]any{"page_url": page, "keep_payloads": true})
	if err != nil {
		return err
	}
	if _, err := w.Call("solve", map[string]any{"url": page, "post": false}, session, 4*time.Minute); err != nil {
		return fmt.Errorf("eval: solve first: %w", err)
	}
	raw, err := w.Call("eval", map[string]any{"expression": expr}, session, time.Minute)
	if err != nil {
		return err
	}
	var pretty any
	if json.Unmarshal(raw, &pretty) == nil {
		out, _ := json.MarshalIndent(pretty, "", "  ")
		fmt.Println(string(out))
		return nil
	}
	fmt.Println(string(raw))
	return nil
}
