package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"gofast/akamai/config"
)

// wredsensor.go builds the sensor with AKAMAI'S OWN SCRIPT, keyed to the CALLER's session.
//
// WHY THIS EXISTS. The offline generator synthesises the grid from a captured canonical, and after a
// long effort it still does not clear (RE_STATE cont.13-20): the fault is spread across the ~35 fields
// it synthesises and the bisect harness cannot localise it. The vendor's own script, run in the wred
// sandbox, clears from this machine every time. So run that instead.
//
// WHY IT CAN RETURN A SENSOR (unlike `gofast bridge`, which must relay). A sensor is keyed to the
// session's bm_sz — its cipher seed comes from that cookie. Measured (TestWredBuildsForAnInjectedSession):
//
//	session A, natural  : bm_sz=9E0AEC89…  cipherSeed=3158595
//	session B, A's bm_sz pre-seeded before load : cipherSeed=3158595   <- identical
//
// Two things make that work, both measured rather than assumed:
//   - a cookie seeded BEFORE the navigation survives it (the origin does not overwrite bm_sz), and
//   - the script reads bm_sz at LOAD time, so seeding after `solve` is too late (an injection there
//     changed nothing).
//
// So: seed the caller's cookies, load the page, and every payload the script builds belongs to the
// caller's session and is postable by the caller's own client.
//
// COST. The first call per session runs a sandbox solve (tens of seconds). Later calls are `payload`
// on the open session (about a second), which is why the session is held for the whole login flow.

// wredBuildTimeout bounds one `payload` call; wredSolveTimeout (wredextract.go) bounds the load.
const wredBuildTimeout = 90 * time.Second

// WredSource holds one wred client and the sandbox sessions opened against it, keyed by the session id
// we hand back to the caller in its context.
type WredSource struct {
	mu       sync.Mutex
	w        *Wred
	sessions map[string]*wredSession
}

type wredSession struct {
	id        string // wred's session id
	endpoint  string // collection endpoint the script named
	userAgent string // the UA the sandbox's profile ACTUALLY carries — see Build
	// transposeSeed is the delivery's baked constant, needed to decode and re-encode a payload when the
	// device is retargeted. The caller sends `script` only on its FIRST post, so serve can resolve the
	// delivery only then; remembering it here keeps posts 2 and 3 retargetable. Without this they went
	// out with the sandbox's Mac device while post 0 was Windows — one session claiming two machines.
	transposeSeed int
	posts         int
	lastPayload   string // to detect a rebuild that produced the same bytes
	lastUsed      time.Time
	// queued are the payloads the SOLVE itself produced, handed out before any are rebuilt.
	//
	// A session's first sensor is not an ordinary one: the vendor's own opens with f3=2048 and a REDUCED
	// grid (2769 bytes) and only then sends f3=0 full posts. `payload` always builds an ordinary one, so
	// calling it for post 0 discarded the script's real opening sensor and gave the edge a session that
	// began the way no browser's does.
	queued []string
}

// NewWredSource starts the sandbox client. The caller closes it.
func NewWredSource() (*WredSource, error) {
	w, err := OpenWred()
	if err != nil {
		return nil, fmt.Errorf("wred source: %w", err)
	}
	return &WredSource{w: w, sessions: map[string]*wredSession{}}, nil
}

func (s *WredSource) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		_, _ = s.w.Call("close", map[string]any{}, sess.id, 20*time.Second)
		delete(s.sessions, id)
	}
	s.w.Close()
}

// WredBuild is one sensor built for the caller's session.
type WredBuild struct {
	SensorData string
	Endpoint   string
	Session    string
	Cookies    string
	PostIndex  int
	// TransposeSeed is the delivery constant this session is pinned to, carried across posts so a
	// caller that sends `script` only on its first request can still have later posts retargeted.
	TransposeSeed int
	// UserAgent is the identity the SENSOR DESCRIBES, which the caller must send on the POST.
	//
	// The sandbox's profile wins over the `user_agent` config: a session opened with a Windows UA still
	// produced a grid reporting MacIntel, macOS and an Apple M2 Pro renderer. Posting that grid behind a
	// Windows UA is the userAgentData-vs-Sec-CH-UA contradiction akamai cross-checks, and it is why a
	// genuine, correctly-keyed sensor still failed to clear. So the caller is told what the sensor says
	// it is, rather than being echoed back what it asked for.
	UserAgent string
}

// Build returns the next sensor for `sessionKey`. The first call for a key opens a sandbox session,
// seeds `cookieHeader` (the caller's own bm_sz/_abck) and loads `pageURL`; later calls build another
// payload from that same session, advancing the page clock so it is not a repeat.
// transposeSeed is the delivery constant when the caller supplied a script this request, or 0; the
// session remembers the first non-zero one it is given.
func (s *WredSource) Build(sessionKey, pageURL, ua, cookieHeader string, transposeSeed int) (WredBuild, error) {
	if pageURL == "" {
		return WredBuild{}, fmt.Errorf("wred source: no page url")
	}
	s.mu.Lock()
	sess, open := s.sessions[sessionKey]
	s.mu.Unlock()

	if !open {
		var err error
		sess, err = s.start(pageURL, ua, cookieHeader)
		if err != nil {
			return WredBuild{}, err
		}
		s.mu.Lock()
		s.sessions[sessionKey] = sess
		s.mu.Unlock()
	}
	if transposeSeed > 0 {
		sess.transposeSeed = transposeSeed
	}

	// Hand out what the solve built first, in order, so the session opens the way the script's own does.
	if len(sess.queued) > 0 {
		out := sess.queued[0]
		sess.queued = sess.queued[1:]
		sess.lastPayload = out
		build := WredBuild{
			SensorData:    out,
			Endpoint:      sess.endpoint,
			Session:       sessionKey,
			Cookies:       s.jar(sess.id),
			PostIndex:     sess.posts,
			UserAgent:     sess.userAgent,
			TransposeSeed: sess.transposeSeed,
		}
		sess.posts++
		sess.lastUsed = time.Now()
		return build, nil
	}

	// Advance the page clock before rebuilding, or the script reports the same telemetry and we hand the
	// caller a byte-identical repeat — the replay tell this whole exercise exists to avoid.
	//
	// The nudge needed is not a fixed number: a 2200ms advance reproduced the previous payload exactly
	// while 2900 did not, because the script only has something new to say once its own timers have
	// moved. So compare against the last payload and escalate until it actually differs, rather than
	// trusting one magic constant.
	var out struct {
		Payload  string `json:"payload"`
		Endpoint string `json:"endpoint"`
	}
	nudge := 0
	if sess.posts > 0 {
		nudge = 2500
	}
	for attempt := 0; ; attempt++ {
		params := map[string]any{}
		if nudge > 0 {
			params["nudge_ms"] = nudge
		}
		raw, err := s.w.Call("payload", params, sess.id, wredBuildTimeout)
		if err != nil {
			return WredBuild{}, fmt.Errorf("wred source: payload: %w (%s)", err, s.w.Stderr(6))
		}
		out.Payload, out.Endpoint = "", ""
		if jerr := json.Unmarshal(raw, &out); jerr != nil {
			return WredBuild{}, fmt.Errorf("wred source: unreadable payload reply: %w", jerr)
		}
		if out.Payload == "" {
			return WredBuild{}, fmt.Errorf("wred source: the sandbox built no payload")
		}
		if out.Payload != sess.lastPayload || attempt >= 4 {
			if out.Payload == sess.lastPayload {
				return WredBuild{}, fmt.Errorf("wred source: the sandbox kept rebuilding an identical payload")
			}
			break
		}
		nudge += 2500
	}
	sess.lastPayload = out.Payload
	if out.Endpoint != "" {
		sess.endpoint = out.Endpoint
	}
	build := WredBuild{
		SensorData: out.Payload,
		Endpoint:   sess.endpoint,
		Session:    sessionKey,
		Cookies:    s.jar(sess.id),
		PostIndex:     sess.posts,
		UserAgent:     sess.userAgent,
		TransposeSeed: sess.transposeSeed,
	}
	sess.posts++
	sess.lastUsed = time.Now()
	return build, nil
}

// start opens a sandbox session, seeds the caller's cookies BEFORE navigating, and loads the page
// without posting — the caller posts what we return, from its own client.
func (s *WredSource) start(pageURL, ua, cookieHeader string) (*wredSession, error) {
	cfg := map[string]any{
		"page_url": pageURL, "keep_payloads": true, "rounds": 1,
		"behaviour": true, "typed": "user@example.com", "live_xhr": false,
	}
	if ua != "" {
		cfg["user_agent"] = ua
	}
	if fp := config.Get("GOFAST_WRED_FINGERPRINT"); fp != "" {
		cfg["fingerprint"] = fp
	}
	// A captured profile is the ONLY way to change the machine the sensor describes. The device cannot be
	// rewritten afterwards (the grid attests it through hashes only the script can produce), so a caller
	// whose user agent is fixed needs the sandbox to have been that machine while the script ran.
	// Capture one with `wre sandbox capture` and name it here.
	if p := WredProfile(); p != "" {
		cfg["profile"] = p
		// random_machine defaults true and would re-randomise the very machine the profile pins.
		cfg["random_machine"] = false
	}
	id, err := s.w.Open("akamai", cfg)
	if err != nil {
		return nil, fmt.Errorf("wred source: open: %w", err)
	}
	// BEFORE the navigation — the script reads bm_sz at load time, so seeding after `solve` is too late.
	if cookieHeader != "" {
		if _, cerr := s.w.Call("cookies", map[string]any{"set": cookieHeader}, id, 30*time.Second); cerr != nil {
			_, _ = s.w.Call("close", map[string]any{}, id, 20*time.Second)
			return nil, fmt.Errorf("wred source: seeding the caller's cookies: %w", cerr)
		}
	}
	// post:false — the caller posts. Building here must not consume the session it is building for.
	// rounds:3 so the script runs its normal opening sequence and we capture the payloads IT chose to
	// build, starting with the reduced f3=2048 one.
	raw, serr := s.w.Call("solve", map[string]any{"url": pageURL, "rounds": 3, "post": false}, id, wredSolveTimeout)
	if serr != nil {
		_, _ = s.w.Call("close", map[string]any{}, id, 20*time.Second)
		return nil, fmt.Errorf("wred source: solve: %w (%s)", serr, s.w.Stderr(6))
	}
	sess := &wredSession{id: id, lastUsed: time.Now()}
	var solved struct {
		Endpoint string `json:"endpoint"`
		Posts    []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	if json.Unmarshal(raw, &solved) == nil {
		sess.endpoint = solved.Endpoint
		for _, p := range solved.Posts {
			if p.Payload != "" {
				sess.queued = append(sess.queued, p.Payload)
			}
		}
	}
	// Ask the sandbox what it actually mounted. `info` reports the profile's real user agent, which is
	// the identity the grid will describe regardless of what we asked for.
	if raw, ierr := s.w.Call("info", map[string]any{}, id, 30*time.Second); ierr == nil {
		var info struct {
			UserAgent string `json:"user_agent"`
		}
		if json.Unmarshal(raw, &info) == nil {
			sess.userAgent = info.UserAgent
		}
	}
	if ua != "" && sess.userAgent != "" && uaPlatform(ua) != uaPlatform(sess.userAgent) {
		fmt.Fprintf(os.Stderr,
			"gofast: WARNING: you asked for a %s user agent but the sandbox profile is %s.\n"+
				"  The sensor describes the SANDBOX's machine, so POST it with the userAgent this API\n"+
				"  returns (%s) and matching client hints, or akamai sees the grid and the request\n"+
				"  disagree about which browser sent them.\n",
			uaPlatform(ua), uaPlatform(sess.userAgent), sess.userAgent)
	}
	return sess, nil
}

// UAPlatformHint is the Sec-CH-UA-Platform value that goes with a user agent, so a caller can send
// client hints that agree with the machine the sensor describes.
func UAPlatformHint(ua string) string { return uaPlatform(ua) }

// uaPlatform names the OS a user-agent string claims, for the coherence warning above.
func uaPlatform(ua string) string {
	switch {
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Macintosh"):
		return "macOS"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "Linux"):
		return "Linux"
	}
	return "unknown"
}

// Release closes one sandbox session. Callers should release when their login flow finishes; Reap
// handles the ones that never say so.
func (s *WredSource) Release(sessionKey string) {
	s.mu.Lock()
	sess, ok := s.sessions[sessionKey]
	delete(s.sessions, sessionKey)
	s.mu.Unlock()
	if ok {
		_, _ = s.w.Call("close", map[string]any{}, sess.id, 20*time.Second)
	}
}

// Reap closes sandbox sessions idle longer than ttl. A sandbox realm is expensive, and a caller that
// abandons a login flow would otherwise hold one forever.
func (s *WredSource) Reap(ttl time.Duration) int {
	s.mu.Lock()
	var stale []*wredSession
	for key, sess := range s.sessions {
		if time.Since(sess.lastUsed) > ttl {
			stale = append(stale, sess)
			delete(s.sessions, key)
		}
	}
	s.mu.Unlock()
	for _, sess := range stale {
		_, _ = s.w.Call("close", map[string]any{}, sess.id, 20*time.Second)
	}
	return len(stale)
}

func (s *WredSource) jar(id string) string {
	raw, err := s.w.Call("cookies", map[string]any{}, id, 30*time.Second)
	if err != nil {
		return ""
	}
	var c struct {
		Header string `json:"header"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return ""
	}
	return c.Header
}

// wredProfile is the captured sandbox profile to mount, if any.
var wredProfile string

// SetWredProfile pins the sandbox profile for every session this source opens.
func SetWredProfile(id string) { wredProfile = strings.TrimSpace(id) }

// WredProfile reports the pinned profile, falling back to GOFAST_WRED_PROFILE.
func WredProfile() string {
	if wredProfile != "" {
		return wredProfile
	}
	return strings.TrimSpace(config.Get("GOFAST_WRED_PROFILE"))
}

// CookieHeader builds the Cookie header to seed from the caller's bm_sz and _abck.
func CookieHeader(bmsz, abck string) string {
	var parts []string
	if bmsz != "" {
		parts = append(parts, "bm_sz="+strings.TrimPrefix(bmsz, "bm_sz="))
	}
	if abck != "" {
		parts = append(parts, "_abck="+strings.TrimPrefix(abck, "_abck="))
	}
	return strings.Join(parts, "; ")
}
