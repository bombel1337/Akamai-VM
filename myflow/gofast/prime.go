package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gofast/sensor"
)

// prime.go fills the delivery cache for ONE script version, so /sensor can serve it.
//
// /sensor reads a script version's constants (ver/key/din/dvc and the ajr format) from the script bytes
// alone. Some versions do not yield them — the 9- and 10-check shapes, and any version whose string
// tables crack only partially — and those get a fast 422 rather than a sensor built on guesses.
//
// This is the operator's way out, without repointing a client at /sensor-sandbox: have akamai's own
// script solve the page in the wred sandbox once, read the constants off the payloads it builds, and
// write them to the cache. Every later session on that version is then served by /sensor in ~2s.
//
// It does NOT post the payloads, so it costs no _abck and burns no session.
//
//	gofast prime --page https://accounts.zalando.com/authenticate
//	gofast prime --page <url> --ua "<the user agent you post with>"
func runPrime(args []string) error {
	pageURL, ua := "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--page":
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			pageURL = args[i]
		case "--ua":
			i++
			if i >= len(args) {
				return fmt.Errorf("--ua needs a user agent")
			}
			ua = args[i]
		default:
			return fmt.Errorf("gofast prime: unknown flag %q", args[i])
		}
	}
	if pageURL == "" {
		return fmt.Errorf("usage: gofast prime --page <login url> [--ua \"<user agent>\"]\n" +
			"  solves the page in the wred sandbox once and caches that script version's constants for /sensor")
	}

	fmt.Fprintf(os.Stderr, "gofast prime: solving %s in the sandbox (wred=%s)\n", pageURL, sensor.WredPath())
	start := time.Now()
	solved, err := sensor.SolveDeliveryViaWred(pageURL, ua)
	if err != nil {
		return err
	}
	if solved.Data.Valid() != nil {
		return fmt.Errorf("the sandbox payloads did not yield a complete delivery: %w", solved.Data.Valid())
	}
	fmt.Fprintf(os.Stderr, "gofast prime: solved in %s\n", time.Since(start).Round(time.Millisecond))
	fmt.Printf("section0 %s\nkey      %d\ndin      %v\ndvc      %s\n",
		solved.Data.Ver, solved.Data.Key, solved.Data.Din, solved.Data.Dvc)
	if solved.Data.Ajr != nil {
		fmt.Printf("ajr      %s rotation %d\n", solved.Data.Ajr.Kind, solved.Data.Ajr.Rotate)
	} else {
		fmt.Printf("ajr      NOT settled by these payloads (%v)\n", solved.AjrErr)
	}

	// Cache against the script the sandbox actually ran. /sensor finds it by section0 even though the
	// caller's own copy of the script differs byte for byte (akamai re-randomises per fetch).
	if strings.TrimSpace(solved.Script) == "" {
		return fmt.Errorf("the sandbox did not hand back the script it ran, so there is nothing to key the cache on")
	}
	if err := sensor.ImportScriptData(solved.Script, solved.Data); err != nil {
		return fmt.Errorf("caching: %w", err)
	}
	harvestSandbox(solved)
	fmt.Fprintf(os.Stderr, "gofast prime: cached. /sensor now serves this script version; re-run it if akamai rotates.\n")
	return nil
}
