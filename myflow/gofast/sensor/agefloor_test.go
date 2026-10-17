package sensor

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// fastSession posts three sensors `gapMs` apart, the way a client with no pacing does.
func fastSession(t *testing.T, gapMs int64) []map[string]string {
	t.Helper()
	const (
		cipherSeed = 4342068
		tseed      = 5198923
		section0   = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		anchor     = int64(1787150869513)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: section0, Ajr: &AjrEncoding{Kind: "sha256-sum"},
	}
	activity := &LoginActivity{}
	var out []map[string]string
	for post := 0; post < 3; post++ {
		rng := rand.New(rand.NewSource(int64(post) + 17))
		wire := GenerateLoginSensor(cipherSeed, tseed, sd, section0,
			"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/x/y", ua,
			"pl-PL,pl;q=0.9", anchor+int64(post)*gapMs, anchor, post, rng, activity)
		r := DecodeV3(wire)
		if !r.OK {
			t.Fatalf("post %d: %s", post, r.Reason)
		}
		flat, err := FlattenGrid(InvTransposeGrid(r.Plain, tseed))
		if err != nil {
			t.Fatalf("post %d: %v", post, err)
		}
		out = append(out, flat)
	}
	return out
}

func rowCount(flat map[string]string, field string) int {
	v := strings.Trim(flat[field], `"`)
	if v == "" {
		return 0
	}
	return strings.Count(v, ";")
}

// TestClaimedAgeFloorKeepsAFastSessionCoherent is why serve no longer sleeps between posts.
//
// The grid places its behaviour on the session clock: typing starts ~0.6-1.3s in, the mouse later. A
// caller firing three posts 300ms apart would otherwise report a login form submitted with no keystrokes
// and no movement — the contradiction that measured 2 of 8 against hyper's 8 of 8. hyper posts that fast
// and claims ssts 11 / 1871 / 7270, so the floor claims a modelled age when the caller outpaces the model.
func TestClaimedAgeFloorKeepsAFastSessionCoherent(t *testing.T) {
	posts := fastSession(t, 300)

	var ages []int
	for i, flat := range posts {
		age, err := strconv.Atoi(strings.Trim(flat["mst.ssts"], `"`))
		if err != nil {
			t.Fatalf("post %d: ssts %q: %v", i, flat["mst.ssts"], err)
		}
		ages = append(ages, age)
	}
	for i := 1; i < len(ages); i++ {
		if ages[i] <= ages[i-1] {
			t.Errorf("post %d claims age %d, not older than post %d's %d", i, ages[i], i-1, ages[i-1])
		}
	}
	if rowCount(posts[1], "kev") == 0 {
		t.Errorf("post1 (claimed age %d) reports no keystrokes — a form filled without typing", ages[1])
	}
	if rowCount(posts[2], "mev") == 0 {
		t.Errorf("post2 (claimed age %d) reports no pointer movement", ages[2])
	}
	// The floor must not invent a session that outruns the behaviour it reports.
	for i, flat := range posts {
		for _, field := range []string{"kev", "mev"} {
			last := lastRowTime(t, flat, field)
			if last > ages[i] {
				t.Errorf("post %d: %s ends at t=%d, after the claimed age %d", i, field, last, ages[i])
			}
		}
	}
	t.Logf("claimed ages %v with kev rows %d/%d/%d and mev rows %d/%d/%d", ages,
		rowCount(posts[0], "kev"), rowCount(posts[1], "kev"), rowCount(posts[2], "kev"),
		rowCount(posts[0], "mev"), rowCount(posts[1], "mev"), rowCount(posts[2], "mev"))
}

// TestSlowCallerKeepsItsRealAge holds the other half: the floor is a floor, never a cap. A caller that
// genuinely dwells must report the age the server watched pass, not a modelled one.
func TestSlowCallerKeepsItsRealAge(t *testing.T) {
	const gap = 30000
	posts := fastSession(t, gap)
	for i, flat := range posts {
		age, _ := strconv.Atoi(strings.Trim(flat["mst.ssts"], `"`))
		if want := i * gap; i > 0 && age != want {
			t.Errorf("post %d claims age %d, want the real %d — the floor must not cap a slow caller", i, age, want)
		}
	}
}

func lastRowTime(t *testing.T, flat map[string]string, field string) int {
	t.Helper()
	v := strings.Trim(flat[field], `"`)
	if v == "" {
		return 0
	}
	rows := strings.Split(strings.TrimSuffix(v, ";"), ";")
	cols := strings.Split(rows[len(rows)-1], ",")
	if len(cols) < 3 {
		return 0
	}
	n, err := strconv.Atoi(cols[2])
	if err != nil {
		t.Fatalf("%s last row %q has no time column", field, rows[len(rows)-1])
	}
	return n
}
