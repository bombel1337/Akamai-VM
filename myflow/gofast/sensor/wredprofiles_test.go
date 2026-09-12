package sensor

import (
	"encoding/json"
	"testing"
	"time"
)

// TestWredProfileLibrary lists what sandbox profiles this wred build actually carries.
//
// The offline generator's canonical grid was harvested on a Mac (it reports navigator.platform
// "MacIntel"), while the caller's user agent is Windows — a contradiction no real Chrome can produce,
// and one that cannot be patched out: RE_STATE records that splicing a different device into a genuine
// grid breaks a payload that otherwise clears, because the grid self-attests its device through derived
// hashes. The only sound fix is a canonical harvested on Windows in the first place.
//
// So: does this build have a Windows profile at all? `info` reports every profile id in the workspace
// library. This answers it in one call instead of assuming either way.
//
//	go test ./sensor -run TestWredProfileLibrary -v -count=1
func TestWredProfileLibrary(t *testing.T) {
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	// `info` needs a session, so open a minimal one first — it reports the library regardless of target.
	id, oerr := w.Open("akamai", map[string]any{"page_url": "https://accounts.zalando.com/authenticate"})
	if oerr != nil {
		t.Fatalf("open: %v (%s)", oerr, w.Stderr(10))
	}
	defer w.Call("close", map[string]any{}, id, 20*time.Second)

	raw, err := w.Call("info", map[string]any{}, id, 60*time.Second)
	if err != nil {
		t.Fatalf("info: %v (%s)", err, w.Stderr(10))
	}
	t.Logf("info: %s", string(raw))

	var out struct {
		Profile   string   `json:"profile"`
		Profiles  []string `json:"profiles"`
		UserAgent string   `json:"user_agent"`
	}
	_ = json.Unmarshal(raw, &out)
	t.Logf("mounted profile : %q", out.Profile)
	t.Logf("user agent      : %q", out.UserAgent)
	t.Logf("library holds %d profile(s)", len(out.Profiles))
	for i, p := range out.Profiles {
		t.Logf("  [%d] %s", i, p)
	}
}
