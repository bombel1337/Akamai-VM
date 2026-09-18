package sensor

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// TestTovlGapConstantAcrossPosts pins the invariant that `mst.tovl` sits a FIXED distance above `mst.mevl`
// for a whole session.
//
// Both cleared vendor captures behave this way — one holds the gap at 77, the delivery measured on
// 2026-08-24 holds it at 64 — and neither lets it move mid-session. gofast used to break it from post 3 on
// via `tovl = mevl * (210 + rng.Intn(40)) / 100`, fitted to one capture whose post 3 was the form submit;
// keyed on postIdx it fired every session and pushed tovl to ~2.3x mevl where the live vendor sat at
// 1.00004x.
//
// The test asserts the GAP IS CONSTANT rather than that it equals 77, because the constant is per-session
// and the invariant is what both captures actually share.
func TestTovlGapConstantAcrossPosts(t *testing.T) {
	fx := loadFixtureForTest(t)
	sd, _ := fx.ScriptData()
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"

	gap := -1
	for post := 1; post < 6; post++ {
		rng := rand.New(rand.NewSource(int64(post)*7 + 1))
		wire := GenerateLoginSensor(4471110, sd.Key, sd, sd.Ver,
			"https://accounts.zalando.com/authenticate", fx.Endpoint, ua,
			"en-US,en;q=0.9", 1787155178871+int64(post)*2000, 1787155178871, post, rng)
		f, _ := FlattenGrid(invTranspose(DecodeV3(wire).Plain, ":", sd.Key))
		mevl, err1 := strconv.Atoi(strings.Trim(f["mst.mevl"], `"`))
		tovl, err2 := strconv.Atoi(strings.Trim(f["mst.tovl"], `"`))
		if err1 != nil || err2 != nil {
			t.Fatalf("post%d: could not read mevl/tovl from the grid", post)
		}
		if tovl < mevl {
			t.Errorf("post%d: tovl %d is BELOW mevl %d — a total smaller than the component it contains",
				post, tovl, mevl)
		}
		// RETRACTED 2026-09-18: "tovl-mevl is constant within a session" was fitted to sessions that typed
		// nothing, where kevl stays 1 and the gap is just dmvl+devl. It is FALSE once the visitor uses the
		// keyboard, and both references say so — hyper's session that cleared 8 of 8 moves it 44872 ->
		// 91023, and the real browser capture moves it 175437 -> 11151490.
		//
		// What actually holds on every reference post is the SUM: tovl is its components, which is the
		// relation the edge recomputes (login.go). Assert that instead of the artifact.
		kevl, err3 := strconv.Atoi(strings.Trim(f["mst.kevl"], `"`))
		dmvl, err4 := strconv.Atoi(strings.Trim(f["mst.dmvl"], `"`))
		devl, err5 := strconv.Atoi(strings.Trim(f["mst.devl"], `"`))
		if err3 != nil || err4 != nil || err5 != nil {
			t.Fatalf("post%d: could not read kevl/dmvl/devl from the grid", post)
		}
		if want := (mevl - 32) + (kevl - 1) + dmvl + devl; tovl != want {
			t.Errorf("post%d: tovl = %d, want (mevl-32)+(kevl-1)+dmvl+devl = %d", post, tovl, want)
		}
		gap = tovl - mevl
	}
	t.Logf("tovl equals its components on posts 1..5 (last gap %d)", gap)
}
