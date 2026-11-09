package main

import (
	"strconv"
	"strings"
	"time"

	"gofast/akamai/config"
	"gofast/sensor"
)

// submitAgeWait is how long /sensor holds its answer to the accounts post that precedes the email submit, so the
// username lookup cannot leave a session younger than GOFAST_SUBMIT_AGE_MS (default 10 s, +0-2 s per session).
//
// Why (11-09, akm attempts 48140-48219): on the accounts page every passing login sent posts 0-2 within 0.6 s and
// its next post — the first one after _abck is valid, which the app sends right before username-lookup — about
// 10 s later (16:31:27.5 -> 16:31:39.2, 16:32:08.1 -> 16:32:17.9, 16:32:47.6 -> 16:32:58.4, 16:33:28.4 ->
// 16:33:38.2). Every failing one sent it 1.6 s later and the lookup answered 403 "akamai ban", on two new
// sensor and SBSD builds whose posts and templates checked out field by field. The claimed age in the grid is
// not enough there: the edge sees when the lookup arrives relative to the cookies it issued.
//
// The post is recognised by what the request says, not by a post number: an accounts page, a running session
// (a context from post 0, whose anchor is the server's clock at that post), and an incoming _abck already
// valid ("~0~"). Posts before the cookie is valid are not held, so the clearing posts stay as fast as before,
// and once the floor has passed nothing waits. A session anchor in the future or one that would hold longer
// than the floor itself (a caller-supplied anchor on another clock) is not trusted and holds nothing.
func submitAgeWait(req *sensorRequest, now time.Time) time.Duration {
	if req.Context == "" || !strings.Contains(req.PageUrl, "accounts.zalando.com") || abckState(req.Abck) != "0" {
		return 0
	}
	floor := 10000
	if v := config.Get("GOFAST_SUBMIT_AGE_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return 0
		}
		floor = n
	}
	info, ok := sensor.DescribeContext(req.Context)
	if !ok || info.AnchorMs <= 0 {
		return 0
	}
	// the jitter is the session's own (anchor-derived), so a retried request waits for the same moment
	target := info.AnchorMs + int64(floor) + info.AnchorMs%2001
	d := time.Duration(target-now.UnixMilli()) * time.Millisecond
	if d <= 0 || d > time.Duration(floor+2000)*time.Millisecond {
		return 0
	}
	return d
}
