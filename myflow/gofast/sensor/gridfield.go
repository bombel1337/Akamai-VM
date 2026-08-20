package sensor

import (
	"strconv"
	"strings"
)

// backslashByte is JSON's string-escape character (0x5C).
const backslashByte = byte(92)

// gridfield.go does surgical field substitution on a canonical grid's TEXT.
//
// It exists for the bisect harness: because gofast's encoder reproduces a vendor payload byte for byte
// (vendor_roundtrip_test.go), we can take the vendor's own CLEARED grid, swap in one of our values, and
// re-encode. Whatever then stops clearing is the offending field. That is a direct measurement, unlike
// diffing two grids and guessing which of the differences matters.
//
// Text surgery rather than unmarshal/marshal: the grid is a byte-exact capture and re-serialising it
// would rewrite number formatting and key order across the whole document, changing far more than the
// field under test.

// SetGridField replaces the value of the first `"name":` occurrence, whatever its depth. value must be
// the complete JSON text of the replacement (quoted for strings). Returns the grid unchanged when the
// field is absent.
func SetGridField(canon, name, value string) string {
	marker := `"` + name + `":`
	i := strings.Index(canon, marker)
	if i < 0 {
		return canon
	}
	start := i + len(marker)
	end := scanJSONValue(canon, start)
	if end < 0 {
		return canon
	}
	return canon[:start] + value + canon[end:]
}

// GetGridField returns the raw JSON text of a field's value.
func GetGridField(canon, name string) (string, bool) {
	marker := `"` + name + `":`
	i := strings.Index(canon, marker)
	if i < 0 {
		return "", false
	}
	start := i + len(marker)
	end := scanJSONValue(canon, start)
	if end < 0 {
		return "", false
	}
	return canon[start:end], true
}

// scanJSONValue returns the offset just past the value beginning at start. Quote- and escape-aware, and
// depth-aware so nested objects/arrays are consumed whole.
func scanJSONValue(s string, start int) int {
	depth := 0
	inStr, esc := false, false
	for j := start; j < len(s); j++ {
		c := s[j]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == backslashByte:
				esc = true
			case c == '"':
				inStr = false
				if depth == 0 {
					return j + 1
				}
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return j
			}
			depth--
			if depth == 0 {
				return j + 1
			}
		case ',':
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// BisectGroups maps a group name to the grid fields it covers. The grouping is by what PRODUCES the
// values, so a failing group points at one piece of gofast rather than one arbitrary field.
var BisectGroups = map[string][]string{
	"counters":  {"mc", "mevl", "tovl", "tst", "ssts", "delt", "fct"},
	"keyboard":  {"kev", "if", "tcd", "te", "pte", "kc", "kevl"},
	"mouse":     {"mev"},
	"ajr":       {"ajr", "ajt"},
	"streams":   {"ffs", "inf", "vev", "oev"},
	"devmotion": {"dme", "doe", "dmvl", "devl"},
	"perf":      {"s148", "s150", "s151", "s153", "s127", "jsrf1", "jsrf2", "dd2", "ww8"},
	"identity":  {"tid", "sts", "hal", "ran", "dvc"},
}

// BisectGroupNames lists the groups in a stable order.
func BisectGroupNames() []string {
	return []string{"counters", "keyboard", "mouse", "ajr", "streams", "devmotion", "perf", "identity"}
}

// ApplyGroup copies every field of one group from src into dst, returning the new grid and the fields
// that were actually substituted.
func ApplyGroup(dst, src string, fields []string) (string, []string) {
	var applied []string
	for _, f := range fields {
		v, ok := GetGridField(src, f)
		if !ok {
			continue
		}
		before := dst
		dst = SetGridField(dst, f, v)
		if dst != before {
			applied = append(applied, f)
		}
	}
	return dst, applied
}

// InvTransposeGrid reverses the wire transpose, giving back the canonical grid text.
func InvTransposeGrid(plain string, transposeSeed int) string {
	return invTranspose(plain, ":", transposeSeed)
}

// ReEncode rebuilds a wire sensor from a MODIFIED canonical grid, reusing the original's prefix,
// section0 and meta. Only the grid changes; the encoding is the same path proven byte-exact against
// vendor payloads (vendor_roundtrip_test.go), so a behavioural difference after ReEncode is caused by
// the grid edit and nothing else.
func ReEncode(original, newCanonical string, transposeSeed int) string {
	return ReEncodeWith(original, newCanonical, transposeSeed, "", "")
}

// ReEncodeWith is ReEncode with optional overrides for the two PLAINTEXT-PREFIX fields the grid does
// not contain: f3 (the prefix's 4th field) and meta. An empty override keeps the original. This is
// what lets `vendor bisect` test f3 and meta — they ride outside the encrypted grid, so grid
// substitution cannot reach them.
func ReEncodeWith(original, newCanonical string, transposeSeed int, f3Override, metaOverride string) string {
	m := prefixRe.FindString(original)
	if m == "" {
		return original
	}
	sec := strings.Split(original[len(m):], ";")
	if len(sec) < 3 {
		return original
	}
	prefixFields := strings.Split(strings.TrimSuffix(m, ";"), ";")
	seed := atoiOr(prefixFields[seedField], 0)
	if f3Override != "" && len(prefixFields) > 3 {
		prefixFields[3] = f3Override
	}
	prefix := strings.Join(prefixFields, ";") + ";"
	meta := sec[1]
	if metaOverride != "" {
		meta = metaOverride
	}
	return prefix + encodeV3(sec[0], meta, seed, transpose(newCanonical, ":", transposeSeed))
}

// RewriteAjrCol3 rewrites the ajr field's tail col3 (the session-elapsed timing, ~ssts) to a new value
// inside a canonical grid. Used by the bisect to keep an ajr coupled to the grid it is transplanted
// into. ssts is passed as its raw JSON text (a number). No-op if ajr is absent or idle (col3 is small
// on idle posts and not ssts-coupled there).
func RewriteAjrCol3(canon, sstsRaw string) string {
	v, ok := GetGridField(canon, "ajr")
	if !ok {
		return canon
	}
	inner := strings.Trim(v, `"`)
	parts := strings.Split(inner, "|")
	if len(parts) != 3 || parts[1] == "-1" { // idle post: col3 not ssts-coupled
		return canon
	}
	tail := strings.Split(parts[2], ",")
	if len(tail) < 3 {
		return canon
	}
	ssts := strings.TrimSpace(sstsRaw)
	// col3 sits a few hundred ms below ssts
	if n := atoiOr(ssts, 0); n > 400 {
		ssts = strconv.Itoa(n - 200)
	}
	tail[2] = ssts
	parts[2] = strings.Join(tail, ",")
	return SetGridField(canon, "ajr", `"`+strings.Join(parts, "|")+`"`)
}

// PrefixF3 returns the f3 field (index 3) of a wire payload's prefix.
func PrefixF3(payload string) string {
	m := prefixRe.FindString(payload)
	if m == "" {
		return ""
	}
	f := strings.Split(strings.TrimSuffix(m, ";"), ";")
	if len(f) > 3 {
		return f[3]
	}
	return ""
}

// PayloadMeta returns the meta CSV (section field[1]) of a wire payload.
func PayloadMeta(payload string) string {
	m := prefixRe.FindString(payload)
	if m == "" {
		return ""
	}
	sec := strings.Split(payload[len(m):], ";")
	if len(sec) < 2 {
		return ""
	}
	return sec[1]
}
