package sensor

import "testing"

// TestCloneGpuSubsetsSplitByVendor proves clone_intel / clone_discrete draw only donors of the intended GPU
// vendor, that the two buckets are disjoint, and that both are subsets of the default fast-first-post draw
// (goodClones) — so an A/B between them differs only by GPU vendor, not by first-post speed, and neither arm
// shifts the default pick (golden stays byte-identical).
func TestCloneGpuSubsetsSplitByVendor(t *testing.T) {
	if len(intelClones) == 0 && len(discreteClones) == 0 {
		t.Skip("no GPU-classifiable donors in the pool")
	}

	good := map[int]bool{}
	for _, i := range goodClones {
		good[i] = true
	}

	for _, i := range intelClones {
		if v := cloneGpuVendor(gridPool[i]); v != "intel" {
			t.Fatalf("intelClones[%d] vendor = %q, want intel", i, v)
		}
		if !good[i] {
			t.Fatalf("intelClones[%d] is not in the default goodClones draw", i)
		}
	}
	for _, i := range discreteClones {
		if v := cloneGpuVendor(gridPool[i]); v != "nvidia" && v != "amd" {
			t.Fatalf("discreteClones[%d] vendor = %q, want nvidia/amd", i, v)
		}
		if !good[i] {
			t.Fatalf("discreteClones[%d] is not in the default goodClones draw", i)
		}
	}

	// disjoint
	in := map[int]bool{}
	for _, i := range intelClones {
		in[i] = true
	}
	for _, i := range discreteClones {
		if in[i] {
			t.Fatalf("donor %d is in both intelClones and discreteClones", i)
		}
	}
}

// TestCloneGpuArmsDrawTheirVendor proves the arms actually select their subset across many anchors (not one
// lucky seed), and that each draws strictly within its vendor bucket.
func TestCloneGpuArmsDrawTheirVendor(t *testing.T) {
	intel := map[int]bool{}
	for _, i := range intelClones {
		intel[i] = true
	}
	discrete := map[int]bool{}
	for _, i := range discreteClones {
		discrete[i] = true
	}
	for s := int64(0); s < 200; s++ {
		anchor := 1791902739924 + s*1300
		if len(intelClones) > 0 {
			if pick := clonePick(anchor, []*LoginActivity{{Exp: "clone_intel,grid_clone"}}); !intel[pick] {
				t.Fatalf("clone_intel drew pool#%d (vendor %q), not an Intel donor", pick, cloneGpuVendor(gridPool[pick]))
			}
		}
		if len(discreteClones) > 0 {
			if pick := clonePick(anchor, []*LoginActivity{{Exp: "clone_discrete,grid_clone"}}); !discrete[pick] {
				t.Fatalf("clone_discrete drew pool#%d (vendor %q), not a discrete donor", pick, cloneGpuVendor(gridPool[pick]))
			}
		}
	}
}
