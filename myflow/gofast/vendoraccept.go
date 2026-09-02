package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// identityPerm returns 0,1,2,…,n-1 — the din ordering a Node mock produces when akamai detects the
// runtime and skips the permuting step. Mangling to exactly this reproduces the cheap extractor's error
// rather than an arbitrary one, so the arm answers the question we actually have.
func identityPerm(n int) []int {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return p
}

// shuffleDvcPerm reorders a dvc permutation's letters while keeping the SAME letter set and format.
// The set matters: dvc is a permutation of a per-delivery SUBSET of a..l whose width varies (10, 11 or
// 12 letters observed, different letters missing each time — cont.39), so replacing the set as well
// would test two things at once and tell us nothing about ordering.
func shuffleDvcPerm(dvc string) string {
	var letters []string
	for _, f := range strings.Split(dvc, "+") {
		if f = strings.TrimSpace(f); f != "" {
			letters = append(letters, f)
		}
	}
	if len(letters) < 2 {
		return dvc
	}
	// Deterministic rotation rather than a random shuffle: the arm must be reproducible, and a rotation
	// is guaranteed to differ from the original for any width >= 2.
	rotated := append(append([]string(nil), letters[1:]...), letters[0])
	return strings.Join(rotated, "+") + "+"
}

// warmSession is one freshly warmed vendor session: the payloads akamai's own script built, the
// constants recovered from them, and the delivery body it ran.
type warmSession struct {
	session    string
	endpoint   string
	built      []string // the vendor script's own payloads, in order
	sd         sensor.ScriptData
	cipherSeed int
	// script is the exact body this session ran, or "" when wred could not hand it back. It is carried
	// rather than re-fetched because akamai re-randomises the script per fetch, so a second fetch would
	// be a DIFFERENT delivery than the one these payloads and constants belong to.
	script string
}

// sessionScript returns the exact delivery body a wred session ran, or "" if it cannot be read.
//
// wred's `script` op is documented in its own descriptor (D:/wre-bin/describe.json, akamai op "script")
// as {url, bytes, source}, where `source` is "the exact body the sandbox ran" — which matters, because
// akamai re-randomises the script per fetch, so re-downloading the URL would give a DIFFERENT delivery
// than the session's payloads were built by.
func sessionScript(w *sensor.Wred, session string) (source, url string) {
	raw, err := w.Call("script", map[string]any{}, session, 60*time.Second)
	if err != nil {
		return "", ""
	}
	var sc struct {
		URL    string `json:"url"`
		Bytes  int    `json:"bytes"`
		Source string `json:"source"`
	}
	if json.Unmarshal(raw, &sc) != nil {
		return "", ""
	}
	return sc.Source, sc.URL
}

// reportStaticVsTruth scores the static extractor against constants recovered from a real payload of the
// same delivery, and prints a per-field verdict.
//
// This is the cheapest possible generalisation test. `truth` came out of a sensor the vendor's own script
// built, so it is right by construction, and every disagreement here is a delivery the offline generator
// would get wrong — reported now, in a run that is already happening, instead of at a live post.
//
// It reports whether all four agree, which is what `gofast checkstatic` turns into an exit code.
func reportStaticVsTruth(script string, truth sensor.ScriptData) bool {
	start := time.Now()
	got := sensor.ExtractStatic(script)
	allOK := true
	verdict := func(name string, ok bool, g, want string) {
		switch {
		case !ok:
			fmt.Fprintf(os.Stderr, "    %-4s NOT RECOVERED (want %s)\n", name, want)
			allOK = false
		case g == want:
			fmt.Fprintf(os.Stderr, "    %-4s MATCH  %s\n", name, g)
		default:
			fmt.Fprintf(os.Stderr, "    %-4s ★ DIFF\n          got  %s\n          want %s\n", name, g, want)
			allOK = false
		}
	}
	fmt.Fprintf(os.Stderr, "  static extraction vs this delivery's real constants (%v, %d bytes):\n",
		time.Since(start).Round(time.Millisecond), len(script))
	verdict("ver", got.Confidence.Ver, got.Data.Ver, truth.Ver)
	verdict("key", got.Confidence.Key, fmt.Sprint(got.Data.Key), fmt.Sprint(truth.Key))
	verdict("din", got.Confidence.Din, fmt.Sprint(got.Data.Din), fmt.Sprint(truth.Din))
	verdict("dvc", got.Confidence.Dvc, got.Data.Dvc, truth.Dvc)
	for _, n := range got.Notes {
		if strings.Contains(n, "ambiguous") || strings.Contains(n, "not resolved") || strings.Contains(n, "not solvable") {
			fmt.Fprintf(os.Stderr, "    note: %s\n", n)
		}
	}
	return allOK
}

// vendorAccept is the end-to-end answer to "do our values work?".
//
// It warms one real session with the vendor's own script (which is known to clear from here), then
// posts payloads into THAT session through wre's transport and reads _abck after each arm:
//
//	vendor  — the payload Akamai's own script built
//	gofast  — ours, for the same delivery, same session, same jar, same transport
//	control — a corrupted payload, to prove the endpoint discriminates at all
//
// Holding the transport, IP, cookies and delivery fixed leaves the sensor BYTES as the only variable,
// which is the comparison every previous live run was missing. The control arm matters because every
// payload post answers 201 regardless of content, so a 201 on its own proves nothing.
//
// This POSTS. It mutates the session's cookies at the target.
func vendorAccept(args []string) error {
	page, ua, dumpPath, profile := "", "", "", ""
	postsOverride := 0 // 0 = match the vendor script's own post count for this session
	repeat := 1        // passes per arm, each in its own fresh session
	mangle := ""       // "din" | "dvc": deliberately corrupt ONE delivery constant to test if it is enforced
	constants := "vendor" // "vendor" | "static": where the gofast arm's delivery constants come from
	arms := map[string]bool{"vendor": true, "gofast": true, "control": true}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--page":
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			page = args[i]
		case "--sandbox-profile":
			// NOTE: this is WRED's sandbox profile, not gofast's own DeviceProfile (profiles.json). The two are
			// unrelated and naming them alike invites picking the wrong one.
			// wred mounts a CAPTURED DEVICE PROFILE in its sandbox, and without one on disk it falls back
			// to the profile built into the binary — a Mac. Our canonical grid is a Windows capture, so the
			// oracle and the thing under test describe different machines and every device-fingerprint
			// field disagrees (RE_STATE cont.72). `--ua` cannot fix that: it overrides only the user-agent
			// STRING the profile carries, leaving navigator.platform, the OS fields and the WebGL renderer
			// macOS. Naming a profile is the only lever that changes the machine.
			i++
			if i >= len(args) {
				return fmt.Errorf("--sandbox-profile needs a wred sandbox profile id (see `wre sandbox list`)")
			}
			profile = strings.TrimSpace(args[i])
		case "--ua":
			i++
			ua = args[i]
		case "--only":
			i++
			arms = map[string]bool{}
			for _, a := range strings.Split(args[i], ",") {
				arms[strings.TrimSpace(a)] = true
			}
		case "--posts":
			// Force the gofast arm's post count instead of matching the vendor's. Use it to test whether
			// the count itself matters (e.g. --posts 3 reproduces the old behaviour).
			i++
			if i >= len(args) {
				return fmt.Errorf("--posts needs a count")
			}
			postsOverride, _ = strconv.Atoi(strings.TrimSpace(args[i]))
			if postsOverride < 1 {
				return fmt.Errorf("--posts: want >= 1, got %q", args[i])
			}
		case "--constants":
			// Where the gofast arm gets din/dvc/key/ver. "vendor" (default) recovers them from the vendor's
			// own payload, which holds them fixed and tests the GRID. "static" derives them from the
			// delivery script, which is the cold-start path a real offline caller has — and the only arm
			// that tests the constants themselves.
			i++
			if i >= len(args) {
				return fmt.Errorf("--constants needs vendor|static")
			}
			constants = strings.TrimSpace(args[i])
			if constants != "vendor" && constants != "static" {
				return fmt.Errorf("--constants: want vendor|static, got %q", args[i])
			}
		case "--mangle":
			// Corrupt exactly one delivery constant in the gofast arm and leave the rest true, to find out
			// whether the server enforces that field. See the MILESTONE 0 note at the gofast arm.
			i++
			if i >= len(args) {
				return fmt.Errorf("--mangle needs din|dvc")
			}
			mangle = strings.TrimSpace(args[i])
			if mangle != "din" && mangle != "dvc" {
				return fmt.Errorf("--mangle: want din|dvc, got %q", args[i])
			}
		case "--repeat":
			i++
			if i >= len(args) {
				return fmt.Errorf("--repeat needs a count")
			}
			repeat, _ = strconv.Atoi(strings.TrimSpace(args[i]))
			if repeat < 1 {
				return fmt.Errorf("--repeat: want >= 1, got %q", args[i])
			}
		case "--dump":
			i++
			if i >= len(args) {
				return fmt.Errorf("--dump needs a path")
			}
			dumpPath = args[i]
		default:
			return fmt.Errorf("vendor accept: unknown flag %q", args[i])
		}
	}
	if page == "" {
		return fmt.Errorf("usage: gofast vendor accept --page <url> [--only vendor,gofast,control] [--posts N] [--repeat N] [--constants vendor|static] [--mangle din|dvc] [--dump path] [--sandbox-profile <id>]")
	}

	w, err := sensor.OpenWred()
	if err != nil {
		return err
	}
	defer w.Close()

	// Deliveries already cross-checked against the static extractor, keyed by section0. warm() runs per
	// arm per pass and usually lands on the same delivery, and the check is worth running once per
	// delivery rather than once per session.
	staticChecked := map[string]bool{}

	// EVERY ARM GETS A FRESH SESSION. Sharing one is worthless: _abck is monotonic, so once any arm
	// clears it every later arm reads ~0~ whatever it posted. An earlier version of this harness shared
	// a session and reported gofast and a deliberately corrupted payload both "clearing", purely because
	// the vendor arm had already cleared the cookie.
	warm := func() (ws warmSession, err error) {
		var session, endpoint string
		var built []string
		var sd sensor.ScriptData
		cfg := map[string]any{
			"page_url": page, "keep_payloads": true, "rounds": 3,
			"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
		}
		if ua != "" {
			cfg["user_agent"] = ua
		}
		if profile != "" {
			cfg["profile"] = profile
			// random_machine defaults TRUE and "puts every session on a different Mac", which would
			// re-randomise the very thing the profile was named to pin. Naming a profile means wanting
			// that machine.
			cfg["random_machine"] = false
		}
		session, err = w.Open("akamai", cfg)
		if err != nil {
			return ws, fmt.Errorf("open: %w (%s)", err, w.Stderr(8))
		}
		raw, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, session, 5*time.Minute)
		if serr != nil {
			return ws, fmt.Errorf("solve: %w (%s)", serr, w.Stderr(12))
		}
		var reply struct {
			Endpoint string `json:"endpoint"`
			Posts    []struct {
				Payload string `json:"payload"`
			} `json:"posts"`
		}
		if jerr := json.Unmarshal(raw, &reply); jerr != nil {
			return ws, jerr
		}
		for _, p := range reply.Posts {
			if p.Payload != "" {
				built = append(built, p.Payload)
			}
		}
		if len(built) < 2 {
			return ws, fmt.Errorf("the vendor script built %d payloads, need at least 2", len(built))
		}
		sd, _, err = deliveryFromSession(built)
		if err != nil {
			return ws, err
		}
		endpoint = reply.Endpoint
		// FREE GROUND TRUTH. `sd` above is recovered from the vendor's own payload, so it is this
		// delivery's constants BY CONSTRUCTION — which makes it the oracle the static extractor has to
		// agree with. Scoring it here costs one script fetch and one extraction per delivery, and turns
		// every live run into a labelled sample: the offline fixtures cover five deliveries, this covers
		// every delivery the harness ever warms. It is also the alarm for a rotation that changes the
		// check shape, which would otherwise surface much later as an unexplained refusal.
		//
		// Scoring only — what the arms POST is decided by --constants, so this cannot move the outcome it
		// is meant to observe.
		//
		// The script is fetched once and carried on the result: a --constants static arm needs the body
		// THIS session ran, and akamai re-randomises the script per fetch, so a second fetch would be a
		// different delivery than these payloads belong to.
		script, _ := sessionScript(w, session)
		if script != "" && !staticChecked[sd.Ver] {
			staticChecked[sd.Ver] = true
			reportStaticVsTruth(script, sd)
		}
		return warmSession{
			session:    session,
			endpoint:   endpoint,
			built:      built,
			sd:         sd,
			cipherSeed: firstNumericToken(jarCookie(w, session, "bm_sz")),
			script:     script,
		}, nil
	}

	results := map[string][]string{}
	// Track the delivery each arm ran against; the script rotates per fetch and a run that straddles two
	// of them cannot be read as repeated measurements of one thing.
	firstDelivery := ""
	deliveryChanged := false
	postArm := func(name, session, endpoint string, payloads []string) {
		fmt.Fprintf(os.Stderr, "--- arm %q: posting %d payload(s) into a FRESH session (baseline ~%s~)\n",
			name, len(payloads), abckStatusOf(jarCookie(w, session, "_abck")))
		reply := struct{ Endpoint string }{endpoint}
		for i, p := range payloads {
			res, perr := w.Call("post", map[string]any{"payload": p, "endpoint": reply.Endpoint}, session, 90*time.Second)
			status := "?"
			if perr != nil {
				status = "ERR " + perr.Error()
			} else {
				// the reply is {"posts":[{status,bytes,live,…}], "cookies":…}, not a bare status
				var pr struct {
					Posts []struct {
						Status int  `json:"status"`
						Live   bool `json:"live"`
					} `json:"posts"`
				}
				if json.Unmarshal(res, &pr) == nil && len(pr.Posts) > 0 {
					last := pr.Posts[len(pr.Posts)-1]
					status = strconv.Itoa(last.Status)
					if !last.Live {
						status += "(not-live)"
					}
				}
			}
			abck := jarCookie(w, session, "_abck")
			fmt.Fprintf(os.Stderr, "    post%d http=%-5s _abck=~%s~  len=%d\n", i, status, abckStatusOf(abck), len(p))
		}
		final := abckStatusOf(jarCookie(w, session, "_abck"))
		verdict := "did NOT clear"
		if final == "0" {
			verdict = "CLEARED"
		}
		fmt.Fprintf(os.Stderr, "    => arm %q: _abck ~%s~  %s\n\n", name, final, verdict)
		_ = reply
		results[name] = append(results[name], final)
	}

	// Repeat each arm N times. gofast first cleared here on a single run, after ~20 consecutive failures
	// across two days — a strong prior, but this project has already withdrawn two findings built on one
	// _abck reading (cont.27, cont.30). One sample is a lead; three is a result.
	order := []string{}
	for _, name := range []string{"vendor", "gofast", "control"} {
		for r := 0; r < repeat; r++ {
			order = append(order, name)
		}
	}
	for _, name := range order {
		if !arms[name] {
			continue
		}
		ws, werr := warm()
		if werr != nil {
			return fmt.Errorf("accept %s: %w", name, werr)
		}
		session, endpoint, built, sd, cipherSeed := ws.session, ws.endpoint, ws.built, ws.sd, ws.cipherSeed
		fmt.Fprintf(os.Stderr, "[%s] delivery section0=%s key=%d seed=%d, script built %d payloads\n",
			name, sd.Ver, sd.Key, cipherSeed, len(built))
		// Akamai re-randomises the script per fetch, so a multi-pass run can silently straddle two
		// DELIVERIES — different section0, key, and even dvc width. When that happens the passes are not
		// repeats of each other and a split result says nothing about the thing under test. It is only
		// visible by eye in the log otherwise, so say it loudly: a `--mangle dvc` run read ~0,0,-1~ where
		// the single failure coincided exactly with the delivery changing.
		if firstDelivery == "" {
			firstDelivery = sd.Ver
		} else if sd.Ver != firstDelivery {
			fmt.Fprintf(os.Stderr,
				"  ⚠ DELIVERY CHANGED since the first arm (%s -> %s). These passes are NOT repeats of one\n"+
					"    another — the script rotated. Treat any difference in outcome as unattributed.\n",
				firstDelivery, sd.Ver)
			deliveryChanged = true
		}
		// Align our Chrome major with the live browser's unless the caller pinned a UA. Without this the
		// generator emits the canonical's baked Chrome/150 into whatever build the browser happens to be,
		// which is exactly what kept every accept run from clearing (cont.35).
		armUA := ua
		if armUA == "" {
			if aligned := alignedUA(built, sd); aligned != "" {
				armUA = aligned
				fmt.Fprintf(os.Stderr, "  aligning our UA to the live browser's Chrome major: %s\n", armUA)
			}
		}
		if name == "gofast" {
			warnUAMismatch(built, sd, armUA)
		}

		var payloads []string
		switch name {
		case "vendor":
			payloads = built
		case "gofast":
			// MILESTONE 0 diagnostic. Everything except the mangled field stays TRUE, so the arm isolates
			// one question: does the server actually enforce this field's exact value?
			//
			// It matters because the cheap sources of the delivery constants get ver+key right and only
			// din/dvc wrong (localextract.go: the din permuting step never runs under a Node mock, so it
			// comes back as the identity permutation). If the server tolerates that, the whole
			// decoder-cracking effort those two fields would require is unnecessary.
			armSD := sd
			// THE COLD-START GATE. By default the arm posts constants recovered from the vendor's own
			// payload, which tests the generator's grid but assumes the constants — the one thing a real
			// offline caller does not have. --constants static makes it derive them from the delivery
			// script instead, so a clear here means the whole offline path works end to end.
			//
			// A delivery the extractor cannot fully resolve FAILS THE ARM rather than falling back: the
			// fallback is what the default already tests, and silently substituting it would report a
			// clear for constants that were never under test.
			if constants == "static" {
				if ws.script == "" {
					return fmt.Errorf("accept gofast --constants static: wred did not return the delivery script")
				}
				st := sensor.ExtractStatic(ws.script)
				if missing := st.MissingConstants(); len(missing) > 0 {
					return fmt.Errorf("accept gofast --constants static: cannot resolve %v from this delivery; notes: %s",
						missing, strings.Join(st.Notes, "; "))
				}
				armSD = st.Data
				fmt.Fprintf(os.Stderr, "  constants: STATIC (din=%v dvc=%s key=%d)\n", armSD.Din, armSD.Dvc, armSD.Key)
			}
			switch mangle {
			case "din":
				armSD.Din = identityPerm(len(sd.Din))
				fmt.Fprintf(os.Stderr, "  MANGLE din -> identity %v\n", armSD.Din)
			case "dvc":
				armSD.Dvc = shuffleDvcPerm(sd.Dvc)
				fmt.Fprintf(os.Stderr, "  MANGLE dvc %q -> %q\n", sd.Dvc, armSD.Dvc)
			}

			// Post as many sensors as the vendor's script just did, not a hardcoded 3. The two arms are
			// meaningless as a comparison otherwise: the vendor's script posted 6 here, so the gofast arm
			// was being judged on half a session, and any server-side requirement that the sequence RUN TO
			// COMPLETION (f3=16384 lands on the vendor's post 4, which we never reached) would fail us for
			// stopping early rather than for the bytes. --posts overrides.
			n := len(built)
			if postsOverride > 0 {
				n = postsOverride
			}
			anchor := time.Now().UnixMilli() - 12000
			for post := 0; post < n; post++ {
				rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
				payloads = append(payloads, sensor.GenerateLoginSensor(cipherSeed, armSD.Key, armSD, armSD.Ver,
					page, endpoint, armUA, "en-US,en;q=0.9",
					anchor+int64(post)*2500+1500, anchor, post, rng))
			}
		case "control":
			// the vendor's own last payload with its body corrupted: same prefix, same length class,
			// so a difference in outcome can only come from the payload contents
			bad := built[len(built)-1]
			if len(bad) > 40 {
				bad = bad[:len(bad)-20] + "AAAAAAAAAAAAAAAAAAAA"
			}
			payloads = []string{bad}
		}
		// Capture BOTH sides from the SAME warm, so a later diff compares like with like: same delivery,
		// same session, same transport. Every earlier field diff in this project compared payloads from
		// different sessions and deliveries, which muddied every conclusion drawn from it.
		if dumpPath != "" && name == "gofast" {
			dump := map[string]any{
				"note":     "vendor and gofast payloads from ONE accept run: same delivery, same session, same transport",
				"section0": sd.Ver, "transposeSeed": sd.Key, "cipherSeed": cipherSeed,
				"endpoint": endpoint,
				"vendor":   built,
				"gofast":   payloads,
				"din":      sd.Din,
				"dvc":      sd.Dvc,
			}
			// Save the delivery's SCRIPT too. Pairing a script with the din the same session really used is
			// what made cold-start din testable (RE_STATE cont.82), and it is what every fixture in
			// pipeline/*_test.go is. Best-effort: a delivery without it is still a usable payload dump.
			if sc, scURL := sessionScript(w, session); sc != "" {
				dump["script"] = sc
				dump["scriptUrl"] = scURL
				fmt.Fprintf(os.Stderr, "  captured delivery script (%d bytes)\n", len(sc))
			}
			if body, jerr := json.MarshalIndent(dump, "", " "); jerr == nil {
				if werr := os.WriteFile(dumpPath, body, 0644); werr == nil {
					fmt.Fprintf(os.Stderr, "  dumped both arms -> %s\n", dumpPath)
				}
			}
		}

		postArm(name, session, endpoint, payloads)
		_, _ = w.Call("close", map[string]any{}, session, 20*time.Second)
	}

	fmt.Println("\n=== RESULTS (each arm in its own fresh session) ===")
	for _, name := range []string{"vendor", "gofast", "control"} {
		v, ok := results[name]
		if !ok {
			continue
		}
		// Print every pass. A split reading means the arm did not settle, and collapsing it to one value
		// would hide exactly the instability this project has twice been fooled by.
		fmt.Printf("  %-8s _abck ~%s~\n", name, strings.Join(v, ","))
	}
	if deliveryChanged {
		fmt.Printf("\n  ⚠ the script rotated mid-run, so the passes above are not all the same delivery.\n" +
			"    A split result here is unattributed — re-run before drawing any conclusion from it.\n")
	}
	return nil
}

func jarCookie(w *sensor.Wred, session, name string) string {
	raw, err := w.Call("cookies", map[string]any{}, session, 30*time.Second)
	if err != nil {
		return ""
	}
	var ck struct {
		Header string `json:"header"`
	}
	if json.Unmarshal(raw, &ck) != nil {
		return ""
	}
	re := regexp.MustCompile(regexp.QuoteMeta(name) + `=([^;]+)`)
	if m := re.FindStringSubmatch(ck.Header); m != nil {
		return m[1]
	}
	return ""
}

func abckStatusOf(abck string) string {
	if p := strings.Split(abck, "~"); len(p) > 1 {
		return p[1]
	}
	return "?"
}

var digitRun = regexp.MustCompile(`^\d+$`)

func firstNumericToken(bmsz string) int {
	for _, p := range strings.Split(bmsz, "~")[1:] {
		if digitRun.MatchString(p) {
			n, _ := strconv.Atoi(p)
			return n
		}
	}
	return 0
}
