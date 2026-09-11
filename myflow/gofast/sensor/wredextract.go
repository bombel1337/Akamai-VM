package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// wredextract.go recovers a delivery's constants by having AKAMAI'S OWN SCRIPT build a sensor in the
// web-re-toolkit sandbox, and reading them back off that sensor.
//
// It exists for exactly one field: `din`.
//
// The other three constants have cheaper sources. Static extraction reads ver/key out of the string
// tables and computes din/dvc by replaying the integrity checks; ExtractScriptDataLocal runs the
// delivery under the Node mock and is authoritative for ver, key and dvc. Neither is reliable for din on
// every delivery: static fails when the check solve does not land on an Aq key, and akrun's canonical
// emits the din block UNPERMUTED — the permuting step does not run under the mock, so what comes back is
// the script's base order and shipping it is worse than refusing.
//
// A real browser does run it. So when both cheaper paths have failed, this is the remaining source, and
// it is authoritative by construction: the payload was built by the delivery's own code.
//
// It does NOT post. The sandbox solves the page and we read the payloads it built, so recovering a
// delivery's constants costs no _abck and burns no session.
//
// COST: a browser sandbox launch and a 3-round solve — tens of seconds. Callers must cache the result
// per delivery (sensor.ImportScriptData) so it is paid once per delivery rotation, not once per request.

// wredSolveTimeout bounds one sandbox solve. The sandbox opens a browser, loads the page and runs three
// telemetry rounds; the bisect harness allows five minutes for the same call.
const wredSolveTimeout = 5 * time.Minute

// ExtractDeliveryViaWred solves pageURL in the sandbox and returns the delivery's constants, read off a
// sensor akamai's own script built. ua is optional; empty means the sandbox's own browser.
//
// GOFAST_NO_WRED=1 disables it, for deploys with no sandbox binary.
func ExtractDeliveryViaWred(pageURL, ua string) (ScriptData, error) {
	if os.Getenv("GOFAST_NO_WRED") == "1" {
		return ScriptData{}, fmt.Errorf("wred delivery: disabled by GOFAST_NO_WRED")
	}
	if pageURL == "" {
		return ScriptData{}, fmt.Errorf("wred delivery: no page url (the sandbox needs a page to solve)")
	}
	w, err := OpenWred()
	if err != nil {
		return ScriptData{}, fmt.Errorf("wred delivery: %w", err)
	}
	defer w.Close()

	cfg := map[string]any{
		"page_url": pageURL, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
	}
	if ua != "" {
		cfg["user_agent"] = ua
	}
	session, err := w.Open("akamai", cfg)
	if err != nil {
		return ScriptData{}, fmt.Errorf("wred delivery: open: %w", err)
	}

	// post:false — we want the payloads the script built, not an _abck. Recovering constants must not
	// consume the session it is recovering them for.
	raw, err := w.Call("solve", map[string]any{"url": pageURL, "rounds": 3, "post": false}, session, wredSolveTimeout)
	if err != nil {
		return ScriptData{}, fmt.Errorf("wred delivery: solve: %w (%s)", err, w.Stderr(6))
	}
	var reply struct {
		Posts []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ScriptData{}, fmt.Errorf("wred delivery: unreadable solve reply: %w", err)
	}
	if len(reply.Posts) == 0 {
		return ScriptData{}, fmt.Errorf("wred delivery: the sandbox built no payloads")
	}

	// Scan BACKWARDS. A session does not always end on a full sensor — it can end on a REDUCED one whose
	// grid carries no din block at all, and reading only the last post then fails on a session where every
	// other post carries the constants. They are per-delivery, so any readable post will do.
	var lastErr error
	for i := len(reply.Posts) - 1; i >= 0; i-- {
		p := reply.Posts[i].Payload
		if p == "" {
			continue
		}
		sd, _, derr := DeliveryFromPayload(p)
		if derr != nil {
			lastErr = derr
			continue
		}
		if verr := sd.Valid(); verr != nil {
			lastErr = verr
			continue
		}
		return sd, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no usable payload")
	}
	return ScriptData{}, fmt.Errorf("wred delivery: %d payloads, none readable (last: %w)", len(reply.Posts), lastErr)
}
