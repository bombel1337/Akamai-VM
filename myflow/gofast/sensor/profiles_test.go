package sensor

import (
	"strconv"
	"strings"
	"testing"
)

// TestApplyProfile: selecting a non-baseline profile swaps the device + timezone fields in the grid.
func TestApplyProfile(t *testing.T) {
	in := SensorInput{Bmsz: "x~" + strconv.Itoa(tmpl.SeedExample) + "~y", Profile: "nvidia-rtx3060-us-newyork"}
	sd, err := Generate(in, 1782497117144)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	r := DecodeV3(sd)
	if !r.OK {
		t.Fatalf("decode: %s", r.Reason)
	}
	if !strings.Contains(r.Plain, "NVIDIA GeForce RTX 3060") || strings.Contains(r.Plain, "AMD Radeon RX 6700 XT") {
		t.Fatalf("GPU not swapped to RTX 3060")
	}
	if !strings.Contains(r.Plain, "1920") || strings.Contains(r.Plain, "2560") {
		t.Fatalf("screen not swapped to 1920 (2560 still present)")
	}
	// timezone coupling: IANA + offset + date suffix all swapped together, none of the baseline left.
	for _, want := range []string{"America/New_York", "GMT-0400 (Eastern Daylight Time)", "240"} {
		if !strings.Contains(r.Plain, want) {
			t.Fatalf("timezone field %q not applied", want)
		}
	}
	for _, gone := range []string{"Europe/Warsaw", "czas środkowoeuropejski letni", "-120"} {
		if strings.Contains(r.Plain, gone) {
			t.Fatalf("baseline timezone value %q still present after swap", gone)
		}
	}
}

// TestPlatformFromUA: navigator.platform follows the UA, not a profile field.
func TestPlatformFromUA(t *testing.T) {
	macUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	sd, err := Generate(SensorInput{Bmsz: "x~" + strconv.Itoa(tmpl.SeedExample) + "~y", UserAgent: macUA}, 1782497117144)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if r := DecodeV3(sd); !strings.Contains(r.Plain, "MacIntel") || strings.Contains(r.Plain, "Win32") {
		t.Fatalf("platform not derived from Mac UA (want MacIntel, no Win32)")
	}
}

// TestProfileRandomThenSticky: first POST (no context) picks a profile; every subsequent POST reuses the
// SAME one via the carried context.
func TestProfileRandomThenSticky(t *testing.T) {
	orig := pickProfile
	pickProfile = func() string { return "intel-uhd620-gb-london" } // deterministic "random"
	defer func() { pickProfile = orig }()
	on := nowMsFn
	nowMsFn = func() int64 { return 1782497117144 }
	defer func() { nowMsFn = on }()

	in := SensorInput{Bmsz: "x~" + strconv.Itoa(tmpl.SeedExample) + "~y", AnchorMs: 1782497117144}

	sd0, ctx, err := GenerateSession(in, "") // first POST: no Profile -> random pick
	if err != nil {
		t.Fatalf("session #0: %v", err)
	}
	if c, _ := decodeContext(ctx); c.Profile != "intel-uhd620-gb-london" {
		t.Fatalf("context profile = %q, want the randomly-picked intel one", c.Profile)
	}
	if !strings.Contains(DecodeV3(sd0).Plain, "Intel(R) UHD Graphics 620") {
		t.Fatalf("POST#0 did not apply the picked profile")
	}

	// subsequent POST (with context, no Profile) must reuse the same profile
	sd1, _, err := GenerateSession(in, ctx)
	if err != nil {
		t.Fatalf("session #1: %v", err)
	}
	if !strings.Contains(DecodeV3(sd1).Plain, "Intel(R) UHD Graphics 620") {
		t.Fatalf("POST#1 did not reuse the session profile")
	}
}
