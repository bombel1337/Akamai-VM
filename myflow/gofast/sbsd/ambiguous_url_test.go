package sbsd

import (
	"math/rand"
	"testing"
	"time"
)

// an ambiguous build must still serve level 1 for a page whose URL has another comma count
func TestAmbiguousBuildKeepsTemplateURLWhenCountDiffers(t *testing.T) {
	now := time.Now()
	for _, s := range loadSamples(t) {
		cs, _ := CipherSeed(s.scriptURL)
		plain, err := Decode(s.body, cs, s.c.TransposeSeed)
		if err != nil {
			continue
		}
		if sh, err := CheckShape(plain); err != nil || !sh.First {
			continue
		}
		b, err := LearnBuild("x"+s.label, []Sample{{s.scriptURL, s.body}}, "t", now)
		if err != nil {
			t.Fatal(err)
		}
		b.AltSeeds = []int{1} // force the unsettled state
		if _, err := BuildBodyFor(b, s.scriptURL, "https://a.example/x?scope=a,b,c,d&q=1,2", "", "", LevelFresh, now, rand.New(rand.NewSource(1)), nil); err != nil {
			t.Errorf("%s: level 1 refused for a page URL with commas: %v", s.label, err)
		}
	}
}
