package sbsd

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gofast/sensor"
)

// The browser release a template claims. A template is a donor's real body, so it carries the Chrome the donor ran
// (every stored template: 154) in seven signals per page — the UA, the UA tail (appVersion), uaFullVersion twice and
// the brand lists (brands and fullVersionList, each twice: the page's copy and the worker's). Sent as it is next to a
// client that presents 156 in its User-Agent and Sec-CH-UA, a body describes another browser than the request it
// rides on (10-30, build f1ea: 105/105 of our bodies said 154, 104/104 of bypass.fast's 156, and the www challenge
// took none of ours). The sensor path has the same rule (sensor.normalizeUAVersion); SetChrome is it for SBSD.
//
// An encoding build (d7b9 on) sends these values shifted in encAlphabet, the page's at one shift and the worker's at
// another (f1ea: 65 and 67), so each value is read under the shift that makes it one of the four forms, rewritten in
// plain text and shifted back.

var (
	reChromeUA   = regexp.MustCompile(`Chrome/(1\d\d)\.0\.0\.0`)
	reUAFullVer  = regexp.MustCompile(`^(1\d\d)\.0\.\d{4}\.\d{1,3}$`)
	reBrandMajor = regexp.MustCompile(`"brand":"(?:Chromium|Google Chrome)","version":"(1\d\d)[".]`)
)

// SetChrome moves every browser-version value of the message to Chrome `major` (one with a UA-CH profile:
// sensor.KnownChromeUACH). It reports how many signals it rewrote; values already on `major` stay as they are, so a
// donor's own build of the same major is kept.
func (f *FirstPost) SetChrome(major string) (int, error) {
	return f.setChrome(major, sensor.ChromeFullVersion(major), false)
}

// SetChromeFull is SetChrome at one patch build: uaFullVersion and the fullVersionList say `full` (a build of
// `major`, sensor.PickChromeFullVersion) even where the template is on `major` already at another build.
func (f *FirstPost) SetChromeFull(major, full string) (int, error) {
	if !strings.HasPrefix(full, major+".0.") {
		return 0, fmt.Errorf("sbsd: %s is not a build of Chrome %s", full, major)
	}
	return f.setChrome(major, full, true)
}

func (f *FirstPost) setChrome(major, full string, exact bool) (int, error) {
	brands, ok1 := sensor.BrandsJSON(major, false)
	brandsFull, ok2 := sensor.BrandsJSONFull(full)
	if full == "" || !ok1 || !ok2 {
		return 0, fmt.Errorf("sbsd: no UA-CH profile for Chrome %s", major)
	}
	n := 0
	for i, kv := range f.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil || s == "" {
			continue
		}
		for k := 0; k < len(encAlphabet); k++ {
			plain := shiftAlpha(s, -k)
			moved, isBrowser := chromeValue(plain, major, full, brands, brandsFull, exact)
			if !isBrowser {
				continue
			}
			if moved != plain {
				f.Signals[i].Raw = JSString(shiftAlpha(moved, k))
				n++
			}
			break
		}
	}
	return n, nil
}

// chromeValue recognises a browser-version value in plain text and returns it on `major`. exact: the full
// version forms must say `full`, not just its major.
func chromeValue(v, major, full, brands, brandsFull string, exact bool) (string, bool) {
	switch {
	case strings.HasPrefix(v, "Mozilla/5.0 (") || strings.HasPrefix(v, "5.0 ("): // the UA, appVersion
		m := reChromeUA.FindStringSubmatch(v)
		if m == nil {
			return v, false
		}
		if m[1] == major {
			return v, true
		}
		return reChromeUA.ReplaceAllLiteralString(v, "Chrome/"+major+".0.0.0"), true
	case reUAFullVer.MatchString(v): // uaFullVersion
		if exact || reUAFullVer.FindStringSubmatch(v)[1] != major {
			return full, true
		}
		return v, true
	case strings.HasPrefix(v, `[{"brand":"`): // brands / fullVersionList
		var list []struct {
			Brand   string `json:"brand"`
			Version string `json:"version"`
		}
		m := reBrandMajor.FindStringSubmatch(v)
		if json.Unmarshal([]byte(v), &list) != nil || m == nil {
			return v, false
		}
		isFull := strings.Contains(list[0].Version, ".")
		if m[1] == major && !(exact && isFull) {
			return v, true
		}
		// the whole list, not its versions: the GREASE brand's name, version and position change per release too
		if isFull {
			return brandsFull, true
		}
		return brands, true
	}
	return v, false
}
