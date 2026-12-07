package sbsd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"gofast/sensor"
)

// builds.go remembers what was learned about each SBSD script BUILD, so that after one real body of a build has
// been seen (from a browser, or from a solver) every later page load on that build can be served without one.
//
// Builds rotate every few hours, so this is a cache of things that stay true for hours, keyed by the hash of the
// script bytes — never a permanent table.

// Build is what one build fixes.
type Build struct {
	ID        string    `json:"id"`
	Constants Constants `json:"constants"`
	// Base is a real first-post message of this build (decoded), the template a body is made from.
	Base string `json:"base"`
	// Bases holds one real first post per PAGE (the host the script ran on): a body carries values that belong to the page —
	// the page URL, and a number that is 3204 on www.zalando.pl and 4272 on accounts.zalando.com in build f82f (qj712; KV276 =
	// 36 / 48 in f2cc) — so a template taken on one page is wrong on the other. Empty on builds learned before this existed;
	// those use Base for every page.
	Bases     map[string]string `json:"bases,omitempty"`
	LearnedAt string            `json:"learnedAt"`
	From      string            `json:"from,omitempty"`
	// AltSeeds is non-empty when the bodies seen so far do not tell the transpose seed from lookalikes: every body
	// had the same number of comma-separated pieces, and for one piece count several seeds decode to a well-formed
	// message. Constants.TransposeSeed is then the smallest candidate. A message with the SAME piece count as the
	// template is safe under any candidate; one with another count needs the build settled first (BuildBody
	// refuses it), and a body whose piece count differs settles it.
	AltSeeds []int `json:"altSeeds,omitempty"`
	// Check is how the build did in the checks run after it was learned statically (nil: not checked).
	Check *Check `json:"check,omitempty"`
}

// Check is the verdict of the checks a statically learned build gets before customers depend on it: the template's
// format against the build's own encoding, the static read's health, and the checksum oracle on the template.
type Check struct {
	OK       bool     `json:"ok"`
	Problems []string `json:"problems,omitempty"`
	At       string   `json:"at"`
}

// Settled reports whether the transpose seed is certain.
func (b Build) Settled() bool { return len(b.AltSeeds) == 0 }

// AmbiguousSeedError is BuildBody refusing a message whose piece count differs from the template's while the
// build's transpose seed is still ambiguous.
type AmbiguousSeedError struct{ Build string }

func (e *AmbiguousSeedError) Error() string {
	return "sbsd: build " + e.Build + " has an ambiguous transpose seed and this message has a different piece count than the template; learn the build from a body with a different piece count first"
}

// HostOf names the page type a script URL belongs to.
func HostOf(scriptURL string) string {
	if u, err := url.Parse(scriptURL); err == nil {
		return strings.ToLower(u.Host)
	}
	return ""
}

// NoHostTemplateError: the build has templates for other pages but none for this one.
type NoHostTemplateError struct{ Build, Host string }

func (e *NoHostTemplateError) Error() string {
	return "sbsd: build " + e.Build + " has no template for the page " + e.Host + " yet"
}

// BaseFor returns the template for a page. A build without per-page templates (Bases empty) has only Base.
func (b Build) BaseFor(host string) (string, bool) {
	if p, ok := b.Bases[host]; ok {
		return p, true
	}
	if len(b.Bases) == 0 && b.Base != "" {
		return b.Base, true
	}
	return "", false
}

// AddBase records a real first post as the template of the page its script URL belongs to.
func (b *Build) AddBase(scriptURL, body string) error {
	cs, err := CipherSeed(scriptURL)
	if err != nil {
		return err
	}
	plain, err := Decode(body, cs, b.Constants.TransposeSeed)
	if err != nil {
		return err
	}
	if sh, err := CheckShape(plain); err != nil || !sh.First {
		return errors.New("sbsd: the body is not a first post")
	}
	if b.Bases == nil {
		b.Bases = map[string]string{}
	}
	b.Bases[HostOf(scriptURL)] = plain
	return nil
}

// Resettle fixes an ambiguous build on its true transpose seed (found some other way, e.g. from the script's own
// POST under node). The stored templates were decoded under the old seed — a lookalike decode is valid JSON with its
// comma-pieces in the wrong places (build 3ee9ac728d6f, 10-17: GPU names inside the screen signals) — so each is
// re-encoded under the old seed and decoded under the new one. The cipher seed cancels out, so any value does.
func (b *Build) Resettle(seed int) error {
	if seed == b.Constants.TransposeSeed && b.Settled() {
		return nil
	}
	known := seed == b.Constants.TransposeSeed
	for _, s := range b.AltSeeds {
		known = known || s == seed
	}
	if !known {
		return fmt.Errorf("sbsd: build %s: seed %d is not one of its candidates", b.ID, seed)
	}
	old := b.Constants.TransposeSeed
	redo := func(plain string) (string, error) {
		if old == seed {
			return plain, nil
		}
		return Decode(Encode(plain, 1, old), 1, seed)
	}
	base, err := redo(b.Base)
	if err != nil {
		return fmt.Errorf("sbsd: build %s: template under seed %d: %w", b.ID, seed, err)
	}
	bases := map[string]string{}
	for h, p := range b.Bases {
		if bases[h], err = redo(p); err != nil {
			return fmt.Errorf("sbsd: build %s: %s template under seed %d: %w", b.ID, h, seed, err)
		}
	}
	b.Base, b.Bases, b.Constants.TransposeSeed, b.AltSeeds = base, bases, seed, nil
	return nil
}

func pieceCount(s string) int { return strings.Count(s, ",") + 1 }

// BuildID is a short stable name for a script build: the hash of its bytes.
func BuildID(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])[:12]
}

// Store persists learned builds in a JSON file.
type Store struct {
	path string
	mu   sync.Mutex
	m    map[string]Build
}

// OpenStore reads the file if it exists; a missing file is an empty store.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, m: map[string]Build{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.m); err != nil {
		return nil, fmt.Errorf("sbsd: %s: %w", path, err)
	}
	return s, nil
}

// Reload re-reads the file, so a build learned by `gofast sbsd learn` while a server is running is picked up
// without restarting it.
func (s *Store) Reload() error {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	m := map[string]Build{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("sbsd: %s: %w", s.path, err)
	}
	s.mu.Lock()
	s.m = m
	s.mu.Unlock()
	return nil
}

func (s *Store) Get(id string) (Build, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.m[id]
	return b, ok
}

// Put stores a build and writes the file.
func (s *Store) Put(b Build) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[b.ID] = b
	raw, err := json.MarshalIndent(s.m, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, raw, 0o644)
}

// Others returns every stored build except id, oldest first.
func (s *Store) Others(id string) []Build {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Build
	for k, b := range s.m {
		if k != id {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LearnedAt < out[j].LearnedAt })
	return out
}

// Sample is one real message and the URL of the script page load it was made for.
type Sample struct {
	ScriptURL string
	Body      string
}

// LearnBuild settles a build's constants from one or more real bodies of it and keeps a first post as the
// template. It fails, rather than guesses, when the bodies do not identify the build (Ambiguous, or from
// different builds) or none of them is a first post.
func LearnBuild(scriptBytes string, samples []Sample, from string, now time.Time) (Build, error) {
	if len(samples) == 0 {
		return Build{}, errors.New("sbsd: no samples to learn from")
	}
	urls := make([]string, len(samples))
	bodies := make([]string, len(samples))
	for i, s := range samples {
		urls[i], bodies[i] = s.ScriptURL, s.Body
	}
	c, _, err := LearnAll(urls, bodies)
	var alt []int
	var amb *AmbiguousError
	if errors.As(err, &amb) && len(amb.Seeds) > 1 {
		// Several seeds decode every body. Keep the smallest and remember the rest (see Build.AltSeeds); the
		// message text is the same under each as far as ver and the signal names go.
		seeds, plains, lerr := LearnCandidates(urls[0], bodies[0])
		if lerr != nil {
			return Build{}, lerr
		}
		alt = amb.Seeds[1:]
		pick := -1
		for i, s := range seeds {
			if s == amb.Seeds[0] {
				pick = i
			}
		}
		if pick < 0 {
			return Build{}, err
		}
		c, _, err = constantsFrom(seeds[pick], plains[pick])
	}
	if err != nil {
		return Build{}, err
	}
	var out *Build
	for _, s := range samples {
		cs, err := CipherSeed(s.ScriptURL)
		if err != nil {
			continue
		}
		plain, err := Decode(s.Body, cs, c.TransposeSeed)
		if err != nil {
			continue
		}
		if sh, err := CheckShape(plain); err == nil && sh.First {
			if out == nil {
				if c.SignalsPrefix == "" {
					if fp, err := ParseFirstPost(plain); err == nil && len(fp.Signals) > 0 {
						c.SignalsPrefix = fp.Signals[0].Key[:2]
					}
				}
				out = &Build{ID: BuildID(scriptBytes), Constants: c, Base: plain, LearnedAt: now.UTC().Format(time.RFC3339), From: from, AltSeeds: alt, Bases: map[string]string{}}
			}
			if h := HostOf(s.ScriptURL); h != "" {
				if _, ok := out.Bases[h]; !ok {
					out.Bases[h] = plain
				}
			}
		}
	}
	if out == nil {
		return Build{}, errors.New("sbsd: none of the bodies is a first post, so there is no template to build from")
	}
	return *out, nil
}

// BuildBody makes a message at a ladder level for one page load of a learned build: the level's mutation of the
// build's template, encoded under this page load's cipher seed and the build's transpose seed.
func BuildBody(b Build, scriptURL string, level Level, now time.Time, rng *rand.Rand, otherKeys []string) (string, error) {
	return BuildBodyFor(b, scriptURL, "", "", "", level, now, rng, otherKeys)
}

// BuildBodyFor is BuildBody for a known page: the message carries the URL of the page the script runs on (every
// real body does — `KV822` in build f2cc is www.zalando.pl/nike/ on one page and the accounts login URL on
// another), so when pageURL is given the template's page URL is replaced by it. A template with zero or several
// URL-valued signals is left alone: which one is the page is then a guess. ua, when given, is the browser the client
// presents: the message's Chrome release follows it (SetChrome); "" keeps the template's.
func BuildBodyFor(b Build, scriptURL, pageURL, ua, acceptLanguage string, level Level, now time.Time, rng *rand.Rand, otherKeys []string) (string, error) {
	return buildBody(b, scriptURL, pageURL, ua, acceptLanguage, func(base *FirstPost) (*FirstPost, error) {
		return base.Mutate(level, now, rng, otherKeys)
	})
}

// buildBody turns the page's template into a body: mutate, move it to the client's Chrome, localize its languages to
// the client's Accept-Language, set the page URL, encode for this page load.
func buildBody(b Build, scriptURL, pageURL, ua, acceptLanguage string, mutate func(*FirstPost) (*FirstPost, error)) (string, error) {
	cs, err := CipherSeed(scriptURL)
	if err != nil {
		return "", err
	}
	host := HostOf(scriptURL)
	baseText, ok := b.BaseFor(host)
	if !ok {
		return "", &NoHostTemplateError{Build: b.ID, Host: host}
	}
	base, err := ParseFirstPost(baseText)
	if err != nil {
		return "", fmt.Errorf("sbsd: stored template of build %s: %w", b.ID, err)
	}
	m, err := mutate(base)
	if err != nil {
		return "", err
	}
	if ua != "" {
		major := sensor.ChromeMajorOf(ua)
		if major == "" {
			return "", fmt.Errorf("sbsd: %q is not a Chrome user agent", ua)
		}
		if _, err := m.SetChrome(major); err != nil {
			return "", err
		}
	}
	// Localize navigator.language/languages to the client's Accept-Language (before Encode, so the CFI checksum pass
	// that follows in serve recomputes over the localized body). Empty acceptLanguage keeps the donor's languages.
	if _, err := m.SetLanguages(acceptLanguage); err != nil {
		return "", err
	}
	msg := m.Marshal()
	if pageURL != "" {
		withURL := m.clone()
		withURL.setPageURL(pageURL)
		// while the build's seed is ambiguous only messages with the template's piece count are safe; a page URL
		// with another number of commas must not turn into a refusal, so the template's page URL stays then
		if m2 := withURL.Marshal(); b.Settled() || pieceCount(m2) == pieceCount(msg) {
			msg = m2
		}
	}
	if !b.Settled() && pieceCount(msg) != pieceCount(baseText) {
		return "", &AmbiguousSeedError{Build: b.ID}
	}
	return Encode(msg, cs, b.Constants.TransposeSeed), nil
}

// KeysOf lists a build's signal names in the script's order.
func KeysOf(b Build) ([]string, error) {
	fp, err := ParseFirstPost(b.Base)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(fp.Signals))
	for i, kv := range fp.Signals {
		out[i] = kv.Key
	}
	return out, nil
}
