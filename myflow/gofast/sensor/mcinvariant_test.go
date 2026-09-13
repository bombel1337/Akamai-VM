package sensor

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// TestMouseCountExceedsMevSamples guards a self-consistency invariant that a live run violated.
//
// `mev` is a SAMPLE of the mouse-event stream and `mc` is the TOTAL count, so mc must always exceed the
// number of mev entries — a total below the sample size is self-contradictory and free for akamai to
// check. gofast drew mc from an absolute range (110-162) independently of the sample count, which holds
// for typical trajectories but breaks when synthMevCursory picks a long one. Observed live in
// sensor/gofast_run.json post3: 124 mev samples with mc=112.
//
// The earlier calibration test only exercised two posts with fixed seeds and happened not to hit it, so
// this sweeps many seeds.
func TestMouseCountExceedsMevSamples(t *testing.T) {
	const (
		cipherSeed = 4342068
		tseed      = 5198923
		section0   = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		pageURL    = "https://accounts.zalando.com/authenticate"
		scriptURL  = "https://accounts.zalando.com/irsQOE-1JtgZiuHy9acrJIEBjNU/XiYhr0LEJ3Ea4VOQ/IBRT/aHV/bIiA9YR4B"
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
		anchor     = int64(1787150869513)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+",
		Key: tseed,
		Ver: section0,
	}

	worstRatio := 999.0
	for seed := int64(0); seed < 60; seed++ {
		for post := 0; post < 3; post++ {
			rng := rand.New(rand.NewSource(seed*1000 + int64(post)))
			out := GenerateLoginSensor(cipherSeed, tseed, sd, section0, pageURL, scriptURL, ua,
				"pl-PL,pl;q=0.9", anchor+int64(post)*2000+8000, anchor, post, rng)

			r := DecodeV3(out)
			if !r.OK {
				t.Fatalf("seed %d post %d: DecodeV3: %s", seed, post, r.Reason)
			}
			canon := invTranspose(r.Plain, ":", tseed)
			var grid map[string]json.RawMessage
			if err := json.Unmarshal([]byte(canon), &grid); err != nil {
				t.Fatalf("seed %d post %d: grid: %v", seed, post, err)
			}

			var mev string
			_ = json.Unmarshal(grid["mev"], &mev)
			mevN := 0
			for _, e := range strings.Split(mev, ";") {
				if len(strings.Split(e, ",")) == 5 {
					mevN++
				}
			}

			var mst []map[string]json.RawMessage
			_ = json.Unmarshal(grid["mst"], &mst)
			mc := -1
			for _, e := range mst {
				if raw, ok := e["mc"]; ok {
					_ = json.Unmarshal(raw, &mc)
				}
			}

			if mc < 0 {
				t.Fatalf("seed %d post %d: could not read mc", seed, post)
			}

			// Posts 0 AND 1 are idle in the vendor's session — post 0 fires within milliseconds of page
			// load and its first FULL post still reports mc=0 with an empty mev. Activity starts at
			// post 2. Anything else is the "fully interacted before the page settled" tell this model
			// exists to remove.
			if post <= 1 {
				if mc != 0 || mevN != 0 {
					t.Errorf("seed %d post %d: expected no interaction, got mc=%d mev=%d", seed, post, mc, mevN)
				}
				continue
			}

			if mevN == 0 {
				t.Errorf("seed %d post %d: interaction post has no mev samples", seed, post)
				continue
			}
			// mev is a SAMPLE of the stream; the total can never be smaller than it.
			if mc < mevN {
				t.Errorf("seed %d post %d: mc=%d must be >= mev samples=%d", seed, post, mc, mevN)
			}
			// CORRECTED 2026-09-13: the "observed cap of 103" was fitted to sandbox and hyper captures.
			// A real-human Windows session that CLEARED carries 122 sampled rows
			// (captures/human_win153_short.json, ssts 7509), so 103 is not a ceiling the script enforces.
			// The bound kept here is the one that is actually load-bearing: a stream far beyond anything
			// observed would inflate the payload past what a clearing post sends (real active posts run
			// 6439-8050 bytes).
			if mevN > 140 {
				t.Errorf("seed %d post %d: mev=%d exceeds 140, above every captured session "+
					"(human capture peaks at 122)", seed, post, mevN)
			}
			if r := float64(mc) / float64(mevN); r < worstRatio {
				worstRatio = r
			}
		}
	}
	t.Logf("worst mc/mev ratio across the sweep: %.2f", worstRatio)
}
