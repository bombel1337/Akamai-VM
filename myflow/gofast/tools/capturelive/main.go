package main

// capturelive: a HUMAN-IN-THE-LOOP capture tool. It launches a REAL headful Chrome (navigator.webdriver
// hidden), navigates to a page, and then asks YOU to browse and move the mouse until Akamai's _abck cookie
// clears to state ~0~. While you browse it records, over CDP:
//
//   - the Akamai delivery SCRIPT   (the large obfuscated JS the page GETs; matched by path to the posts)
//   - every posted sensor_data     (the POST bodies carrying {"sensor_data":"3;0;1;..."})
//   - the live _abck state          (polled once a second; "0" == cleared)
//
// The SAME session also carries Akamai's SBSD layer (the second script, whose {"body":"<encoded>"} POSTs
// update bm_s). We capture that for free off the same CDP network stream: the SBSD POST is distinguished from
// the _abck sensor POST purely by BODY SHAPE — the sensor post is {"sensor_data":"3;0;1;..."} while the SBSD
// post is a single-key {"body":"<encoded>"} with no sensor_data. The path those SBSD posts land on is the SBSD
// scope path, and the large obfuscated JS GETted from that same path is the SBSD delivery script (which does
// NOT contain `bmak`/`sensor_data`, so it is selected by path, not by content). This feeds
// `gofast sbsd wred-pool --from-chrome`, so one human capture self-sources BOTH the _abck donor pool and the
// SBSD donor pool.
//
// When _abck clears it keeps capturing for a few more seconds (to grab the post-clear sensors) and writes a
// capture JSON of the shape the gofast ingest consumes:
//
//	{ "pageUrl", "scriptUrl", "script", "scopePath", "posts": ["<sensor_data>", ...], "cleared", "abckFinal",
//	  "sbsdScriptUrl", "sbsdScript", "sbsdScopePath", "sbsdPosts": ["<encoded>", ...] }
//
// This is DELIBERATELY not automated past the mouse: synthetic/naive-trusted mouse does not clear _abck —
// only genuine human behaviour does (RE_STATE). So the tool captures; the human clears.
//
// It is a SEPARATE Go module (its own go.mod) on purpose: chromedp must not be pulled into the main gofast
// module. Build and run it from this directory.
//
// Usage:
//
//	go run .  -url https://www.zalando.pl/  -out capture.json  -after 6  -timeout 10m
//
// Then feed the result to gofast:
//
//	gofast gridpool        --from-chrome capture.json   # the _abck donor pool
//	gofast sbsd wred-pool  --from-chrome capture.json --out <tmp pool> [--store <tmp builds>]   # the SBSD donor pool

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// capture is the on-disk shape the gofast `gridpool --from-chrome` ingest reads.
type capture struct {
	PageURL   string   `json:"pageUrl"`
	ScriptURL string   `json:"scriptUrl"`
	Script    string   `json:"script"`
	ScopePath string   `json:"scopePath"`
	Posts     []string `json:"posts"`
	Cleared   bool     `json:"cleared"`
	AbckFinal string   `json:"abckFinal"`
	// SBSD layer captured off the same session (empty if the page ran no SBSD): the delivery script GET (with
	// its ?v=), the scope path the {"body":...} posts landed on, and the encoded post bodies themselves.
	SbsdScriptURL string   `json:"sbsdScriptUrl,omitempty"`
	SbsdScript    string   `json:"sbsdScript,omitempty"`
	SbsdScopePath string   `json:"sbsdScopePath,omitempty"`
	SbsdPosts     []string `json:"sbsdPosts,omitempty"`
}

// reqMeta is what we remember about an in-flight request so loadingFinished can decide whether to pull its body.
type reqMeta struct {
	u      *url.URL
	method string
	mime   string
}

// collector accumulates the script + sensor posts seen on the wire. Guarded by mu because the CDP event
// listener fires on its own goroutine and the body fetches run on more.
type collector struct {
	mu            sync.Mutex
	reqInfo       map[network.RequestID]reqMeta
	scriptsByPath map[string]string // path -> largest JS body (>=50KB) seen on it (sensor OR sbsd)
	scriptAkamai  map[string]bool   // path -> whether that body looks like the _abck sensor script
	scriptURL     map[string]string // path -> full url of that script
	posts         []string          // sensor_data wires, arrival order, de-duped
	postPaths     map[string]int    // path -> number of sensor posts, to choose the scope path
	seenPost      map[string]bool
	sbsdPosts     []string       // SBSD {"body":...} wires (the inner encoded value), arrival order, de-duped
	sbsdPostPaths map[string]int // path -> number of sbsd posts, to choose the sbsd scope path
	seenSbsd      map[string]bool
}

func newCollector() *collector {
	return &collector{
		reqInfo:       map[network.RequestID]reqMeta{},
		scriptsByPath: map[string]string{},
		scriptAkamai:  map[string]bool{},
		scriptURL:     map[string]string{},
		postPaths:     map[string]int{},
		seenPost:      map[string]bool{},
		sbsdPostPaths: map[string]int{},
		seenSbsd:      map[string]bool{},
	}
}

// sensorDataOf returns the sensor_data value of a POST body, or "" if the body is not a sensor post.
func sensorDataOf(body string) string {
	if body == "" || !strings.Contains(body, "sensor_data") {
		return ""
	}
	var p struct {
		SensorData string `json:"sensor_data"`
	}
	if json.Unmarshal([]byte(body), &p) == nil && p.SensorData != "" {
		return p.SensorData
	}
	return ""
}

// looksLikeAkamai is a cheap check that a JS body is the Akamai sensor (_abck) script rather than some other
// large bundle: the runtime names its global `bmak` and references sensor_data. (The SBSD script contains
// neither, so it is never matched here — it is selected by its scope path instead.)
func looksLikeAkamai(body string) bool {
	return strings.Contains(body, "bmak") || strings.Contains(body, "sensor_data")
}

// sbsdBodyOf returns the inner encoded value of an SBSD POST body, or "" if the body is not one. An SBSD post
// is a single-key {"body":"<encoded>"} JSON object with NO sensor_data — that shape alone distinguishes it
// from the _abck sensor post {"sensor_data":"3;0;1;..."}. The encoded value is long (SBSD bodies run ~5KB), so
// a short string is rejected to keep a stray {"body":"ok"} from some unrelated endpoint out of the capture;
// the gofast ingest then validates each by decoding it under the build's constants.
func sbsdBodyOf(body string) string {
	if body == "" || !strings.Contains(body, "body") || strings.Contains(body, "sensor_data") {
		return ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &m) != nil || len(m) != 1 {
		return ""
	}
	raw, ok := m["body"]
	if !ok {
		return ""
	}
	var inner string
	if json.Unmarshal(raw, &inner) != nil || len(inner) < 100 {
		return ""
	}
	return inner
}

func (c *collector) addPost(path, sd string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seenPost[sd] {
		return
	}
	c.seenPost[sd] = true
	c.posts = append(c.posts, sd)
	c.postPaths[path]++
	fmt.Printf("  [post %d] %dB to %s  head=%s\n", len(c.posts), len(sd), path, head(sd, 24))
}

func (c *collector) addSbsdPost(path, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seenSbsd[body] {
		return
	}
	c.seenSbsd[body] = true
	c.sbsdPosts = append(c.sbsdPosts, body)
	c.sbsdPostPaths[path]++
	fmt.Printf("  [sbsd post %d] %dB to %s  head=%s\n", len(c.sbsdPosts), len(body), path, head(body, 24))
}

func (c *collector) addScript(path, fullURL, body string, akamai bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(body) > len(c.scriptsByPath[path]) {
		first := c.scriptsByPath[path] == ""
		c.scriptsByPath[path] = body
		c.scriptURL[path] = fullURL
		c.scriptAkamai[path] = akamai
		if first {
			fmt.Printf("  [script] %dB at %s  akamai=%v\n", len(body), path, akamai)
		}
	}
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// fetchResponseBody / fetchPostData run a single raw CDP command on the chromedp context (v0.23 generics API).
func fetchResponseBody(ctx context.Context, id network.RequestID) (string, error) {
	r, err := chromedp.Call(ctx, network.GetResponseBody, network.GetResponseBodyParams{RequestID: id})
	return string(r.Body), err
}

func fetchPostData(ctx context.Context, id network.RequestID) (string, error) {
	r, err := chromedp.Call(ctx, network.GetRequestPostData, network.GetRequestPostDataParams{RequestID: id})
	return string(r.PostData), err
}

// abckState reads the _abck cookie's ~<state>~ field. "0" means cleared; "none" if the cookie is absent.
func abckState(ctx context.Context) string {
	s, _ := chromedp.Run(ctx, chromedp.Evaluate[string](
		`(function(){var m=document.cookie.match(/_abck=([^;]+)/);if(!m)return'none';`+
			`var p=decodeURIComponent(m[1]).split('~');return p.length>1?p[1]:'?';})()`))
	return s
}

func main() {
	var (
		pageURL = flag.String("url", "https://www.zalando.pl/", "page to open and browse until _abck clears")
		out     = flag.String("out", "capture.json", "capture file to write when _abck clears")
		after   = flag.Duration("after", 6*time.Second, "keep capturing this long after _abck clears, to grab post-clear sensors")
		timeout = flag.Duration("timeout", 10*time.Minute, "give up if _abck has not cleared within this long")
		writeAnyway = flag.Bool("write-uncleared", false, "on timeout, still write what was captured (cleared:false) for inspection")
	)
	flag.Parse()

	fmt.Printf("capturelive: opening %s\n", *pageURL)
	fmt.Println("  Chrome will launch headful with navigator.webdriver hidden.")
	fmt.Println("  >>> BROWSE and MOVE THE MOUSE until _abck clears (state 0). Only real human behaviour clears it. <<<")

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", false),
		chromedp.Flag("enable-automation", false),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.WindowSize(1280, 900),
	)
	alloc, cancelA := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelA()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()

	// Ctrl-C writes whatever has been captured so far, so a long human session is never lost.
	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, os.Interrupt)

	col := newCollector()
	// Listen starts the browser/target if none yet and registers before we navigate, so no event is missed.
	if err := chromedp.Listen(ctx, func(ev any) {
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			u, err := url.Parse(e.Request.URL)
			if err != nil {
				return
			}
			col.mu.Lock()
			col.reqInfo[e.RequestID] = reqMeta{u: u, method: e.Request.Method}
			col.mu.Unlock()
			if e.Request.Method != "POST" {
				return
			}
			// Fast path: the body may already be inline as post-data entries.
			var inline strings.Builder
			for _, pd := range e.Request.PostDataEntries {
				inline.Write(pd.Bytes)
			}
			if sd := sensorDataOf(inline.String()); sd != "" {
				col.addPost(u.Path, sd)
			} else if sb := sbsdBodyOf(inline.String()); sb != "" {
				col.addSbsdPost(u.Path, sb)
			} else if e.Request.HasPostData {
				id, path := e.RequestID, u.Path
				go func() {
					if b, err := fetchPostData(ctx, id); err == nil {
						if sd := sensorDataOf(b); sd != "" {
							col.addPost(path, sd)
						} else if sb := sbsdBodyOf(b); sb != "" {
							col.addSbsdPost(path, sb)
						}
					}
				}()
			}
		case *network.EventResponseReceived:
			col.mu.Lock()
			if m, ok := col.reqInfo[e.RequestID]; ok {
				m.mime = e.Response.MimeType
				col.reqInfo[e.RequestID] = m
			}
			col.mu.Unlock()
		case *network.EventLoadingFinished:
			col.mu.Lock()
			meta, ok := col.reqInfo[e.RequestID]
			col.mu.Unlock()
			if !ok || meta.method != "GET" || !strings.Contains(meta.mime, "script") && !strings.Contains(meta.mime, "javascript") {
				return
			}
			id := e.RequestID
			go func() {
				body, err := fetchResponseBody(ctx, id)
				if err != nil || len(body) < 50000 {
					return
				}
				// Keep every large JS GET keyed by path: the _abck sensor script looks Akamai; the SBSD script
				// does not (no bmak/sensor_data) and is picked out later by its scope path. Unrelated large
				// bundles are held but never selected.
				col.addScript(meta.u.Path, meta.u.String(), body, looksLikeAkamai(body))
			}()
		}
	}); err != nil {
		fmt.Println("listen error:", err)
		os.Exit(1)
	}

	if _, err := chromedp.Call(ctx, network.Enable, network.EnableParams{}); err != nil {
		fmt.Println("network enable error:", err)
		os.Exit(1)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(*pageURL)); err != nil {
		fmt.Println("navigate error:", err)
		os.Exit(1)
	}

	deadline := time.Now().Add(*timeout)
	var clearedAt time.Time
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	interrupted := false

	for {
		select {
		case <-sigc:
			fmt.Println("\ninterrupted — writing what was captured so far")
			interrupted = true
		case <-ticker.C:
		case <-ctx.Done():
			fmt.Println("browser closed — writing what was captured so far")
			interrupted = true
		}

		st := abckState(ctx)
		if !interrupted {
			col.mu.Lock()
			np, haveScript, nsb := len(col.posts), len(col.scriptsByPath) > 0, len(col.sbsdPosts)
			col.mu.Unlock()
			fmt.Printf("_abck=%s  posts=%d  script=%v  sbsdPosts=%d\n", st, np, haveScript, nsb)
		}

		if st == "0" && clearedAt.IsZero() {
			clearedAt = time.Now()
			fmt.Printf("CLEARED (_abck ~0~). Capturing %s more for post-clear sensors...\n", *after)
		}

		done := interrupted ||
			(!clearedAt.IsZero() && time.Since(clearedAt) >= *after) ||
			time.Now().After(deadline)
		if !done {
			continue
		}

		cleared := !clearedAt.IsZero()
		if !cleared && !interrupted {
			fmt.Printf("timed out after %s without clearing (_abck=%s)\n", *timeout, st)
			if !*writeAnyway {
				fmt.Println("not writing an uncleared capture (pass -write-uncleared to keep it for inspection)")
				os.Exit(2)
			}
		}
		if err := writeCapture(*out, *pageURL, st, cleared, col); err != nil {
			fmt.Println("write error:", err)
			os.Exit(1)
		}
		return
	}
}

// writeCapture picks the delivery script whose path the sensors were posted to and writes the capture JSON.
func writeCapture(out, pageURL, abckFinal string, cleared bool, col *collector) error {
	col.mu.Lock()
	defer col.mu.Unlock()

	// Scope path = the path most sensors were posted to; on Akamai the script is GETted from that same path.
	scope := ""
	best := -1
	for p, n := range col.postPaths {
		if n > best {
			best, scope = n, p
		}
	}
	script := col.scriptsByPath[scope]
	scriptURL := col.scriptURL[scope]
	if script == "" || !col.scriptAkamai[scope] {
		// Fall back to the single largest _abck sensor script seen on any path (never an SBSD/other bundle).
		for p, b := range col.scriptsByPath {
			if col.scriptAkamai[p] && len(b) > len(script) {
				script, scriptURL, scope = b, col.scriptURL[p], p
			}
		}
	}

	// SBSD scope = the path most {"body":...} posts landed on; the large JS GETted from that same path is the
	// SBSD delivery script (selected by path, since it carries no bmak/sensor_data to recognise by content).
	sbsdScope := ""
	best = -1
	for p, n := range col.sbsdPostPaths {
		if n > best {
			best, sbsdScope = n, p
		}
	}
	sbsdScript := col.scriptsByPath[sbsdScope]
	sbsdScriptURL := col.scriptURL[sbsdScope]
	sbsdPosts := append([]string(nil), col.sbsdPosts...)

	posts := append([]string(nil), col.posts...)
	c := capture{
		PageURL:       pageURL,
		ScriptURL:     scriptURL,
		Script:        script,
		ScopePath:     scope,
		Posts:         posts,
		Cleared:       cleared,
		AbckFinal:     abckFinal,
		SbsdScriptURL: sbsdScriptURL,
		SbsdScript:    sbsdScript,
		SbsdScopePath: sbsdScope,
		SbsdPosts:     sbsdPosts,
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s: cleared=%v abckFinal=%s posts=%d scriptBytes=%d scope=%s | sbsdPosts=%d sbsdScriptBytes=%d sbsdScope=%s\n",
		out, cleared, abckFinal, len(posts), len(script), scope, len(sbsdPosts), len(sbsdScript), sbsdScope)
	if script == "" {
		fmt.Println("  WARNING: no delivery script captured — the ingest needs it to read the transpose key. Re-run and reload the page.")
	}
	if len(posts) == 0 {
		fmt.Println("  WARNING: no sensor_data posts captured.")
	}
	if len(sbsdPosts) == 0 {
		fmt.Println("  note: no SBSD {\"body\":...} posts seen (page may run no SBSD, or it did not post yet).")
	} else if sbsdScript == "" {
		fmt.Println("  WARNING: SBSD posts captured but no SBSD script — the sbsd ingest needs it for the build id/seed. Reload the page.")
	}
	return nil
}
