package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gofast/sensor"
)

func TestAcceptGapValidation(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  time.Duration
		bad   bool
	}{
		{"0", 0, false},
		{" 2500 ", 2500 * time.Millisecond, false},
		{"-1", 0, true},
		{"", 0, true},
		{"abc", 0, true},
		{"1.5", 0, true},
		{"9223372036854775807", 0, true},
		{"9223372036854775808", 0, true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := parseAcceptGap(tc.input)
			if (err != nil) != tc.bad || got != tc.want {
				t.Fatalf("parseAcceptGap(%q) = %v, %v; want %v, bad=%v", tc.input, got, err, tc.want, tc.bad)
			}
		})
	}
	// These fail before opening wred, even when a page was supplied.
	for _, flags := range [][]string{{"--gap-ms"}, {"--gap-ms", "-1"}, {"--clock"}, {"--clock", "virtual"}} {
		if err := vendorAccept(append([]string{"--page", "https://example.test"}, flags...)); err == nil {
			t.Fatalf("accepted invalid flags %v", flags)
		}
	}
}

func TestAcceptVendorTimingUsesSessionAnchor(t *testing.T) {
	const key = 1174181
	wire := func(grid string) string {
		return sensor.ReEncode("3;0;1;0;42;fixture;0;unused", grid, key)
	}
	built := []string{
		wire(`{"ssts":7}`),
		wire(`{"sts":1783032900000,"ssts":3200}`),
		wire(`{"sts":1783032900000,"ssts":67500}`),
		wire(`{"reduced":true}`),
	}
	got, err := vendorAcceptTiming(built, key)
	if err != nil {
		t.Fatal(err)
	}
	if got.AnchorMs != 1783032900000 || got.MaxElapsedMs != 67500 || !reflect.DeepEqual(got.ElapsedMs, []int64{7, 3200, 67500, -1}) {
		t.Fatalf("clock = %+v; lost the full-post anchor or reduced-post timing", got)
	}
	for _, broken := range [][]string{
		{wire(`{"ssts":67500}`)},
		{wire(`{"sts":0}`)},
		{built[1], wire(`{"sts":1783032900001}`)},
		{"not a sensor"},
	} {
		if _, err := vendorAcceptTiming(broken, key); err == nil {
			t.Fatal("invented an anchor or accepted conflicting anchors")
		}
	}
}

func TestAcceptDispatchSamplesClockAfterPreviousPostAndGap(t *testing.T) {
	clock := time.UnixMilli(10000)
	var generated []int64
	var sleeps int
	sent, timings, err := dispatchAcceptPayloads(3, 2500*time.Millisecond,
		func(i int, at int64) (string, error) {
			generated = append(generated, at)
			clock = clock.Add(5 * time.Millisecond) // nonzero generator cost
			return fmt.Sprint(at), nil
		},
		func(i int, payload string, generatedAt, dispatchedAt int64) acceptPostTiming {
			if payload != fmt.Sprint(generatedAt) || dispatchedAt != generatedAt+5 {
				t.Fatalf("post%d has stale or unmeasured generation time: %q, %d, %d", i, payload, generatedAt, dispatchedAt)
			}
			clock = clock.Add(80 * time.Millisecond) // remote post and cookie update
			return acceptPostTiming{Index: i, PreparedAtMs: generatedAt, DispatchAtMs: dispatchedAt, FinishedAtMs: clock.UnixMilli()}
		},
		func() time.Time { return clock },
		func(d time.Duration) { sleeps++; clock = clock.Add(d) },
	)
	if err != nil || len(sent) != 3 || len(timings) != 3 {
		t.Fatalf("dispatch result: sent=%v timings=%v err=%v", sent, timings, err)
	}
	if want := []int64{10000, 12585, 15170}; !reflect.DeepEqual(generated, want) || sleeps != 2 {
		t.Fatalf("generation times=%v sleeps=%d; want %v and exactly two inter-post gaps", generated, sleeps, want)
	}
}

func TestAcceptDispatchRetainsSentPayloadsOnBuildFailure(t *testing.T) {
	wantErr := errors.New("clock unavailable")
	sent, timings, err := dispatchAcceptPayloads(3, 0,
		func(i int, at int64) (string, error) {
			if i == 1 {
				return "", wantErr
			}
			return "actually dispatched", nil
		},
		func(i int, payload string, generatedAt, dispatchedAt int64) acceptPostTiming {
			return acceptPostTiming{Index: i}
		},
		time.Now,
		func(time.Duration) { t.Fatal("zero gap called sleep") },
	)
	if !errors.Is(err, wantErr) || !reflect.DeepEqual(sent, []string{"actually dispatched"}) || len(timings) != 1 {
		t.Fatalf("partial evidence lost: %v %v %v", sent, timings, err)
	}
}

func TestAcceptDumpKeepsEachPassAndFinalFielddiffSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accept.json")
	for pass := 1; pass <= 2; pass++ {
		dump := map[string]any{"transposeSeed": 1174181, "vendor": []string{"reference"}, "gofast": []string{fmt.Sprintf("sent-%d", pass)}}
		if err := writeAcceptDump(path, "gofast", pass, dump); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeAcceptDump(path, "vendor", 1, map[string]any{"dispatched": []string{"vendor-sent"}}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"accept.gofast-1.json": "sent-1", "accept.gofast-2.json": "sent-2", "accept.json": "sent-2"} {
		body, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatal(err)
		}
		var dump struct {
			TransposeSeed int      `json:"transposeSeed"`
			Vendor        []string `json:"vendor"`
			Gofast        []string `json:"gofast"`
		}
		if err := json.Unmarshal(body, &dump); err != nil {
			t.Fatal(err)
		}
		if dump.TransposeSeed != 1174181 || !reflect.DeepEqual(dump.Vendor, []string{"reference"}) || !reflect.DeepEqual(dump.Gofast, []string{want}) {
			t.Fatalf("%s lost fielddiff data or was overwritten: %+v", name, dump)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "accept.vendor-1.json")); err != nil {
		t.Fatal(err)
	}
}
