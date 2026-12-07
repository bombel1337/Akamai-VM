package sbsd

import (
	"errors"
	"math/rand"
	"testing"
	"time"
)

// TestAmbiguousBuildIsServedSafely: from ONE first post, several transpose seeds can decode the body (they differ
// only on interchangeable pieces). LearnBuild must then say so (AltSeeds), serve same-piece-count rungs that
// still decode to a well-formed message under the TRUE seed, and refuse a rung with another piece count.
func TestAmbiguousBuildIsServedSafely(t *testing.T) {
	now := time.Date(2026, 10, 1, 16, 0, 0, 0, time.UTC)
	checked := 0
	for _, s := range loadSamples(t) {
		cs, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, cs, s.c.TransposeSeed)
		if err != nil {
			continue
		}
		if sh, err := CheckShape(plain); err != nil || !sh.First {
			continue
		}
		b, err := LearnBuild("script-"+s.label, []Sample{{s.scriptURL, s.body}}, "test", now)
		if err != nil {
			t.Fatalf("%s: %v", s.label, err)
		}
		if b.Settled() {
			if b.Constants.TransposeSeed != s.c.TransposeSeed {
				t.Errorf("%s: settled on %d, the truth is %d", s.label, b.Constants.TransposeSeed, s.c.TransposeSeed)
			}
			continue
		}
		t.Logf("%s: ambiguous: chose %d, alternatives %v, truth %d", s.label, b.Constants.TransposeSeed, b.AltSeeds, s.c.TransposeSeed)
		checked++
		for _, lvl := range []Level{LevelReplay, LevelFresh, LevelScrambled} {
			body, err := BuildBody(b, s.scriptURL, lvl, now, rand.New(rand.NewSource(7)), nil)
			if err != nil {
				t.Errorf("%s level %s: %v", s.label, lvl, err)
				continue
			}
			got, err := Decode(body, cs, s.c.TransposeSeed) // what the server, which knows the truth, sees
			if err != nil {
				t.Errorf("%s level %s: under the TRUE seed the body is not valid JSON: %v", s.label, lvl, err)
				continue
			}
			if _, err := CheckShape(got); err != nil {
				t.Errorf("%s level %s: under the TRUE seed the body is not a well-formed message: %v", s.label, lvl, err)
			}
		}
		// The harder case: the lookalike was the one chosen. Its template is the body decoded under THAT seed.
		for _, alt := range b.AltSeeds {
			wrong := b
			wrong.Constants.TransposeSeed = alt
			wrong.Base, _ = Decode(s.body, cs, alt)
			for _, lvl := range []Level{LevelReplay, LevelFresh, LevelScrambled} {
				body, err := BuildBody(wrong, s.scriptURL, lvl, now, rand.New(rand.NewSource(7)), nil)
				if err != nil {
					t.Errorf("%s lookalike %d level %s: %v", s.label, alt, lvl, err)
					continue
				}
				got, err := Decode(body, cs, s.c.TransposeSeed)
				if err != nil {
					t.Errorf("%s lookalike %d level %s: under the TRUE seed the body is not valid JSON", s.label, alt, lvl)
					continue
				}
				if _, err := CheckShape(got); err != nil {
					t.Errorf("%s lookalike %d level %s: under the TRUE seed: %v", s.label, alt, lvl, err)
				}
			}
		}
		var amb *AmbiguousSeedError
		if _, err := BuildBody(b, s.scriptURL, LevelFewer, now, rand.New(rand.NewSource(7)), nil); !errors.As(err, &amb) {
			t.Errorf("%s: LevelFewer changes the piece count and must be refused while the seed is ambiguous, got %v", s.label, err)
		}
	}
	t.Logf("%d ambiguous single-body builds checked", checked)
}

// TestLearnBuildKeepsOneTemplatePerPage: bodies from two pages give two templates, the right one is used per script URL, and a
// page with none is reported rather than served the other page's values (a body carries page-specific values: a page URL and
// a number that differs between www and accounts).
func TestLearnBuildKeepsOneTemplatePerPage(t *testing.T) {
	now := time.Date(2026, 10, 1, 18, 0, 0, 0, time.UTC)
	byHost := map[string]Sample{}
	for _, s := range loadSamples(t) {
		if s.c.TransposeSeed != 2826 { // the dc41 build: bypass_check.json's calls
			continue
		}
		cs, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, cs, s.c.TransposeSeed)
		if err != nil {
			continue
		}
		if sh, err := CheckShape(plain); err != nil || !sh.First {
			continue
		}
		if _, ok := byHost[HostOf(s.scriptURL)]; !ok {
			byHost[HostOf(s.scriptURL)] = Sample{s.scriptURL, s.body}
		}
	}
	if len(byHost) < 2 {
		t.Skipf("fixtures have first posts from %d page(s); need 2", len(byHost))
	}
	var samples []Sample
	for _, s := range byHost {
		samples = append(samples, s)
	}
	b, err := LearnBuild("script-x", samples, "test", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Bases) != len(byHost) {
		t.Fatalf("%d templates for %d pages", len(b.Bases), len(byHost))
	}
	for h, s := range byHost {
		if _, err := BuildBodyFor(b, s.ScriptURL, "", "", "", LevelFresh, now, rand.New(rand.NewSource(1)), nil); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	delete(b.Bases, "www.zalando.pl")
	var miss *NoHostTemplateError
	if _, err := BuildBodyFor(b, "https://www.zalando.pl/x/y?v=aaaa", "", "", "", LevelFresh, now, rand.New(rand.NewSource(1)), nil); !errors.As(err, &miss) {
		t.Errorf("a page without a template must be reported, got %v", err)
	}
}
