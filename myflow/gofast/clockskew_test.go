package main

import (
	"testing"
	"time"
)

func TestSbsdNowUsesTheCallersClock(t *testing.T) {
	want := time.Date(2026, 10, 1, 16, 0, 0, 0, time.UTC)
	if got := sbsdNow(want.UnixMilli()); !got.Equal(want) {
		t.Errorf("sbsdNow(now_ms) = %v, want %v", got, want)
	}
	t.Setenv("GOFAST_CLOCK_OFFSET_MS", "-28000")
	if off := sbsdClockOffset(); off != -28*time.Second {
		t.Errorf("offset = %v, want -28s", off)
	}
	if d := time.Since(sbsdNow(0).Add(28 * time.Second)); d > time.Second || d < -time.Second {
		t.Errorf("sbsdNow(0) is not the local clock minus 28s (diff %v)", d)
	}
}
