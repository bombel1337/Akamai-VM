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

	// ---- the UNAUDITED half of the grid. The eight groups above were built around what gofast SYNTHESIZES
	// per post; everything below is what it copies from the canonical and mostly leaves alone. Nothing had
	// ever tested them, which is exactly why the forward sweep could clear every arm while the real posts
	// still failed. scanJSONValue is depth-aware, so naming a container ("din", "sww", "dsi", "fwd") moves
	// the WHOLE block in one substitution.
	"device":  {"din"}, // navigator/screen/hardware block — note it also contains ran and hal
	"sww":     {"sww"}, // s024-s074: UA data, timezone, locale, WebGL vendor/renderer
	"dsi":     {"dsi"}, // get/set/ico/ift/xof/xot/wev/wre/iks/lds/sst
	"fwd":     {"fwd"}, // fmh/fmz/ssh
	"mstrest": {"tevl", "pevl", "it", "tc", "rval", "rcfp", "nfas", "jsrf", "signals", "mwd", "hea", "srd", "pc"},
	"misc": {"fpt", "fpc", "eem", "pev", "o9", "tev", "sde", "per", "wsl", "hls", "pde", "pus", "ffl",
		"nte", "mte", "pnte", "pmte", "tab", "sws", "mis", "og", "s017", "s003", "s002", "s157", "s158",
		"s162", "s163", "s173"},
	// Current script-generation fields added by scriptgen.go. Their values need their own arm.
	"s1xx": {"s166", "s170", "s171", "s172", "s177", "s180", "s181", "s183", "s184"},

	// uaset: din and sww together. The userAgent is stored in BOTH (din.ua, sww.s041/s042 + the s047/s048
	// brand versions), so moving one without the other posts a grid that disagrees with itself about which
	// browser it is — a fault the substitution invents. Use this instead of `device` or `sww` alone
	// whenever the two sides' UAs differ.
	"uaset": {"din", "sww"},

	// f3 and meta ride in the PLAINTEXT PREFIX, not the grid, so vendorBisect handles them by overriding
	// the re-encoded prefix instead of substituting a field — the empty list is deliberate. They are
	// registered here so `--groups f3` resolves; previously only `--fields f3` did, and `--groups f3,meta`
	// silently reported "skipping unknown group".
	"f3":   {},
	"meta": {},

	// prefix: f3 AND meta in one arm — the whole outside-the-grid surface, since the leading "3;0;1", the
	// cipher seed and section0 are shared by both sides. It is the direct complement of running
	// `everything` on the vendor carrier, and the pair brackets the payload: grid vs not-grid.
	"prefix": {},

	// Control arms, handled entirely by vendorBisect — empty lists for the same reason as f3/meta.
	// `control` posts our payloads with the body corrupted and MUST fail; `vendorbase` posts the vendor's
	// untouched and MUST clear. Interleave them with real arms to measure the noise floor in the same
	// burst of sessions the real arms run in.
	"control":    {},
	"vendorbase": {},

	// dvcset: the dvc inputs, CLOSED OVER THEIR OWN COUPLINGS. A first cut listed only what the hash
	// eats — tovl/delt/ajr/ajt/sts/dvc — and broke live while `counters` and `ajr` each cleared, because
	// tovl and delt are themselves paired to fields it left behind (login.go: delt == ssts, tst ≈ 0.9·tovl,
	// mevl/mc track the mouse stream). Moving half of a pair is what a group must never do: the closure is
	// part of the group's definition, not a detail.
	"dvcset": {"tovl", "tst", "mevl", "mc", "delt", "ssts", "ajr", "ajt", "sts", "dvc"},

	// dvcprefix: substitutes NOTHING. With --dvc-sync it re-derives the dvc PREFIX over the vendor's own
	// untouched fields and keeps the vendor's n and permutation — an isolated live test of our dvc
	// algorithm alone. Clears => the port is right and the server accepts a prefix we computed.
	"dvcprefix": {},
}

// "everything" is every GRID field the named groups cover, as one arm — now the whole grid, since the
// device/sww/dsi/fwd/mstrest/misc groups were added. What it still does NOT reach is the plaintext prefix
// (f3, meta), section0, and the transport; run `--groups f3,meta` for the first of those.
//
// On the vendor carrier it asks "are ALL our grid values jointly acceptable?"; on ours, the exact
// complement, "does replacing all of them with the vendor's rescue us?". Read the pair together: if both
// clear while our own untouched posts fail, no single side is at fault and the failure needs OUR values on
// BOTH sides of whatever line the arms drew — narrow by re-running the sweep at group granularity on the
// carrier that cleared.
func init() {
	seen := map[string]bool{}
	var all []string
	for _, name := range BisectGroupNames() {
		for _, f := range BisectGroups[name] {
			if !seen[f] {
				seen[f] = true
				all = append(all, f)
			}
		}
	}
	BisectGroups["everything"] = all
}

// BisectGroupNames lists the groups that between them cover the WHOLE grid, in a stable order. The
// synthesized groups come first, then the copied-from-canonical blocks. f3 and meta are deliberately
// absent: they live in the plaintext prefix, so they are neither part of a grid sweep nor of
// "everything" — run them by name.
func BisectGroupNames() []string {
	return []string{
		"counters", "keyboard", "mouse", "ajr", "streams", "devmotion", "perf", "identity",
		"device", "sww", "dsi", "fwd", "mstrest", "misc", "s1xx",
	}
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
