package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
	"gofast/akamai/config"
)

// A body that carries timestamps is only as good as the clock it was made with. Measured 2026-10-01 (flow/aad.har,
// `w32tm /stripchart`): the dev PC's clock ran 28.2 s AHEAD of akamai's (every response's `Date` header is 28 s behind the
// request that fetched it), so every SBSD body made here claimed a moment 28 s in the future, while bypass.fast's bodies
// (made on a correct clock) were 28 s "old" when they arrived. SBSD level 1 — the real template with fresh times — got
// bm_sc=3 on every first POST.
//
// sbsdNow is the time to put into a body: the local clock corrected by the offset measured against an NTP server, or the
// caller's own `now_ms` (the edge's time, e.g. from a response `Date` header) when the request carries one.

var sbsdClock = struct {
	mu       sync.Mutex
	offset   time.Duration
	measured bool
	at       time.Time
}{}

// ntpOffset returns how far the NTP server's clock is ahead of the local one (negative = the local clock is fast).
func ntpOffset(server string, timeout time.Duration) (time.Duration, error) {
	conn, err := net.DialTimeout("udp", net.JoinHostPort(server, "123"), timeout)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	req := make([]byte, 48)
	req[0] = 0x1B // LI 0, version 3, mode 3 (client)
	conn.SetDeadline(time.Now().Add(timeout))
	t1 := time.Now()
	if _, err := conn.Write(req); err != nil {
		return 0, err
	}
	resp := make([]byte, 48)
	n, err := conn.Read(resp)
	t4 := time.Now()
	if err != nil {
		return 0, err
	}
	if n < 48 {
		return 0, errors.New("short NTP reply")
	}
	secs := binary.BigEndian.Uint32(resp[40:44])
	frac := binary.BigEndian.Uint32(resp[44:48])
	if secs == 0 {
		return 0, errors.New("NTP reply without a transmit time")
	}
	tx := time.Unix(int64(secs)-2208988800, (int64(frac)*1e9)>>32)
	// the server stamped tx about half a round trip before we read it
	return tx.Add(t4.Sub(t1) / 2).Sub(t4), nil
}

// sbsdClockOffset returns the cached offset, measuring it on first use and every ten minutes after (in the background
// once there is a value, so a request never waits for a refresh). GOFAST_NTP=off disables it, GOFAST_CLOCK_OFFSET_MS=<n>
// fixes it.
func sbsdClockOffset() time.Duration {
	if v := config.Get("GOFAST_CLOCK_OFFSET_MS"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return time.Duration(n) * time.Millisecond
		}
	}
	if config.Get("GOFAST_NTP") == "off" {
		return 0
	}
	sbsdClock.mu.Lock()
	defer sbsdClock.mu.Unlock()
	if sbsdClock.measured && time.Since(sbsdClock.at) < 10*time.Minute {
		return sbsdClock.offset
	}
	measure := func() {
		for _, srv := range []string{"time.windows.com", "pool.ntp.org", "time.cloudflare.com"} {
			if off, err := ntpOffset(srv, 1500*time.Millisecond); err == nil {
				sbsdClock.mu.Lock()
				sbsdClock.offset, sbsdClock.measured, sbsdClock.at = off, true, time.Now()
				sbsdClock.mu.Unlock()
				note := ""
				if off > 2*time.Second || off < -2*time.Second {
					note = " — LARGE: bodies are made with the corrected time, but the sensor path and your own clock are not corrected (run `w32tm /resync` as administrator)"
				}
				fmt.Fprintf(os.Stderr, "gofast serve: clock: the local clock is %+.2fs from %s%s\n", -off.Seconds(), srv, note)
				return
			}
		}
		sbsdClock.mu.Lock()
		sbsdClock.measured, sbsdClock.at = true, time.Now()
		sbsdClock.mu.Unlock()
		fmt.Fprintln(os.Stderr, "gofast serve: clock: no NTP server answered (UDP 123 blocked?) — using the local clock as is")
	}
	if sbsdClock.measured { // stale: refresh without making the request wait
		sbsdClock.at = time.Now()
		go measure()
		return sbsdClock.offset
	}
	sbsdClock.mu.Unlock()
	measure()
	sbsdClock.mu.Lock()
	return sbsdClock.offset
}

// sbsdNow is the moment a body should claim: nowMs (the edge's time, from the request) when given, else the local clock
// corrected by the measured offset.
func sbsdNow(nowMs int64) time.Time {
	if nowMs > 0 {
		return time.UnixMilli(nowMs)
	}
	return time.Now().Add(sbsdClockOffset())
}
