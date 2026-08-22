package sensor

import "testing"

// TestSynthDvcPrefix verifies the Go dvc port is byte-exact with the login VM's _Xv, against 6 samples
// captured live via ghostwire (charCodeAt hook on the djb2 inputs). Inputs map to grid fields:
// ZE=tovl, L6=ajt[1], fb=delt, w5=ajr, startTs=mst.sts. See jsrun/dvcverify.js and RE_STATE cont.22.
func TestSynthDvcPrefix(t *testing.T) {
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	cases := []struct {
		tovl, postIdx, delt int
		ajr                 string
		sts                 int64
		want                string
	}{
		{364157, 14, 181150, "1,1114272,2,557136,3,371424|-1|2,1,24,159,146", 1787382591708, "3e3iji9jdiidjfjqwid9k"},
		{133, 14, 271112, "1,14537120,2,7268560,4,3634280|-1|4,1,58,260,241", 1787382591708, "393ikidkckfckcaas3d21"},
		{544104, 15, 271124, "1,1936740,2,968370,3,645580|-1|2,1,26,191,195", 1787382591708, "dhdYjYej9ji9je9a9je27"},
		{133, 15, 271134, "1,714000,2,357000,3,238000|-1|1,1,30,140,170", 1787382591708, "3e3ikidkckfck9cas3dk1"},
		{102631, 14, 25584, "1,8680140,2,4340070,3,2893380|-1|3,1,70,166,249", 1787383279424, "cfciki9k99agaak17uQi7"},
		{120771, 14, 59367, "1,2469600,2,1234800,3,823200|-1|4,1,40,105,147", 1787383279424, "dfdYkYekeeekY7dgvez2w"},
	}
	ok := 0
	for i, c := range cases {
		got, _ := synthDvcPrefix(c.tovl, c.postIdx, c.delt, c.ajr, c.sts, ua)
		if got == c.want {
			ok++
		} else {
			t.Errorf("case %d: got %q want %q", i, got, c.want)
		}
	}
	t.Logf("%d/%d dvc prefixes byte-exact", ok, len(cases))
}
