package sensor

import "testing"

// TestGoodClonesAreFastFirstPost: the default draw set is non-trivial and every member's first post is fast; the
// slow-first-post recordings (the 10-31 failing set) are excluded.
func TestGoodClonesAreFastFirstPost(t *testing.T) {
	if len(gridPool) == 0 {
		t.Skip("empty pool")
	}
	if len(goodClones) < 20 {
		t.Fatalf("goodClones=%d — too few to draw from; threshold or pool wrong", len(goodClones))
	}
	if len(goodClones) == len(gridPool) {
		t.Errorf("goodClones == whole pool (%d) — the slow-first-post filter kept everything", len(gridPool))
	}
	for _, i := range goodClones {
		if d := gridInt(gridPool[i].Posts[0].Canon, "delt"); d > goodCloneMaxP0Delt {
			t.Fatalf("pool[%d] in goodClones has p0 delt %d > %d", i, d, goodCloneMaxP0Delt)
		}
	}
	// clonePick without an experiment must return a goodClones member
	in := map[int]bool{}
	for _, i := range goodClones {
		in[i] = true
	}
	for a := int64(0); a < 200; a++ {
		if got := clonePick(1793400000000+a, nil); !in[got] {
			t.Fatalf("clonePick drew %d, not in goodClones", got)
		}
	}
}
