package sensor

import "testing"

// TestIsLoginFlow pins which hosts take the real cloned-grid path (accounts, www.zalando, zalando-lounge) and
// which fall through to Generate. zalando-lounge was added 2026-11-03 after a www.zalando-lounge.pl cart flow
// sat at _abck -1 on the replay path.
func TestIsLoginFlow(t *testing.T) {
	for _, c := range []struct {
		page string
		want bool
	}{
		{"https://accounts.zalando.com/authenticate", true},
		{"https://www.zalando.pl/", true},
		{"https://www.zalando.de/sso/callback", true},
		{"https://www.zalando-lounge.pl/event", true},
		{"https://www.zalando-lounge.de/campaigns/x", true},
		{"https://secure.zalando-lounge.com/cart", true},
		{"https://shop.example/", false},
		{"https://www.example.com/zalando", false}, // not a zalando host
	} {
		if got := IsLoginFlow(c.page, c.page); got != c.want {
			t.Errorf("IsLoginFlow(%q) = %v, want %v", c.page, got, c.want)
		}
	}
}
