package main

import (
	"fmt"
	"testing"
)

// TestSandboxPages: the caller's page first, then a plain path of the same host, then the root — deduped.
func TestSandboxPages(t *testing.T) {
	got := sandboxPages("https://accounts.zalando.com/authenticate/otp?redirect_uri=x&generated_otp=true")
	want := []string{
		"https://accounts.zalando.com/authenticate/otp?redirect_uri=x&generated_otp=true",
		"https://accounts.zalando.com/authenticate",
		"https://accounts.zalando.com/",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sandboxPages = %v, want %v", got, want)
	}
	// a page already at /authenticate adds only the root
	got = sandboxPages("https://accounts.zalando.com/authenticate")
	want = []string{"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("one-segment page: %v, want %v", got, want)
	}
	// the root is not duplicated
	if got := sandboxPages("https://accounts.zalando.com/"); len(got) != 1 {
		t.Errorf("root page should not expand: %v", got)
	}
}

// TestPageRefused tells a page that would not load from a failure inside the script.
func TestPageRefused(t *testing.T) {
	if !pageRefused(fmt.Errorf("wred resource: http://…/otp?… answered 400 before any script ran")) {
		t.Error("a 400-before-any-script-ran error must count as a refused page")
	}
	if pageRefused(fmt.Errorf("ajr encoding: the sandbox payloads do not settle it")) {
		t.Error("an in-script failure must not count as a refused page")
	}
	if pageRefused(nil) {
		t.Error("nil is not a refused page")
	}
}
