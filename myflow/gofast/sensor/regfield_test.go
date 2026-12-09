package sensor

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func gridStr(t *testing.T, canon, key string) string {
	t.Helper()
	m := regexp.MustCompile(`"` + key + `":"(.*?)"`).FindStringSubmatch(canon)
	if m == nil {
		return "\x00MISSING"
	}
	return m[1]
}

// TestRegFieldDonorsDecode: every donor inverse-transposes to valid canonical JSON with the stored seed, and
// its decoded `if` matches the value harvested into the pool (the pool is intact and the seed is right).
func TestRegFieldDonorsDecode(t *testing.T) {
	for _, d := range RegFieldDonors() {
		canon, ok := decodeWithSeed(d.SensorData, regFieldDonors.TransposeSeed)
		if !ok {
			t.Fatalf("%s: donor did not decode with stored transpose seed %d", d.Field, regFieldDonors.TransposeSeed)
		}
		if got := gridStr(t, canon, "if"); got != d.If {
			t.Errorf("%s: decoded if=%q, pool if=%q", d.Field, got, d.If)
		}
		if got := gridStr(t, canon, "mev"); got != "" {
			t.Errorf("%s: mev not empty: %q", d.Field, got)
		}
		if !strings.HasPrefix(canon, `{"ver":"`+d.Section0+`"`) {
			t.Errorf("%s: canon does not start with ver==section0", d.Field)
		}
	}
}

// TestRegFieldReplayIntoLiveSession replays each donor into a synthetic LIVE delivery (different section0 +
// cipher seed + transpose seed + anchor) and proves the emitted bytes are a correct field-sensor for THAT
// delivery: right prefix/f3, the live section0 in both the wire segment and the grid `ver`, the donor's
// keyboard body preserved (if, empty mev), and the grid inverse-transposing cleanly with the LIVE seed.
func TestRegFieldReplayIntoLiveSession(t *testing.T) {
	const liveSec0 = "LiVeSeCtIoN0ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ="
	const liveCipher = 7654321
	const liveTSeed = 1234567
	const liveAnchor = int64(1764780000000)

	for _, d := range RegFieldDonors() {
		sd, err := GenerateRegFieldSensor(d, liveSec0, liveCipher, liveTSeed, liveAnchor, "")
		if err != nil {
			t.Fatalf("%s: replay: %v", d.Field, err)
		}
		// prefix: 3;0;1;<f3>;<liveCipher>;
		wantPrefix := "3;0;1;" + strconv.Itoa(d.F3) + ";" + strconv.Itoa(liveCipher) + ";"
		if !strings.HasPrefix(sd, wantPrefix) {
			t.Errorf("%s: prefix=%q, want %q", d.Field, sd[:min(len(sd), 30)], wantPrefix)
		}
		r := DecodeV3(sd)
		if !r.OK {
			t.Fatalf("%s: emitted sensor did not decode: %s", d.Field, r.Reason)
		}
		if r.Section0 != liveSec0 {
			t.Errorf("%s: wire section0=%q, want live", d.Field, r.Section0)
		}
		if r.Seed != liveCipher {
			t.Errorf("%s: cipher seed=%d, want %d", d.Field, r.Seed, liveCipher)
		}
		canon, ok := decodeWithSeed(sd, liveTSeed)
		if !ok {
			t.Fatalf("%s: emitted grid did not inverse-transpose with the live seed", d.Field)
		}
		if got := gridStr(t, canon, "ver"); got != liveSec0 {
			t.Errorf("%s: grid ver=%q, want live section0", d.Field, got)
		}
		if got := gridStr(t, canon, "if"); got != d.If {
			t.Errorf("%s: replayed if=%q, want donor %q", d.Field, got, d.If)
		}
		if got := gridStr(t, canon, "mev"); got != "" {
			t.Errorf("%s: replayed mev not empty: %q", d.Field, got)
		}
		// the re-anchored session epoch is present
		if !strings.Contains(canon, "1764780000000") {
			t.Errorf("%s: live anchor epoch not found in replayed grid", d.Field)
		}
	}
}

// TestRegFieldOverrideIf: a caller may report its own typed field while keeping the proven donor body.
func TestRegFieldOverrideIf(t *testing.T) {
	d, ok := RegFieldDonorFor("submit", "first_name")
	if !ok {
		t.Fatal("no first_name submit donor")
	}
	const myIf = "1064,first_name,6,0,6,0,30000,4;"
	sd, err := GenerateRegFieldSensor(d, "", 0, 0, 0, myIf)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	canon, ok := decodeWithSeed(sd, regFieldDonors.TransposeSeed)
	if !ok {
		t.Fatal("decode")
	}
	if got := gridStr(t, canon, "if"); got != myIf {
		t.Errorf("override if=%q, want %q", got, myIf)
	}
}
