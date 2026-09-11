package sensor

import (
	_ "embed"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// wiredecode.go turns a captured REAL wire sensor_data string back into its pre-transpose canonical grid, by
// reversing the cipher (DecodeV3) and brute-forcing the per-delivery transpose seed. Used by the pool builder to
// harvest real mouse trajectories (mev) + their consistent mst/meta from live-cleared login sensors.

// bruteTransposeSeedFor finds a delivery's transpose seed from one decrypted plaintext, searching PAST
// the LCG's 23-bit mask.
//
// transpose() consumes the RAW seed for its first (em>>8)&65535 extraction and only masks from the
// first advance() onward, so a seed above 2^23 is meaningful and is NOT equivalent to seed&0x7FFFFF.
// Delivery MMBvFM3m… really has key 8771719. bruteTransposeSeed below stops at 2^23 and therefore
// cannot find such a seed at all — this is the version the vendor harvest uses.
//
// The pre-check is what keeps it fast: rather than inverting the whole grid for every candidate, it
// tracks where tokens 0 and 1 land and only inverts when token 0 is the `ver` key and token 1 carries
// this delivery's section0. That also rejects the smaller COLLISION seeds that plain valid-JSON
// matching admits (RE_STATE S11cont3).
func bruteTransposeSeedFor(plain, section0 string) (seed int, canon string, ok bool) {
	return bruteTransposeSeedMatching(plain, section0, nil)
}

// An individual grid can admit collision seeds even after its ver and JSON are
// checked. A session supplies additional grids with which to reject those seeds.
func bruteTransposeSeedMatching(plain, section0 string, accept func(int) bool) (seed int, canon string, ok bool) {
	zw := strings.Split(plain, ":")
	n := len(zw)
	if n < 2 {
		return 0, "", false
	}
	const verTok = `{"ver"`
	want := `"` + section0 + `"`

	as := make([]int, n)
	bs := make([]int, n)
	idx := make([]int, n)
	const limit = 1 << 24 // covers the observed >2^23 seeds
	for s := 0; s < limit; s++ {
		em := s
		for k := 0; k < n; k++ {
			as[k] = ((em >> 8) & 65535) % n
			em = advance(em)
			bs[k] = ((em >> 8) & 65535) % n
			em = advance(em)
		}
		for k := range idx {
			idx[k] = k
		}
		for k := n - 1; k >= 0; k-- {
			idx[as[k]], idx[bs[k]] = idx[bs[k]], idx[as[k]]
		}
		if !strings.HasPrefix(zw[idx[0]], verTok) {
			continue
		}
		if !strings.HasPrefix(zw[idx[1]], want) {
			continue
		}
		c := invTranspose(plain, ":", s)
		if json.Valid([]byte(c)) && (accept == nil || accept(s)) {
			return s, c, true
		}
	}
	return 0, "", false
}

// invTranspose reverses transpose() for the same (sep, seed): apply the FY-LCG swaps in reverse order.
func invTranspose(grid, sep string, seed int) string {
	zw := strings.Split(grid, sep)
	n := len(zw)
	if n < 2 {
		return grid
	}
	type sw struct{ a, b int }
	swaps := make([]sw, 0, n)
	em := seed
	for range zw {
		rw := ((em >> 8) & 65535) % n
		em = advance(em)
		b9 := ((em >> 8) & 65535) % n
		em = advance(em)
		swaps = append(swaps, sw{rw, b9})
	}
	for i := len(swaps) - 1; i >= 0; i-- {
		zw[swaps[i].a], zw[swaps[i].b] = zw[swaps[i].b], zw[swaps[i].a]
	}
	return strings.Join(zw, sep)
}

// LIMITATION (found 2026-08-19 via RooLink /parse): transpose seeds are NOT confined to [0, 2^23). The LCG masks
// to 23 bits only from the first advance() onward, so the raw seed can be larger and is not equivalent to
// seed&0x7FFFFF — delivery MMBvFM3m… has key=8771719. This brute therefore CANNOT find such a delivery's seed and
// will report ok=false (or, worse, a collision). Prefer ScriptData.Key from `gofast parse`, which is exact; this
// function stays as the fallback for deliveries whose seed happens to be in range.
//
// bruteTransposeSeed finds the transpose seed s in [0, 2^23) such that invTranspose(plain, ":", s) is the real
// canonical JSON for this delivery. Disambiguated by requiring the recovered grid to start with the canonical
// `{"ver"` key whose value is exactly `section0` (self-consistent), then confirmed with json.Valid. Returns the
// seed and the recovered canonical JSON, or ok=false if none matches.
func bruteTransposeSeed(plain, section0 string) (seed int, canon string, ok bool) {
	zw := strings.Split(plain, ":")
	n := len(zw)
	if n < 2 {
		return 0, "", false
	}
	const verTok = `{"ver"`           // canonical token[0] is always the ver KEY
	secPrefix := `"` + section0 + `"` // token[1] begins with the ver VALUE (== section0)

	idx := make([]int, n)
	as := make([]int, n)
	bs := make([]int, n)
	for s := 0; s < (1 << 23); s++ {
		em := s
		for k := 0; k < n; k++ {
			as[k] = ((em >> 8) & 65535) % n
			em = advance(em)
			bs[k] = ((em >> 8) & 65535) % n
			em = advance(em)
		}
		for k := 0; k < n; k++ {
			idx[k] = k
		}
		for i := n - 1; i >= 0; i-- {
			idx[as[i]], idx[bs[i]] = idx[bs[i]], idx[as[i]]
		}
		// cheap disambiguating prefilter: position 0 == `{"ver"`, position 1 starts with the section0 value.
		if zw[idx[0]] != verTok {
			continue
		}
		if !strings.HasPrefix(zw[idx[1]], secPrefix) {
			continue
		}
		var sb strings.Builder
		for k := 0; k < n; k++ {
			if k > 0 {
				sb.WriteByte(':')
			}
			sb.WriteString(zw[idx[k]])
		}
		out := sb.String()
		// json.Valid alone admits COLLISION seeds that produce valid-looking JSON but SCRAMBLE the interior
		// (e.g. dmvl landing inside din, `ran` becoming an integer). Require the grid to also be CLEAN: `ran` must
		// be a Math.random float string ("0.xxx") and dmvl must NOT appear inside the din array. This rejects the
		// near-collisions that previously mis-decoded grids (RE_STATE S11 cont.10c).
		if json.Valid([]byte(out)) && cleanCanon(out) {
			return s, out, true
		}
	}
	return 0, "", false
}

// cleanCanon reports whether a decoded canonical grid looks correctly un-transposed (not a collision scramble):
// `ran` is a float string and the din array doesn't contain a stray dmvl (a mst-only field).
func cleanCanon(canon string) bool {
	if !strings.Contains(canon, `"ran":"0.`) {
		return false
	}
	if i := strings.Index(canon, `"din":[`); i >= 0 {
		d, j := 0, i+6
		for ; j < len(canon); j++ {
			if canon[j] == '[' {
				d++
			} else if canon[j] == ']' {
				d--
				if d == 0 {
					break
				}
			}
		}
		if j < len(canon) && strings.Contains(canon[i:j], `"dmvl"`) {
			return false
		}
	}
	return true
}

//go:embed seed_cache.json
var seedCacheRaw []byte

// seedCache maps a script-version's section0 (a per-version constant) to its transpose seed (also per-version).
// Populated by `gofast poolbuild` from real captures. section0 extraction is reliable (unlike Node seed extraction),
// so once a version is captured, every future session of that version can look its seed up here.
var verSeedCache = func() map[string]int {
	m := map[string]int{}
	_ = json.Unmarshal(seedCacheRaw, &m)
	return m
}()

// SeedForSection0 returns the cached transpose seed for a script version's section0, or ok=false if unknown.
func SeedForSection0(section0 string) (int, bool) {
	s, ok := verSeedCache[section0]
	return s, ok
}

// seedSearchLimit bounds every transpose-seed search. Seeds are NOT confined to [0, 2^23): transpose()
// consumes the RAW seed for its first (em>>8)&65535 extraction and only masks from the first advance()
// onward, so a seed above 2^23 is meaningful and is not equivalent to seed&0x7FFFFF.
//
// This constant exists because the two searches disagreed. bruteTransposeSeedFor was widened to 2^24
// after delivery MMBvFM3m… turned out to have key 8771719, but bruteSeedFromPair was left at 2^23 — so a
// live delivery with seed 8551473 was simply unfindable and `/sensor` 422'd on a script it should have
// cracked. One constant, one place to change.
const seedSearchLimit = 1 << 24

// seedSwaps fills as/bs with the swap pairs the transpose LCG produces for `seed` at width `n`. It is the
// single definition of that construction, shared by every seed search so they cannot drift apart again.
func seedSwaps(seed, n int, as, bs []int) {
	em := seed
	for k := 0; k < n; k++ {
		as[k] = ((em >> 8) & 65535) % n
		em = advance(em)
		bs[k] = ((em >> 8) & 65535) % n
		em = advance(em)
	}
}

// seedSearchRanges orders the search space so the likely answer is found first, while still covering it
// all. Every seed observed in the wild (sensor/seed_cache.json plus the scriptdata cache) lies in
// [4.4M, 8.8M], so that window is swept before the remainder — a hit there costs a fraction of a full
// scan, and nothing is skipped if the guess is wrong.
func seedSearchRanges() [][2]int {
	const denseLo, denseHi = 4_000_000, 9_000_000
	return [][2]int{{denseLo, denseHi}, {0, denseLo}, {denseHi, seedSearchLimit}}
}

// bruteSeedFromPair finds the seed s with transpose(pre, ":", s) == post. Content-INDEPENDENT: it recovers
// the per-delivery transpose seed from a captured split(":")->shuffle->join(":") pair even when the grid
// content itself is corrupted (ver replaced), which is where DecodeWire's ver==section0 brute fails.
//
// Parallel across CPUs: the search is embarrassingly parallel and each candidate costs O(n) swaps, so a
// single-threaded sweep of the full 2^24 space is seconds — the difference between meeting the request
// latency budget and not.
func bruteSeedFromPair(pre, post string) (int, bool) {
	pt := strings.Split(pre, ":")
	qt := strings.Split(post, ":")
	n := len(pt)
	if n < 2 || len(qt) != n {
		return 0, false
	}
	for _, r := range seedSearchRanges() {
		if s, ok := searchSeedRange(pt, qt, n, r[0], r[1]); ok {
			return s, true
		}
	}
	return 0, false
}

// searchSeedRange sweeps [lo,hi) for a seed whose transpose maps pt onto qt, splitting the range across
// workers. The first worker to match sets `found` and every other worker stops at its next chunk boundary.
func searchSeedRange(pt, qt []string, n, lo, hi int) (int, bool) {
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	var (
		mu     sync.Mutex
		best   = -1
		stop   atomic.Bool
		wg     sync.WaitGroup
		stride = (hi - lo + workers - 1) / workers
	)
	for w := 0; w < workers; w++ {
		from := lo + w*stride
		to := from + stride
		if to > hi {
			to = hi
		}
		if from >= to {
			continue
		}
		wg.Add(1)
		go func(from, to int) {
			defer wg.Done()
			work := make([]string, n)
			as := make([]int, n)
			bs := make([]int, n)
			for s := from; s < to; s++ {
				// Check the stop flag periodically rather than every iteration: an atomic load per
				// candidate would cost more than the work it guards.
				if s&0xFFF == 0 && stop.Load() {
					return
				}
				seedSwaps(s, n, as, bs)
				copy(work, pt)
				for k := 0; k < n; k++ {
					work[as[k]], work[bs[k]] = work[bs[k]], work[as[k]]
				}
				match := true
				for k := 0; k < n; k++ {
					if work[k] != qt[k] {
						match = false
						break
					}
				}
				if match {
					// Keep the SMALLEST matching seed so the result does not depend on which worker won
					// the race — the search must be deterministic to be debuggable.
					mu.Lock()
					if best < 0 || s < best {
						best = s
					}
					mu.Unlock()
					stop.Store(true)
					return
				}
			}
		}(from, to)
	}
	wg.Wait()
	if best < 0 {
		return 0, false
	}
	return best, true
}

// decodeWithSeed decodes a v3 sensor to its canonical grid using a KNOWN transpose seed (no brute-force) — fast,
// for our own freshly-generated sensors where the seed is on hand. Returns the canonical grid JSON and ok.
func decodeWithSeed(sensorData string, transposeSeed int) (string, bool) {
	r := DecodeV3(sensorData)
	if !r.OK {
		return "", false
	}
	return invTranspose(r.Plain, ":", transposeSeed), true
}

// DecodeWire reverses one captured wire sensor_data string to its real canonical grid JSON. Returns the canonical,
// the cipher seed (prefix field[4]), the transpose seed, and ok. section0 is taken from the sensor itself.
func DecodeWire(sensorData string) (canon string, cipherSeed, transposeSeed int, ok bool) {
	r := DecodeV3(sensorData)
	if !r.OK {
		return "", 0, 0, false
	}
	ts, c, found := bruteTransposeSeed(r.Plain, r.Section0)
	if !found {
		return "", r.Seed, 0, false
	}
	return c, r.Seed, ts, true
}
