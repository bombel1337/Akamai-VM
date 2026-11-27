package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// TestFlowLogAndTotals (Plan v3 S0): --log keeps the whole printout, and flow totals count the www SBSD
// verdicts (accepted/judged) and the sessions where grid_clone fell back.
func TestFlowLogAndTotals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.log")
	stop, err := flowTeeStdout(path)
	if err != nil {
		t.Fatal(err)
	}
	ss := []*clearSession{
		{flow: true, idx: 1, origins: map[string]int{"ours/sbsd-ours": 1}, sbsdWWW: "3", clone: 5, posts: []string{"0"}, clearedAt: 1},
		{flow: true, idx: 2, origins: map[string]int{"ours/sbsd-ours": 1}, sbsdWWW: "2", fallback: 1},
		{flow: true, idx: 3, origins: map[string]int{"ours/sbsd-ours": 1}, sbsdWWW: "-"},
	}
	printSessions("flow 1", ss[:1], false)
	printClearTotals(ss)
	stop()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, want := range []string{"www-sbsd=REFUSED clone=#4", "sbsd ok", "fallback",
		fmt.Sprintf("%-18s %8d %8d %8d %10d %12d %8d %8s %8d", "ours/sbsd-ours", 3, 1, 1, 0, 0, 0, "1/2", 1)} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

// TestFlowProxyPool (Plan v4 step 0): lines go round robin as before, a dead line is never handed out again, and
// with --parallel no two flows in flight share a line.
func TestFlowProxyPool(t *testing.T) {
	p := &flowProxyPool{urls: []string{"a", "b", "c", "d"}, dead: map[int]bool{}}
	i0, u0 := p.take()
	i1, _ := p.take()
	if i0 != 0 || u0 != "a" || i1 != 1 {
		t.Fatalf("round robin: got %d %q, %d", i0, u0, i1)
	}
	p.kill(i1)
	p.release(i0)
	if i, _ := p.take(); i != 2 {
		t.Errorf("after line 1 died the next is 2, got %d", i)
	}
	if i, _ := p.take(); i != 3 {
		t.Errorf("then 3, got %d", i)
	}
	if i, _ := p.take(); i != 0 {
		t.Errorf("then wrap to 0 (1 is dead), got %d", i)
	}
	for _, i := range []int{0, 2, 3} {
		p.kill(i)
	}
	if i, _ := p.take(); i != -1 {
		t.Errorf("all dead: got %d, want -1", i)
	}

	// 4 workers over 6 lines, 200 takes: a line is never held twice at once.
	q := &flowProxyPool{urls: make([]string, 6), dead: map[int]bool{}}
	var mu sync.Mutex
	held := map[int]bool{}
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 50; k++ {
				i, _ := q.take()
				mu.Lock()
				if held[i] {
					t.Errorf("line %d handed to two flows at once", i)
				}
				held[i] = true
				mu.Unlock()
				mu.Lock()
				delete(held, i)
				mu.Unlock()
				q.release(i)
			}
		}()
	}
	wg.Wait()
}

func TestFlowHeadersOrder(t *testing.T) {
	h := flowHeaders("content-length", "", "user-agent", "UA", "x-xsrf-token", "", "cookie", "", "priority", "u=1, i")
	if got, want := h[http.HeaderOrderKey], []string{"content-length", "user-agent", "x-xsrf-token", "cookie", "priority"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if _, ok := h["cookie"]; ok {
		t.Error("an empty cookie must only fix the position; the jar fills it in")
	}
	if v, ok := h["x-xsrf-token"]; !ok || v[0] != "" {
		t.Error("an empty x-xsrf-token is sent as captured (the lookup carries it empty)")
	}
}

func TestFlowCookieValid(t *testing.T) {
	cases := []struct {
		abck  string
		count int
		want  bool
	}{
		{"AAA~-1~YAAQ~-1~-1~-1", 5, false},
		{"AAA~0~YAAQ~-1~-1~-1", 0, true},
		{"AAA~2~YAAQ~-1~-1~-1", 1, false},
		{"AAA~2~YAAQ~-1~-1~-1", 2, true},
	}
	for _, c := range cases {
		if got := flowCookieValid(c.abck, c.count); got != c.want {
			t.Errorf("flowCookieValid(%q, %d) = %v, want %v", c.abck, c.count, got, c.want)
		}
	}
}

func TestFlowParsePage(t *testing.T) {
	page := []byte(`<html><script src="https://www.zalando.pl/akam/13/173e94a5" defer></script>
<script type="text/javascript"  src="/CgPQj9zYywH3/6Yn_ZT/LKoNlL/LihEDXwrOYVtkmr3/VCFqBwNIMAE/cWd/IOUgQa3A"></script>
<script src="/CgPQj9zYywH3/6Yn_ZT/LKoNlL/DmhEDXEcOY/LCNvBwNIMAE/XER/pJ1tMbwoT?v=e4097c72-f9a5-88c9-56"></script>
{"model":{"flowId":"+iT8NPrfdB+tVrue"}}</html>`)
	if p, ok := flowParseSensor(page); !ok || p != "/CgPQj9zYywH3/6Yn_ZT/LKoNlL/LihEDXwrOYVtkmr3/VCFqBwNIMAE/cWd/IOUgQa3A" {
		t.Errorf("sensor path = %q, %v", p, ok)
	}
	if p, v, ok := flowParseSbsd(page); !ok || p != "/CgPQj9zYywH3/6Yn_ZT/LKoNlL/DmhEDXEcOY/LCNvBwNIMAE/XER/pJ1tMbwoT" || v != "e4097c72-f9a5-88c9-56" {
		t.Errorf("sbsd = %q %q %v", p, v, ok)
	}
	if px := flowParsePixel(page); px != "https://www.zalando.pl/akam/13/173e94a5" {
		t.Errorf("pixel = %q", px)
	}
	if id, err := flowExtractFlowID(page); err != nil || id != "+iT8NPrfdB+tVrue" {
		t.Errorf("flowId = %q, %v", id, err)
	}
	if _, ok := flowParseChallenge(page); ok {
		t.Error("a normal page is not a challenge")
	}
	ch := []byte(`<div id="sec-if-cpt-container"></div><script src="/a/b?v=uuid-1&amp;t=12345"></script>`)
	if c, ok := flowParseChallenge(ch); !ok || c.path != "/a/b" || c.v != "uuid-1" || c.t != "12345" {
		t.Errorf("challenge = %+v, %v", c, ok)
	}
}

func TestFlowRequestIDPlus(t *testing.T) {
	in := "https://accounts.zalando.com/authenticate?request_id=ER+zXs:abc&x=a+b"
	want := "https://accounts.zalando.com/authenticate?request_id=ER%2BzXs:abc&x=a+b"
	if got := flowPreserveRequestIDPlus(in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	ref := flowEncodeReferer("https://accounts.zalando.com/authenticate?redirect_uri=https://www.zalando.pl/sso/callback&request_id=+iT8:850")
	if want := "https://accounts.zalando.com/authenticate?redirect_uri=https%3A%2F%2Fwww.zalando.pl%2Fsso%2Fcallback&request_id=+iT8%3A850"; ref != want {
		t.Errorf("referer %q, want %q", ref, want)
	}
}

// TestFlowPixelProviderNeedsHyperKey pins the startup-time refusal: --pixel-provider hyper (and alt)
// without HYPER_API_KEY in the environment must fail before any flow runs, so the A/B does not silently
// treat an unreachable Hyper API as "the hyper arm answered". flow_pixel.go's postPixel has its own
// late check, but this gate stops the run earlier (before even the server /healthz probe), the same way
// --sensor bypass without BYPASS_API_KEY does.
func TestFlowPixelProviderNeedsHyperKey(t *testing.T) {
	t.Chdir(t.TempDir())  // no .env in cwd or ./akm
	t.Setenv("HYPER_API_KEY", "")
	t.Setenv("AKM_REMOTE", "")
	t.Setenv("AKM_KEY", "")
	t.Setenv("BYPASS_API_KEY", "")
	err := runFlow([]string{"--pixel-provider", "hyper"})
	if err == nil || !strings.Contains(err.Error(), "HYPER_API_KEY") {
		t.Fatalf("--pixel-provider hyper without HYPER_API_KEY: want HYPER_API_KEY error, got %v", err)
	}
	err = runFlow([]string{"--pixel-provider", "alt"})
	if err == nil || !strings.Contains(err.Error(), "HYPER_API_KEY") {
		t.Fatalf("--pixel-provider alt without HYPER_API_KEY: want HYPER_API_KEY error, got %v", err)
	}
	// Sanity: a rejected VALUE is a different error, and an unknown value should not say HYPER_API_KEY.
	err = runFlow([]string{"--pixel-provider", "nope"})
	if err == nil || strings.Contains(err.Error(), "HYPER_API_KEY") {
		t.Fatalf("--pixel-provider nope: want a value error, got %v", err)
	}
}

// TestFlowSensorHyperValidation pins the hyper arms' startup gates: --sensor hyper / --sbsd hyper need
// HYPER_API_KEY (like --pixel-provider hyper) but, unlike bypass, need NO bypass key — a hyper arm's
// counterpart under alternation is ours, never bypass. The full-provider ours-vs-Hyper A/B is
// `--sensor hyper --sbsd hyper --alternate --alternate-sbsd`.
func TestFlowSensorHyperValidation(t *testing.T) {
	t.Chdir(t.TempDir()) // no .env in cwd or ./akm
	t.Setenv("AKM_REMOTE", "")
	t.Setenv("AKM_KEY", "")
	t.Setenv("BYPASS_API_KEY", "")

	// --sensor hyper (or --sbsd hyper) without HYPER_API_KEY must refuse before any flow runs.
	t.Setenv("HYPER_API_KEY", "")
	err := runFlow([]string{"--sensor", "hyper", "--flows", "1"})
	if err == nil || !strings.Contains(err.Error(), "HYPER_API_KEY") {
		t.Fatalf("--sensor hyper without HYPER_API_KEY: want HYPER_API_KEY error, got %v", err)
	}
	err = runFlow([]string{"--sbsd", "hyper", "--flows", "1"})
	if err == nil || !strings.Contains(err.Error(), "HYPER_API_KEY") {
		t.Fatalf("--sbsd hyper without HYPER_API_KEY: want HYPER_API_KEY error, got %v", err)
	}

	// With the key set, the full-provider ours-vs-Hyper A/B must NOT demand a bypass key (counterpart is ours).
	t.Setenv("HYPER_API_KEY", "k")
	err = runFlow([]string{"--sensor", "hyper", "--sbsd", "hyper", "--alternate", "--alternate-sbsd", "--flows", "2", "--gofast", "http://127.0.0.1:1"})
	if err != nil && strings.Contains(err.Error(), "bypass.fast is used but no key") {
		t.Fatalf("full-provider ours-vs-Hyper A/B must not need a bypass key, got %v", err)
	}

	// A bogus sbsd value is still rejected.
	err = runFlow([]string{"--sbsd", "nope"})
	if err == nil || !strings.Contains(err.Error(), "--sbsd") {
		t.Fatalf("--sbsd nope: want an --sbsd value error, got %v", err)
	}
}

// TestFlowPixelPostURL pins the Akamai-documented rewrite: /akam/13/<id> -> /akam/13/pixel_<id>.
func TestFlowPixelPostURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://www.zalando.pl/akam/13/173e97df", "https://www.zalando.pl/akam/13/pixel_173e97df"},
		{"https://accounts.zalando.com/akam/13/c3e3552", "https://accounts.zalando.com/akam/13/pixel_c3e3552"},
		{"", ""},
		{"https://www.zalando.pl/akam/13/", ""},
	}
	for _, c := range cases {
		if got := flowPixelPostURL(c.in); got != c.want {
			t.Errorf("flowPixelPostURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFlowParsePixelScriptVar pins the dynamic-var parse against the live 2026-11-18 capture:
// `g=_[134]` on www, `g=_[196]` on accounts (browser12listopadflow.har pixel scripts).
func TestFlowParsePixelScriptVar(t *testing.T) {
	if got := flowParsePixelScriptVar("var a=0,g=_[134],p=_[3],O=_[37];"); got != "134" {
		t.Errorf("www sample: got %q, want %q", got, "134")
	}
	if got := flowParsePixelScriptVar("g=_[196],p=_[2];"); got != "196" {
		t.Errorf("accounts sample: got %q, want %q", got, "196")
	}
	if got := flowParsePixelScriptVar("no match here"); got != "" {
		t.Errorf("no match: got %q, want \"\"", got)
	}
}

// TestFlowParsePixelHTMLVar pins the page-HTML parse Hyper's /pixel takes as htmlVar.
func TestFlowParsePixelHTMLVar(t *testing.T) {
	page := []byte(`<script>window.bazadebezolkohpepadr="1700894322"</script>`)
	if got := flowParsePixelHTMLVar(page); got != "1700894322" {
		t.Errorf("got %q, want %q", got, "1700894322")
	}
	if got := flowParsePixelHTMLVar([]byte("no pixel var here")); got != "" {
		t.Errorf("no match: got %q, want \"\"", got)
	}
}
