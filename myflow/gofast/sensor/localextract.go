package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gofast/akamai/proc"
)

// localextract.go recovers a delivery's ScriptData WITHOUT any third-party API, by running the akamai
// script in Node (jsrun/akrun.js) so akamai's own code builds real v3 sensors, then reading the four
// per-delivery constants back out of what it produced.
//
// This is the intended replacement for roolink.go's /parse. Use `gofast parse --local <script>
// --compare <capture.json>` to score it against known-good values.
//
// STATUS (measured 2026-08-19 against the cleared delivery De1NvM9i…):
//
//	ver — CORRECT. akrun's sensors carry the delivery's real section0.
//	key — CORRECT. Recovered from akamai's OWN shuffle pair (pre->post full-permutation match), the
//	      same reliable path ExtractSeed uses. Content-independent, no reference sensor needed.
//	din — the pre-transpose CANONICAL this extractor reads emits the din block in dinBaseOrder, i.e.
//	      unpermuted ([0 1 2 … 22]) — the permuting step is not visible in that intermediate. So
//	      extractedFromRun's canonical din stays UNUSABLE and its confidence is not set from here.
//	      HOWEVER (2026-11-13) node's POSTED sensor — the body the script actually builds and would send —
//	      DOES carry the real permutation for the current delivery family: the script selects a baked Ht
//	      table and applies it when serialising. ResolveDinLocally (localver.go) reads din off that posted
//	      sensor and accepts it only when it is non-identity and equals one of the statically-read Ht
//	      candidates, which is safe where the canonical reading was not. Older deliveries still come out
//	      identity under the mock and are correctly refused there.
//	dvc — CORRECT. Re-measured 2026-09-09 against four captures carrying their real constants
//	      (akrundin_test.go): 4/4 byte-exact, ver and key likewise 4/4.
//
//	      It was previously recorded here as "nearly right: one character differs" (`d+j+g+i^b+…` vs
//	      `d+j+g+i+b+…`). That was not a content difference — akrun REWROTE the script before eval for
//	      its VM-dump hook, and akamai's per-family string decoders are seeded by a self-hash of the
//	      source, so every decoded string came out subtly wrong. With the rewrite made opt-in
//	      (AKRUN_VM_DUMP=1) the discrepancy is gone.
//
// So this extractor is authoritative for ver, key and dvc, and NOT for din. ExtractedScriptData reports
// per-field confidence rather than silently returning values that look plausible but are wrong.

// ExtractConfidence records, per field, whether the local extraction is trustworthy.
type ExtractConfidence struct {
	Ver bool
	Key bool
	Din bool
	Dvc bool
}

// ExtractedScriptData is a local extraction plus what is known about its reliability.
type ExtractedScriptData struct {
	Data       ScriptData
	Confidence ExtractConfidence
	// Canonical is the pre-transpose grid akrun's run produced, kept for diagnosis.
	Canonical string
	// SeedCandidate is a transpose seed that WAS found but is not trusted on its own, because section0
	// came from the same table crack and did not resolve (staticextract.go). It is not a usable constant;
	// it exists so a caller holding other evidence — a cached delivery matching this script's din and dvc
	// — can recognise the same version.
	SeedCandidate int
	// AjrInferred marks an ajr format whose push/unshift was inferred rather than stated in the source
	// (pipeline.AjrFormat.MethodInferred). serve confirms such a format against the script's own payloads
	// when node is available.
	AjrInferred bool
	// AjrPartial is an ajr format whose shape was read but whose last parameter was not (a divisors head:
	// the list limit is known, the max/min reducer is a decoder-hidden name). serve passes it to the
	// payload inference as a hint, so a handful of samples cannot be ambiguous about the parameter that
	// WAS read.
	AjrPartial *AjrEncoding
	// Notes carries human-readable detail about anything that could not be recovered.
	Notes []string
}

// akrunOutput is the machine-readable part of an akrun run.
type akrunOutput struct {
	Sensors   []string
	ShufPairs []struct{ Pre, Post string }
}

// runAkrun executes jsrun/akrun.js against the script and parses its stdout contract.
func runAkrun(script, bmsz, ua, abck string) (akrunOutput, error) {
	var out akrunOutput
	f, err := os.CreateTemp("", "aklocal-*.js")
	if err != nil {
		return out, err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		return out, err
	}
	f.Close()

	if ua == "" {
		ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	}
	cmd := proc.Hidden(exec.Command("node", filepath.Join(jsrunDir, "akrun.js"), f.Name(), ua, bmsz))
	cmd.Env = os.Environ()
	if abck != "" {
		cmd.Env = append(cmd.Env, "GOFAST_ABCK="+abck)
	}
	stdout, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return out, fmt.Errorf("akrun: %s", tailStr(string(ee.Stderr), 300))
		}
		return out, fmt.Errorf("akrun: %w (is `node` on PATH and jsrun set up?)", err)
	}
	for _, ln := range strings.Split(string(stdout), "\n") {
		switch {
		case strings.HasPrefix(ln, "V3SENSORS="):
			_ = json.Unmarshal([]byte(strings.TrimPrefix(ln, "V3SENSORS=")), &out.Sensors)
		case strings.HasPrefix(ln, "SHUFPAIRS="):
			_ = json.Unmarshal([]byte(strings.TrimPrefix(ln, "SHUFPAIRS=")), &out.ShufPairs)
		}
	}
	if len(out.Sensors) == 0 && len(out.ShufPairs) == 0 {
		return out, fmt.Errorf("akrun produced no v3 sensor or shuffle pair (env-detection or build gate?)")
	}
	return out, nil
}

// ExtractScriptDataLocal recovers what it can of a delivery's ScriptData using only the script + Node.
// It never guesses: fields it cannot establish are left zero and flagged in Confidence/Notes.
func ExtractScriptDataLocal(script, bmsz, ua, abck string) (ExtractedScriptData, error) {
	run, err := runAkrun(script, bmsz, ua, abck)
	if err != nil {
		return ExtractedScriptData{}, err
	}
	return extractedFromRun(run), nil
}

// extractedFromRun reads the constants out of one akrun run, so a caller that also needs the run's
// sensors (localver.go reads the ajr format off them) pays for a single node spawn, not two.
func extractedFromRun(run akrunOutput) ExtractedScriptData {
	var res ExtractedScriptData

	// KEY — from akamai's own shuffle pair. bruteSeedFromPair demands the full pre->post permutation
	// match, so it yields the exact seed rather than a collision (RE_STATE S11cont3).
	for _, p := range run.ShufPairs {
		if s, ok := bruteSeedFromPair(p.Pre, p.Post); ok {
			res.Data.Key = s
			res.Confidence.Key = true
			break
		}
	}

	// VER — the section0 every built sensor carries.
	for _, sd := range run.Sensors {
		if r := DecodeV3(sd); r.OK && len(r.Section0) == 44 {
			res.Data.Ver = r.Section0
			res.Confidence.Ver = true
			break
		}
	}

	// CANONICAL — prefer the shuffle pair's pre (that IS the pre-transpose grid); else invert a sensor
	// with the recovered key.
	for _, p := range run.ShufPairs {
		if strings.Contains(p.Pre, `"ver"`) && strings.Contains(p.Pre, `"din"`) {
			res.Canonical = p.Pre
			break
		}
	}
	if res.Canonical == "" && res.Confidence.Key {
		for _, sd := range run.Sensors {
			if r := DecodeV3(sd); r.OK {
				if c := invTranspose(r.Plain, ":", res.Data.Key); json.Valid([]byte(c)) {
					res.Canonical = c
					break
				}
			}
		}
	}
	if res.Canonical == "" {
		res.Notes = append(res.Notes, "no canonical grid recovered: din/dvc unavailable")
		return res
	}

	// DIN — read the block's field order and map back through dinBaseOrder. Under the Node mock this
	// comes out as the identity permutation, which is NOT the delivery's, so it is reported but never
	// marked confident until that is solved.
	if perm, ok := dinPermFromCanonical(res.Canonical); ok {
		res.Data.Din = perm
		if isIdentityPerm(perm) {
			res.Notes = append(res.Notes,
				"din is the IDENTITY permutation — akrun's Node mock does not run the permuting step, "+
					"so this is the script's base order, not this delivery's. Do not ship it.")
		} else {
			// A non-identity perm from Node would be new behaviour worth trusting-but-verifying.
			res.Confidence.Din = true
		}
	} else {
		res.Notes = append(res.Notes, "din block not found in the recovered canonical")
	}

	// DVC — the third comma-field of the dvc value, normalised.
	if v, ok := dvcPermFromCanonical(res.Canonical); ok {
		norm := normalizeDvcPerm(v)
		res.Data.Dvc = norm
		// A REAL payload's dvc is ground truth for its delivery, whatever its length. Only reject a token
		// that is malformed — repeated letters, or letters outside the vocabulary — which means we misread
		// it rather than that the delivery is short.
		if err := validDvcPerm(norm); err != nil {
			res.Confidence.Dvc = false
			res.Notes = append(res.Notes, "dvc read from the reference sensor is unusable: "+err.Error())
		} else {
			res.Confidence.Dvc = true
		}
		if norm != v {
			res.Notes = append(res.Notes, fmt.Sprintf(
				"dvc separator normalised: %q -> %q (same letter permutation; the Node mock emits a stray "+
					"delimiter, the ORDER is what carries the meaning)", v, norm))
		}
	} else {
		res.Notes = append(res.Notes, "dvc field not found in the recovered canonical")
	}

	return res
}

// dinPermFromCanonical maps a canonical grid's din field order back to indices into dinBaseOrder.
func dinPermFromCanonical(canon string) ([]int, bool) {
	open, closing, ok := findJSONArray(canon, "din")
	if !ok {
		return nil, false
	}
	elems := splitJSONObjects(canon[open+1 : closing])
	if len(elems) != dinFieldCount {
		return nil, false
	}
	perm := make([]int, 0, dinFieldCount)
	for _, e := range elems {
		name := FieldKey(strings.TrimPrefix(e, "{"))
		idx := -1
		for i, b := range dinBaseOrder {
			if b == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, false
		}
		perm = append(perm, idx)
	}
	return perm, true
}

// dvcPermFromCanonical returns the permutation token from "dvc":"<prefix>,<n>,<perm>".
func dvcPermFromCanonical(canon string) (string, bool) {
	const key = `"dvc":"`
	i := strings.Index(canon, key)
	if i < 0 {
		return "", false
	}
	start := i + len(key)
	end := strings.IndexByte(canon[start:], '"')
	if end < 0 {
		return "", false
	}
	parts := strings.SplitN(canon[start:start+end], ",", 3)
	if len(parts) != 3 {
		return "", false
	}
	return parts[2], true
}

// normalizeDvcPerm rebuilds a dvc permutation token into its canonical `<letter>+` form.
//
// The token encodes an ORDER of single letters; the '+' between them is only a delimiter. akrun's Node
// run emits the right letters but occasionally a stray delimiter (observed `d+j+g+i^b+…` where the real
// value is `d+j+g+i+b+…` — same 12 letters, same order). Re-emitting from the letter sequence recovers
// the real token exactly. Returns "" if the token holds no letters.
func normalizeDvcPerm(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if c := v[i]; c >= 'a' && c <= 'z' {
			b.WriteByte(c)
			b.WriteByte('+')
		}
	}
	return b.String()
}

func isIdentityPerm(p []int) bool {
	for i, v := range p {
		if i != v {
			return false
		}
	}
	return true
}
