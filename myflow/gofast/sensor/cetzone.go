package sensor

import (
	"strconv"
	"strings"
	"time"
)

// Central European time without tzdata (the server is a Windows box with no Go root).
//
// Every donor we hold (grids, SBSD templates) was recorded in summer and says GMT+0200 with the summer zone name,
// and fpt's getTimezoneOffset() is -120. Since the 2026-10-25 change a Chrome in Europe/Warsaw says GMT+0100
// "(czas środkowoeuropejski standardowy)" / "(Central European Standard Time)" and -60 (bypass.fast's grids and
// SBSD bodies of 10-30, the real Chrome post of build 80be). A date re-stamped to "now" with the donor's summer
// offset claims a zone that does not exist at that instant.

// CentralEuropeanOffset is Europe/Warsaw's offset from UTC in seconds at t: summer time (+2 h) from the last Sunday
// of March 01:00 UTC to the last Sunday of October 01:00 UTC (the EU rule), else +1 h.
func CentralEuropeanOffset(t time.Time) int {
	y := t.UTC().Year()
	if !t.Before(euChange(y, time.March)) && t.Before(euChange(y, time.October)) {
		return 2 * 3600
	}
	return 3600
}

// euChange is the EU clock change of a year's March or October: its last Sunday, 01:00 UTC.
func euChange(year int, month time.Month) time.Time {
	d := time.Date(year, month+1, 1, 1, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	return d.AddDate(0, 0, -int(d.Weekday()))
}

// centralEuropeanNames are Chrome's Date.toString() zone names for Europe/Warsaw, summer then standard, per locale.
var centralEuropeanNames = [][2]string{
	{"(czas środkowoeuropejski letni)", "(czas środkowoeuropejski standardowy)"},
	{"(Central European Summer Time)", "(Central European Standard Time)"},
}

// centralEuropeanZone tells whether a Date.toString() zone (offset "+0200", name " (…)") is Europe/Warsaw's, and
// returns the same locale's name pair.
func centralEuropeanZone(offset, name string) ([2]string, bool) {
	if offset != "+0100" && offset != "+0200" {
		return [2]string{}, false
	}
	name = strings.TrimSpace(name)
	for _, p := range centralEuropeanNames {
		if name == p[0] || name == p[1] {
			return p, true
		}
	}
	return [2]string{}, false
}

// DateLike renders t as `new Date(t).toString()` in the zone a template Date.toString() carries. A Europe/Warsaw
// template follows the clock change (offset and name); any other zone keeps its fixed offset and name. ok is false
// when the template is not a Date.toString().
func DateLike(template string, t time.Time) (string, bool) {
	m := dateZoneRe.FindStringSubmatch(template)
	if m == nil {
		return "", false
	}
	offset := m[1] + m[2] + m[3]
	name := m[4]
	var secs int
	if pair, ok := centralEuropeanZone(offset, name); ok {
		secs = CentralEuropeanOffset(t)
		offset, name = "+0200", " "+pair[0]
		if secs == 3600 {
			offset, name = "+0100", " "+pair[1]
		}
	} else {
		hh, _ := strconv.Atoi(m[2])
		mm, _ := strconv.Atoi(m[3])
		secs = hh*3600 + mm*60
		if m[1] == "-" {
			secs = -secs
		}
	}
	return t.In(time.FixedZone("", secs)).Format("Mon Jan 02 2006 15:04:05") + " GMT" + offset + name, true
}

// TimezoneOffsetMinutes is getTimezoneOffset() at t for a template Date.toString()'s zone: -60/-120 for
// Europe/Warsaw, the template's own fixed offset otherwise.
func TimezoneOffsetMinutes(template string, t time.Time) (int, bool) {
	m := dateZoneRe.FindStringSubmatch(template)
	if m == nil {
		return 0, false
	}
	if _, ok := centralEuropeanZone(m[1]+m[2]+m[3], m[4]); ok {
		return -CentralEuropeanOffset(t) / 60, true
	}
	hh, _ := strconv.Atoi(m[2])
	mm, _ := strconv.Atoi(m[3])
	min := hh*60 + mm
	if m[1] == "+" {
		min = -min
	}
	return min, true
}

// withFptTimezone sets fpt's getTimezoneOffset() (its 8th ';' field: ";-1;dis;,7;true;true;true;-120;…") to
// minutes. Only a value that already is a Central European offset is replaced, so an fpt of another shape is left
// alone.
func withFptTimezone(fpt string, minutes int) string {
	parts := strings.Split(fpt, ";")
	if len(parts) < 8 || (parts[7] != "-60" && parts[7] != "-120") {
		return fpt
	}
	parts[7] = strconv.Itoa(minutes)
	return strings.Join(parts, ";")
}

// refreshZone re-stamps a grid's device-clock Date strings (sww s025/s026) at anchorMs and keeps fpt's
// getTimezoneOffset() in the same zone.
func refreshZone(g string, anchorMs int64) string {
	t := time.UnixMilli(anchorMs)
	zoneOf := ""
	for _, k := range []string{"s025", "s026"} {
		if cur, ok := GetGridField(g, k); ok {
			cur = strings.Trim(cur, `"`)
			if zoneOf == "" {
				zoneOf = cur
			}
			g = SetGridField(g, k, strconv.Quote(akamaiDateLike(cur, anchorMs)))
		}
	}
	// The opening post has no s025/s026 (sww is just {"s024":-1}) but still carries fpt. Its -60/-120 is a Central
	// European offset by itself (withFptTimezone touches nothing else), so it follows the clock change without a
	// date to read the zone from: before this, post 0 said summer time (-120) while posts 1+ said -60 (valtable
	// of our.har vs their.har, 10-31; bypass sends -60 on every post).
	min, ok := -CentralEuropeanOffset(t)/60, true
	if zoneOf != "" {
		min, ok = TimezoneOffsetMinutes(zoneOf, t)
	}
	if ok {
		if cur, ok := GetGridField(g, "fpt"); ok {
			if s, err := strconv.Unquote(cur); err == nil {
				if nw := withFptTimezone(s, min); nw != s {
					g = SetGridField(g, "fpt", strconv.Quote(nw))
				}
			}
		}
	}
	return g
}
