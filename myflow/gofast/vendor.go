package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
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
// deliveryFromSession recovers a delivery's constants from the vendor's payloads, scanning from the LAST
// one BACKWARDS.
//
// Reading only built[len-1] is wrong: a session does not always end on a full sensor. It can end on a
// REDUCED one — the same shape as the opening post — whose grid carries no `din` block, and the whole run
// then dies with "delivery: din not readable" even though every full post in that same session carries the
// constants. They are per-delivery, so any readable post will do.
func deliveryFromSession(built []string) (sensor.ScriptData, string, error) {
	var lastErr error
	for i := len(built) - 1; i >= 0; i-- {
		sd, canon, err := sensor.DeliveryFromPayload(built[i])
		if err == nil {
			return sd, canon, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no payloads")
	}
	return sensor.ScriptData{}, "", fmt.Errorf("delivery: none of %d payloads readable (last error: %w)", len(built), lastErr)
}

// vendorSessionUA returns the user agent of the browser that actually produced the vendor's payloads,
// read from the last readable post's din.ua.
func vendorSessionUA(built []string, sd sensor.ScriptData) string {
	for i := len(built) - 1; i >= 0; i-- {
		d := sensor.DecodeV3(built[i])
		if !d.OK {
			continue
		}
		g := sensor.InvTransposeGrid(d.Plain, sd.Key)
		if v, ok := sensor.GetGridField(g, "ua"); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// alignedUA returns the UA our generator should use: OUR canonical platform carrying the live browser's
// Chrome MAJOR VERSION.
//
// Measured, not guessed. `vendor accept` had never cleared while we emitted a Chrome/150 grid into a
// Chrome/151 session; passing --ua with 151 cleared it on the first try — and cleared it while our grid
// still claimed Windows against a macOS browser, with the mismatch warning printing the whole time. So
// akamai enforces the VERSION agreement between the request's client hints and the grid's userAgentData,
// and does not (here) enforce the platform. Taking the vendor's UA wholesale would import "Macintosh" into
// a grid whose navigator.platform, OS fields and Direct3D11 WebGL renderer all say Windows — trading a
// mismatch that demonstrably clears for one that has never been tested. So: our platform, their version.
func alignedUA(built []string, sd sensor.ScriptData) string {
	ours := sensor.CanonicalLoginUA()
	live := vendorSessionUA(built, sd)
	if ours == "" || live == "" {
		return ""
	}
	liveMajor := chromeMajorOf(live)
	if liveMajor == "" || liveMajor == chromeMajorOf(ours) {
		return ""
	}
	return chromeMajorRe.ReplaceAllString(ours, "Chrome/"+liveMajor)
}

var chromeMajorRe = regexp.MustCompile(`Chrome/(\d+)`)

func chromeMajorOf(ua string) string {
	if m := chromeMajorRe.FindStringSubmatch(ua); m != nil {
		return m[1]
	}
	return ""
}

// warnUAMismatch shouts when the browser that produced the vendor's payloads is not the browser our
// sensor claims to be.
//
// The harness's whole premise is "same session, same transport, so the BYTES are the only variable" — and
// the user agent was silently violating it. A live dump caught the vendor session running macOS
// Chrome/151 while we generated a Windows Chrome/150 grid, complete with a Direct3D11 Radeon WebGL
// renderer that cannot exist on a Mac. That disagrees with the real Sec-CH-UA headers on the wire, which
// akamai cross-checks against the grid's userAgentData — so the arm can fail for the platform alone, no
// matter how right every value in it is.
func warnUAMismatch(built []string, sd sensor.ScriptData, ourUA string) {
	for i := len(built) - 1; i >= 0; i-- {
		d := sensor.DecodeV3(built[i])
		if !d.OK {
			continue
		}
		g := sensor.InvTransposeGrid(d.Plain, sd.Key)
		v, ok := sensor.GetGridField(g, "ua")
		if !ok {
			continue
		}
		vendorUA := strings.Trim(v, `"`)
		if ourUA == "" {
			ourUA = sensor.CanonicalLoginUA()
		}
		if vendorUA == ourUA {
			return
		}
		// Separate the two mismatches, because only one of them has ever been shown to matter. A Chrome
		// MAJOR that disagrees with the live browser kept every accept run from clearing; correcting it
		// cleared on the first attempt WHILE the platform still disagreed. So the version line is a defect
		// and the platform line is an observation.
		if chromeMajorOf(vendorUA) != chromeMajorOf(ourUA) {
			fmt.Fprintf(os.Stderr,
				"WARNING: Chrome VERSION mismatch — this is the one that sinks the arm.\n"+
					"  live browser: Chrome/%s      our sensor: Chrome/%s\n"+
					"  akamai cross-checks the request's client hints against the grid's userAgentData.\n"+
					"  Pass --ua with the live major, or let the harness align it automatically.\n\n",
				chromeMajorOf(vendorUA), chromeMajorOf(ourUA))
		} else {
			fmt.Fprintf(os.Stderr,
				"note: platform differs (live %q vs our grid's Windows), versions agree.\n"+
					"  Observed NON-fatal: a Windows grid cleared from this browser. Left alone deliberately —\n"+
					"  adopting the live UA would put \"Macintosh\" on a grid whose navigator.platform, OS fields\n"+
					"  and Direct3D11 WebGL renderer all say Windows.\n\n",
				vendorUA)
		}
		return
	}
}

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
	case "fielddiff":
		return vendorFieldDiff(args[1:])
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
