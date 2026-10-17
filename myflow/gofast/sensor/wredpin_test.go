package sensor

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

// TestPinProxyServesPinnedAndForwardsRest: through the proxy, the pinned path answers the pinned bytes (any
// query) and every other request goes to the origin over https, with the jar kept working on http.
func TestPinProxyServesPinnedAndForwardsRest(t *testing.T) {
	var gotURL string
	var gotHeader http.Header
	up := func(method, rawURL string, h http.Header, body []byte) (int, http.Header, []byte, error) {
		gotURL, gotHeader = rawURL, h
		return 302, http.Header{
			"Set-Cookie": {"bm_sz=x; Domain=.example.test; Path=/; Secure; SameSite=None", "_abck=y; Secure"},
			"Location":   {"https://example.test/next"},
		}, []byte("origin"), nil
	}
	p, err := startPinProxy(ScriptPin{URL: "https://example.test/akam/script", Source: "PINNED"}, up)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	client := &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyURL(mustURL(p.URL()))},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	resp, err := client.Get("http://example.test/akam/script?v=123")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "PINNED" || p.Hits() != 1 {
		t.Errorf("pinned url answered %q, hits %d", b, p.Hits())
	}

	req, _ := http.NewRequest("GET", "http://example.test/login?a=1", nil)
	req.Header.Set("Cookie", "a=1")
	req.Header.Set("Referer", "http://example.test/")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if gotURL != "https://example.test/login?a=1" || gotHeader.Get("Cookie") != "a=1" || gotHeader.Get("Referer") != "https://example.test/" {
		t.Errorf("forwarded as %s with %v", gotURL, gotHeader)
	}
	if string(b) != "origin" || resp.StatusCode != 302 || resp.Header.Get("Location") != "http://example.test/next" {
		t.Errorf("relayed %d %q location %q", resp.StatusCode, b, resp.Header.Get("Location"))
	}
	want := []string{"bm_sz=x; Domain=.example.test; Path=/", "_abck=y"}
	if got := resp.Header.Values("Set-Cookie"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("set-cookie %q, want %q", got, want)
	}
}

// TestPinProxyTunnelsConnect: a CONNECT is spliced through untouched (wred's own TLS reaches the target).
func TestPinProxyTunnelsConnect(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		c, err := target.Accept()
		if err == nil {
			_, _ = io.Copy(c, c) // echo
			c.Close()
		}
	}()
	p, err := startPinProxy(ScriptPin{URL: "https://example.test/s.js", Source: "PINNED"}, func(string, string, http.Header, []byte) (int, http.Header, []byte, error) {
		t.Error("a tunnel must not reach the upstream client")
		return 0, nil, nil, fmt.Errorf("no")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c, err := net.Dial("tcp", p.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %[1]s\r\n\r\n", target.Addr())
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("connect: %v %v", resp, err)
	}
	fmt.Fprint(c, "ping\n")
	if line, _ := br.ReadString('\n'); line != "ping\n" {
		t.Errorf("tunnel echoed %q", line)
	}
}

// TestWredRunsPinnedScript is the live check: pin a script version akamai no longer serves and the sandbox
// must report THAT version's section0. Needs wred and the network.
//
//	WREDPIN_PAGE=<page url> WREDPIN_SCRIPT_URL=<script url> WREDPIN_FIXTURE=captures/sandbox/<x>.json \
//	  go test ./sensor -run TestWredRunsPinnedScript -v -count=1
func TestWredRunsPinnedScript(t *testing.T) {
	page, scriptURL, fixture := os.Getenv("WREDPIN_PAGE"), os.Getenv("WREDPIN_SCRIPT_URL"), os.Getenv("WREDPIN_FIXTURE")
	if page == "" || scriptURL == "" || fixture == "" {
		t.Skip("set WREDPIN_PAGE, WREDPIN_SCRIPT_URL and WREDPIN_FIXTURE")
	}
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Script   string `json:"script"`
		Section0 string `json:"section0"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	got, err := SolveDeliveryViaWredPinned(page, "", &ScriptPin{URL: scriptURL, Source: fx.Script})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("pinned=%v section0=%s key=%d", got.Pinned, got.Data.Ver, got.Data.Key)
	if !got.Pinned {
		t.Fatal("the page never requested the pinned url")
	}
	if got.Data.Ver != fx.Section0 {
		t.Fatalf("sandbox ran section0 %s, pinned %s", got.Data.Ver, fx.Section0)
	}
}

func mustURL(s string) *url.URL {
	u, _ := url.Parse(s)
	return u
}
