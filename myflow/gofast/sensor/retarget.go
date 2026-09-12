package sensor

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// retarget.go makes a sandbox-built sensor describe the CALLER's machine.
//
// THE PROBLEM. `--source wred` gets the grid from akamai's own script, which is why its behavioural
// fields are right where the offline generator's are not. But the sandbox mounts its own device profile
// — a Mac — and that profile wins over the `user_agent` we pass. A caller whose flow is fixed to a
// Windows user agent therefore posts a grid claiming MacIntel/macOS/Apple M2 Pro behind a Windows UA,
// and akamai cross-checks exactly that pair. The sensor is genuine and correctly keyed and still fails.
//
// THE FIX. Swap the DEVICE half of the grid for a real capture of the platform the caller says it is,
// leaving everything the script measured about behaviour untouched. The fields below are the ones that
// name the machine; every other field in the grid stays as the script built it.
//
// device_windows.json is a genuine capture from a real Windows machine (the canonical this project used
// before it was re-baselined), so the values spliced in are internally coherent with each other — a
// Win32 platform with a Direct3D11 renderer and matching brands, not a hand-written mixture.

//go:embed device_windows.json
var deviceWindowsRaw string

// deviceFields are the sww members that describe the MACHINE: its user agent, platform and OS, the
// userAgentData brand lists, the two WebGL vendor/renderer pairs — and its ENVIRONMENT: timezone,
// language, languages, memory and cores.
//
// The environment belongs here because it is part of the same claim. The sandbox's profile reports
// Europe/Tallinn and en-US, so a caller sending `Accept-Language: pl-PL` posted a grid whose
// navigator.language said en-US, and whose timezone said Estonia while its own Date string rendered a
// Polish zone — the grid contradicting both the request and itself. The capture is a real Polish
// Windows machine (Europe/Warsaw, pl-PL), so taking the whole environment from it keeps one story.
//
// s025/s026 (the Date strings) are deliberately NOT spliced: they must stay the CURRENT session's time,
// and the sandbox already renders them in the host's zone, which is the capture's zone.
var deviceFields = []string{
	"s041", "s043", "s045", "s047", "s049", "s051", "s053", "s055", "s057",
	"s059", "s061", "s063", "s065", "s067", "s069", "s071", "s073",
	"s027", "s029", "s031", "s033", "s035", "s037",
}

// RetargetDeviceToPlatform rewrites the grid's device block to the given platform when it does not
// already match. Returns the grid unchanged for a platform we hold no capture of, so an unsupported
// caller keeps a coherent (if foreign) sensor rather than a spliced-together one.
//
// `canon` is the decoded pre-transpose grid; the result is the same grid with the device swapped.
// `ua` is the caller's user agent: the spliced capture carries ITS OWN browser version (the Windows
// capture is Chrome 150), and leaving that against a caller on Chrome 152 just moves the contradiction
// from the platform to the version — the grid would claim 150 while the request header says 152.
// normalizeUAVersion brings the UA string, the brand lists, the GREASE brand and the full build into
// line with the caller's major.
// acceptLanguage is the header the caller will send: after the splice the grid claims the capture's
// locale, which is only right while the caller speaks the same language. Reconciling it here means the
// grid's navigator.language agrees with the request's Accept-Language whatever the caller sends.
func RetargetDeviceToPlatform(canon, platform, ua, acceptLanguage string) (string, error) {
	// ALWAYS splice, even when the grid already claims this platform. Skipping on a platform match twice
	// left a contradiction behind: first the capture's Chrome 150 against a Chrome 152 caller, then a grid
	// that was Windows but still carried the sandbox's Europe/Tallinn timezone while its own Date string
	// rendered a Polish zone. The splice is idempotent — writing the same values again costs nothing — so
	// there is no reason to make correctness depend on what the grid happened to say already.
	canon, err := spliceDevice(canon, platform)
	if err != nil {
		return canon, err
	}
	if ua != "" {
		canon = normalizeUAVersion(canon, ua)
	}
	if acceptLanguage != "" {
		canon = applyLoginLocale(canon, acceptLanguage)
	}
	return canon, nil
}

// spliceDevice copies the machine-identifying fields of a real capture of `platform` into the grid.
func spliceDevice(canon, platform string) (string, error) {
	var source string
	switch platform {
	case "Windows":
		source = deviceWindowsRaw
	default:
		return canon, fmt.Errorf("no device capture for %s", platform)
	}
	var src map[string]json.RawMessage
	if err := json.Unmarshal([]byte(source), &src); err != nil {
		return canon, fmt.Errorf("device source: %w", err)
	}
	var srcSww map[string]json.RawMessage
	if raw, ok := src["sww"]; ok {
		if err := json.Unmarshal(raw, &srcSww); err != nil {
			return canon, fmt.Errorf("device source sww: %w", err)
		}
	}

	// The sww members that name the machine. Only fields the TARGET grid already has are written: the
	// script generation in the grid decides which keys exist, and inventing one the script never emits
	// would be its own tell.
	for _, f := range deviceFields {
		val, ok := srcSww[f]
		if !ok {
			continue
		}
		if _, present := GetGridField(canon, f); !present {
			continue
		}
		canon = SetGridField(canon, f, string(val))
	}

	// din.ua carries the user agent a second time; leaving the sandbox's there would contradict sww.
	srcDin := map[string]json.RawMessage{}
	if raw, ok := src["din"]; ok {
		var arr []map[string]json.RawMessage
		if json.Unmarshal(raw, &arr) == nil {
			for _, e := range arr {
				for k, v := range e {
					srcDin[k] = v
				}
			}
		}
	}
	for _, f := range []string{"ua", "she", "ash"} {
		val, ok := srcDin[f]
		if !ok {
			continue
		}
		if _, present := GetGridField(canon, f); !present {
			continue
		}
		canon = SetGridField(canon, f, string(val))
	}
	return canon, nil
}

// RetargetPayloadToPlatform decodes a built sensor, swaps its device block to `platform`, and
// re-encodes it byte-for-byte otherwise: same wire prefix, same f3, same meta, same cipher seed, same
// transpose. `transposeSeed` is the delivery's baked constant.
//
// Returns the payload unchanged, and an error, when it cannot be decoded or the platform is one we hold
// no capture of — a caller is better served by a coherent foreign sensor than a half-rewritten one.
func RetargetPayloadToPlatform(payload string, transposeSeed int, platform, ua, acceptLanguage string) (string, error) {
	r := DecodeV3(payload)
	if !r.OK {
		return payload, fmt.Errorf("retarget: decode: %s", r.Reason)
	}
	canon := InvTransposeGrid(r.Plain, transposeSeed)
	if !json.Valid([]byte(canon)) {
		return payload, fmt.Errorf("retarget: transpose seed %d does not decode this payload", transposeSeed)
	}
	out, err := RetargetDeviceToPlatform(canon, platform, ua, acceptLanguage)
	if err != nil {
		return payload, err
	}
	if !json.Valid([]byte(out)) {
		return payload, fmt.Errorf("retarget: the spliced grid is not valid JSON")
	}
	// Rebuild the wire: everything ahead of the body is preserved, so only the grid changed.
	head := strings.SplitN(payload, ";", 6)
	if len(head) < 6 {
		return payload, fmt.Errorf("retarget: unexpected wire shape")
	}
	body := encodeV3(r.Section0, r.Meta, r.Seed, transpose(out, ":", transposeSeed))
	return strings.Join(head[:5], ";") + ";" + body, nil
}

// DevicePlatformOf reports the platform a grid claims, read from navigator.platform.
func DevicePlatformOf(canon string) string {
	v, ok := GetGridField(canon, "s045")
	if !ok {
		return "unknown"
	}
	switch {
	case strings.Contains(v, "Win"):
		return "Windows"
	case strings.Contains(v, "Mac"):
		return "macOS"
	case strings.Contains(v, "Linux"):
		return "Linux"
	}
	return "unknown"
}

// fmtSscan is a tiny helper so tests can parse an env int without importing fmt twice.
func fmtSscan(s string, out *int) (int, error) { return fmt.Sscan(s, out) }

// fmtSscan64 parses an int64 out of a grid field for the A/B harness.
func fmtSscan64(s string, out *int64) (int, error) { return fmt.Sscan(s, out) }
