package sensor

import (
	"testing"
	"time"
)

// TestCentralEuropeanOffsetFollowsTheClockChange: 2026's changes are Sunday 29 March and Sunday 25 October, 01:00 UTC.
func TestCentralEuropeanOffsetFollowsTheClockChange(t *testing.T) {
	for _, c := range []struct {
		at   time.Time
		want int
	}{
		{time.Date(2026, 3, 29, 0, 59, 59, 0, time.UTC), 3600},
		{time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), 7200},
		{time.Date(2026, 10, 25, 0, 59, 59, 0, time.UTC), 7200},
		{time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC), 3600},
		{time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC), 3600},
		{time.Date(2027, 3, 28, 1, 0, 0, 0, time.UTC), 7200}, // 2027's last Sunday of March
	} {
		if got := CentralEuropeanOffset(c.at); got != c.want {
			t.Errorf("%s: offset %d, want %d", c.at, got, c.want)
		}
	}
}

// TestDateLikeSwitchesASummerDonorToStandardTime: every donor was recorded in summer; stamped on 10-30 it must read
// as Chrome's of that day (bypass.fast's 10-30 bodies, the real Chrome post of build 80be).
func TestDateLikeSwitchesASummerDonorToStandardTime(t *testing.T) {
	at := time.Date(2026, 10, 30, 9, 5, 11, 0, time.UTC)
	for _, c := range []struct{ template, want string }{
		{"Sat Oct 17 2026 10:00:28 GMT+0200 (Central European Summer Time)",
			"Fri Oct 30 2026 10:05:11 GMT+0100 (Central European Standard Time)"},
		{"Fri Jul 03 2026 00:55:15 GMT+0200 (czas środkowoeuropejski letni)",
			"Fri Oct 30 2026 10:05:11 GMT+0100 (czas środkowoeuropejski standardowy)"},
		{"Fri Oct 30 2026 10:05:11 GMT+0100 (Central European Standard Time)",
			"Fri Oct 30 2026 10:05:11 GMT+0100 (Central European Standard Time)"},
		// another zone keeps its own fixed offset and name
		{"Sat Oct 17 2026 04:00:28 GMT-0400 (Eastern Daylight Time)",
			"Fri Oct 30 2026 05:05:11 GMT-0400 (Eastern Daylight Time)"},
	} {
		got, ok := DateLike(c.template, at)
		if !ok || got != c.want {
			t.Errorf("DateLike(%q):\n got %q\nwant %q", c.template, got, c.want)
		}
	}
	// and back to summer time in summer
	if got, _ := DateLike("Fri Oct 30 2026 10:05:11 GMT+0100 (czas środkowoeuropejski standardowy)",
		time.Date(2026, 7, 3, 10, 0, 0, 0, time.UTC)); got != "Fri Jul 03 2026 12:00:00 GMT+0200 (czas środkowoeuropejski letni)" {
		t.Errorf("summer: %q", got)
	}
}

func TestRefreshZoneMovesFptTimezoneWithTheDate(t *testing.T) {
	g := `{"fpt":";-1;dis;,7;true;true;true;-120;true;24;24;true;false;-1","sww":{"s025":"Sat Oct 10 2026 10:03:10 GMT+0200 (Central European Summer Time)"}}`
	winter := time.Date(2026, 10, 30, 9, 5, 11, 0, time.UTC).UnixMilli()
	got := refreshZone(g, winter)
	if fpt, _ := GetGridField(got, "fpt"); fpt != `";-1;dis;,7;true;true;true;-60;true;24;24;true;false;-1"` {
		t.Errorf("fpt %s, want -60", fpt)
	}
	if d, _ := GetGridField(got, "s025"); d != `"Fri Oct 30 2026 10:05:11 GMT+0100 (Central European Standard Time)"` {
		t.Errorf("s025 %s", d)
	}
	if withFptTimezone(";-1;dis;,7;true;true;true;240;true", -60) != ";-1;dis;,7;true;true;true;240;true" {
		t.Error("an fpt with a non-Central-European offset was changed")
	}
}
