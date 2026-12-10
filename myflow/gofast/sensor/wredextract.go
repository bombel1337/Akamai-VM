package sensor

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"gofast/akamai/config"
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
	solved, err := SolveDeliveryViaWred(pageURL, ua)
	return solved.Data, err
}

// WredDelivery is one sandbox solve: the constants (Ajr included when the payloads settle it), the exact
// script the sandbox ran, and the payloads it built.
type WredDelivery struct {
	Data     ScriptData
	Script   string
	Payloads []string
	// AjrErr says why Data.Ajr is nil, when it is.
	AjrErr error
	// Pinned: the sandbox ran the caller's script bytes (ScriptPin), not a version it fetched itself.
	Pinned bool
}

// SolveDeliveryViaWred solves pageURL in the sandbox and reads every delivery constant, including the
// ajr format, off the payloads akamai's own script built. It does not post.
func SolveDeliveryViaWred(pageURL, ua string) (WredDelivery, error) {
	return SolveDeliveryViaWredPinned(pageURL, ua, nil)
}

// SolveDeliveryViaWredPinned is SolveDeliveryViaWred with the sandbox made to run pin's bytes (wredpin.go)
// instead of fetching the script itself. nil pins nothing. WredDelivery.Pinned says whether the page
// actually requested the pinned URL — when it did not, the sandbox ran whatever the page referenced.
func SolveDeliveryViaWredPinned(pageURL, ua string, pin *ScriptPin) (WredDelivery, error) {
	if config.Get("GOFAST_NO_WRED") == "1" {
		return WredDelivery{}, fmt.Errorf("wred delivery: disabled by GOFAST_NO_WRED")
	}
	if pageURL == "" {
		return WredDelivery{}, fmt.Errorf("wred delivery: no page url (the sandbox needs a page to solve)")
	}
	var proxy *pinProxy
	if pin != nil {
		p, perr := startPinProxy(*pin, nil)
		if perr != nil {
			return WredDelivery{}, fmt.Errorf("wred delivery: %w", perr)
		}
		defer p.Close()
		// The page is loaded over http:// so the script request reaches the proxy readable (wredpin.go).
		proxy, pageURL = p, "http://"+strings.TrimPrefix(strings.TrimPrefix(pageURL, "https://"), "http://")
	}
	w, err := OpenWred()
	if err != nil {
		return WredDelivery{}, fmt.Errorf("wred delivery: %w", err)
	}
	defer w.Close()

	cfg := map[string]any{
		"page_url": pageURL, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
	}
	if proxy != nil {
		cfg["proxy"] = proxy.URL()
	}
	if ua != "" {
		cfg["user_agent"] = ua
	}
	session, err := w.Open("akamai", cfg)
	if err != nil {
		return WredDelivery{}, fmt.Errorf("wred delivery: open: %w", err)
	}

	// post:false — we want the payloads the script built, not an _abck. Recovering constants must not
	// consume the session it is recovering them for.
	raw, err := w.Call("solve", map[string]any{"url": pageURL, "rounds": 3, "post": false}, session, wredSolveTimeout)
	if err != nil {
		return WredDelivery{}, fmt.Errorf("wred delivery: solve: %w (%s)", err, w.Stderr(6))
	}
	var reply struct {
		Posts []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return WredDelivery{}, fmt.Errorf("wred delivery: unreadable solve reply: %w", err)
	}

	var out WredDelivery
	for _, post := range reply.Posts {
		if post.Payload != "" {
			out.Payloads = append(out.Payloads, post.Payload)
		}
	}
	if len(out.Payloads) == 0 {
		return WredDelivery{}, fmt.Errorf("wred delivery: the sandbox built no payloads")
	}
	// The script the constants belong to. Best-effort: the constants stand on the payloads alone.
	if raw, serr := w.Call("script", map[string]any{}, session, 30*time.Second); serr == nil {
		var s struct {
			Source string `json:"source"`
		}
		if json.Unmarshal(raw, &s) == nil {
			out.Script = s.Source
		}
	}
	pinned := proxy != nil && proxy.Hits() > 0
	solved, err := deliveryFromSandboxPayloads(out)
	solved.Pinned = pinned
	return solved, err
}

// deliveryFromSandboxPayloads fills Data from the payloads. Split out so it runs without a sandbox.
func deliveryFromSandboxPayloads(out WredDelivery) (WredDelivery, error) {
	sd, _, err := DeliveryFromPayloads(out.Payloads)
	if err != nil {
		return WredDelivery{}, fmt.Errorf("wred delivery: %w", err)
	}
	sd.Ajr, out.AjrErr = AjrEncodingFromPayloads(out.Payloads, sd.Key, sd.Ver, divisorLoopHint(out.Script))
	// Learn the delivery's generation from the sensor the sandbox's own browser built. The doubled sww (Gen1205)
	// and the top-level s219 block (ScriptGenV2) are INDEPENDENT per-delivery shapes that cannot be read
	// statically, so this sandbox solve is where we detect both; the verdicts then ride ScriptData into the
	// per-version ImportScriptData cache and the generator gates each feature on its own signal, with no static
	// env flag. ok=false (no decodable payload) leaves both at their false zero value.
	if g1205, gv2, ok := DetectGen1205FromPayloads(out.Payloads, sd.Key); ok {
		sd.Gen1205, sd.ScriptGenV2, sd.Gen1205Known = g1205, gv2, true
	}
	out.Data = sd
	return out, nil
}

// DeliveryFromSandboxPayloads is deliveryFromSandboxPayloads for callers holding captured payloads.
func DeliveryFromSandboxPayloads(script string, payloads []string) (WredDelivery, error) {
	return deliveryFromSandboxPayloads(WredDelivery{Script: script, Payloads: payloads})
}
