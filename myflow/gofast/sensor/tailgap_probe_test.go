package sensor

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// TestGeneratedTailGap measures the ONE thing the mouse work exists to fix: the distance between the
// last mev row and ssts. Every cleared capture sits at 0-2ms; ours was 1833ms stale.
func TestGeneratedTailGap(t *testing.T) {
	const (
		ua       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		section0 = "iL7YX+y8v9sGZMigRsG8RNrBcI/jDErfLETF3+4zgzs="
		tseed    = 5427464
		cseed    = 3356996
		page     = "https://accounts.zalando.com/authenticate"
		anchor   = int64(1789222400000)
	)
	sd := ScriptData{
		Din: []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8},
		Dvc: "d+j+g+i+b+k+e+l+f+h+c+a+", Key: tseed, Ver: section0,
	}
	for _, age := range []int64{4243, 7509, 67624, 172717} {
		rng := rand.New(rand.NewSource(7))
		wire := GenerateLoginSensor(cseed, tseed, sd, section0, page, page, ua, "pl-PL,pl;q=0.9",
			anchor+age, anchor, 2, rng)
		d := DecodeV3(wire)
		if !d.OK {
			t.Fatalf("age %d: decode failed", age)
		}
		g := InvTransposeGrid(d.Plain, tseed)
		mev, _ := GetGridField(g, "mev")
		mev = strings.Trim(mev, `"`)
		if mev == "" {
			t.Logf("age %-7d: no rows", age)
			continue
		}
		rows := strings.Split(strings.TrimSuffix(mev, ";"), ";")
		lastT := 0
		if f := strings.Split(rows[len(rows)-1], ","); len(f) >= 3 {
			lastT, _ = strconv.Atoi(f[2])
		}
		// Observed gaps in sessions that CLEARED: 0, 1, 2, 404, 967, 2686 — and two posts with NO rows at
		// all (long capture p1 at ssts 1096, p3 at ssts 177767). So a multi-second gap is normal and a
		// post can legitimately carry an empty mev. An earlier reading of this probe called the range
		// "0-2ms", which was taken from the first nine posts only.
		t.Logf("age %-7d: rows=%-4d lastT=%-7d gap=%-7d  (cleared captures: 0-2686, and empty mev occurs)",
			age, len(rows), lastT, int(age)-lastT)
	}
}
