package sensor

import (
	"fmt"
	"sync"

	"gofast/akamai/config"
	"gofast/pipeline"
)

// localver.go completes a static extraction from ONE local node run of the delivery's own code, for the
// two values static extraction can be left without: section0 and the ajr head format.
//
// WHY THIS EXISTS.
//
//	section0 — one live class of delivery does not carry it as a string at all. Measured on the
//	  2026-09-20 script: ZERO 44-character string literals (the working deliveries have two), no
//	  multi-character substring of its section0 in any cracked table, not in the number tables, and its own
//	  sha256 is never called during a run. The value IS a per-delivery constant — identical across user
//	  agents and bm_sz — so it is computable in principle, but there is nothing for a static READER to read.
//
//	ajr format — the head builder is read by statement shape (pipeline/ajrformat.go), and each new
//	  delivery has so far found a new spelling: a getter-valued start, a getter-valued count, a table-entry
//	  start, a count pinned only by a split guard, a non-zero start. The static reader keeps learning them,
//	  but a request should not 422 while it does.
//
// akrun is NOT the sandbox: node running the script in-process with a mock browser — no browser, no
// profile, about 2-3 seconds, and ONCE per script version, because serve caches what it yields. The
// alternative for these deliveries is a 25-second wred solve.
//
// WHAT IS TAKEN, AND WHY SO LITTLE.
//
//	ver    — from the prefix of every sensor the script built.
//	key    — only when static refused its own seed, and only when the two AGREE (see below).
//	ajr    — read off the script's own payloads by AjrEncodingFromPayloads, which decodes them with the
//	         verified key and requires exactly one splice rule to explain every sample.
//	din    — NEVER. The permuting step does not run under the node mock, so akrun emits the script's base
//	         order and shipping that is worse than refusing (localextract.go).
//	dvc    — never; static owns it.
//
// The key cross-check: static finds the transpose seed but refuses it alone, because a lone survivor in
// the seed band cannot be told from "the real seed was never extracted". akrun recovers the seed from
// akamai's OWN shuffle pair (a full pre->post permutation match), so the two agree or the delivery is not
// served. On the 2026-09-20 script both said 2685257.

// localRun is one node run: what it establishes about the constants, and the sensors it built.
type localRun struct {
	data    ExtractedScriptData
	sensors []string
}

// runLocalFor spawns node; a variable so tests can count and fake the runs.
var runLocalFor = func(script, bmsz, ua string) (localRun, error) {
	run, err := runAkrun(script, bmsz, ua, "")
	if err != nil {
		return localRun{}, err
	}
	return localRun{data: extractedFromRun(run), sensors: run.Sensors}, nil
}

type localRunResult struct {
	run localRun
	err error
}

var (
	localRunMu  sync.Mutex
	localRunMem = map[string]localRunResult{}
)

// localRunOnce runs node at most once per script, however many requests or fields ask. A cold version
// otherwise spawns one node per in-flight request, and ver and ajr would each pay for their own.
func localRunOnce(script, ua, bmsz string) (localRun, error) {
	if bmsz == "" {
		// Any well-formed bm_sz will do: it seeds the payload cipher, which AjrEncodingFromPayloads undoes
		// with the delivery key; ver comes out of the prefix and key out of akamai's own shuffle pair.
		bmsz = "3224898~YAAQxyz~1~ABCDEF"
	}
	if ua == "" {
		ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
	}
	hash := scriptHash(script)
	localRunMu.Lock()
	defer localRunMu.Unlock()
	if got, ok := localRunMem[hash]; ok {
		return got.run, got.err
	}
	run, err := runLocalFor(script, bmsz, ua)
	localRunMem[hash] = localRunResult{run: run, err: err}
	return run, err
}

// localNodeEnabled reports whether serve may run the script under node. GOFAST_AKRUN=0 keeps a
// deployment pure Go, at the cost of a 422 on the deliveries this file exists for.
func localNodeEnabled() bool { return config.Get("GOFAST_AKRUN") != "0" }

// CompleteVerLocally fills a static extraction's missing ver (and key) from the node run.
//
// It is a no-op when ver is already known, when din or dvc is also missing (node cannot supply those,
// so the request ends in 422 either way and the spawn would only add seconds to it), or when node is
// disabled.
//
// It also fills a missing KEY when ver is known (10-27, delivery u1sJqjCE…: static found ver, din and dvc but no
// seed in the band — "0 candidates" — and the wred sandbox built no payloads; akamai's own shuffle pair under node
// gave 8378705). Node's ver must then equal static's, or nothing is taken.
func CompleteVerLocally(script string, st ExtractedScriptData, ua, bmsz string) (ExtractedScriptData, bool, error) {
	if (st.Confidence.Ver && st.Confidence.Key) || !localNodeEnabled() || !st.Confidence.Din || !st.Confidence.Dvc {
		return st, false, nil
	}
	run, err := localRunOnce(script, ua, bmsz)
	if err != nil {
		return st, false, err
	}
	loc := run.data
	if !loc.Confidence.Ver {
		return st, false, fmt.Errorf("node ran the script but no sensor it built carried a section0")
	}
	if st.Confidence.Ver && loc.Data.Ver != st.Data.Ver {
		return st, false, fmt.Errorf("section0 disagrees: static read %s, the script's own sensors say %s", st.Data.Ver, loc.Data.Ver)
	}
	if st.Confidence.Ver && !loc.Confidence.Key {
		return st, false, fmt.Errorf("node ran the script but recovered no transpose seed from its shuffle")
	}
	// The seeds must AGREE when both are known. Static's is otherwise refused as unverifiable and
	// akrun's comes from akamai's own shuffle pair; a disagreement means one of them is reading a delivery
	// this code does not understand, and a wrong seed is a grid akamai cannot invert.
	if st.SeedCandidate > 0 && loc.Confidence.Key && loc.Data.Key != st.SeedCandidate {
		return st, false, fmt.Errorf("transpose seed disagrees: static read %d, the script's own shuffle says %d",
			st.SeedCandidate, loc.Data.Key)
	}
	usable := ScriptData{Ver: loc.Data.Ver}
	if !st.Confidence.Key && loc.Confidence.Key {
		usable.Key = loc.Data.Key
	}
	return st.Merge(usable), true, nil
}

// ResolveAjrLocally reads the ajr head format off the sensors the script itself built under node.
//
// The delivery's ver and key are REQUIRED and are what the payloads are checked against: a payload that
// does not carry this ver, or does not decode with this key, is refused rather than read. Shares the node
// run with CompleteVerLocally, so a delivery missing both costs one spawn.
func ResolveAjrLocally(script, ua, bmsz string, delivery ScriptData, hint ...*AjrEncoding) (*AjrEncoding, error) {
	if !localNodeEnabled() {
		return nil, fmt.Errorf("node disabled (GOFAST_AKRUN=0)")
	}
	if delivery.Ver == "" || delivery.Key <= 0 {
		return nil, fmt.Errorf("ver and key are needed to read the ajr format off the payloads")
	}
	run, err := localRunOnce(script, ua, bmsz)
	if err != nil {
		return nil, err
	}
	if len(run.sensors) == 0 {
		return nil, fmt.Errorf("node ran the script but it built no sensors")
	}
	return AjrEncodingFromPayloads(run.sensors, delivery.Key, delivery.Ver, append(hint, divisorLoopHint(script))...)
}

// ResolveDinLocally fills a static extraction's missing din (and dvc) by decoding them from the sensors the
// delivery's OWN script builds under node. The script selects one of five baked Ht permutation tables by an
// integrity-accumulator value and applies it when it builds the body, so node's POSTED sensor carries the real
// permutation (DeliveryFromPayloads reads it exactly as the harvest path reads a bypass post). The long-standing
// "din — NEVER (identity)" note above was reading the PRE-transpose canonical grid, not the posted sensor; the
// posted sensor's din is the script's genuine selection.
//
// It is accepted only when it is safe to, because a wrong din permutes the grid so akamai cannot invert it —
// the session is then burned silently (the invariant corpus_test protects):
//
//   - non-identity: under a mock that does not reproduce the deciding checks the script falls back to the base
//     order [0,1,…,22]; that is the refusal signal, never a real delivery's din (measured: the already-resolved
//     sandbox captures all come out identity under node, the live hard deliveries come out permuted);
//   - a legal selection: node's din must equal one of the delivery's own baked Ht candidate tables, read
//     statically (pipeline.ProgramTables). This proves it is a table the script could select, not garbage.
//
// node runs the script once and ver/key/ajr/din all read off the same run (localRunOnce), so a delivery missing
// several costs one spawn. GOFAST_AKRUN=0 disables it.
func ResolveDinLocally(script string, st ExtractedScriptData, ua, bmsz string) (ExtractedScriptData, bool, error) {
	if (st.Confidence.Din && st.Confidence.Dvc) || !localNodeEnabled() {
		return st, false, nil
	}
	run, err := localRunOnce(script, ua, bmsz)
	if err != nil {
		return st, false, err
	}
	if len(run.sensors) == 0 {
		return st, false, fmt.Errorf("node ran the script but it built no sensors to read din from")
	}
	sd, _, derr := DeliveryFromPayloads(run.sensors)
	if derr != nil {
		return st, false, fmt.Errorf("node din: %w", derr)
	}
	if len(sd.Din) != dinFieldCount {
		return st, false, fmt.Errorf("node din: got %d entries, want %d", len(sd.Din), dinFieldCount)
	}
	if isIdentityPerm(sd.Din) {
		return st, false, fmt.Errorf("node din is the base order (identity) — the mock did not reproduce the script's selection")
	}
	if !dinIsBakedCandidate(script, sd.Din) {
		return st, false, fmt.Errorf("node din is not one of the delivery's baked Ht candidate tables")
	}
	return st.Merge(ScriptData{Din: sd.Din, Dvc: sd.Dvc}), true, nil
}

// dinIsBakedCandidate reports whether din is one of the five Ht permutation tables the delivery's script bakes,
// read statically (the same tables pipeline.(*CheckSolve).Din() selects among). This is the legality proof for a
// din recovered from node: the script can only ever emit one of these, so a match means node reported a real
// selection rather than a corrupted body. When the checks do not parse, there is nothing to verify against and
// the din is refused.
func dinIsBakedCandidate(script string, din []int) bool {
	s, err := pipeline.SolveChecks(script)
	if err != nil || s == nil {
		return false
	}
	for _, pt := range s.ProgramTables() {
		for _, c := range pt.Cands {
			if len(c) == len(din) {
				same := true
				for i := range c {
					if c[i] != din[i] {
						same = false
						break
					}
				}
				if same {
					return true
				}
			}
		}
	}
	return false
}

// ForgetLocalVerMemory drops the per-script run memo, for tests.
func ForgetLocalVerMemory() {
	localRunMu.Lock()
	defer localRunMu.Unlock()
	localRunMem = map[string]localRunResult{}
}
