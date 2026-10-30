package sensor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
)

// chromelearn.go: a Chrome major that chromeUACH does not list is learned instead of refused.
//
// The two halves of a profile come from two places:
//   - the brand list (GREASE name, version, position) from chrome's own rule, chromeBrandsFor — the rule
//     chromium's GenerateBrandVersionList applies, held against every measured major (150-155) by
//     TestChromeUACHFollowsChromesOwnRule, so it is chrome's real list, not a guess;
//   - the build behind "<major>.0.0.0", which nothing derives, from Google's public release history
//     (versionhistory.googleapis.com): the newest STABLE build of that major for the caller's platform — the
//     build most real browsers of that major run. A major that has no stable release yet stays unknown and is
//     refused, as before: a build that never shipped is exactly what the gate exists to prevent.
//
// Learned builds are kept in GOFAST_CHROME_BUILDS (default sensor/chrome_builds.json), so a restart or a machine
// without network keeps what it learned. GOFAST_CHROME_LOOKUP=0 turns the lookup off (tests, offline runs).

// chromeBrandsFor returns the brand list chrome builds for a major: the GREASE brand, Chromium and Google
// Chrome, permuted by the seed (the major). An entry's empty Version means "this major".
func chromeBrandsFor(seed int) []brandEntry {
	chars := []string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	versions := []string{"8", "99", "24"}
	parts := []brandEntry{
		{"Not" + chars[seed%11] + "A" + chars[(seed+1)%11] + "Brand", versions[seed%3]},
		{"Chromium", ""},
		{"Google Chrome", ""},
	}
	orders := [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {2, 0, 1}, {1, 2, 0}, {2, 1, 0}}
	var out []brandEntry
	for _, i := range orders[seed%6] {
		out = append(out, parts[i])
	}
	return out
}

type uachEntry struct {
	Build  string
	Brands []brandEntry
}

var learnedChrome = struct {
	sync.Mutex
	loaded bool
	builds map[string]string    // major -> build ("8059.85"), as learned
	missed map[string]time.Time // major -> when a lookup last found nothing (retried after 10 min)
}{builds: map[string]string{}, missed: map[string]time.Time{}}

func chromeBuildsPath() string {
	if v := config.Get("GOFAST_CHROME_BUILDS"); v != "" {
		return v
	}
	return filepath.Join("sensor", "chrome_builds.json")
}

// uachFor returns the profile of a major: the measured table first, then a learned build with the rule's brands.
func uachFor(major string) (uachEntry, bool) {
	if e, ok := chromeUACH[major]; ok {
		return uachEntry{Build: e.Build, Brands: e.Brands}, true
	}
	seed, err := strconv.Atoi(major)
	if err != nil || seed < 100 || seed > 999 {
		return uachEntry{}, false
	}
	build := learnedBuild(major, "win")
	if build == "" {
		return uachEntry{}, false
	}
	return uachEntry{Build: build, Brands: chromeBrandsFor(seed)}, true
}

// LearnChromeUA makes sure the UA's major has a profile, looking its build up for the UA's platform when the
// table does not list it. It reports whether a profile exists afterwards.
func LearnChromeUA(ua string) bool {
	maj := chromeMajor(ua)
	if maj == "" {
		return false
	}
	if _, ok := chromeUACH[maj]; ok {
		return true
	}
	platform := "win"
	switch {
	case strings.Contains(ua, "Macintosh"):
		platform = "mac"
	case strings.Contains(ua, "Linux") && !strings.Contains(ua, "Android"):
		platform = "linux"
	}
	if learnedBuild(maj, platform) == "" {
		return false
	}
	_, ok := uachFor(maj)
	return ok
}

// learnedBuild returns the cached build of a major, looking it up once when it is not cached.
func learnedBuild(major, platform string) string {
	learnedChrome.Lock()
	defer learnedChrome.Unlock()
	if !learnedChrome.loaded {
		learnedChrome.loaded = true
		if raw, err := os.ReadFile(chromeBuildsPath()); err == nil {
			_ = json.Unmarshal(raw, &learnedChrome.builds)
		}
	}
	if b := learnedChrome.builds[major]; b != "" {
		return b
	}
	if config.Get("GOFAST_CHROME_LOOKUP") == "0" {
		return ""
	}
	if at, ok := learnedChrome.missed[major]; ok && time.Since(at) < 10*time.Minute {
		return ""
	}
	build, err := lookupChromeBuild(major, platform)
	if err != nil || build == "" {
		learnedChrome.missed[major] = time.Now()
		fmt.Fprintf(os.Stderr, "gofast: chrome %s: no stable build found (%v) — this major is refused for now\n", major, errOrNone(err))
		return ""
	}
	learnedChrome.builds[major] = build
	if raw, err := json.MarshalIndent(learnedChrome.builds, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(chromeBuildsPath()), 0o755)
		_ = os.WriteFile(chromeBuildsPath(), raw, 0o644)
	}
	fmt.Fprintf(os.Stderr, "gofast: chrome %s learned: build %s.0.%s (%s stable), brands %v\n", major, major, build, platform, chromeBrandsForMajor(major))
	return build
}

func chromeBrandsForMajor(major string) []brandEntry {
	seed, _ := strconv.Atoi(major)
	return chromeBrandsFor(seed)
}

func errOrNone(err error) any {
	if err == nil {
		return "no release of it on the stable channel"
	}
	return err
}

// lookupChromeBuild asks Google's release history for the newest stable build of a major. Returns "8059.85"
// for 155.0.8059.85. Falls back to the Windows channel when the platform has no release of it.
func lookupChromeBuild(major, platform string) (string, error) {
	try := []string{platform}
	if platform != "win" {
		try = append(try, "win")
	}
	var lastErr error
	for _, p := range try {
		build, err := lookupChromeBuildOn(major, p)
		if err == nil && build != "" {
			return build, nil
		}
		lastErr = err
	}
	return "", lastErr
}

var chromeHistoryURL = "https://versionhistory.googleapis.com/v1/chrome/platforms/%s/channels/stable/versions"

func lookupChromeBuildOn(major, platform string) (string, error) {
	q := url.Values{}
	q.Set("filter", fmt.Sprintf("version>=%s.0.0.0,version<%d.0.0.0", major, mustAtoi(major)+1))
	q.Set("order_by", "version desc")
	q.Set("pageSize", "50")
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Get(fmt.Sprintf(chromeHistoryURL, platform) + "?" + q.Encode())
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("version history answered %d", resp.StatusCode)
	}
	var out struct {
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	vs := make([]string, len(out.Versions))
	for i, v := range out.Versions {
		vs[i] = v.Version
	}
	return newestBuildOf(major, vs), nil
}

// newestBuildOf picks the highest "<major>.0.B.P" among the versions, as "B.P".
func newestBuildOf(major string, vs []string) string {
	best, bestB, bestP := "", -1, -1
	for _, v := range vs {
		parts := strings.Split(v, ".")
		if len(parts) != 4 || parts[0] != major || parts[1] != "0" {
			continue
		}
		b, e1 := strconv.Atoi(parts[2])
		p, e2 := strconv.Atoi(parts[3])
		if e1 != nil || e2 != nil {
			continue
		}
		if b > bestB || (b == bestB && p > bestP) {
			best, bestB, bestP = parts[2]+"."+parts[3], b, p
		}
	}
	return best
}

func mustAtoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
