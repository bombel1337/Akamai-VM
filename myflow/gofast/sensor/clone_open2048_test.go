package sensor

import "testing"

// TestCloneOpen2048PicksA2048Opener proves the clone_open2048 arm makes grid_clone open with Chrome's real
// f3=2048 (a COHERENT opener drawn from the pool, body matching the prefix) while the default arm still opens
// with 0 — the one structural field bypass (clears the lookup wave) has and ours+hyper (fail it) lack.
func TestCloneOpen2048PicksA2048Opener(t *testing.T) {
	if len(openClones) == 0 {
		t.Skip("no f3=2048 opener donor in the pool")
	}
	// every openClones donor is a cleared, coherent 2048 opener
	for _, i := range openClones {
		p := gridPool[i]
		if !p.Cleared || len(p.Posts) == 0 || p.Posts[0].Field3 != 2048 {
			t.Fatalf("openClones[%d] is not a cleared f3=2048 opener: cleared=%v f3=%d", i, p.Cleared, p.Posts[0].Field3)
		}
	}
	// and it is kept OUT of the default draw, so adding it never shifts the default pick (golden stays stable)
	for _, i := range goodClones {
		if gridPool[i].Posts[0].Field3 == 2048 {
			t.Fatalf("a 2048 opener leaked into the default goodClones draw (index %d)", i)
		}
	}

	// clone_open2048 makes clonePick draw a 2048 opener; the default arm draws a non-2048 donor. Checked over
	// many anchors so it is the arm selecting the subset, not one lucky seed. (The clone then emits the donor's
	// own Field3 — gridclone.go:275 — so a clone_open2048 clone opens with 2048; a non-cloneable delivery falls
	// back to the generator, which also opens with a coherent 2048, so the arm yields 2048 either way.)
	openSet := map[int]bool{}
	for _, i := range openClones {
		openSet[i] = true
	}
	for s := int64(0); s < 200; s++ {
		anchor := 1791902739924 + s*1300
		if pick := clonePick(anchor, []*LoginActivity{{Exp: "clone_open2048,grid_clone"}}); !openSet[pick] {
			t.Fatalf("clone_open2048 drew pool#%d (f3=%d), not a 2048 opener", pick, gridPool[pick].Posts[0].Field3)
		}
		if pick := clonePick(anchor, []*LoginActivity{{Exp: "clone_mouse_shift,grid_clone"}}); openSet[pick] {
			t.Fatalf("the default arm drew the 2048 opener pool#%d — it leaked into the default draw", pick)
		}
	}
}
