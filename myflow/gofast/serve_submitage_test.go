package main

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"
)

func submitAgeCtx(anchorMs int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"a":%d,"s":2}`, anchorMs)))
}

// TestSubmitAgeWaitHoldsOnlyTheFirstValidAccountsPost: the 11-09 failing shape (posts 0-2 in 0.6 s, the valid-
// cookie post 1.6 s later) is held until the session is 10-12 s old; nothing else waits.
func TestSubmitAgeWaitHoldsOnlyTheFirstValidAccountsPost(t *testing.T) {
	t.Setenv("GOFAST_SUBMIT_AGE_MS", "")
	anchor := int64(1794243929253) // post 0 of the 11-09 17:05 failing run
	now := time.UnixMilli(anchor + 2075) // its post 3, 2.1 s later
	accounts := "https://accounts.zalando.com/authenticate?redirect_uri=x"
	valid, invalid := "AB~0~YAAQ~-1~-1~-1", "AB~-1~YAAQ~-1~-1~-1"

	req := &sensorRequest{PageUrl: accounts, Abck: valid, Context: submitAgeCtx(anchor)}
	d := submitAgeWait(req, now)
	want := time.Duration(10000+anchor%2001-2075) * time.Millisecond
	if d != want {
		t.Fatalf("held %s, want %s", d, want)
	}
	if age := now.Add(d).UnixMilli() - anchor; age < 10000 || age > 12000 {
		t.Fatalf("the post leaves at session age %d ms, want 10-12 s", age)
	}

	for name, r := range map[string]*sensorRequest{
		"cookie not valid yet": {PageUrl: accounts, Abck: invalid, Context: submitAgeCtx(anchor)},
		"post 0 (no context)":  {PageUrl: accounts, Abck: valid},
		"www page":             {PageUrl: "https://www.zalando.pl/myaccount/", Abck: valid, Context: submitAgeCtx(anchor)},
	} {
		if d := submitAgeWait(r, now); d != 0 {
			t.Errorf("%s: held %s, want 0", name, d)
		}
	}
	// past the floor: the passing runs' own timing (post 3 ~11.7 s in) waits for nothing
	if d := submitAgeWait(req, time.UnixMilli(anchor+12500)); d != 0 {
		t.Errorf("an old session was held %s", d)
	}
	// an anchor on another clock (in the future) is not trusted
	if d := submitAgeWait(&sensorRequest{PageUrl: accounts, Abck: valid, Context: submitAgeCtx(anchor + 60000)}, now); d != 0 {
		t.Errorf("a future anchor held %s", d)
	}
	t.Setenv("GOFAST_SUBMIT_AGE_MS", "0")
	if d := submitAgeWait(req, now); d != 0 {
		t.Errorf("GOFAST_SUBMIT_AGE_MS=0 still held %s", d)
	}
}
