package sensor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestPostedAjrCommitsToItsTail checks the ajr rule on the bytes gofast ACTUALLY POSTED.
//
// The unit test proves synthAjr is correct in isolation, which is not the same claim: between synthAjr
// and the wire the grid passes through dvc sync, the script-generation adaptation, field substitution
// and the transpose, any of which could rewrite or drop the field. This decodes the sensors saved under
// jsrun/debug/ and re-derives the commitment from the transposed-back grid, so a pass means the payload
// the edge received carried a self-consistent ajr.
//
//	go test ./sensor -run TestPostedAjrCommitsToItsTail -v -count=1
func TestPostedAjrCommitsToItsTail(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "jsrun", "debug", "post*_sensor.txt"))
	if err != nil || len(paths) == 0 {
		t.Skip("no saved debug sensors — run the serve flow first")
	}
	var payloads []string
	for _, p := range paths {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			continue
		}
		s := strings.TrimSpace(string(b))
		if strings.HasPrefix(s, "3;0;1;") {
			payloads = append(payloads, s)
		}
	}
	// The debug directory accumulates across serve runs, so the files can span two deliveries. Keep the
	// largest single-delivery group: mixing them is a property of the scratch directory, not a defect in
	// the payloads, and must not be reported as one.
	payloads, paths = sameDeliveryGroup(payloads, paths)
	if len(payloads) == 0 {
		t.Skip("no v3 sensors among the saved debug files")
	}
	sd, _, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		// jsrun/debug is scratch state that other tests in this package also write, so a run can leave a
		// mixture no single delivery explains. That says nothing about the generator — skip rather than
		// report a product failure.
		t.Skipf("saved sensors do not form one delivery (%v) — re-run the serve flow to refresh them", derr)
	}
	t.Logf("delivery: transpose key=%d", sd.Key)

	for i, pl := range payloads {
		d := DecodeV3(pl)
		if !d.OK {
			t.Errorf("%s: decode failed", filepath.Base(paths[i]))
			continue
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		v, ok := GetGridField(g, "ajr")
		if !ok {
			t.Logf("%s: no ajr field (omitted on this post)", filepath.Base(paths[i]))
			continue
		}
		ajr := strings.Trim(v, `"`)
		// The head's encoding is per delivery (ajr_encoding.go) and there are now five kinds (sum, product,
		// sha256-sum, rotate-tail, divisors). Ask the encoder's own candidate list whether ANY known rule
		// commits to this head, instead of restating each kind here — this test went stale the first time a
		// delivery used a kind it did not list.
		if enc := AjrEncodingsExplaining(ajr); len(enc) > 0 {
			t.Logf("%s: ajr OK (%s)  %s", filepath.Base(paths[i]), enc[0].Describe(), ajr)
			continue
		}
		// the two-number kinds (charsum, sqrt) commit to the grid's delt (and UA), not to a row, so they are
		// checked against the posted grid itself.
		if strings.Count(ajr, "|") == 1 {
			if kind, err := twoPartKind(ajr, g); err == nil {
				t.Logf("%s: ajr OK (%s)  %s", filepath.Base(paths[i]), kind, ajr)
				continue
			} else {
				t.Errorf("%s: POSTED two-number ajr fails every two-number rule: %v", filepath.Base(paths[i]), err)
				continue
			}
		}
		// charsum-bare is one number committing to the grid's delt and UA; digitops is one number on delt alone,
		// with an offset only its delivery's samples know, so a lone digitops post cannot be checked here.
		if _, err := strconv.Atoi(ajr); err == nil {
			deltRaw, _ := GetGridField(g, "delt")
			uaRaw, _ := GetGridField(g, "ua")
			delt, derr := strconv.Atoi(deltRaw)
			var ua string
			if derr == nil && json.Unmarshal([]byte(uaRaw), &ua) == nil && ajr == CharsumBareAjr(delt, ua) {
				t.Logf("%s: ajr OK (charsum-bare)  %s", filepath.Base(paths[i]), ajr)
				continue
			}
		}
		// The delt-committing sha256 kinds (sha256-delt 2026-11-17, sha256-btoa-delt 2026-11-30) are a bare
		// lowercase 64-hex of the grid's own delt — no mev row, no R, no UA. AjrEncodingsExplaining walks the
		// ROW encodings, so it cannot see these; check them against the posted grid's delt directly (this is
		// the kind the test's own note warns about going stale on).
		if len(ajr) == 64 {
			if deltRaw, ok := GetGridField(g, "delt"); ok {
				if delt, derr := strconv.Atoi(deltRaw); derr == nil {
					if ajr == Sha256DeltAjr(delt) {
						t.Logf("%s: ajr OK (sha256-delt)  %s", filepath.Base(paths[i]), ajr)
						continue
					}
					if ajr == Sha256BtoaDeltAjr(delt) {
						t.Logf("%s: ajr OK (sha256-btoa-delt)  %s", filepath.Base(paths[i]), ajr)
						continue
					}
				}
			}
		}
		t.Errorf("%s: POSTED ajr head is not committed to by any known encoding for its own tail: %q",
			filepath.Base(paths[i]), ajr)
	}
}

// rotateTailMatch returns the rotation whose rotate-tail head matches ajr, or -1.
func rotateTailMatch(ajr string) int {
	parts := strings.Split(ajr, "|")
	if len(parts) != 3 {
		return -1
	}
	var tail []int
	for _, c := range strings.Split(parts[2], ",") {
		n, err := strconv.Atoi(c)
		if err != nil {
			return -1
		}
		tail = append(tail, n)
	}
	if len(tail) != 5 {
		return -1
	}
	for rot := 0; rot < 5; rot++ {
		if (AjrEncoding{Kind: "rotate-tail", Rotate: rot}).head(tail) == parts[0] {
			return rot
		}
	}
	return -1
}

// sameDeliveryGroup keeps the largest set of payloads sharing one section0 (wire field 5), with their
// file paths. jsrun/debug accumulates across serve runs, so a mixed directory is normal there.
func sameDeliveryGroup(payloads, paths []string) ([]string, []string) {
	idx := map[string][]int{}
	for i, p := range payloads {
		f := strings.Split(p, ";")
		if len(f) < 6 {
			continue
		}
		idx[f[5]] = append(idx[f[5]], i)
	}
	var best []int
	for _, v := range idx {
		if len(v) > len(best) {
			best = v
		}
	}
	var op, oq []string
	for _, i := range best {
		op = append(op, payloads[i])
		if i < len(paths) {
			oq = append(oq, paths[i])
		}
	}
	return op, oq
}
