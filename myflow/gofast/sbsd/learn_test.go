package sbsd

import (
	"errors"
	"testing"
	"time"
)

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// TestLearnFindsTheKnownConstants: Learn is given only a script URL and a body. Whatever it decides, the
// TRUE transpose seed (established independently, by running the script) must be among its candidates — a
// candidate list that misses it would mean the search or the shape check is wrong — and when it does decide it
// must decide correctly. A first post can be ambiguous (long signal values hold many interchangeable pieces);
// that must surface as AmbiguousError naming the truth, never as a wrong answer.
func TestLearnFindsTheKnownConstants(t *testing.T) {
	for _, s := range loadSamples(t) {
		start := time.Now()
		seeds, _, err := LearnCandidates(s.scriptURL, s.body)
		if err != nil {
			t.Errorf("%s: %v", s.label, err)
			continue
		}
		if !contains(seeds, s.c.TransposeSeed) {
			t.Errorf("%s: candidates %v do not include the true seed %d", s.label, seeds, s.c.TransposeSeed)
		}
		c, _, err := Learn(s.scriptURL, s.body)
		var amb *AmbiguousError
		switch {
		case err == nil:
			if c.TransposeSeed != s.c.TransposeSeed || c.Ver != s.c.Ver {
				t.Errorf("%s: WRONG answer %+v, want transposeSeed %d ver %q", s.label, c, s.c.TransposeSeed, s.c.Ver)
			}
		case errors.As(err, &amb):
			t.Logf("%s: ambiguous %v (true %d) — a second body settles it", s.label, amb.Seeds, s.c.TransposeSeed)
		default:
			t.Errorf("%s: %v", s.label, err)
		}
		t.Logf("%s: %d candidate(s) in %s", s.label, len(seeds), time.Since(start).Round(time.Millisecond))
	}
}

// TestLearnAllSettlesEachBuild: bodies of one build share exactly one seed; the lookalikes of different bodies
// are unrelated. Every real body, grouped by build.
func TestLearnAllSettlesEachBuild(t *testing.T) {
	groups := map[int][]sample{}
	for _, s := range loadSamples(t) {
		groups[s.c.TransposeSeed] = append(groups[s.c.TransposeSeed], s)
	}
	if len(groups) != 2 {
		t.Fatalf("%d builds in the fixtures, want 2", len(groups))
	}
	for seed, g := range groups {
		var urls, bodies []string
		for _, s := range g {
			urls = append(urls, s.scriptURL)
			bodies = append(bodies, s.body)
		}
		c, _, err := LearnAll(urls, bodies)
		if err != nil {
			t.Errorf("build %d (%d bodies): %v", seed, len(g), err)
			continue
		}
		if c.TransposeSeed != seed || c.Ver != g[0].c.Ver {
			t.Errorf("build %d: learned %+v, want ver %q", seed, c, g[0].c.Ver)
		}
	}
	// bodies from DIFFERENT builds must not be reconciled into one
	all := loadSamples(t)
	var urls, bodies []string
	for _, s := range all {
		urls, bodies = append(urls, s.scriptURL), append(bodies, s.body)
	}
	if _, _, err := LearnAll(urls, bodies); err == nil {
		t.Error("bodies from two different builds were accepted as one")
	}
}

// TestLearnRefusesTheWrongScript: a wrong v makes the message noise, so nothing may be learned from it.
func TestLearnRefusesTheWrongScript(t *testing.T) {
	s := loadSamples(t)
	if _, _, err := Learn(s[0].scriptURL[:len(s[0].scriptURL)-1]+"1", s[0].body); err == nil {
		t.Error("a wrong v produced constants")
	}
	if _, _, err := Learn("https://accounts.zalando.com/x/y", s[0].body); err == nil {
		t.Error("a URL with no v produced constants")
	}
}

// TestCheckShapeAcceptsRealMessages: every real body decodes (with the true seeds) to a message CheckShape
// accepts, and 120 signals are counted for first posts.
func TestCheckShapeAcceptsRealMessages(t *testing.T) {
	for _, s := range loadSamples(t) {
		cs, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, cs, s.c.TransposeSeed)
		if err != nil {
			t.Fatalf("%s: %v", s.label, err)
		}
		sh, err := CheckShape(plain)
		if err != nil {
			t.Errorf("%s: %v", s.label, err)
			continue
		}
		if sh.First && sh.Signals != 120 {
			t.Errorf("%s: %d signals, want 120", s.label, sh.Signals)
		}
	}
}
