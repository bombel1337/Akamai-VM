package sensor

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

// FieldDiff is one field whose value differs between a real captured sensor and the
// one we generate for the same seed/anchor.
type FieldDiff struct {
	Field string `json:"field"`
	Real  string `json:"real"`
	Gen   string `json:"gen"`
}

// DiffResult summarizes how a generated sensor differs from a real captured one. It's
// the iteration aid: POST a known-good (accepted) sensor, see exactly which fields our
// generator gets wrong — the remaining work is almost entirely the dynamic counters.
type DiffResult struct {
	Seed          int         `json:"seed"`
	Section0Match bool        `json:"section0_match"`
	MetaMatch     bool        `json:"meta_match"`
	FieldsTotal   int         `json:"fields_total"`
	Matching      int         `json:"matching"`
	Differing     []FieldDiff `json:"differing"`
	OnlyReal      []string    `json:"only_real"`
	OnlyGen       []string    `json:"only_gen"`
	Note          string      `json:"note"`
}

// fieldRe captures "name":value pairs (string-quoted or up to the next delimiter). The
// transpose shuffles field ORDER per-POST but keeps name:value together, so comparing by
// NAME is the correct way to diff two sensors.
var fieldRe = regexp.MustCompile(`"(\w+)":("[^"]*"|[^,}\]]*)`)

func parseFields(plain string) map[string]string {
	out := map[string]string{}
	for _, m := range fieldRe.FindAllStringSubmatch(plain, -1) {
		if _, seen := out[m[1]]; !seen { // first occurrence wins
			out[m[1]] = m[2]
		}
	}
	return out
}

// Diff decodes a real captured sensor, generates one for the SAME seed and session anchor
// (so the cipher keystream and timing line up), then compares the two plaintext grids by
// field name. Section0/meta are compared separately (they come from the template).
func Diff(realSensorData string) (DiffResult, error) {
	r := DecodeV3(realSensorData)
	if !r.OK {
		return DiffResult{}, fmt.Errorf("decode real sensor: %s", r.Reason)
	}

	// match the real sensor's seed and session anchor so only field-content deltas remain.
	var anchor int64
	if a := anchorEpochRe.FindString(r.Plain); a != "" {
		anchor, _ = strconv.ParseInt(a, 10, 64)
	}
	o := tmpl.OrigInputs
	in := SensorInput{
		UserAgent:      o.UserAgent,
		PageUrl:        "https://" + o.PageUrlHost,
		ScriptUrl:      "https://www.zalando.pl/x/" + o.ScriptToken + "/y",
		AcceptLanguage: o.Locale,
		Bmsz:           fmt.Sprintf("x~%d~y", r.Seed), // force the same cipher seed
	}
	genBody, err := Generate(in, anchor)
	if err != nil {
		return DiffResult{}, fmt.Errorf("generate: %w", err)
	}
	g := DecodeV3(genBody)
	if !g.OK {
		return DiffResult{}, fmt.Errorf("decode generated sensor: %s", g.Reason)
	}

	realF := parseFields(r.Plain)
	genF := parseFields(g.Plain)

	res := DiffResult{
		Seed:          r.Seed,
		Section0Match: r.Section0 == g.Section0,
		MetaMatch:     r.Meta == g.Meta,
		FieldsTotal:   len(realF),
	}
	for name, rv := range realF {
		gv, ok := genF[name]
		if !ok {
			res.OnlyReal = append(res.OnlyReal, name)
			continue
		}
		if rv == gv {
			res.Matching++
		} else {
			res.Differing = append(res.Differing, FieldDiff{Field: name, Real: rv, Gen: gv})
		}
	}
	for name := range genF {
		if _, ok := realF[name]; !ok {
			res.OnlyGen = append(res.OnlyGen, name)
		}
	}
	sort.Strings(res.OnlyReal)
	sort.Strings(res.OnlyGen)
	sort.Slice(res.Differing, func(i, j int) bool { return res.Differing[i].Field < res.Differing[j].Field })
	res.Note = "RELIABLE: section0_match, meta_match, only_real/only_gen (field-name set). " +
		"VALUE diffs are reliable only when the real sensor is from the SAME script rotation as the template; " +
		"deeply-nested fields may show false diffs because each POST has a different transpose order."
	return res, nil
}
