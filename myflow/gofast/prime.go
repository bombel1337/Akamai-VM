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
	pageURL, ua, scriptPath, bmsz := "", "", "", ""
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
		case "--script":
			i++
			if i >= len(args) {
				return fmt.Errorf("--script needs a file")
			}
			scriptPath = args[i]
		case "--bmsz":
			i++
			if i >= len(args) {
				return fmt.Errorf("--bmsz needs a value")
			}
			bmsz = args[i]
		default:
			return fmt.Errorf("gofast prime: unknown flag %q", args[i])
		}
	}
	if scriptPath != "" {
		return primeFromScript(scriptPath, bmsz, ua)
	}
	if pageURL == "" {
		return fmt.Errorf("usage: gofast prime --script <file> [--ua \"<ua>\"]      # runs the script once under node\n" +
			"       gofast prime --page <login url> [--ua \"<ua>\"]    # solves the page in the wred sandbox\n" +
			"  both cache that script version's constants so /sensor can serve it")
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

// primeFromScript fills the cache WITHOUT a browser, for the class of delivery whose section0 static
// extraction cannot read (it is not a 44-character string literal anywhere in those scripts — see
// RE_STATE 2026-09-17). akrun runs the delivery's own code under node in about a second, and every sensor
// it builds carries section0 in its prefix.
//
// din and dvc still come from STATIC extraction: akrun's canonical emits the din block unpermuted, so its
// ordering is the script's base order, not this delivery's, and shipping that is worse than refusing.
// What akrun supplies is checked, not trusted — DeliveryFromPayloads re-derives ver and key from the
// payloads it built and only accepts a key that actually decodes them.
func primeFromScript(path, bmsz, ua string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	script := string(body)
	st := sensor.ExtractStatic(script)
	fmt.Fprintf(os.Stderr, "gofast prime: static gives %v (missing %v)\n",
		nonEmpty(st.Data), st.MissingConstants())

	if len(st.MissingConstants()) > 0 {
		if bmsz == "" {
			// Any well-formed bm_sz will do: it seeds the payload CIPHER, and nothing here reads the
			// ciphertext — ver comes out of the prefix and key out of akamai's own shuffle pair.
			bmsz = "3224898~YAAQxyz~1~ABCDEF"
		}
		if ua == "" {
			ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		}
		start := time.Now()
		loc, lerr := sensor.ExtractScriptDataLocal(script, bmsz, ua, "")
		if lerr != nil {
			return fmt.Errorf("running the script under node: %w", lerr)
		}
		// ver and key ONLY — never din (unpermuted under the node mock) and never dvc (static owns it).
		usable := sensor.ScriptData{}
		if !st.Confidence.Ver && loc.Confidence.Ver {
			usable.Ver = loc.Data.Ver
		}
		if !st.Confidence.Key && loc.Confidence.Key {
			usable.Key = loc.Data.Key
		}
		st = st.Merge(usable)
		fmt.Fprintf(os.Stderr, "gofast prime: node run took %s\n", time.Since(start).Round(time.Millisecond))
	}

	if missing := st.MissingConstants(); len(missing) > 0 {
		return fmt.Errorf("still missing %v after running the script: %s", missing, strings.Join(st.Notes, "; "))
	}
	if st.Data.Ajr == nil {
		// The same step serve takes before the sandbox: read the format off the sensors the script itself
		// builds under node (rowless kinds such as delt-divisors are only readable this way).
		if bmsz == "" {
			bmsz = "3224898~YAAQxyz~1~ABCDEF"
		}
		if ua == "" {
			ua = sensor.ChromeUA("")
		}
		enc, lerr := sensor.ResolveAjrLocally(script, ua, bmsz, st.Data)
		if lerr != nil {
			return fmt.Errorf("the ajr format is not readable from this script (node: %v); use --page so the sandbox can read it off real payloads", lerr)
		}
		st.Data.Ajr = enc
	}
	fmt.Printf("section0 %s\nkey      %d\ndin      %v\ndvc      %s\najr      %s\n",
		st.Data.Ver, st.Data.Key, st.Data.Din, st.Data.Dvc, st.Data.Ajr.Describe())
	if err := sensor.ImportScriptData(script, st.Data); err != nil {
		return fmt.Errorf("caching: %w", err)
	}
	fmt.Fprintf(os.Stderr, "gofast prime: cached. /sensor now serves this script version.\n")
	return nil
}

// nonEmpty names the constants a static pass did establish, for a log line that says what was gained.
func nonEmpty(sd sensor.ScriptData) []string {
	var got []string
	if sd.Ver != "" {
		got = append(got, "ver")
	}
	if sd.Key > 0 {
		got = append(got, "key")
	}
	if len(sd.Din) > 0 {
		got = append(got, "din")
	}
	if sd.Dvc != "" {
		got = append(got, "dvc")
	}
	if sd.Ajr != nil {
		got = append(got, "ajr")
	}
	return got
}
