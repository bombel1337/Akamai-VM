package sensor

import "testing"

// TestCurrentGenFieldsInBypassOrder: the three fields the 2026-10-30 script added land where bypass.fast's posts
// of that day carry them (their.har), and only on the posts that carry them.
func TestCurrentGenFieldsInBypassOrder(t *testing.T) {
	full := `{"pmte":0,"tab":0,"s184":"0,0","fwd":[],"sww":{"s024":0,"swrt":2,"wrt":7}}`
	want := `{"pmte":0,"oed":[0,0,0,0,0],"tab":0,"s184":"0,0","rext":"0","fwd":[],"sww":{"s024":0,"ext":"1|0,0,0","swrt":2,"wrt":7}}`
	if got := addCurrentGenFields(full); got != want {
		t.Errorf("full post:\n got %s\nwant %s", got, want)
	}
	if got := addCurrentGenFields(want); got != want {
		t.Errorf("fields already present were added again: %s", got)
	}
	// the opening post: no s1xx block, reduced sww — oed only
	opening := `{"pmte":0,"tab":0,"fwd":[],"sww":{"s024":-1}}`
	if got, w := addCurrentGenFields(opening), `{"pmte":0,"oed":[0,0,0,0,0],"tab":0,"fwd":[],"sww":{"s024":-1}}`; got != w {
		t.Errorf("opening post:\n got %s\nwant %s", got, w)
	}
	t.Setenv("GOFAST_GEN1030", "off")
	if got := addCurrentGenFields(full); got != full {
		t.Errorf("GOFAST_GEN1030=off changed the grid: %s", got)
	}
}
