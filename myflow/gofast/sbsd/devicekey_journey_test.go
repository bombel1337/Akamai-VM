package sbsd

import (
	"math/rand"
	"testing"
)

// TestDeviceKeyUnifiesJourney proves the serve_sbsd.go device_key contract at the generation level:
// the donor device is picked by the DEVICE (pick) rng alone and is independent of the per-call rng (the
// thing that differs between a journey's www post and its accounts post besides sbsd_o). So seeding the
// pick rng from one journey key makes both hosts present ONE device; a different key picks another.
func TestDeviceKeyUnifiesJourney(t *testing.T) {
	st, err := OpenStore("../sbsd_builds.json")
	if err != nil || len(st.m) == 0 {
		t.Skip("no ../sbsd_builds.json")
	}
	pool := EmbeddedDonors()
	if len(pool.Devices) < 10 {
		t.Skipf("embedded pool has %d devices", len(pool.Devices))
	}

	// identity of a donor Device, independent of any build's signal encoding
	id := func(d *Device) string {
		if d == nil {
			return ""
		}
		return d.Renderer + "|" + d.Vendor + "|" + d.Platform
	}

	checked := 0
	for bid, b := range st.m {
		bases := b.Bases
		if len(bases) == 0 {
			bases = map[string]string{"any": b.Base}
		}
		for _, plain := range bases {
			tpl, err := ParseFirstPost(plain)
			if err != nil {
				continue
			}
			// journey J1: same pick seed, DIFFERENT per-call rng (= www vs accounts). Must pick ONE device.
			_, www := tpl.WithDonor(pool, rand.New(rand.NewSource(1)), rand.New(rand.NewSource(111)))
			_, acct := tpl.WithDonor(pool, rand.New(rand.NewSource(2)), rand.New(rand.NewSource(111)))
			if www == nil || acct == nil {
				continue // no donor applies to this template; skip, not a failure
			}
			if id(www) != id(acct) {
				t.Errorf("%s: one journey key gave two devices across hosts: www=%q accounts=%q", bid, id(www), id(acct))
			}
			// a DIFFERENT journey key must be free to pick another device; over several keys we expect >1.
			seen := map[string]bool{id(www): true}
			for _, k := range []int64{222, 333, 444, 555, 666, 777, 888} {
				if _, d := tpl.WithDonor(pool, rand.New(rand.NewSource(9)), rand.New(rand.NewSource(k))); d != nil {
					seen[id(d)] = true
				}
			}
			if len(seen) < 2 {
				t.Errorf("%s: device never varied across journey keys (rotation collapsed): %v", bid, seen)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Skip("no stored build takes a donor device")
	}
	t.Logf("device_key unifies the journey and still rotates across keys on %d templates", checked)
}
