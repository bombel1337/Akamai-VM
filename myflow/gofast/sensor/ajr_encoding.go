package sensor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// AjrEncoding describes the head of ajr, which varies between script deliveries.
// The September 12 capture hashes the sum; the September 16 delivery rotates
// the five tail columns and joins them with commas. Neither is a global default
// for a newly fetched script.
type AjrEncoding struct {
	Kind   string `json:"kind"`
	Rotate int    `json:"rotate,omitempty"`
}

func (a AjrEncoding) Valid() error {
	if a.Kind == "sha256-sum" && a.Rotate == 0 {
		return nil
	}
	if a.Kind == "rotate-tail" && a.Rotate >= 0 && a.Rotate < 5 {
		return nil
	}
	return fmt.Errorf("unsupported ajr encoding %q (rotation %d)", a.Kind, a.Rotate)
}

func (a AjrEncoding) head(tail []int) string {
	if err := a.Valid(); err != nil {
		panic(err) // never silently emit a guessed encoding
	}
	if a.Kind == "rotate-tail" {
		if len(tail) != 5 {
			panic("rotate-tail ajr requires five columns")
		}
		cols := make([]string, 5)
		for i := range cols {
			cols[i] = strconv.Itoa(tail[(i+a.Rotate)%5])
		}
		return strings.Join(cols, ",")
	}
	sum := 0
	for _, n := range tail {
		sum += n
	}
	h := sha256.Sum256([]byte(strconv.Itoa(sum)))
	return base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(h[:])))
}

// InferAjrEncoding requires a unique rule explaining at least two distinct
// samples from the script's own output. Unknown or ambiguous forms are errors.
func InferAjrEncoding(samples []string) (*AjrEncoding, error) {
	candidates := []AjrEncoding{{Kind: "sha256-sum"}}
	for rotation := 0; rotation < 5; rotation++ {
		candidates = append(candidates, AjrEncoding{Kind: "rotate-tail", Rotate: rotation})
	}
	seen := map[string]bool{}
	for _, sample := range samples {
		if seen[sample] {
			continue
		}
		seen[sample] = true
		parts := strings.Split(sample, "|")
		if len(parts) != 3 {
			return nil, fmt.Errorf("malformed ajr sample")
		}
		var tail []int
		for _, column := range strings.Split(parts[2], ",") {
			n, err := strconv.Atoi(column)
			if err != nil {
				return nil, fmt.Errorf("non-numeric ajr tail")
			}
			tail = append(tail, n)
		}
		remaining := candidates[:0]
		for _, candidate := range candidates {
			if candidate.Kind == "rotate-tail" && len(tail) != 5 {
				continue
			}
			if candidate.head(tail) == parts[0] {
				remaining = append(remaining, candidate)
			}
		}
		candidates = remaining
	}
	if len(seen) < 2 || len(candidates) != 1 {
		return nil, fmt.Errorf("ajr encoding unresolved: %d distinct samples, %d matching rules", len(seen), len(candidates))
	}
	return &candidates[0], nil
}

// AjrEncodingFromPayloads uses a verified delivery key, preserving the ciphertext
// exactly. It does not infer a rule from gofast-generated reference payloads.
func AjrEncodingFromPayloads(payloads []string, key int, version string) (*AjrEncoding, error) {
	var samples []string
	for _, wire := range payloads {
		d := DecodeV3(wire)
		if !d.OK || d.Section0 != version {
			return nil, fmt.Errorf("ajr sample belongs to an unreadable or different delivery")
		}
		grid := InvTransposeGrid(d.Plain, key)
		if !json.Valid([]byte(grid)) {
			return nil, fmt.Errorf("ajr sample does not decode with the delivery key")
		}
		value, ok := GetGridField(grid, "ajr")
		var sample string
		if !ok || json.Unmarshal([]byte(value), &sample) != nil {
			return nil, fmt.Errorf("script output has no ajr field")
		}
		samples = append(samples, sample)
	}
	return InferAjrEncoding(samples)
}

// ResolveAjrEncoding runs the exact supplied script locally once per session.
// The resulting rule is carried in Context through ScriptData. Running with the
// caller's inputs avoids assuming a rule inferred for some other session.
func ResolveAjrEncoding(script, bmsz, ua, abck string, delivery ScriptData) (*AjrEncoding, error) {
	if strings.TrimSpace(script) == "" {
		return nil, fmt.Errorf("script is required to resolve ajr encoding")
	}
	run, err := runAkrun(script, bmsz, ua, abck)
	if err != nil {
		return nil, err
	}
	return AjrEncodingFromPayloads(run.Sensors, delivery.Key, delivery.Ver)
}
