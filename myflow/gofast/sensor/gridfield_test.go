package sensor

import "testing"

// TestReEncodeIsLossless guards the bisect harness: decoding a vendor payload, putting the grid back
// untouched and re-encoding must reproduce the original byte for byte.
//
// If this ever fails, every bisect result is meaningless — a "group breaks the clear" verdict would be
// reporting the harness's own corruption rather than the substituted field.
func TestReEncodeIsLossless(t *testing.T) {
	fx := loadFixtureForTest(t)
	for _, p := range fx.Posts {
		d := DecodeV3(p.SensorData)
		if !d.OK {
			t.Fatalf("post%d: decode: %s", p.Index, d.Reason)
		}
		grid := InvTransposeGrid(d.Plain, fx.TransposeSeed)
		if got := ReEncode(p.SensorData, grid, fx.TransposeSeed); got != p.SensorData {
			t.Errorf("post%d: re-encode is lossy\n got %.70s\nwant %.70s", p.Index, got, p.SensorData)
		}
	}
}

// TestSetGridFieldSurgical checks the substitution only touches the named field.
func TestSetGridFieldSurgical(t *testing.T) {
	fx := loadFixtureForTest(t)
	full := fx.FullPosts()
	grid := full[0].Canonical

	before, ok := GetGridField(grid, "mc")
	if !ok {
		t.Fatal("mc not found in the vendor grid")
	}
	out := SetGridField(grid, "mc", "4242")
	after, _ := GetGridField(out, "mc")
	if after != "4242" {
		t.Errorf("mc = %s, want 4242", after)
	}
	if len(out)-len(grid) != len("4242")-len(before) {
		t.Errorf("substitution changed %d bytes, expected only the value delta", len(out)-len(grid))
	}
	// every other field must be untouched
	fa, err := FlattenGrid(grid)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := FlattenGrid(out)
	if err != nil {
		t.Fatalf("substituted grid is not valid JSON: %v", err)
	}
	for k, v := range fa {
		if k == "mst.mc" {
			continue
		}
		if fb[k] != v {
			t.Errorf("field %s changed unexpectedly: %s -> %s", k, v, fb[k])
		}
	}
}
