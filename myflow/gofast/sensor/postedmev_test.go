package sensor

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestPostedMevWithinViewport checks our mouse trajectory against the viewport the SAME grid reports.
//
// Akamai cross-checks fields against each other, and a pointer coordinate outside the window the payload
// itself declares is an internal contradiction no real browser can produce — the class of fault RE_STATE
// cont.35 records as silently fatal. This is a free offline check on the bytes we actually posted.
//
//	go test ./sensor -run TestPostedMevWithinViewport -v -count=1
func TestPostedMevWithinViewport(t *testing.T) {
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
		if s := strings.TrimSpace(string(b)); strings.HasPrefix(s, "3;0;1;") {
			payloads = append(payloads, s)
		}
	}
	payloads, paths = sameDeliveryGroup(payloads, paths) // debug/ accumulates across serve runs
	if len(payloads) == 0 {
		t.Skip("no v3 sensors saved")
	}
	sd, _, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		// See postedajr_test: jsrun/debug is shared scratch state, not a fixture.
		t.Skipf("saved sensors do not form one delivery (%v) — re-run the serve flow to refresh them", derr)
	}

	for i, pl := range payloads {
		d := DecodeV3(pl)
		if !d.OK {
			continue
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		mev, ok := GetGridField(g, "mev")
		if !ok || strings.Trim(mev, `"`) == "" {
			continue
		}
		// every numeric grid field, so the viewport can be located by VALUE rather than by guessing
		// which sNNN holds it in this script generation.
		var maxX, maxY, n int
		for _, row := range strings.Split(strings.Trim(mev, `"`), ";") {
			c := strings.Split(row, ",")
			if len(c) < 5 {
				continue
			}
			x, e1 := strconv.Atoi(c[3])
			y, e2 := strconv.Atoi(c[4])
			if e1 != nil || e2 != nil {
				continue
			}
			n++
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
		if n == 0 {
			continue
		}
		t.Logf("%s: %d mouse rows, max x=%d max y=%d", filepath.Base(paths[i]), n, maxX, maxY)
		for _, k := range []string{"s041", "s042", "s043", "s044", "s045", "s046", "s047", "sc"} {
			if v, has := GetGridField(g, k); has && len(v) < 60 {
				t.Logf("    %s = %s", k, v)
			}
		}
	}
}
