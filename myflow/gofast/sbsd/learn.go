package sbsd

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"

	"gofast/sensor"
)

// Constants are what a script BUILD fixes and a page load does not: the transpose seed and the `ver` token.
// (The cipher seed is per page load — CipherSeed.) Builds rotate every few hours.
type Constants struct {
	TransposeSeed int    `json:"transposeSeed"`
	Ver           string `json:"ver"`
	// SignalsPrefix is the two-letter prefix of the build's signal names (XH, AG, ...).
	SignalsPrefix string `json:"signalsPrefix,omitempty"`
}

// Learn recovers a build's constants from ONE real body (from a browser or a solver) and the URL of the script
// it was made for.
//
// The cipher seed follows from the URL, which leaves only the transpose seed unknown, and that is a small
// search: undo the cipher, then for each candidate seed check that the first piece of the message is the
// `{"ver":"` opening and the last is the `"}` closing. Both pieces are followed through the swaps by position
// alone, so a candidate costs one pass over the swap list and no allocation. Survivors are confirmed by
// decoding the whole message to valid JSON.
//
// It is the method that first recovered 10332 and 2826 by hand; ~1s on a laptop.
func Learn(scriptURL, body string) (Constants, string, error) {
	seeds, plains, err := LearnCandidates(scriptURL, body)
	if err != nil {
		return Constants{}, "", err
	}
	if len(seeds) != 1 {
		return Constants{}, "", &AmbiguousError{Seeds: seeds}
	}
	return constantsFrom(seeds[0], plains[0])
}

// AmbiguousError means several transpose seeds decode the body to a well-formed message. It happens for a
// FIRST post, whose long signal values hold many interchangeable comma-pieces; a second body of the same build
// settles it (LearnAll).
type AmbiguousError struct{ Seeds []int }

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("sbsd: %d transpose seeds decode the body (%v); give a second body of the same build", len(e.Seeds), e.Seeds)
}

// LearnCandidates returns every transpose seed under which the body decodes to a well-formed message, with the
// decoded text for each.
func LearnCandidates(scriptURL, body string) ([]int, []string, error) {
	cs, err := CipherSeed(scriptURL)
	if err != nil {
		return nil, nil, err
	}
	mixed := sensor.DecryptSub(body, cs)
	pieces := strings.Split(mixed, ",")
	n := len(pieces)
	if n < 8 {
		return nil, nil, errors.New("sbsd: the body has too few pieces to be an SBSD message (wrong cipher seed?)")
	}

	const space = 0x800000 // the LCG is 23 bits; SBSD seeds seen so far are < 2^14
	workers := runtime.NumCPU()
	type hit struct{ seed int }
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		hits []int
	)
	chunk := (space + workers - 1) / workers
	for w := 0; w < workers; w++ {
		lo, hi := w*chunk, (w+1)*chunk
		if hi > space {
			hi = space
		}
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			for seed := lo; seed < hi; seed++ {
				first, last := 0, n-1 // where plain piece 0 and n-1 currently sit
				em := seed
				for i := 0; i < n; i++ {
					a := ((em >> 8) & 65535) % n
					em = sensor.LCGAdvance(em)
					b := ((em >> 8) & 65535) % n
					em = sensor.LCGAdvance(em)
					switch first {
					case a:
						first = b
					case b:
						first = a
					}
					switch last {
					case a:
						last = b
					case b:
						last = a
					}
				}
				if !strings.HasPrefix(pieces[first], `{"ver":"`) || !strings.HasSuffix(pieces[last], `"}`) {
					continue
				}
				mu.Lock()
				hits = append(hits, seed)
				mu.Unlock()
			}
		}(lo, hi)
	}
	wg.Wait()

	sort.Ints(hits)
	var found []int
	var plains []string
	for _, seed := range hits {
		p := sensor.InvTranspose(mixed, ",", seed)
		// valid JSON is not enough — several wrong seeds pass it (see CheckShape)
		if _, err := CheckShape(p); err == nil {
			found = append(found, seed)
			plains = append(plains, p)
		}
	}
	if len(found) == 0 {
		return nil, nil, errors.New("sbsd: no transpose seed decodes this body to a well-formed SBSD message (wrong script URL, or a body from a different build)")
	}
	return found, plains, nil
}

// constantsFrom reads ver (and the signal-name prefix) out of a decoded message.
func constantsFrom(seed int, plain string) (Constants, string, error) {
	var doc struct {
		Ver     string                     `json:"ver"`
		Signals map[string]json.RawMessage `json:"signals"`
	}
	if err := json.Unmarshal([]byte(plain), &doc); err != nil || doc.Ver == "" {
		return Constants{}, "", errors.New("sbsd: the decoded message has no ver")
	}
	c := Constants{TransposeSeed: seed, Ver: doc.Ver}
	for k := range doc.Signals {
		if len(k) >= 2 {
			c.SignalsPrefix = k[:2]
		}
		break
	}
	return c, plain, nil
}

// LearnAll settles a build from several bodies of it. Wrong seeds that happen to decode one body are unrelated
// to the ones that decode another, so the seed common to every body is the build's. All bodies must be for the
// same build (the script URLs may differ in v: the cipher seed follows each one's own).
func LearnAll(scriptURLs, bodies []string) (Constants, string, error) {
	if len(scriptURLs) != len(bodies) || len(bodies) == 0 {
		return Constants{}, "", errors.New("sbsd: LearnAll needs one script URL per body")
	}
	var common map[int]string
	for i := range bodies {
		seeds, plains, err := LearnCandidates(scriptURLs[i], bodies[i])
		if err != nil {
			return Constants{}, "", fmt.Errorf("sbsd: body %d: %w", i, err)
		}
		next := map[int]string{}
		for j, s := range seeds {
			if common == nil {
				next[s] = plains[j]
			} else if _, ok := common[s]; ok {
				next[s] = plains[j]
			}
		}
		common = next
		if len(common) == 0 {
			return Constants{}, "", fmt.Errorf("sbsd: the bodies share no transpose seed (are they from the same build?)")
		}
	}
	if len(common) != 1 {
		var s []int
		for k := range common {
			s = append(s, k)
		}
		sort.Ints(s)
		return Constants{}, "", &AmbiguousError{Seeds: s}
	}
	for seed, plain := range common {
		return constantsFrom(seed, plain)
	}
	return Constants{}, "", nil
}
