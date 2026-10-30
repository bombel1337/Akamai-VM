package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/sensor"
)

// validate.go scores a sensor against akamai-v3.fxnatic.dev, which decrypts the payload and runs 13
// named consistency checks over the decoded grid.
//
// This is an ORACLE, not an acceptance test. It never talks to Akamai and cannot tell you a sensor will
// clear `_abck`: hyper's own clearing post scores 11/13. A green result means "no self-contradictions
// found", which is still the fastest way to find a generator bug — it located `tovl` (emitted as a fitted
// constant instead of the sum of its components) in one call, after HAR archaeology had produced a whole
// round of confidently wrong conclusions.
//
// The live 3-post run against the site remains the real pass/fail (WORKFLOW phase 8).

const validatorURL = "https://akamai-v3.fxnatic.dev/api/validate-sensor"

// asciiFoldFrom/To: the validator's parser cannot handle non-ASCII anywhere in the payload. This is a
// limitation of the VALIDATOR, not a defect in the sensor — taking hyper's cleared sensor and swapping
// only this timezone name in flips it to "Unable to parse sensor payload", and compare.har shows a real
// browser sending the Polish name and clearing. --ascii-fold swaps it purely so the other 13 checks
// become readable; nothing that is checked reads this string.
const (
	asciiFoldFrom = "czas środkowoeuropejski letni"
	asciiFoldTo   = "Central European Summer Time"
)

type validateReq struct {
	SensorData string `json:"sensorData"`
	JsFile     string `json:"jsFile"`
}

type validateCheck struct {
	Valid    bool            `json:"valid"`
	Expected json.RawMessage `json:"expected"`
	Actual   json.RawMessage `json:"actual"`
	Details  []struct {
		Label string `json:"label"`
		Value string `json:"value"`
	} `json:"details"`
}

type validateResp struct {
	Success    bool                     `json:"success"`
	Error      string                   `json:"error"`
	Validation map[string]validateCheck `json:"validation"`
}

func runValidate(args []string) error {
	harPath, scriptPath, sensorPath := "", "", ""
	asciiFold := false
	seed := 0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--har", "--script", "--sensor":
			flag := args[i]
			i++
			if i >= len(args) {
				return fmt.Errorf("%s needs a path", flag)
			}
			switch flag {
			case "--har":
				harPath = args[i]
			case "--script":
				scriptPath = args[i]
			case "--sensor":
				sensorPath = args[i]
			}
		case "--ascii-fold":
			asciiFold = true
		case "--seed":
			i++
			if i >= len(args) {
				return fmt.Errorf("--seed needs a transpose seed")
			}
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("--seed %q: %w", args[i], err)
			}
			seed = n
		default:
			return fmt.Errorf("validate: unknown flag %q", args[i])
		}
	}
	if harPath == "" && (scriptPath == "" || sensorPath == "") {
		return fmt.Errorf("usage: gofast validate --har <file> [--script <file>] [--ascii-fold]\n" +
			"       gofast validate --script <script.js> --sensor <payload> [--ascii-fold] [--seed <n>]")
	}

	script, sensors, err := validateInputs(harPath, scriptPath, sensorPath)
	if err != nil {
		return err
	}
	fmt.Printf("script %d bytes, %d sensor post(s)\n\n", len(script), len(sensors))

	failed := 0
	for i, sd := range sensors {
		if err := validateOne(i, sd, script, asciiFold, seed); err != nil {
			fmt.Printf("post%d: %v\n\n", i, err)
			failed++
			continue
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d/%d post(s) could not be scored", failed, len(sensors))
	}
	return nil
}

// validateInputs resolves the script source and the sensor bodies from either a HAR or an explicit pair.
func validateInputs(harPath, scriptPath, sensorPath string) (script string, sensors []string, err error) {
	if scriptPath != "" {
		b, err := os.ReadFile(scriptPath)
		if err != nil {
			return "", nil, fmt.Errorf("read script: %w", err)
		}
		script = string(b)
	}
	if harPath != "" {
		harScript, harSensors, err := sensorsFromHAR(harPath)
		if err != nil {
			return "", nil, err
		}
		if script == "" {
			script = harScript
		}
		sensors = harSensors
		if script == "" {
			return "", nil, fmt.Errorf("%s carries no Akamai script (no hypersolutions /v2/sensor call in it) — "+
				"pass --script with the delivery that produced these sensors", harPath)
		}
		if len(sensors) == 0 {
			return "", nil, fmt.Errorf("%s carries no sensor_data POSTs", harPath)
		}
		return script, sensors, nil
	}

	b, err := os.ReadFile(sensorPath)
	if err != nil {
		return "", nil, fmt.Errorf("read sensor: %w", err)
	}
	sd := strings.TrimSpace(string(b))
	var wrap struct {
		SensorData string `json:"sensor_data"`
	}
	if json.Unmarshal(b, &wrap) == nil && wrap.SensorData != "" {
		sd = wrap.SensorData
	}
	return script, []string{sd}, nil
}

// sensorsFromHAR pulls every sensor_data POST out of a HAR, plus the delivery script when the capture
// contains a hypersolutions /v2/sensor call (its request body carries the whole script).
func sensorsFromHAR(path string) (script string, sensors []string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("read har: %w", err)
	}
	var har struct {
		Log struct {
			Entries []struct {
				Request struct {
					URL      string `json:"url"`
					PostData struct {
						Text string `json:"text"`
					} `json:"postData"`
				} `json:"request"`
			} `json:"entries"`
		} `json:"log"`
	}
	if err := json.Unmarshal(b, &har); err != nil {
		return "", nil, fmt.Errorf("parse har: %w", err)
	}
	for _, e := range har.Log.Entries {
		body := decodeMaybeBase64(e.Request.PostData.Text)
		if body == "" {
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(body), &m) != nil {
			continue
		}
		if raw, ok := m["sensor_data"]; ok {
			var sd string
			if json.Unmarshal(raw, &sd) == nil && strings.HasPrefix(sd, "3;") {
				sensors = append(sensors, sd)
			}
			continue
		}
		if raw, ok := m["script"]; ok && script == "" {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				script = s
			}
		}
	}
	return script, sensors, nil
}

// decodeMaybeBase64 returns the text as-is when it is already JSON, else its base64 decoding. HAR
// exporters differ on which they store.
func decodeMaybeBase64(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	if strings.HasPrefix(t, "{") {
		return t
	}
	if dec, err := base64.StdEncoding.DecodeString(t); err == nil && bytes.HasPrefix(bytes.TrimSpace(dec), []byte("{")) {
		return string(dec)
	}
	return t
}

// validateOne runs the local pre-flight, posts to the validator, and prints the scorecard.
//
// The local decode is ADVISORY. The validator derives the delivery's key from the script itself, so a
// sensor this side cannot decode is still perfectly scoreable remotely — refusing to send it would throw
// away the answer over a limitation of our own brute-forcer, which is exactly what it used to do.
func validateOne(idx int, sd, script string, asciiFold bool, seed int) error {
	canon, transposeSeed := "", seed
	if seed > 0 {
		if r := sensor.DecodeV3(sd); r.OK {
			canon = sensor.InvTransposeGrid(r.Plain, seed)
		}
	} else {
		var ok bool
		canon, _, transposeSeed, ok = sensor.DecodeWire(sd)
		if !ok {
			canon, transposeSeed = "", 0
		}
	}
	if transposeSeed > 0 {
		fmt.Printf("=== post%d  (%d bytes, transposeSeed=%d)\n", idx, len(sd), transposeSeed)
	} else {
		fmt.Printf("=== post%d  (%d bytes)\n", idx, len(sd))
		fmt.Println("    note: could not decode locally (the seed brute found nothing) — local checks " +
			"skipped, scoring remotely anyway. Pass --seed <n> to enable them.")
	}

	if canon != "" {
		if want, got, ok := tovlFromCanonical(canon); !ok {
			fmt.Println("    note: could not read the mst velocity block locally")
		} else if want != got {
			fmt.Printf("    LOCAL: tovl=%d but its own components sum to %d (short by %d)\n", got, want, want-got)
		}
	}

	send := sd
	if n := countNonASCII(sd); n > 0 {
		if !asciiFold {
			return fmt.Errorf("body has %d non-ASCII byte(s); the validator's parser rejects those "+
				"(a limitation of the validator, NOT a defect — a real browser sends them and clears). "+
				"Re-run with --ascii-fold to score the other checks", n)
		}
		// Folding rewrites the grid, so it needs a decode. Without one, say so precisely instead of
		// sending a body the validator will reject for a reason that looks unrelated.
		if canon == "" {
			return fmt.Errorf("body has %d non-ASCII byte(s) and --ascii-fold needs to re-encode the "+
				"grid, which needs the transpose seed — pass --seed <n>", n)
		}
		// winter (standard time) as well since the dates follow the clock change (sensor/cetzone.go)
		folded := strings.NewReplacer(asciiFoldFrom, asciiFoldTo,
			"czas środkowoeuropejski standardowy", "Central European Standard Time").Replace(canon)
		if folded == canon {
			return fmt.Errorf("body has %d non-ASCII byte(s) that --ascii-fold does not know how to "+
				"substitute (it only rewrites %q)", n, asciiFoldFrom)
		}
		send = sensor.ReEncode(sd, folded, transposeSeed)
		fmt.Printf("    --ascii-fold: substituted %q -> %q for scoring only\n", asciiFoldFrom, asciiFoldTo)
	}

	resp, err := postValidator(send, script)
	if err != nil {
		return err
	}
	printScorecard(resp)
	fmt.Println()
	return nil
}

// tovlFromCanonical recomputes the total-velocity invariant from a grid's own mst block:
//
//	tovl == (kevl-1) + (mevl-32) + (tevl-32) + devl + dmvl + pevl
//
// The baselines are the session's opening values, which are fixed by the canonical template.
func tovlFromCanonical(canon string) (want, got int, ok bool) {
	flat, err := sensor.FlattenGrid(canon)
	if err != nil {
		return 0, 0, false
	}
	// FlattenGrid namespaces nested singleton arrays, so the velocity block lives under "mst.".
	num := func(k string) int { n, _ := strconv.Atoi(strings.Trim(flat["mst."+k], `"`)); return n }
	for _, k := range []string{"kevl", "mevl", "tevl", "devl", "dmvl", "pevl", "tovl"} {
		if _, present := flat["mst."+k]; !present {
			return 0, 0, false
		}
	}
	want = (num("kevl") - 1) + (num("mevl") - 32) + (num("tevl") - 32) + num("devl") + num("dmvl") + num("pevl")
	return want, num("tovl"), true
}

func countNonASCII(s string) int {
	n := 0
	for _, r := range s {
		if r > 127 {
			n++
		}
	}
	return n
}

func postValidator(sd, script string) (*validateResp, error) {
	body, err := json.Marshal(validateReq{SensorData: sd, JsFile: script})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, validatorURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")

	// the body is ~550KB and the server decrypts + re-derives the delivery constants before answering
	client := &http.Client{Timeout: 180 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("validator: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("validator: read response: %w", err)
	}
	var out validateResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("validator: HTTP %s, unreadable response: %.200s", resp.Status, raw)
	}
	if !out.Success {
		return nil, fmt.Errorf("validator rejected it: %s%s", out.Error, explainValidatorError(out.Error))
	}
	return &out, nil
}

// explainValidatorError turns the server's three terse errors into something actionable.
func explainValidatorError(msg string) string {
	switch {
	case strings.Contains(msg, "JavaScript file"):
		return "\n  => --script is missing, or is not the Akamai script SOURCE (it wants the file contents, never a URL)"
	case strings.Contains(msg, "parse sensor payload"):
		return "\n  => the script is not the delivery that produced this sensor, or the body contains non-ASCII (try --ascii-fold)"
	case strings.Contains(msg, "Invalid request payload"):
		return "\n  => the request JSON was malformed or a field was empty"
	}
	return ""
}

func printScorecard(r *validateResp) {
	names := make([]string, 0, len(r.Validation))
	for n := range r.Validation {
		names = append(names, n)
	}
	sort.Strings(names)

	pass := 0
	for _, n := range names {
		if r.Validation[n].Valid {
			pass++
		}
	}
	fmt.Printf("    %d/%d checks passed\n", pass, len(names))
	for _, n := range names {
		c := r.Validation[n]
		if c.Valid {
			continue
		}
		fmt.Printf("    FAIL %-17s expected=%s actual=%s\n", n, trunc(c.Expected, 60), trunc(c.Actual, 60))
		for _, d := range c.Details {
			fmt.Printf("         %-18s %s\n", d.Label, d.Value)
		}
	}
}

func trunc(raw json.RawMessage, n int) string {
	s := string(raw)
	if s == "" {
		s = "-"
	}
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
