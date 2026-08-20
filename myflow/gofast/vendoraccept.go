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
	page, ua, dumpPath := "", "", ""
	arms := map[string]bool{"vendor": true, "gofast": true, "control": true}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--page":
			i++
			if i >= len(args) {
				return fmt.Errorf("--page needs a url")
			}
			page = args[i]
		case "--ua":
			i++
			ua = args[i]
		case "--only":
			i++
			arms = map[string]bool{}
			for _, a := range strings.Split(args[i], ",") {
				arms[strings.TrimSpace(a)] = true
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
		return fmt.Errorf("usage: gofast vendor accept --page <url> [--only vendor,gofast,control]")
	}

	w, err := sensor.OpenWred()
	if err != nil {
		return err
	}
	defer w.Close()

	// EVERY ARM GETS A FRESH SESSION. Sharing one is worthless: _abck is monotonic, so once any arm
	// clears it every later arm reads ~0~ whatever it posted. An earlier version of this harness shared
	// a session and reported gofast and a deliberately corrupted payload both "clearing", purely because
	// the vendor arm had already cleared the cookie.
	warm := func() (session, endpoint string, built []string, sd sensor.ScriptData, cipherSeed int, err error) {
		cfg := map[string]any{
			"page_url": page, "keep_payloads": true, "rounds": 3,
			"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
		}
		if ua != "" {
			cfg["user_agent"] = ua
		}
		session, err = w.Open("akamai", cfg)
		if err != nil {
			return "", "", nil, sd, 0, fmt.Errorf("open: %w (%s)", err, w.Stderr(8))
		}
		raw, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, session, 5*time.Minute)
		if serr != nil {
			return "", "", nil, sd, 0, fmt.Errorf("solve: %w (%s)", serr, w.Stderr(12))
		}
		var reply struct {
			Endpoint string `json:"endpoint"`
			Posts    []struct {
				Payload string `json:"payload"`
			} `json:"posts"`
		}
		if jerr := json.Unmarshal(raw, &reply); jerr != nil {
			return "", "", nil, sd, 0, jerr
		}
		for _, p := range reply.Posts {
			if p.Payload != "" {
				built = append(built, p.Payload)
			}
		}
		if len(built) < 2 {
			return "", "", nil, sd, 0, fmt.Errorf("the vendor script built %d payloads, need at least 2", len(built))
		}
		sd, _, err = sensor.DeliveryFromPayload(built[len(built)-1])
		if err != nil {
			return "", "", nil, sd, 0, err
		}
		cipherSeed = firstNumericToken(jarCookie(w, session, "bm_sz"))
		return session, reply.Endpoint, built, sd, cipherSeed, nil
	}

	results := map[string]string{}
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
		results[name] = final
	}

	order := []string{"vendor", "gofast", "control"}
	for _, name := range order {
		if !arms[name] {
			continue
		}
		session, endpoint, built, sd, cipherSeed, werr := warm()
		if werr != nil {
			return fmt.Errorf("accept %s: %w", name, werr)
		}
		fmt.Fprintf(os.Stderr, "[%s] delivery section0=%s key=%d seed=%d, script built %d payloads\n",
			name, sd.Ver, sd.Key, cipherSeed, len(built))

		var payloads []string
		switch name {
		case "vendor":
			payloads = built
		case "gofast":
			anchor := time.Now().UnixMilli() - 12000
			for post := 0; post < 3; post++ {
				rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
				payloads = append(payloads, sensor.GenerateLoginSensor(cipherSeed, sd.Key, sd, sd.Ver,
					page, endpoint, ua, "en-US,en;q=0.9",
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
	for _, name := range order {
		if v, ok := results[name]; ok {
			fmt.Printf("  %-8s _abck ~%s~\n", name, v)
		}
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
