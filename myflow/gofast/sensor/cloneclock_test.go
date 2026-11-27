package sensor

import (
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCloneEventTimeFreezesPublishedSegments(t *testing.T) {
	old := []cloneClockPoint{{4, 4}, {1074, 217}}
	next := append(append([]cloneClockPoint(nil), old...), cloneClockPoint{1736, 514})
	for _, event := range []int64{0, 4, 54, 500, 1074} {
		a, ok := cloneEventTime(event, old)
		b, ok2 := cloneEventTime(event, next)
		if !ok || !ok2 || a != b {
			t.Fatalf("published event %d changed from %d to %d", event, a, b)
		}
	}
	if _, ok := cloneEventTime(1737, next); ok {
		t.Fatal("accepted an event after the recorded snapshot")
	}
}

func TestCloneRealtimeAcrossEligiblePool(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	const anchor int64 = 1794417729145
	const key = 4436379
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
	// Includes the actual failing capture's fast requests, its delayed
	// continuation, and a longer pause. No waits or network are needed.
	ages := []int64{4, 217, 514, 2291, 2375, 9000}
	for _, pick := range goodClones {
		state := &LoginActivity{Exp: "clone_mouse_shift,clone_pin_" + strconv.Itoa(pick) + ",clone_realtime,grid_clone"}
		previous := map[string]int64{}
		previousAge := int64(-1)
		for post, age := range ages {
			sd := ScriptData{Key: key, Ver: "audit", Ajr: &AjrEncoding{Kind: "delt-divisors", Limit: 6}}
			wire := GenerateLoginSensor(3158840, key, sd, "audit", "https://accounts.zalando.com/authenticate",
				"https://accounts.zalando.com/a/b", ua, "pl-PL", anchor+age, anchor, post,
				rand.New(rand.NewSource(anchor+int64(post)*7919)), state)
			if state.Fallback != 0 || len(state.CloneClock) == 0 {
				t.Fatalf("pool %d post %d fell back from the clone", pick, post)
			}
			d := DecodeV3(wire)
			grid := InvTransposeGrid(d.Plain, key)
			if !d.OK || !json.Valid([]byte(grid)) {
				t.Fatalf("pool %d post %d: unreadable output", pick, post)
			}
			str := func(k string) string {
				raw, _ := GetGridField(grid, k)
				var out string
				_ = json.Unmarshal([]byte(raw), &out)
				return out
			}
			for _, field := range []string{"delt", "ssts"} {
				if got := int64(gridInt(grid, field)); got != age {
					t.Fatalf("pool %d post %d: %s=%d, caller age=%d", pick, post, field, got, age)
				}
			}
			if got := str("ajr"); got != DeltDivisorsAjr(6, int(age)) {
				t.Fatalf("pool %d post %d: ajr does not commit to current age", pick, post)
			}
			if recomputed, ok := RecomputeDvc(grid); !ok || recomputed != grid {
				t.Fatalf("pool %d post %d: stale dvc", pick, post)
			}
			if date := str("s025"); date != "" {
				want := time.UnixMilli(anchor + age).In(time.FixedZone("CET", 3600)).Format("Mon Jan 02 2006 15:04:05")
				if !strings.HasPrefix(date, want+" GMT+0100") {
					t.Fatalf("pool %d post %d: date %q does not describe current send time %s", pick, post, date, want)
				}
			}
			timeSum := int64(0)
			for _, stream := range []struct {
				field  string
				column int
			}{{"mev", 2}, {"kev", 2}, {"dme", 1}, {"doe", 1}} {
				for _, row := range strings.Split(str(stream.field), ";") {
					if row == "" {
						continue
					}
					cells := strings.Split(row, ",")
					at, err := strconv.ParseInt(cells[stream.column], 10, 64)
					if err != nil || at > age {
						t.Fatalf("pool %d post %d: future/bad %s row %q", pick, post, stream.field, row)
					}
					timeSum += at
					if stream.field == "mev" {
						id := cells[0]
						if old, exists := previous[id]; exists && old != at {
							t.Fatalf("pool %d post %d: mouse event %s changed time", pick, post, id)
						} else if !exists && at <= previousAge {
							t.Fatalf("pool %d post %d: new event %s backdated to %d <= %d", pick, post, id, at, previousAge)
						}
						previous[id] = at
					}
				}
			}
			if int64(gridInt(grid, "tst")) != timeSum {
				t.Fatalf("pool %d post %d: tst=%d, transmitted times=%d", pick, post, gridInt(grid, "tst"), timeSum)
			}
			total := gridInt(grid, "kevl") - 1 + gridInt(grid, "mevl") - 32 + gridInt(grid, "tevl") - 32 +
				gridInt(grid, "devl") + gridInt(grid, "dmvl") + gridInt(grid, "pevl")
			if gridInt(grid, "tovl") != total {
				t.Fatalf("pool %d post %d: inconsistent tovl", pick, post)
			}
			// Round-trip continuation state as the HTTP API does.
			saved, _ := json.Marshal(state)
			state = &LoginActivity{}
			if err := json.Unmarshal(saved, state); err != nil {
				t.Fatal(err)
			}
			previousAge = age
		}
	}
}

func TestCloneClockDefaultRemainsRecorded(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	const anchor int64 = 1794417729145
	sd := ScriptData{Ajr: &AjrEncoding{Kind: "delt-divisors", Limit: 6}}
	var wires []string
	for _, send := range []int64{anchor + 250, anchor + 9000} {
		state := &LoginActivity{Exp: DefaultLoginExperiment}
		wires = append(wires, GenerateLoginSensor(3158840, 4436379, sd, "audit", "https://accounts.zalando.com/authenticate",
			"https://accounts.zalando.com/a/b", CanonicalLoginUA(), "pl-PL", send, anchor, 2,
			rand.New(rand.NewSource(7)), state))
		if state.CloneClock != nil {
			t.Fatal("default arm acquired a retiming clock")
		}
	}
	if wires[0] != wires[1] {
		t.Fatal("default arm changed with send time")
	}
}

func TestCloneRealtimeSessionContext(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_ANCHOR", "caller")
	t.Setenv("GOFAST_TSEED", "")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	delivery.Ajr = &AjrEncoding{Kind: "delt-divisors", Limit: 6}
	const anchor int64 = 1794417729145
	in := SensorInput{PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
		UserAgent: CanonicalLoginUA(), Bmsz: "x~4471110~y", Section0: delivery.Ver,
		TransposeSeed: delivery.Key, ScriptData: delivery, AnchorMs: anchor,
		Experiment: "clone_mouse_shift,clone_realtime,grid_clone"}
	context := ""
	for _, age := range []int64{4, 217, 514, 2291, 2375} {
		in.SendTimeMs = anchor + age
		wire, next, err := GenerateSession(in, context)
		if err != nil {
			t.Fatal(err)
		}
		state, err := decodeContext(next)
		if err != nil || state.Activity == nil || state.Activity.CallerElapsedMs != age || len(state.Activity.CloneClock) == 0 {
			t.Fatalf("clock was not preserved in continuation context: %v", err)
		}
		d := DecodeV3(wire)
		if got := gridInt(InvTransposeGrid(d.Plain, delivery.Key), "ssts"); int64(got) != age {
			t.Fatalf("age=%d, want %d", got, age)
		}
		context = next
		in.Experiment = "none" // An ongoing session must keep its original arm.
	}
	in.SendTimeMs = anchor + 2300
	if _, _, err := GenerateSession(in, context); err == nil {
		t.Fatal("accepted a caller clock older than the last quiet continuation")
	}
}

func TestCloneRealtimeRefusesGeneratorFallback(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	delivery.Ajr = &AjrEncoding{Kind: "sha256-sum"} // The clone cannot rebuild this row-based format.
	in := SensorInput{PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
		UserAgent: CanonicalLoginUA(), Bmsz: "x~4471110~y", Section0: delivery.Ver,
		TransposeSeed: delivery.Key, ScriptData: delivery, SendTimeMs: 1794417729145,
		Experiment: "clone_realtime_strict"}
	if wire, context, err := GenerateSession(in, ""); err == nil || wire != "" || context != "" {
		t.Fatal("strict retiming mode silently switched to the synthesized device")
	}
}

// TestCloneRealtimeServesOnRetimeMiss is the complement: plain clone_realtime (what a served login uses) must
// NOT hard-fail when the recording cannot be retimed — it degrades to the generator sensor, so a real user's
// login is never 422'd by a clock-retiming miss. Only clone_realtime_strict refuses the fallback.
func TestCloneRealtimeServesOnRetimeMiss(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	delivery.Ajr = &AjrEncoding{Kind: "sha256-sum"} // same un-retimable delivery as the strict test
	in := SensorInput{PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
		UserAgent: CanonicalLoginUA(), Bmsz: "x~4471110~y", Section0: delivery.Ver,
		TransposeSeed: delivery.Key, ScriptData: delivery, SendTimeMs: 1794417729145,
		Experiment: "clone_realtime"}
	wire, context, err := GenerateSession(in, "")
	if err != nil {
		t.Fatalf("plain clone_realtime hard-failed a login on a retime miss: %v", err)
	}
	if wire == "" || context == "" {
		t.Fatal("clone_realtime served an empty sensor instead of the generator fallback")
	}
}
