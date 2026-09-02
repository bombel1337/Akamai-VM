package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gofast/sensor"
)

// checkstatic.go scores the static extractor against a delivery's REAL constants, using nothing but
// files on disk.
//
// This is the wred-free verification path. `vendor accept` gives the same answer from a live session,
// but it needs the wre sandbox; everything this needs is obtainable from a browser with DevTools open:
// the delivery script, and one sensor_data body the page actually POSTed.
//
// The oracle is exact rather than assumed. A real payload was built by akamai's own script for that
// delivery, so DeliveryFromPayload recovers the constants it was built with — decoding the body, bruting
// the transpose seed, and reading din and dvc off the decoded grid. Whatever that yields is what the
// static extractor has to reproduce from the script bytes alone.
//
// It does NOT prove the server accepts a sensor built this way — only that the four constants are right.
// Acceptance needs a live post (WORKFLOW phase 8).
func runCheckStatic(args []string) error {
	scriptPath, sensorPath, capturePath := "", "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--script":
			i++
			if i >= len(args) {
				return fmt.Errorf("--script needs a path")
			}
			scriptPath = args[i]
		case "--sensor":
			i++
			if i >= len(args) {
				return fmt.Errorf("--sensor needs a path")
			}
			sensorPath = args[i]
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("checkstatic: unknown flag %q", args[i])
			}
			capturePath = args[i]
		}
	}
	if capturePath == "" && (scriptPath == "" || sensorPath == "") {
		return fmt.Errorf("usage: gofast checkstatic <capture.json> | --script <script.js> --sensor <payload>")
	}

	var script string
	var truth sensor.ScriptData

	if capturePath != "" {
		raw, err := os.ReadFile(capturePath)
		if err != nil {
			return fmt.Errorf("read %s: %w", capturePath, err)
		}
		var cap map[string]json.RawMessage
		if err := json.Unmarshal(raw, &cap); err != nil {
			return fmt.Errorf("parse %s: %w (a capture must be JSON carrying `script` and a payload)", capturePath, err)
		}
		if err := json.Unmarshal(cap["script"], &script); err != nil || script == "" {
			return fmt.Errorf("%s carries no `script`", capturePath)
		}
		// Prefer a payload: it is the delivery's own output, so the constants come from the same evidence
		// a live run would use. A recorded `scriptData` is second choice — it is only as good as whatever
		// produced it, and captures exist whose scriptData came from the very extractor under test.
		if ps := payloadsFromCapture(cap); len(ps) > 0 {
			// deliveryFromSession tries the bodies back to front: not every post in a session is a FULL
			// one (a reduced post has no readable din — RE_STATE cont.33), so "the first body in the file"
			// is not good enough.
			sd, _, err := deliveryFromSession(ps)
			if err != nil {
				return fmt.Errorf("recover constants from the capture's %d payload(s): %w", len(ps), err)
			}
			truth = sd
			fmt.Fprintf(os.Stderr, "oracle: constants recovered from a real payload in %s\n", capturePath)
		} else if rawSD, ok := cap["scriptData"]; ok {
			if err := json.Unmarshal(rawSD, &truth); err != nil {
				return fmt.Errorf("parse scriptData: %w", err)
			}
			fmt.Fprintf(os.Stderr, "oracle: the capture's recorded scriptData (no payload found in %s)\n", capturePath)
		} else {
			return fmt.Errorf("%s carries neither a sensor payload nor a scriptData to check against", capturePath)
		}
	} else {
		raw, err := os.ReadFile(scriptPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", scriptPath, err)
		}
		script = string(raw)
		praw, err := os.ReadFile(sensorPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", sensorPath, err)
		}
		payload := strings.TrimSpace(string(praw))
		// Accept a bare body or a one-field JSON wrapper, since a body copied out of DevTools arrives
		// either way.
		candidates := []string{strings.Trim(payload, `"`)}
		if strings.HasPrefix(payload, "{") {
			var m map[string]json.RawMessage
			if json.Unmarshal([]byte(payload), &m) == nil {
				if ps := payloadsFromCapture(m); len(ps) > 0 {
					candidates = ps
				}
			}
		}
		sd, _, err := deliveryFromSession(candidates)
		if err != nil {
			return fmt.Errorf("recover constants from %s: %w", sensorPath, err)
		}
		truth = sd
	}

	if err := truth.Valid(); err != nil {
		return fmt.Errorf("the oracle constants are not usable, so there is nothing to check against: %w", err)
	}
	if !reportStaticVsTruth(script, truth) {
		return fmt.Errorf("static extraction does not reproduce this delivery's constants (see above)")
	}
	fmt.Fprintln(os.Stderr, "  => all four constants reproduced from the script alone")
	return nil
}

// payloadsFromCapture collects every v3 sensor body in a capture object, looking through the shapes this
// repo's captures actually use: a bare string field, an array of bodies (vendor/gofast dumps), or the
// numbered keys a browser hook writes ("1", "2", "3").
//
// All of them, not the first: within a session every body carries the same delivery's constants, but only
// a FULL post has a readable din, so the caller needs the choice.
func payloadsFromCapture(cap map[string]json.RawMessage) []string {
	isPayload := func(s string) bool { return strings.HasPrefix(s, "3;0;") || strings.HasPrefix(s, "2;0;") }

	var out []string
	for _, k := range []string{"sensorData", "sensor_data", "payload", "sensor"} {
		var s string
		if raw, ok := cap[k]; ok && json.Unmarshal(raw, &s) == nil && isPayload(s) {
			out = append(out, s)
		}
	}
	for _, k := range []string{"vendor", "gofast", "posts", "payloads"} {
		var arr []string
		if raw, ok := cap[k]; ok && json.Unmarshal(raw, &arr) == nil {
			for _, s := range arr {
				if isPayload(s) {
					out = append(out, s)
				}
			}
		}
	}
	for _, k := range []string{"1", "2", "3", "4", "5", "6"} {
		var s string
		if raw, ok := cap[k]; ok && json.Unmarshal(raw, &s) == nil && isPayload(s) {
			out = append(out, s)
		}
	}
	return out
}
