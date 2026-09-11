package sensor

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// This checks a relationship within each captured request, without comparing
// magnitudes between sessions. A tail whose index is outside the sampled mouse
// stream cannot establish either agreement or disagreement.
func TestVendorAjrTailMatchesMouseSamples(t *testing.T) {
	fx := loadFixtureForTest(t)
	seen := map[string]bool{}
	compared := 0
	check := func(label, grid string, assert bool) {
		t.Helper()
		if seen[label+grid] {
			return
		}
		seen[label+grid] = true
		ajrRaw, _ := GetGridField(grid, "ajr")
		mevRaw, _ := GetGridField(grid, "mev")
		var ajr, mev string
		if json.Unmarshal([]byte(ajrRaw), &ajr) != nil || json.Unmarshal([]byte(mevRaw), &mev) != nil {
			return
		}
		// When every counted mouse event is present, its accumulator is independently
		// checkable: opening value 32 plus the first five numeric columns of each row.
		// Optional trailing fields (for example a layout width) do not contribute.
		rows, sum := 0, 0
		for _, row := range strings.Split(mev, ";") {
			if row == "" {
				continue
			}
			cells := strings.Split(row, ",")
			if len(cells) < 5 {
				t.Fatal("mouse row has fewer than five columns")
			}
			rows++
			for _, cell := range cells[:5] {
				n, err := strconv.Atoi(cell)
				if err != nil {
					t.Fatal(err)
				}
				sum += n
			}
		}
		mcRaw, _ := GetGridField(grid, "mc")
		mevlRaw, _ := GetGridField(grid, "mevl")
		mc, _ := strconv.Atoi(mcRaw)
		mevl, _ := strconv.Atoi(mevlRaw)
		if rows > 0 {
			t.Logf("%s: samples=%d mc=%d mevl=%d event-sum+32=%d", label, rows, mc, mevl, sum+32)
			if assert && mc == rows && mevl != sum+32 {
				t.Errorf("%s: complete mouse stream disagrees with its accumulator", label)
			}
		}
		parts := strings.Split(ajr, "|")
		if len(parts) != 3 || parts[1] == "-1" {
			return
		}
		tail := parts[2]
		index := strings.Split(tail, ",")[0]
		for _, row := range strings.Split(mev, ";") {
			if row == "" || strings.Split(row, ",")[0] != index {
				continue
			}
			t.Logf("%s: index=%s tail=%s mouse=%s equal=%t", label, index, tail, row, tail == row)
			if assert {
				compared++
				if tail != row {
					t.Errorf("%s: ajr tail disagrees with its indexed mouse event", label)
				}
			}
			return
		}
		t.Logf("%s: tail index %s is not present in the sampled mouse stream", label, index)
	}
	for _, post := range fx.Posts {
		check("fixture", post.Canonical, true)
	}
	// Optional current-format evidence from an existing accept dump. No network.
	if path := os.Getenv("GOFAST_AJR_MOUSE_DUMP"); path != "" {
		body, err := os.ReadFile(path)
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
		for _, arm := range []struct {
			name  string
			posts []string
		}{
			{"vendor dump", dump.Vendor},
			{"gofast dump", dump.Gofast},
		} {
			for _, wire := range arm.posts {
				d := DecodeV3(wire)
				if !d.OK {
					t.Fatal("cannot decode saved payload")
				}
				grid := InvTransposeGrid(d.Plain, dump.TransposeSeed)
				if !json.Valid([]byte(grid)) {
					t.Fatal("saved payload does not use the dump's transpose seed")
				}
				check(arm.name, grid, arm.name == "vendor dump")
			}
		}
	}
	if compared == 0 {
		t.Fatal("no captured ajr tail could be compared with its indexed mouse event")
	}
}
