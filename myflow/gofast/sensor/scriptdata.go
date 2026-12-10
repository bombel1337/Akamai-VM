package sensor

import (
	"encoding/json"
	"fmt"
	"strings"

	"gofast/akamai/config"
)

// scriptdata.go models the PER-DELIVERY constant set that Akamai's script decodes at runtime and
// bakes into every sensor of that delivery. None of these four values appear as literals in the
// script source — they are emitted by the obfuscated string decoder — which for a long time meant
// recovering them by RUNNING the script (jsrun/) or by asking a parser service (roolink.go).
//
// That is no longer the primary route: ExtractStatic recovers all four from the script BYTES, with
// din and dvc COMPUTED by replaying the delivery's integrity checks rather than read (staticextract.go,
// pipeline/din.go, pipeline/dvc.go). The runtime and API routes remain as fallbacks for a delivery whose
// dvc comes back ambiguous.
//
// Found 2026-08-19 from a RooLink-generated accounts.zalando.com login session that CLEARED
// (_abck ~-1~ -> ~0~; sensor/debug.json). Its /parse response carried exactly four values:
//
//	ver — the section0 token          (also recoverable via ExtractSection0)
//	key — the transpose seed          (also recoverable via ExtractSeed / bruteTransposeSeed)
//	din — a 23-element permutation selecting the ORDER of the din device block
//	dvc — the 12-token letter permutation carried in the dvc field
//
// din and dvc were previously HARDCODED into login_canonical.json from an older capture, so every
// sensor gofast emitted carried a DIFFERENT delivery's ordering for both.
type ScriptData struct {
	Din []int  `json:"din"`
	Dvc string `json:"dvc"`
	Key int    `json:"key"`
	Ver string `json:"ver"`
	// Optional for old fixtures. serve resolves it from the current script before
	// generating a new login session, then carries it in the session context.
	Ajr *AjrEncoding `json:"ajr,omitempty"`
	// Gen1205 is TRUE when this delivery emits the DOUBLED SWW (even members s026..s074 repeat their odd twins)
	// plus sww.ext — the marker that governs whether _abck clears (ECdASLc2 A/B, 2026-12-10). It is PER-DELIVERY
	// — Akamai rotates generations and the obfuscated script hides the field set, so it cannot be read
	// statically; serve detects it by solving the script once in the sandbox (DetectGen1205FromPayloads) and
	// caches the verdict with the rest of this delivery's ScriptData. The generator reads it via gen1205For.
	Gen1205 bool `json:"gen1205,omitempty"`
	// Gen1205Known distinguishes "detected, and it is non-GEN1205" (Gen1205=false, Known=true) from "not yet
	// classified" (both false). It is the per-version memo that lets serve sandbox-classify a delivery ONCE
	// per rotation (like the ajr format) instead of on every request. Only a sandbox solve sets it. The same
	// Known flag covers ScriptGenV2 below — both are read in one sandbox solve.
	Gen1205Known bool `json:"gen1205Known,omitempty"`
	// ScriptGenV2 is TRUE when this delivery carries the top-level s219..s240 block — a generation feature
	// INDEPENDENT of the doubled sww: some GEN1205 deliveries have it, some (ECdASLc2, 2026-12-10) do not. It is
	// detected in the same sandbox solve as Gen1205 (gridHasScriptGenV2) and drives addScriptGenV2Fields; gating
	// it on its own signal, not on Gen1205, is what the 2026-12-10 split fixed. Known-ness rides Gen1205Known.
	ScriptGenV2 bool `json:"scriptGenV2,omitempty"`
}

// gen1205For resolves whether to emit the DOUBLED SWW + sww.ext for a delivery. The per-delivery detected value
// (sd.Gen1205, from the sandbox probe, cached per version) is the source of truth; GOFAST_GEN1205 is only a
// manual debug override ("on"/"off"), never set in production — serve adapts per delivery on its own.
func gen1205For(sd ScriptData) bool {
	switch config.Get("GOFAST_GEN1205") {
	case "on":
		return true
	case "off":
		return false
	}
	return sd.Gen1205
}

// scriptGenV2For resolves whether to emit the top-level s219..s240 block, independently of the sww doubling.
// sd.ScriptGenV2 (sandbox-detected, cached per version) is the source of truth; GOFAST_SCRIPTGENV2 is a debug
// override only.
func scriptGenV2For(sd ScriptData) bool {
	switch config.Get("GOFAST_SCRIPTGENV2") {
	case "on":
		return true
	case "off":
		return false
	}
	return sd.ScriptGenV2
}

// dinFieldCount is the number of device fields in the din block.
const dinFieldCount = 23

// dvcLetters is the dvc operand VOCABULARY — the twelve letters pipeline.dvcLetterOf can emit, one per
// operand in akamai's fixed check pairs.
//
// It is NOT a per-delivery requirement, and a token is not required to use all twelve. The cleared
// vendor fixture (sensor/vendor/ — akamai's own script, _abck ~0~) carries `d+b+f+i+c+a+e+g+h+k+` on
// every one of its eight posts: ten letters, no `j`, no `l`. A delivery uses the subset of checks it
// contains, so the LENGTH carries no information about correctness and must not be validated.
//
// This is worth stating because the opposite looks compelling: 11 of the 15 deliveries in this repo's
// cache carry 8-11 letters, and one produced a live dvc mismatch (`e+i+l+g+d+h+j+a+b+f+k+` against an
// expected `c+e+i+l+g+d+h+j+a+b+f+k+`). That delivery really was missing a check — but the fix is to
// extract every check the SCRIPT contains, which no length rule can police. Only the script, a reference
// sensor, or the validator can settle it.
const dvcLetters = "abcdefghijkl"

// validDvcPerm reports whether a dvc token is well-formed: a repeat-free selection from the vocabulary.
// It deliberately says nothing about length — see dvcLetters.
func validDvcPerm(tok string) error {
	seen := map[rune]bool{}
	for _, r := range tok {
		if r == '+' {
			continue // only a delimiter
		}
		if !strings.ContainsRune(dvcLetters, r) {
			return fmt.Errorf("scriptdata: dvc %q has unknown letter %q (vocabulary is %q)",
				tok, string(r), dvcLetters)
		}
		if seen[r] {
			return fmt.Errorf("scriptdata: dvc %q repeats %q (not a permutation)", tok, string(r))
		}
		seen[r] = true
	}
	if len(seen) == 0 {
		return fmt.Errorf("scriptdata: dvc %q holds no letters", tok)
	}
	return nil
}

// dinBaseOrder is the delivery-INDEPENDENT base ordering of the 23 din device fields. A delivery's
// ScriptData.Din permutes into it:
//
//	din[i] = dinBaseOrder[perm[i]]
//
// Derived (2026-08-19) from the cleared RooLink session in debug.json: its /parse perm plus its
// decoded din order determine the base uniquely, and reconstructing that session's din from
// (base, perm) reproduces it byte-for-byte.
//
// CONFIRMED on a SECOND, independent delivery (see TestDinBaseOrderSecondDelivery): the product-page
// capture script/sensor_data.json (ver tgjYz+3W…, key 6094933, a different perm and a 10-token dvc)
// decodes to a din order that base[perm[i]] predicts exactly. Two deliveries with unrelated
// permutations both resolving against the same base is what makes this a real base ordering rather
// than an artifact of the sample it was derived from.
//
// STILL UNPROVEN: that a sensor BUILT with a fresh delivery's perm is accepted by akamai. The model
// reproduces observed grids; a live 3-post clear is the remaining test.
var dinBaseOrder = []string{
	"ua", "xag", "nps", "nal", "nap", "npl", "pha", "wdr", "dau", "hz1", "tsd", "asw",
	"ash", "swi", "she", "wiw", "wih", "wow", "adp", "ucs", "ran", "hal", "ibr",
}

// Valid reports whether the ScriptData is complete enough to build a sensor from.
func (s ScriptData) Valid() error {
	if s.Ajr != nil {
		if err := s.Ajr.Valid(); err != nil {
			return err
		}
	}
	if len(s.Din) != dinFieldCount {
		return fmt.Errorf("scriptdata: din has %d entries, want %d", len(s.Din), dinFieldCount)
	}
	seen := make([]bool, dinFieldCount)
	for _, p := range s.Din {
		if p < 0 || p >= dinFieldCount {
			return fmt.Errorf("scriptdata: din index %d out of range 0..%d", p, dinFieldCount-1)
		}
		if seen[p] {
			return fmt.Errorf("scriptdata: din index %d repeated (not a permutation)", p)
		}
		seen[p] = true
	}
	if s.Dvc == "" {
		return fmt.Errorf("scriptdata: dvc is empty")
	}
	if err := validDvcPerm(s.Dvc); err != nil {
		return err
	}
	// The transpose seed is NOT bounded by the LCG's 23-bit mask. transpose() consumes the raw seed for
	// the first extraction and only masks from the first advance() onward, so a seed above 2^23 is
	// meaningful and is NOT equivalent to seed&0x7FFFFF. Observed live: delivery MMBvFM3m… has
	// key=8771719 > 2^23 (2026-08-19). Only reject non-positive / absurd values.
	if s.Key <= 0 || s.Key >= 1<<31 {
		return fmt.Errorf("scriptdata: key %d is not a plausible transpose seed", s.Key)
	}
	if len(s.Ver) != 44 || !strings.HasSuffix(s.Ver, "=") {
		return fmt.Errorf("scriptdata: ver %q is not a 44-char base64 section0", s.Ver)
	}
	return nil
}

// ParseScriptData decodes a /parse response. It accepts either the documented wrapper
// {"scriptData":{...}} or a bare {...}, since captures (debug.json) carry the bare form.
func ParseScriptData(raw []byte) (ScriptData, error) {
	var wrapped struct {
		ScriptData *ScriptData `json:"scriptData"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.ScriptData != nil {
		return *wrapped.ScriptData, nil
	}
	var bare ScriptData
	if err := json.Unmarshal(raw, &bare); err != nil {
		return ScriptData{}, fmt.Errorf("scriptdata: parse response: %w", err)
	}
	return bare, nil
}

// ApplyScriptData rewrites a canonical login grid so its per-delivery fields match THIS delivery:
// the din block is reordered to the delivery's permutation and dvc's permutation token is replaced.
// Field VALUES are untouched — only ordering and the dvc token are delivery-bound.
func ApplyScriptData(canon string, sd ScriptData) (string, error) {
	if err := sd.Valid(); err != nil {
		return canon, err
	}
	out, err := applyDin(canon, sd.Din)
	if err != nil {
		return canon, err
	}
	return applyDvcPerm(out, sd.Dvc), nil
}

// applyDin reorders the canonical's din array into the delivery's permutation. Each element's raw
// text is preserved exactly (the canonical is a byte-exact capture; re-marshalling it through
// encoding/json would reformat numbers and re-escape strings).
func applyDin(canon string, perm []int) (string, error) {
	open, closing, ok := findJSONArray(canon, "din")
	if !ok {
		return canon, fmt.Errorf("applyDin: no din array in the canonical grid")
	}
	elems := splitJSONObjects(canon[open+1 : closing])
	if len(elems) != dinFieldCount {
		return canon, fmt.Errorf("applyDin: din holds %d objects, want %d", len(elems), dinFieldCount)
	}

	// index the canonical's din objects by field name, so the reorder is driven by name and does not
	// care what order the source canonical happened to be captured in.
	byName := make(map[string]string, dinFieldCount)
	for _, e := range elems {
		byName[FieldKey(strings.TrimPrefix(e, "{"))] = e
	}
	ordered := make([]string, 0, dinFieldCount)
	for _, p := range perm {
		name := dinBaseOrder[p]
		e, found := byName[name]
		if !found {
			return canon, fmt.Errorf("applyDin: canonical din is missing field %q", name)
		}
		ordered = append(ordered, e)
	}
	return canon[:open+1] + strings.Join(ordered, ",") + canon[closing:], nil
}

// applyDvcPerm swaps the permutation token in "dvc":"<prefix>,<n>,<perm>" for the delivery's.
// No-op when the field or the third comma-field is absent.
func applyDvcPerm(canon, perm string) string {
	const key = `"dvc":"`
	i := strings.Index(canon, key)
	if i < 0 {
		return canon
	}
	start := i + len(key)
	end := strings.IndexByte(canon[start:], '"')
	if end < 0 {
		return canon
	}
	val := canon[start : start+end]
	parts := strings.SplitN(val, ",", 3)
	if len(parts) != 3 {
		return canon
	}
	parts[2] = perm
	return canon[:start] + strings.Join(parts, ",") + canon[start+end:]
}

// findJSONArray locates "<key>":[ ... ] and returns the offsets of its opening and closing
// brackets. Bracket matching is quote- and escape-aware so values containing brackets are safe.
func findJSONArray(s, key string) (open, closing int, ok bool) {
	marker := `"` + key + `":[`
	i := strings.Index(s, marker)
	if i < 0 {
		return 0, 0, false
	}
	open = i + len(marker) - 1
	depth := 0
	inStr, esc := false, false
	for j := open; j < len(s); j++ {
		c := s[j]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return open, j, true
			}
		}
	}
	return 0, 0, false
}

// splitJSONObjects returns the raw text of each top-level {...} element inside a JSON array body,
// preserving each element's exact bytes. Quote- and escape-aware.
func splitJSONObjects(inner string) []string {
	var out []string
	depth, start := 0, -1
	inStr, esc := false, false
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			depth--
			if depth == 0 && start >= 0 {
				out = append(out, inner[start:i+1])
				start = -1
			}
		}
	}
	return out
}
