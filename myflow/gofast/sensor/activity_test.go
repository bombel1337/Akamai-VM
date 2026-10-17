package sensor

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// Exercise the public continuation path, including serialization of its state.
// The generator models snapshots of one event stream: a later snapshot cannot
// introduce movement inside an interval it already reported as idle.
func TestLoginSessionActivityChronology(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_ANCHOR", "caller")
	t.Setenv("GOFAST_TSEED", "")
	t.Setenv("GOFAST_AJR", "")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	const anchor int64 = 1789478595839
	for _, tc := range []struct {
		name string
		ages []int64
	}{
		{"reported_failure", []int64{25, 4010, 8550, 11000, 16000}},
		{"immediate_requests", []int64{25, 40, 40, 200, 700, 2200, 4200}},
		{"delayed_opening", []int64{20000, 60000, 63000, 68000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := SensorInput{
				PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
				UserAgent:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36",
				AcceptLanguage: "pl-PL,pl;q=0.9", Bmsz: "x~4471110~y",
				AnchorMs: anchor, Section0: delivery.Ver, TransposeSeed: delivery.Key, ScriptData: delivery,
			}
			ctx, prevMev, prevVev := "", "", ""
			prevAge, prevRows, active := int64(-1), 0, false
			for post, age := range tc.ages {
				in.SendTimeMs = anchor + age
				wire, next, err := GenerateSession(in, ctx)
				if err != nil {
					t.Fatalf("post%d: %v", post, err)
				}
				ctx = next
				state, err := decodeContext(ctx)
				if err != nil || state.AnchorMs != anchor || state.Seq != post {
					t.Fatalf("post%d: session identity or sequence changed: %v", post, err)
				}
				d := DecodeV3(wire)
				if !d.OK {
					t.Fatalf("post%d: %s", post, d.Reason)
				}
				grid := InvTransposeGrid(d.Plain, delivery.Key)
				if !json.Valid([]byte(grid)) {
					t.Fatalf("post%d: invalid grid JSON", post)
				}
				textField := func(key string) string {
					t.Helper()
					raw, ok := GetGridField(grid, key)
					var value string
					if !ok || json.Unmarshal([]byte(raw), &value) != nil {
						t.Fatalf("missing string %s", key)
					}
					return value
				}
				number := func(key string) int64 {
					t.Helper()
					raw, ok := GetGridField(grid, key)
					value, err := strconv.ParseInt(raw, 10, 64)
					if !ok || err != nil {
						t.Fatalf("missing integer %s", key)
					}
					return value
				}
				// The claimed age drives every chronology check below. It is the caller's elapsed time or
				// more, never less: a fast caller is given the modelled age instead (the claimed-age floor,
				// login.go), so what a row must not outrun is what the grid CLAIMS, not what was asked for.
				if claimed := number("ssts"); claimed < age {
					t.Fatalf("post%d: session age went backwards: claims %d, caller sent %d", post, claimed, age)
				} else {
					age = claimed
				}
				mev, vev, ajr := textField("mev"), textField("vev"), textField("ajr")
				var rows []string
				if mev != "" {
					rows = strings.Split(strings.TrimSuffix(mev, ";"), ";")
				}
				if !strings.HasPrefix(mev, prevMev) {
					t.Fatalf("post%d: previously emitted movement changed", post)
				}
				sum, backdated := int64(32), 0
				for i, row := range rows {
					cols := strings.Split(row, ",")
					if len(cols) != 5 {
						t.Fatalf("post%d: malformed mouse row", post)
					}
					for j, col := range cols {
						n, err := strconv.ParseInt(col, 10, 64)
						if err != nil {
							t.Fatal(err)
						}
						sum += n
						if j == 2 {
							if n > age {
								t.Errorf("post%d: future movement at %d > %d", post, n, age)
							}
							if i >= prevRows && n <= prevAge {
								backdated++
							}
						}
					}
				}
				if backdated > 0 {
					t.Errorf("post%d: %d new rows predate previous snapshot at %dms", post, backdated, prevAge)
				}
				if post < 2 && (len(rows) != 0 || number("mc") != 0) {
					t.Errorf("post%d: opening idle phase contains movement", post)
				}
				if number("mevl") != sum || number("mc") < int64(len(rows)) {
					t.Errorf("post%d: mouse totals disagree with emitted rows", post)
				}
				if want := number("kevl") - 1 + number("mevl") - 32 + number("tevl") - 32 + number("devl") + number("dmvl") + number("pevl"); number("tovl") != want {
					t.Errorf("post%d: total velocity disagrees with components", post)
				}
				parts := strings.Split(ajr, "|")
				if len(parts) != 3 {
					t.Fatal("malformed ajr")
				}
				if len(rows) == 0 {
					if parts[1] != "-1" {
						t.Errorf("post%d: active ajr without mouse rows", post)
					}
				} else {
					active = true
					i, err := strconv.Atoi(parts[1])
					if err != nil || i < 0 || i >= len(rows) || rows[i] != parts[2] {
						t.Errorf("post%d: ajr does not reference an emitted mouse row", post)
					}
				}
				if got, want, ok := ajrRecompute(ajr); !ok || got != want {
					t.Errorf("post%d: ajr digest disagrees with its tail", post)
				}
				if checked, ok := RecomputeDvc(grid); !ok || checked != grid {
					t.Errorf("post%d: dvc disagrees with the updated event totals", post)
				}
				if vev != "" {
					cols := strings.Split(strings.TrimSuffix(vev, ";"), ",")
					if len(cols) != 2 {
						t.Fatal("malformed vev")
					}
					when, err := strconv.ParseInt(cols[1], 10, 64)
					if err != nil || when > age || (prevVev == "" && when <= prevAge) {
						t.Errorf("post%d: visibility event at %d outside newly collected interval (%d, %d]", post, when, prevAge, age)
					}
				}
				if prevVev != "" && vev != prevVev {
					t.Errorf("post%d: previously emitted visibility event changed", post)
				}
				t.Logf("post%d age=%d rows=%d mc=%d backdated=%d", post, age, len(rows), number("mc"), backdated)
				prevAge, prevRows, prevMev, prevVev = age, len(rows), mev, vev
			}
			if !active {
				t.Fatal("no active snapshot exercised")
			}
		})
	}
}

func TestLoginActivityContextCompatibility(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_ANCHOR", "caller")
	t.Setenv("GOFAST_TSEED", "")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	const anchor int64 = 1789478595839
	in := SensorInput{
		PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
		UserAgent: CanonicalLoginUA(), Bmsz: "x~4471110~y", AnchorMs: anchor,
		Section0: delivery.Ver, TransposeSeed: delivery.Key, ScriptData: delivery,
		SendTimeMs: anchor + 25,
	}
	_, opening, err := GenerateSession(in, "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := decodeContext(opening)
	if err != nil || c.Activity == nil {
		t.Fatalf("new context has no activity state: %v", err)
	}
	// The header probe builds a full post but must not advance real session state.
	if c.Activity.LastElapsedMs != 25 || c.Seq != 0 {
		t.Fatal("opening header probe advanced the activity clock")
	}
	c.Activity = nil // an opening context issued by the old executable
	in.SendTimeMs = anchor + 4010
	_, next, err := GenerateSession(in, encodeContext(c))
	if err != nil {
		t.Fatalf("old opening context cannot continue: %v", err)
	}
	c, err = decodeContext(next)
	if err != nil || c.Activity == nil || c.Activity.IdleUntilMs != 4010 {
		t.Fatalf("continuation did not establish the idle boundary: %v", err)
	}

	in.SendTimeMs = anchor + 4009
	if _, _, err := GenerateSession(in, next); err == nil || !strings.Contains(err.Error(), "precedes") {
		t.Fatalf("backwards clock must be rejected, got %v", err)
	}

	c.Activity = nil // old post1 lacks the elapsed time needed to place activity
	in.SendTimeMs = anchor + 8550
	if _, _, err := GenerateSession(in, encodeContext(c)); err == nil || !strings.Contains(err.Error(), "start a new session") {
		t.Fatalf("missing history must request a fresh session, got %v", err)
	}
}
