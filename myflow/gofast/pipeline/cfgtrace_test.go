package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestFindDispatchersModelsRelativeEdges pins the one thing the tracer got badly wrong at first.
//
// Flattened dispatchers move between states BOTH ways: absolutely (`state = 528`) and relatively
// (`state += 207`, `state -= 14`). Modelling only absolute assignments left 97 of the oracle dispatcher's
// 186 states with no successor at all — more than half the graph missing, and silently so.
func TestFindDispatchersModelsRelativeEdges(t *testing.T) {
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	src, err := Beautify(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	if src, err = DecodeHex(src); err != nil {
		t.Fatal(err)
	}
	if src, err = InlineOperators(src); err != nil {
		t.Fatal(err)
	}
	if src, err = FoldConstants(src); err != nil {
		t.Fatal(err)
	}

	ds, err := FindDispatchers(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) == 0 {
		t.Fatal("no dispatchers found")
	}
	d := ds[0]
	dead := 0
	for _, edges := range d.States {
		if len(edges) == 0 {
			dead++
		}
	}
	t.Logf("largest dispatcher: var=%s states=%d, %d without a successor", d.Var, len(d.States), dead)
	// Allow a handful of genuine terminals; anything more means the edge model is missing a form again.
	if dead*4 > len(d.States) {
		t.Errorf("%d of %d states have no successor — the transition model is incomplete "+
			"(relative `state += N` edges were missed once already)", dead, len(d.States))
	}
	if got := d.Walk(d.EntryCandidates()[0], 400); len(got) < 2 {
		t.Errorf("walk from an entry candidate covered %d states; the graph should chain", len(got))
	}
}
