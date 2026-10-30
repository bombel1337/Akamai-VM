package sensor

import (
	_ "embed"
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"gofast/akamai/config"
)

// profiles.go applies a per-request DEVICE PROFILE to the grid: a curated set of device-fingerprint
// fields that are safe to vary by value (each current value occurs only in its own field — verified).
// This lets the generator emit sensors for different devices instead of always the one captured device.
//
// What it does NOT touch (and why): the OS string (collides with the UserAgent), and the canvas/speech
// SHA-256 hashes (s042/s054 — those must come from a real capture; a wildly different GPU/screen without a
// matching canvas hash is a mild inconsistency). See profiles.json `_risk`.

type DeviceProfile struct {
	Name         string `json:"name"`
	GpuRenderer  string `json:"gpuRenderer"`
	GpuVendor    string `json:"gpuVendor"`
	ScreenWidth  int    `json:"screenWidth"`
	ScreenHeight int    `json:"screenHeight"`
	Locale       string `json:"locale"`       // primary locale, e.g. "en-US"
	LangArray    string `json:"langArray"`    // navigator.languages literal, e.g. ["en-US","en"]
	Timezone     string `json:"timezone"`     // IANA, e.g. "America/New_York"
	TzDateSuffix string `json:"tzDateSuffix"` // Date.toString() suffix, e.g. GMT-0400 (Eastern Daylight Time)
	TzOffsetMin  int    `json:"tzOffsetMin"`  // getTimezoneOffset(), e.g. 240
	// platform is intentionally absent — it is derived from the request UserAgent (platformFromUA).
}

//go:embed profiles.json
var profilesJSON []byte

var profiles = func() struct {
	Current  string
	ByName   map[string]DeviceProfile
	BaseName string
} {
	var raw struct {
		Current  string          `json:"current"`
		Profiles []DeviceProfile `json:"profiles"`
	}
	if err := json.Unmarshal(profilesJSON, &raw); err != nil {
		panic("sensor: bad embedded profiles.json: " + err.Error())
	}
	m := make(map[string]DeviceProfile, len(raw.Profiles))
	for _, p := range raw.Profiles {
		m[p.Name] = p
	}
	return struct {
		Current  string
		ByName   map[string]DeviceProfile
		BaseName string
	}{Current: raw.Current, ByName: m, BaseName: raw.Current}
}()

// taskbarPx is the screen.height - screen.availHeight delta the template was captured with (1440-1392).
const taskbarPx = 48

// templatePlatform is the navigator.platform value baked into the captured template grid.
const templatePlatform = "Win32"

// platformFromUA maps a UserAgent to navigator.platform (the value the real browser would report), so the
// grid's platform stays consistent with the UA the caller sends. Defaults to the template's Win32.
func platformFromUA(ua string) string {
	switch {
	case strings.Contains(ua, "Windows"):
		return "Win32"
	case strings.Contains(ua, "Macintosh"), strings.Contains(ua, "Mac OS"):
		return "MacIntel"
	case strings.Contains(ua, "Android"):
		return "Linux armv8l"
	case strings.Contains(ua, "Linux"), strings.Contains(ua, "X11"):
		return "Linux x86_64"
	default:
		return templatePlatform
	}
}

// ProfileNames lists the available device-profile names.
func ProfileNames() []string {
	out := make([]string, 0, len(profiles.ByName))
	for n := range profiles.ByName {
		out = append(out, n)
	}
	return out
}

// pickProfile chooses the device profile used on a session's FIRST POST when the caller did not specify
// one. DEFAULT = the baseline (captured) device, so the GPU/screen stay CONSISTENT with the captured
// canvas/voices fingerprint hashes (varying them without a matching real capture is detectable). Set
// GOFAST_RANDOM_PROFILE=1 to opt into random profiles (only sound once profiles carry matching hashes).
// Overridable in tests.
var pickProfile = func() string {
	if config.Get("GOFAST_RANDOM_PROFILE") == "1" {
		names := ProfileNames()
		if len(names) > 0 {
			return names[rand.Intn(len(names))]
		}
	}
	return profiles.Current // coherent captured device
}

// applyProfile substitutes the device fields of the BASELINE ('current') profile in plain with those of
// the named target profile. Returns the new plain and whether a (non-identity) profile was applied. An
// empty or unknown name, or the current profile itself, is a no-op.
func applyProfile(plain, name string) (string, bool) {
	if name == "" || name == profiles.Current {
		return plain, false
	}
	tgt, ok := profiles.ByName[name]
	if !ok {
		return plain, false
	}
	cur := profiles.ByName[profiles.Current]

	// numeric screen fields first (distinct values: width, height, availHeight = height-taskbar).
	repl := func(s, old, new string) string {
		if old == "" || old == new {
			return s
		}
		return strings.ReplaceAll(s, old, new)
	}
	plain = repl(plain, strconv.Itoa(cur.ScreenHeight-taskbarPx), strconv.Itoa(tgt.ScreenHeight-taskbarPx))
	plain = repl(plain, strconv.Itoa(cur.ScreenHeight), strconv.Itoa(tgt.ScreenHeight))
	plain = repl(plain, strconv.Itoa(cur.ScreenWidth), strconv.Itoa(tgt.ScreenWidth))
	// GPU + timezone (coupled offset/name swapped together so the tz stays coherent).
	plain = repl(plain, cur.GpuRenderer, tgt.GpuRenderer)
	plain = repl(plain, cur.GpuVendor, tgt.GpuVendor)
	plain = repl(plain, cur.Timezone, tgt.Timezone)
	plain = repl(plain, cur.TzDateSuffix, tgt.TzDateSuffix)
	plain = repl(plain, strconv.Itoa(cur.TzOffsetMin), strconv.Itoa(tgt.TzOffsetMin))
	// locale: swap the languages-array literal FIRST (it contains the locale), then the standalone locale.
	plain = repl(plain, cur.LangArray, tgt.LangArray)
	plain = repl(plain, cur.Locale, tgt.Locale)
	return plain, true
}
