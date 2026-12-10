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
// GEN1205 markers (all present together on a GEN1205 full post, all absent on a non-GEN1205 one — confirmed
// 2026-12-09 across seven non-GEN1205 sandbox captures, true-negative 7/7):
//   - the top-level s219..s240 block (s219 is its first, delivery-constant member)
//   - the doubled sww: every even member s026..s074 repeats its odd twin (s026 is the first even key)
// Both are structural and load-bearing; the detector requires BOTH so a stray field can never flip the
// verdict. (perf and sww.ext travel with the block but are weaker signals — perf varies per session.)

// DetectGen1205FromPayloads reports whether the delivery that built these payloads is a GEN1205 generation,
// reading the fullest decodable grid. ok is false when no payload could be decoded with key (so a caller
// never caches a guess). key is the delivery's transpose key (ScriptData.Key).
func DetectGen1205FromPayloads(payloads []string, key int) (gen1205, ok bool) {
	best := ""
	for _, p := range payloads {
		if r := DecodeV3(p); r.OK {
			if g := InvTransposeGrid(r.Plain, key); len(g) > len(best) {
				best = g
			}
		}
	}
	if best == "" {
		return false, false
	}
	return gridIsGen1205(best), true
}

// gridIsGen1205 reports whether a decoded, inverse-transposed grid carries the GEN1205 shape. It needs the
// top-level s219 block AND the doubled sww (even twin s026 inside the sww object) — both, so neither a stray
// top-level field nor a donor-carried sww artifact can flip the verdict alone.
func gridIsGen1205(grid string) bool {
	if !strings.Contains(grid, `"s219"`) {
		return false
	}
	sww, ok := GetGridField(grid, "sww")
	if !ok {
		return false
	}
	return strings.Contains(sww, `"s026"`)
}
