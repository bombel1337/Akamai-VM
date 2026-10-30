package main

import "testing"

// A submit-triggered sensor carries 16384 in the 4th prefix field, as Chrome's does; nothing else changes.
func TestWithTrigger(t *testing.T) {
	const sd = "3;0;1;0;4342340;BTVWTWahZh0sKcvrAe5MjZGKHPRN/Wx1T0DFUgooqLc=;24,0,0,0,4,0;ab;c"
	got, err := withTrigger(sd, "submit")
	if err != nil || got != "3;0;1;16384;4342340;BTVWTWahZh0sKcvrAe5MjZGKHPRN/Wx1T0DFUgooqLc=;24,0,0,0,4,0;ab;c" {
		t.Fatalf("%q %v", got, err)
	}
	if got, _ := withTrigger(sd, ""); got != sd {
		t.Fatal("no trigger changed the sensor")
	}
	if _, err := withTrigger(sd, "load"); err == nil {
		t.Fatal("an unknown trigger was taken")
	}
}
