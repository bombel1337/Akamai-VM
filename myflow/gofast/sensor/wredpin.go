package sensor

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	tlsprofiles "github.com/bogdanfinn/tls-client/profiles"
)

// wredpin.go makes the sandbox run the CALLER'S script bytes instead of whatever akamai serves it.
//
// wred has no script override for akamai: `solve` loads the page and fetches the sensor script itself
// (describe.json carries only a prelude), and akamai serves a different version per fetch — 3 solves of 3
// landed on another version on 2026-10-13 (runs\pin-2). What wred does take is a `proxy`.
//
// A TLS man-in-the-middle is out: wred's HTTP stack (wreq on BoringSSL) trusts only its baked-in webpki
// roots and ignores SSL_CERT_FILE — tried, "tls: unknown certificate authority". So the sandbox loads the
// page over plain http:// through a local proxy instead. The proxy fetches the page from the origin over
// https with a Chrome TLS fingerprint (a Go or curl handshake gets a 403 halt from this edge), answers
// the script path with the pinned bytes, and keeps the jar working on an http origin by dropping `Secure`
// from Set-Cookie and pointing same-host redirects back at http. Any CONNECT (an absolute https:// link)
// is tunnelled untouched, so it reaches the origin with wred's own handshake — and if the script itself is
// fetched that way the pin is missed, which WredDelivery.Pinned reports.
//
// Good for what the sandbox does here — reading constants off payloads it builds with post:false — and not
// for a solve whose _abck matters (the page sees location.protocol "http:").

// ScriptPin is the script the sandbox must run: Source is answered for any request to URL's host and path
// (the query is ignored — the page may cache-bust it).
type ScriptPin struct {
	URL    string
	Source string
}

// pinUpstream fetches one request from the origin. A variable so tests can stand in for the network.
type pinUpstream func(method, rawURL string, header http.Header, body []byte) (status int, respHeader http.Header, respBody []byte, err error)

// pinProxy is one solve's proxy. hits counts the requests answered with the pinned bytes.
type pinProxy struct {
	ln       net.Listener
	host     string // lower-case, no port
	path     string
	body     []byte
	hits     atomic.Int32
	upstream pinUpstream
}

// startPinProxy listens on loopback and serves pin.Source for pin.URL. The caller must Close it.
func startPinProxy(pin ScriptPin, upstream pinUpstream) (*pinProxy, error) {
	u, err := url.Parse(pin.URL)
	if err != nil || u.Host == "" || u.Path == "" {
		return nil, fmt.Errorf("script pin: unusable script url %q", pin.URL)
	}
	if upstream == nil {
		if upstream, err = chromeUpstream(); err != nil {
			return nil, fmt.Errorf("script pin: %w", err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &pinProxy{ln: ln, host: strings.ToLower(u.Hostname()), path: u.Path, body: []byte(pin.Source), upstream: upstream}
	go p.acceptLoop()
	return p, nil
}

// URL is the proxy address handed to wred's `proxy` config.
func (p *pinProxy) URL() string { return "http://" + p.ln.Addr().String() }

func (p *pinProxy) Close() { _ = p.ln.Close() }

// Hits is how many times the sandbox fetched the pinned script.
func (p *pinProxy) Hits() int { return int(p.hits.Load()) }

func (p *pinProxy) acceptLoop() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.serveClient(c)
	}
}

// serveClient answers absolute-URL proxy requests on one connection, or tunnels a CONNECT untouched.
func (p *pinProxy) serveClient(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		if req.Method == http.MethodConnect {
			p.tunnel(c, br, req.URL.Host)
			return
		}
		resp := p.answer(req)
		err = resp.Write(c)
		if err != nil || req.Close {
			return
		}
	}
}

// tunnel splices a CONNECT through to its target.
func (p *pinProxy) tunnel(c net.Conn, br *bufio.Reader, hostport string) {
	up, err := net.DialTimeout("tcp", hostport, 20*time.Second)
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	defer up.Close()
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, br); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	<-done
}

// answer serves the pinned script, or fetches the request from the origin over https.
func (p *pinProxy) answer(req *http.Request) *http.Response {
	host := strings.ToLower(req.URL.Hostname())
	if host == "" {
		host = strings.ToLower(req.Host)
	}
	var reqBody []byte
	if req.Body != nil {
		reqBody, _ = io.ReadAll(req.Body)
	}
	if req.Method == http.MethodGet && host == p.host && req.URL.Path == p.path {
		n := p.hits.Add(1)
		fmt.Fprintf(os.Stderr, "gofast pin: served the caller's script for %s%s (%d bytes, fetch %d)\n", host, p.path, len(p.body), n)
		return pinResponse(req, http.StatusOK, http.Header{
			"Content-Type":  {"text/javascript"},
			"Cache-Control": {"no-cache, no-store"},
		}, p.body)
	}

	target := *req.URL
	target.Scheme, target.Host = "https", req.URL.Host
	if target.Host == "" {
		target.Host = req.Host
	}
	header := req.Header.Clone()
	for _, h := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authorization", "Te", "Trailer", "Upgrade",
		"Upgrade-Insecure-Requests", "Accept-Encoding"} { // the client negotiates and undoes compression itself
		header.Del(h)
	}
	for _, h := range []string{"Origin", "Referer"} { // the origin is https; say so
		if v := header.Get(h); v != "" {
			header.Set(h, strings.Replace(v, "http://"+req.URL.Host, "https://"+req.URL.Host, 1))
		}
	}
	status, rh, rb, err := p.upstream(req.Method, target.String(), header, reqBody)
	if err != nil {
		return pinResponse(req, http.StatusBadGateway, http.Header{"Content-Type": {"text/plain"}}, []byte("gofast pin: upstream: "+err.Error()))
	}
	for _, h := range []string{"Connection", "Keep-Alive", "Transfer-Encoding", "Content-Length", "Content-Encoding",
		"Alt-Svc", "Strict-Transport-Security"} {
		rh.Del(h)
	}
	if cs := rh.Values("Set-Cookie"); len(cs) > 0 {
		rh.Del("Set-Cookie")
		for _, c := range cs {
			rh.Add("Set-Cookie", insecureCookie(c))
		}
	}
	if loc := rh.Get("Location"); strings.HasPrefix(loc, "https://"+target.Host) {
		rh.Set("Location", "http://"+strings.TrimPrefix(loc, "https://"))
	}
	return pinResponse(req, status, rh, rb)
}

var cookieSecureAttr = regexp.MustCompile(`(?i);\s*(secure|samesite=none|partitioned)\s*(;|$)`)

// insecureCookie drops the attributes an http origin's jar would refuse the cookie for.
func insecureCookie(c string) string {
	for {
		out := cookieSecureAttr.ReplaceAllString(c, "$2")
		if out == c {
			return out
		}
		c = out
	}
}

func pinResponse(req *http.Request, status int, h http.Header, body []byte) *http.Response {
	return &http.Response{
		StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		ProtoMajor: 1, ProtoMinor: 1, Header: h,
		ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body)), Request: req,
	}
}

// chromeUpstream is the production upstream: a Chrome TLS fingerprint, no redirects followed (the sandbox
// follows them), no jar (the sandbox's own cookies ride in the Cookie header).
func chromeUpstream() (pinUpstream, error) {
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(),
		tls_client.WithTimeoutSeconds(60),
		tls_client.WithClientProfile(tlsprofiles.Chrome_157),
		tls_client.WithRandomTLSExtensionOrder(),
		tls_client.WithNotFollowRedirects(),
	)
	if err != nil {
		return nil, fmt.Errorf("tls client: %w", err)
	}
	return func(method, rawURL string, header http.Header, body []byte) (int, http.Header, []byte, error) {
		var rd io.Reader
		if len(body) > 0 {
			rd = bytes.NewReader(body)
		}
		r, err := fhttp.NewRequest(method, rawURL, rd)
		if err != nil {
			return 0, nil, nil, err
		}
		for k, vs := range header {
			for _, v := range vs {
				r.Header.Add(k, v)
			}
		}
		resp, err := c.Do(r)
		if err != nil {
			return 0, nil, nil, err
		}
		defer resp.Body.Close()
		rb, err := io.ReadAll(resp.Body)
		if err != nil {
			return 0, nil, nil, err
		}
		return resp.StatusCode, http.Header(resp.Header), rb, nil
	}, nil
}
