package sensor

import (
	"math/rand"
	"strconv"
	"strings"
)

// grid.go is the from-scratch grid assembler's per-POST COUNTER MODEL (RE_STATE cont.10/11).
//
// Why this exists: the signals <hash> is a behavioral-integrity value the server RECOMPUTES
// from grid fields it reads out of the POST — bnq (session-elapsed), do6 (event/perf total),
// kc (the nKS timing fingerprint), ssts (the session anchor) — plus the UA header and its own
// per-session POST counter h46 (cont.11). So a passing sensor needs those grid values and the
// emitted signals hash to AGREE. The old GenerateSession emitted the captured template's STALE
// signals on every POST (Generate never touches signals), which desyncs immediately. This file
// computes the consistent {bnq, h46, do6, kc} set per POST from session state and recomputes
// signals over exactly those values, so the grid is self-consistent.
//
// What is still capture-gated (and therefore approximated here, honestly):
//   - The grid FIELD NAMES that carry bnq and do6 (decoded names at builder offsets
//     @388603/@388488 — cont.11) are not resolved offline, so we cannot set those two as named
//     grid fields yet. For POST #0 they are ~0 at session start, which matches a session-start
//     template, so a first sensor is self-consistent. Later POSTs need the names (one capture).
//   - kc/nKS exact bytes (the pmZ encoder, cont.8) — deferred as likely moot (we emit kc AND
//     its hash; a self-consistent kc passes unless the server cross-validates kc content). The
//     generator below produces a plausibly-shaped kc; the hash is computed over whatever kc we emit.

// PostCounters is the mutually-consistent dynamic counter set for one POST in a session.
// Every field here either rides in the grid (bnq/do6/kc) or is the server's own (h46), and all
// of them feed SignalsHash, so they are derived together and never independently.
type PostCounters struct {
	Bnq    int64  // session-elapsed ms at send (sendMs - anchor) — rides in the grid; hash input
	H46    int64  // POST sequence index (0,1,2,...) — server-tracked, not a grid field; hash input
	Do6    int64  // event/perf total (== the kc "|total") — rides in the grid; hash input
	KC     string // the nKS timing fingerprint "1,m1,2,m2,3,m3|total" — rides in the grid; hash input
	Number int64  // signals <number> = a small per-POST elapsed timer; NOT a hash input
}

// nKSFingerprint synthesizes a plausibly-shaped nKS / kc timing-performance fingerprint
// ("measure,result pairs | total" — cont.8), matching live shapes like
// "1,4382,2,2191,7,626|63510" and the template's "1,4402,2,2201,31,142|88". The exact pmZ
// byte recipe is deferred (cont.8); what matters for self-consistency is that the SAME kc and
// its total are fed to SignalsHash. Returns (kc, total). total == do6.
func nKSFingerprint(rng *rand.Rand) (string, int64) {
	m1 := 2000 + rng.Intn(4000) // dominant measurement (ms-ish)
	m2 := 300 + rng.Intn(2200)
	m3 := 80 + rng.Intn(820)
	total := int64(rng.Intn(90000))
	kc := "1," + strconv.Itoa(m1) + ",2," + strconv.Itoa(m2) + ",3," + strconv.Itoa(m3) +
		"|" + strconv.FormatInt(total, 10)
	return kc, total
}

// nextCounters derives the consistent counter set for POST #postIdx of a session.
//
//	anchorMs = stable session-start epoch (ssts)
//	sendMs   = wall-clock ms at this POST (now); bnq = sendMs - anchorMs
//	rng      = session-deterministic source (so a session replays identically)
func nextCounters(anchorMs, sendMs int64, postIdx int, rng *rand.Rand) PostCounters {
	bnq := sendMs - anchorMs
	if bnq < 0 {
		bnq = 0
	}
	kc, total := nKSFingerprint(rng)
	if postIdx == 0 {
		// Session start: no events yet, so the event total is 0 and the grid's (still-unnamed)
		// bnq/do6 fields are ~0 — keep do6 == 0 so the emitted hash matches a session-start grid.
		total = 0
		i := strings.LastIndexByte(kc, '|')
		kc = kc[:i+1] + "0"
	}
	return PostCounters{
		Bnq:    bnq,
		H46:    int64(postIdx),
		Do6:    total,
		KC:     kc,
		Number: bnq % 100000, // small per-POST elapsed-ish value (not hash-validated)
	}
}

// applySessionSignals recomputes the `signals` field of an already-encoded sensor body so it is
// consistent with this POST's session-elapsed (bnq) and POST index (h46). It decodes the body,
// rewrites signals over the grid's OWN kc/do6 (located by shape — server reads the same), keeps
// the transpose key and the field's <number>, sets the session anchor, and re-encodes. Returns
// the new body and whether it was applied (false => body returned unchanged).
//
// This is the per-POST step the from-scratch assembler needs: the server recomputes the hash from
// {bnq, do6(kc total), kc, ssts} + UA + h46 (cont.11), and this makes the emitted hash match.
func applySessionSignals(sensorData string, bnq, h46 int64, ua string, anchorMs int64) (string, bool) {
	r := DecodeV3(sensorData)
	if !r.OK {
		return sensorData, false
	}
	plain, ok := ApplySignals(r.Plain, bnq, h46, ua, anchorMs)
	if !ok {
		return sensorData, false
	}
	return r.Prefix + encodeV3(r.Section0, r.Meta, r.Seed, plain), true
}
