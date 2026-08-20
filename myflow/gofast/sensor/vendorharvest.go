package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// vendorharvest.go drives wred to make Akamai's own script build sensors for a delivery, decodes them,
// measures which fields the script varies per post and which it holds constant, and writes a fixture.
//
// The fixture is the reference the conformance tests score against, so this is how a NEW delivery (or a
// differently-driven session) becomes testable offline.

// HarvestOptions controls one vendor run.
type HarvestOptions struct {
	PageURL   string
	UserAgent string
	Rounds    int
	// Post submits the payloads to the collection endpoint. With Post=false the script still runs and
	// builds them, but nothing is sent — that is the default and it answers most questions.
	Post bool
	// Behaviour drives a pointer/click/key stream into the page. Needed to calibrate the per-post
	// counters, which are meaningless from an idle run.
	Behaviour bool
	// Typed is what the visitor types into the page's first text field.
	Typed   string
	WaitMs  int
	Profile string
	Timeout time.Duration
}

// HarvestResult is what one run produced.
type HarvestResult struct {
	Fixture *VendorFixture
	// Abck is the cookie after the run; only meaningful when Post was true.
	Abck string
	// Cleared reports whether Abck reached ~0~.
	Cleared bool
	// Endpoint is where the script posted.
	Endpoint string
}

type solveReply struct {
	URL      string          `json:"url"`
	Endpoint string          `json:"endpoint"`
	Payload  string          `json:"payload"`
	Posts    []solvePost     `json:"posts"`
	Cookies  json.RawMessage `json:"cookies"`
}

type solvePost struct {
	URL     string `json:"url"`
	Status  int    `json:"status"`
	Bytes   int    `json:"bytes"`
	Live    bool   `json:"live"`
	Payload string `json:"payload"`
}

var abckRe = regexp.MustCompile(`_abck=([^;]+)`)

// HarvestVendor runs the vendor script through wred and builds a fixture from what it produced.
func HarvestVendor(opts HarvestOptions) (*HarvestResult, error) {
	if opts.PageURL == "" {
		return nil, fmt.Errorf("harvest: PageURL is required")
	}
	if opts.Rounds <= 0 {
		opts.Rounds = 3
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}

	w, err := OpenWred()
	if err != nil {
		return nil, err
	}
	defer w.Close()

	cfg := map[string]any{
		"page_url":      opts.PageURL,
		"keep_payloads": true,
		"rounds":        opts.Rounds,
		"behaviour":     opts.Behaviour,
		"live_xhr":      opts.Post,
	}
	if opts.UserAgent != "" {
		cfg["user_agent"] = opts.UserAgent
	}
	if opts.Typed != "" {
		cfg["typed"] = opts.Typed
	}
	if opts.WaitMs > 0 {
		cfg["wait_ms"] = opts.WaitMs
	}
	if opts.Profile != "" {
		cfg["profile"] = opts.Profile
	}

	session, err := w.Open("akamai", cfg)
	if err != nil {
		return nil, fmt.Errorf("harvest: %w (wred log: %s)", err, w.Stderr(8))
	}

	raw, err := w.Call("solve", map[string]any{
		"url": opts.PageURL, "rounds": opts.Rounds, "post": opts.Post,
	}, session, opts.Timeout)
	if err != nil {
		return nil, fmt.Errorf("harvest solve: %w (wred log: %s)", err, w.Stderr(12))
	}
	var reply solveReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, fmt.Errorf("harvest: parse solve reply: %w", err)
	}

	payloads := make([]string, 0, len(reply.Posts))
	statuses := make([]int, 0, len(reply.Posts))
	for _, p := range reply.Posts {
		if p.Payload != "" {
			payloads = append(payloads, p.Payload)
			statuses = append(statuses, p.Status)
		}
	}
	if len(payloads) == 0 {
		return nil, fmt.Errorf("harvest: the script built no payloads (wred log: %s)", w.Stderr(12))
	}

	abck := ""
	if ckRaw, cerr := w.Call("cookies", map[string]any{}, session, 30*time.Second); cerr == nil {
		var ck struct {
			Header string `json:"header"`
		}
		if json.Unmarshal(ckRaw, &ck) == nil {
			if m := abckRe.FindStringSubmatch(ck.Header); m != nil {
				abck = m[1]
			}
		}
	}

	fx, err := buildFixture(payloads, statuses, reply, abck, opts)
	if err != nil {
		return nil, err
	}
	return &HarvestResult{
		Fixture:  fx,
		Abck:     abck,
		Cleared:  abckStatus(abck) == "0",
		Endpoint: reply.Endpoint,
	}, nil
}

func abckStatus(abck string) string {
	parts := strings.Split(abck, "~")
	if len(parts) > 1 {
		return parts[1]
	}
	return ""
}

var vendorPrefixRe = regexp.MustCompile(`^(\d+;\d+;\d+;\d+;(\d+);)`)

// buildFixture decodes each payload and measures the field classes.
func buildFixture(payloads []string, statuses []int, reply solveReply, abck string, opts HarvestOptions) (*VendorFixture, error) {
	fx := &VendorFixture{
		Note: "Vendor session captured via proofofbots/web-re-toolkit wred (native-V8 browser surface). " +
			"Every payload was computed by the target's own script, not reimplemented.",
		CapturedAt: time.Now().UTC().Format("2006-01-02"),
		Cleared:    abckStatus(abck) == "0",
		AbckStatus: abckStatus(abck),
		Endpoint:   reply.Endpoint,
		Page:       reply.URL,
		Caveats: []string{
			"The device block reflects the sandbox profile used for this run, not necessarily the target device.",
			fmt.Sprintf("behaviour=%v typed=%q rounds=%d post=%v — per-post counter MAGNITUDES reflect this run.",
				opts.Behaviour, opts.Typed, opts.Rounds, opts.Post),
		},
	}

	seed := 0
	for i, sd := range payloads {
		m := vendorPrefixRe.FindStringSubmatch(sd)
		if m == nil {
			continue
		}
		cipherSeed, _ := strconv.Atoi(m[2])
		rest := strings.Split(sd[len(m[1]):], ";")
		if len(rest) < 3 {
			continue
		}
		sec0, meta := rest[0], rest[1]
		plain := decryptSub(strings.Join(rest[2:], ";"), cipherSeed)

		canon := ""
		if seed != 0 {
			if c := invTranspose(plain, ":", seed); json.Valid([]byte(c)) {
				canon = c
			}
		}
		if canon == "" {
			if s, c, ok := bruteTransposeSeedFor(plain, sec0); ok {
				seed, canon = s, c
			}
		}
		if canon == "" {
			continue // undecodable with the seed we have; skip rather than store something wrong
		}
		var top map[string]json.RawMessage
		_ = json.Unmarshal([]byte(canon), &top)

		f3 := 0
		if parts := strings.Split(m[1], ";"); len(parts) > 3 {
			f3, _ = strconv.Atoi(parts[3])
		}
		st := 0
		if i < len(statuses) {
			st = statuses[i]
		}
		fx.Posts = append(fx.Posts, VendorPost{
			Index: len(fx.Posts), Prefix: m[1], F3: f3, CipherSeed: cipherSeed,
			Section0: sec0, Meta: meta, Status: st, KeyCount: len(top),
			SensorData: sd, Canonical: canon,
		})
		if fx.Section0 == "" {
			fx.Section0 = sec0
		}
	}
	if len(fx.Posts) == 0 {
		return nil, fmt.Errorf("harvest: no payload could be decoded (transpose seed not found)")
	}
	fx.TransposeSeed = seed
	fx.FieldClass = measureFieldClasses(fx)
	return fx, nil
}

// measureFieldClasses diffs the fixture's own posts to decide which fields the script varies.
// Derived from the capture, never assumed — that is the whole point of holding a fixture.
func measureFieldClasses(fx *VendorFixture) FieldClasses {
	full := fx.FullPosts()
	var fc FieldClasses
	if len(full) < 2 {
		return fc
	}
	flats := make([]map[string]string, 0, len(full))
	for _, p := range full {
		f, err := FlattenGrid(p.Canonical)
		if err != nil {
			return fc
		}
		flats = append(flats, f)
	}
	keys := map[string]bool{}
	for _, f := range flats {
		for k := range f {
			keys[k] = true
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	for _, k := range sorted {
		same := true
		first := flats[0][k]
		for _, f := range flats[1:] {
			if f[k] != first {
				same = false
				break
			}
		}
		if same {
			fc.SessionConst = append(fc.SessionConst, k)
		} else {
			fc.PerPost = append(fc.PerPost, k)
		}
	}
	if first := fx.FirstPost(); first != nil {
		if ff, err := FlattenGrid(first.Canonical); err == nil {
			for _, k := range sorted {
				if _, ok := ff[k]; !ok {
					fc.OmittedOnFirstPost = append(fc.OmittedOnFirstPost, k)
				}
			}
		}
	}
	return fc
}

// SaveFixture writes a fixture into dir, named by its section0.
func SaveFixture(fx *VendorFixture, dir string) (string, error) {
	if dir == "" {
		dir = vendorDir()
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	name := strings.NewReplacer("/", "_", "+", "_", "=", "_").Replace(fx.Section0) + ".json"
	path := filepath.Join(dir, name)
	body, err := json.MarshalIndent(fx, "", " ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, append(body, '\n'), 0644)
}
