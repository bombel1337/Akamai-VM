package main

import (
	"strings"
	"testing"
)

// The reason a python tool failed is its traceback's last line; it must lead what the caller sees.
func TestStderrTailLeadsWithTheReason(t *testing.T) {
	tb := "Traceback (most recent call last):\r\n  File \"C:\\x\\sbsdtemplate.py\", line 217, in <module>\r\n    main()\r\n" +
		"  File \"C:\\x\\sbsdtemplate.py\", line 140, in cmd_build\r\n    out = template(a.static, a.vm)\r\n" +
		"          ^^^^^^^^^^^^^^^^^^^^^^^\r\nKeyError: 'sig42'\r\n"
	got := stderrTail(tb)
	if !strings.HasPrefix(got, "KeyError: 'sig42'") {
		t.Errorf("stderrTail = %q, want the KeyError first", got)
	}
	if strings.Contains(got, "^^^") || !strings.Contains(got, "line 140") {
		t.Errorf("stderrTail = %q, want the raising frame and no marker line", got)
	}
}
