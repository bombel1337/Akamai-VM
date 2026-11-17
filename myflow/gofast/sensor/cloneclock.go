package sensor

import (
	"encoding/json"
	"strconv"
	"strings"
)

// cloneClockPoint is a published boundary, in milliseconds since each session's
// anchor. A new segment changes only event times after the previous boundary.
type cloneClockPoint struct {
	Recorded int64 `json:"r"`
	Actual   int64 `json:"a"`
}

// cloneEventTime maps a recorded event through the already published boundaries.
// Interpolation uses a fixed segment once published, so cumulative mouse rows
// retain the same timestamps when a later snapshot repeats them.
func cloneEventTime(t int64, points []cloneClockPoint) (int64, bool) {
	if t <= 0 {
		return t, true
	}
	var prev cloneClockPoint
	for _, p := range points {
		if t <= p.Recorded && p.Recorded > prev.Recorded {
			span := p.Recorded - prev.Recorded
			return prev.Actual + ((t-prev.Recorded)*(p.Actual-prev.Actual)+span-1)/span, true
		}
		prev = p
	}
	return 0, false
}

// retimeCloneGrid is opt-in: it fixes the measured clock discrepancy without
// changing the default, which must remain available as the acceptance control.
// It edits event timestamps and their accumulator contributions together. Merely
// setting delt/ssts would leave future events and stale integrity inputs.
func retimeCloneGrid(g string, recordedAge int, sendMs, anchorMs int64, state *LoginActivity) (string, bool) {
	if state == nil || sendMs < anchorMs || recordedAge < 0 {
		return g, false
	}
	age := sendMs - anchorMs
	if age < state.CallerElapsedMs {
		return g, false
	}
	points := append([]cloneClockPoint(nil), state.CloneClock...)
	if n := len(points); n > 0 {
		last := points[n-1]
		if age < last.Actual || int64(recordedAge) < last.Recorded {
			return g, false
		}
		// Quiet continuations repeat the last recorded snapshot. Its event
		// mapping stays frozen; only the current sampling clock advances.
		if int64(recordedAge) > last.Recorded {
			points = append(points, cloneClockPoint{int64(recordedAge), age})
		}
	} else {
		points = append(points, cloneClockPoint{int64(recordedAge), age})
	}

	// Each changed timestamp contributes once to its stream's velocity and
	// once to tst. Other row values (including sentinel/extra click columns)
	// stay byte-identical. These accumulator relations hold on all eligible
	// recorded snapshots, including rows whose extra columns affect mevl.
	timeDelta := int64(0)
	for _, stream := range []struct {
		field, velocity string
		column          int
	}{
		{"mev", "mevl", 2}, {"kev", "kevl", 2},
		{"dme", "dmvl", 1}, {"doe", "devl", 1},
		{"pev", "pevl", 2}, {"tev", "tevl", 2},
		{"oev", "", 6},
	} {
		raw, exists := GetGridField(g, stream.field)
		if !exists {
			continue
		}
		var events string
		if json.Unmarshal([]byte(raw), &events) != nil {
			return g, false
		}
		if events == "" {
			continue
		}
		rows := strings.Split(events, ";")
		delta := int64(0)
		for i, row := range rows {
			if row == "" {
				continue
			}
			cells := strings.Split(row, ",")
			if len(cells) <= stream.column {
				return g, false
			}
			old, err := strconv.ParseInt(cells[stream.column], 10, 64)
			if err != nil {
				return g, false
			}
			mapped, ok := cloneEventTime(old, points)
			if !ok || mapped > age {
				return g, false
			}
			cells[stream.column] = strconv.FormatInt(mapped, 10)
			rows[i] = strings.Join(cells, ",")
			delta += mapped - old
		}
		g = SetGridField(g, stream.field, strconv.Quote(strings.Join(rows, ";")))
		if stream.velocity != "" {
			g = SetGridField(g, stream.velocity, strconv.FormatInt(int64(gridInt(g, stream.velocity))+delta, 10))
		}
		timeDelta += delta
	}
	g = SetGridField(g, "tst", strconv.FormatInt(int64(gridInt(g, "tst"))+timeDelta, 10))
	total := gridInt(g, "kevl") - 1 + gridInt(g, "mevl") - 32 + gridInt(g, "tevl") - 32 +
		gridInt(g, "devl") + gridInt(g, "dmvl") + gridInt(g, "pevl")
	g = SetGridField(g, "tovl", strconv.Itoa(total))
	g = SetGridField(g, "delt", strconv.FormatInt(age, 10))
	g = SetGridField(g, "ssts", strconv.FormatInt(age, 10))
	g = refreshZone(g, sendMs)
	state.CloneClock = points
	state.CallerElapsedMs, state.LastElapsedMs = age, age
	return g, true
}
