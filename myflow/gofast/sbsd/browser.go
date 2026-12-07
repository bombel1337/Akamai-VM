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

	// A navigator.language value: a BCP-47 tag WITH a region (e.g. "en-US", "pl-PL"). The region form is what Chrome's
	// navigator.language always carries, so requiring it keeps SetLanguages off a bare two-letter code that means
	// something else in another signal.
	reLangSingle = regexp.MustCompile(`^[a-z]{2,3}-[A-Za-z]{2,4}$`)
	// A navigator.languages value: a JSON array of 2-3 letter tags, each optionally region-tagged. Very distinctive.
	reLangArray = regexp.MustCompile(`^\["[a-z]{2,3}(-[A-Za-z]{2,4})?"(,"[a-z]{2,3}(-[A-Za-z]{2,4})?")*\]$`)
)

// parseAcceptLanguage turns an Accept-Language header ("pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7") into the ordered,
// de-duplicated tag list a browser's navigator.languages carries for it (["pl-PL","pl","en-US","en"]). Quality values
// only ORDER the header and Chrome drops them from navigator.languages, so they are stripped here.
func parseAcceptLanguage(h string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(h, ",") {
		tag := strings.TrimSpace(part)
		if i := strings.IndexByte(tag, ';'); i >= 0 { // drop ";q=0.9"
			tag = strings.TrimSpace(tag[:i])
		}
		if tag == "" || tag == "*" || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	return out
}

// SetLanguages rewrites every navigator.language / navigator.languages signal of the message to the session's
// Accept-Language, so the body's locale matches the request it rides on. A body ships its donor's languages
// (sbsdtemplate.py reads them "from the donor's own values"), so a Polish session carried an en-US donor's
// ["en-US","en"] — a navigator.languages that does not match the Accept-Language the client sends, which the protected
// www challenge rejects (2026-12-07: ours bm_sc->3 vs Hyper's accepted ["pl-PL","pl","en-US","en"]). Same shift-scan as
// SetChrome: each encoding build sends values shifted in encAlphabet, so a value is read under the shift that makes it
// one of the two language forms, rewritten in plain text and shifted back. An empty header rewrites nothing (every
// existing caller that sends no accept_language keeps the donor's languages, unchanged).
func (f *FirstPost) SetLanguages(acceptLanguage string) (int, error) {
	langs := parseAcceptLanguage(acceptLanguage)
	if len(langs) == 0 {
		return 0, nil
	}
	primary := langs[0]
	arr, err := json.Marshal(langs)
	if err != nil {
		return 0, err
	}
	arrText := string(arr)

	// The per-signal encAlphabet shift is content-invariant for a lone language tag (every shift of "en-US" still looks
	// like "xx-XX"), so the singular navigator.language cannot be recognised by shape alone — it would match at the
	// wrong shift. The navigator.languages ARRAY is self-anchoring: its literal '[' is in encAlphabet, so the array
	// regex only matches under the shift that restores the bracket. Pass 1 therefore rewrites the arrays AND learns the
	// donor's own primary tag from one; pass 2 rewrites the lone navigator.language signals that equal it (a content
	// match, so only the correct shift).
	donorPrimary := ""
	n := 0
	for i, kv := range f.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil || s == "" {
			continue
		}
		for k := 0; k < len(encAlphabet); k++ {
			plain := shiftAlpha(s, -k)
			if !reLangArray.MatchString(plain) {
				continue
			}
			var cur []string
			if json.Unmarshal([]byte(plain), &cur) != nil || len(cur) == 0 {
				break // bracket-shaped but not a real tag array: leave it
			}
			if donorPrimary == "" {
				donorPrimary = cur[0]
			}
			if plain != arrText {
				f.Signals[i].Raw = JSString(shiftAlpha(arrText, k))
				n++
			}
			break
		}
	}
	if donorPrimary == "" || donorPrimary == primary {
		return n, nil // no array to learn the donor's tag from, or already localized
	}
	for i, kv := range f.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil || s == "" {
			continue
		}
		for k := 0; k < len(encAlphabet); k++ {
			plain := shiftAlpha(s, -k)
			if !reLangSingle.MatchString(plain) || plain != donorPrimary {
				continue
			}
			f.Signals[i].Raw = JSString(shiftAlpha(primary, k))
			n++
			break
		}
	}
	return n, nil
}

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
