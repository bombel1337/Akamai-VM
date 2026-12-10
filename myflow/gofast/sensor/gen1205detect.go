package sensor

import "strings"

// gen1205detect.go reads a delivery's SHAPE — whether it is a GEN1205 generation — off the payloads a real
// browser (the wred sandbox) built for it. GEN1205 is PER-DELIVERY: akamai serves mixed script generations
// concurrently and the obfuscated script hides the field set, so it cannot be read statically (0% literal
// overlap between deliveries; the GEN1205 constants are not in the raw/deobfuscated source or the cracked
// string tables). The only reliable source is a sensor the delivery's own code built, which is exactly what
// a sandbox solve produces. The verdict rides ScriptData.Gen1205 into the per-version ImportScriptData cache,
// so it is read once per delivery rotation, never per request, and the generator adapts with no static env.
//
// GEN1205 is TWO INDEPENDENT markers, not one. 2026-12-09 we saw them travel together (7/7 non-GEN1205 captures
// had neither) and so required both; 2026-12-10 the live delivery ECdASLc2 broke that — a real GEN1205 sensor
// (bypass, which clears _abck 3/3 on it) carries the doubled sww AND sww.ext but NO top-level s219 block. A
// single verdict that AND-ed the two mis-classified it as non-GEN1205, so we served the odd-only sww and _abck
// never cleared. So read each marker on its own, and the generator gates each feature on its own signal:
//   - DOUBLED SWW (the _abck-clearing one): every even member s026..s074 repeats its odd twin (s026 is the first
//     even key). This drives expandSwwPairs + sww.ext in the generator; detected here as gen1205.
//   - the top-level s219..s240 block (s219 is its first, delivery-constant member): a SEPARATE feature that only
//     some deliveries carry. Drives addScriptGenV2Fields; detected here as scriptGenV2.
// Each marker is structural (a stray field cannot synthesise the even-sww run or the s219 block), so reading
// them off the sandbox sensor the delivery's own code built is reliable; the 7/7 true-negative still holds since
// those captures have neither marker.

// DetectGen1205FromPayloads reads the two generation markers of the delivery that built these payloads off the
// fullest decodable grid: gen1205 (the doubled sww) and scriptGenV2 (the top-level s219 block). ok is false when
// no payload could be decoded with key (so a caller never caches a guess). key is the transpose key.
func DetectGen1205FromPayloads(payloads []string, key int) (gen1205, scriptGenV2, ok bool) {
	best := ""
	for _, p := range payloads {
		if r := DecodeV3(p); r.OK {
			if g := InvTransposeGrid(r.Plain, key); len(g) > len(best) {
				best = g
			}
		}
	}
	if best == "" {
		return false, false, false
	}
	return gridIsGen1205(best), gridHasScriptGenV2(best), true
}

// gridIsGen1205 reports whether a decoded, inverse-transposed grid carries the DOUBLED SWW — the even twin s026
// inside the sww object. This is the marker that governs whether _abck clears (ECdASLc2 A/B, 2026-12-10), and it
// is read off the sandbox sensor (what the delivery's own code built), not a donor, so a donor-carried artifact
// cannot flip it.
func gridIsGen1205(grid string) bool {
	sww, ok := GetGridField(grid, "sww")
	if !ok {
		return false
	}
	return strings.Contains(sww, `"s026"`)
}

// gridHasScriptGenV2 reports whether the grid carries the top-level s219..s240 block (s219 its first member) —
// a generation feature independent of the doubled sww: some GEN1205 deliveries have it, some (ECdASLc2) do not.
func gridHasScriptGenV2(grid string) bool {
	return strings.Contains(grid, `"s219"`)
}
