package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gofast/sbsd"
)

// A template of an encoding build that still carries plain device values and worded test answers (the static v1
// templates of 10-27, refused at the hard challenge) fails the format check; the same template of a plain build passes.
func TestSbsdFormatProblems(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) { os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644) }
	write(sbsdNodeSignals, `{"aa001":"1V","aa002":"Lnyhkk'/4[9"}`)
	b := sbsd.Build{ID: "x", Bases: map[string]string{
		"www.zalando.pl": `{"ver":"v","signals":{"aa001":"true","aa002":"Mozilla/5.0 (Windows NT 10.0)","aa003":"0"}}`,
	}}

	write("static.json", `{"prefix":"aa","names":["aa001","aa002","aa003"],"encoders":{"page":{"shift":-1},"worker":{"shift":-2},"roots":{"page":["A","B"],"worker":["C","D"]}}}`)
	p := strings.Join(sbsdFormatProblems(dir, b), " | ")
	if !strings.Contains(p, "sent plain, the build encodes them: aa002") || !strings.Contains(p, "in words where the build answers in codes: aa001") {
		t.Fatalf("encoding build: %q", p)
	}

	// a list joined with "|" where this build joins with "!" (38e7)
	write(sbsdNodeSignals, `{"aa003":"a!b"}`)
	b.Bases["www.zalando.pl"] = `{"ver":"v","signals":{"aa003":"x|y"}}`
	write("static.json", `{"prefix":"aa","names":["aa003"],"encoders":{"page":{"shift":-1},"worker":{"shift":-2},"roots":{"page":["A","B"],"worker":["C","D"]},"separators":{",":"^",";":"$","|":"!"}}}`)
	if p := strings.Join(sbsdFormatProblems(dir, b), " | "); !strings.Contains(p, "plain separators where the build uses its own: aa003") {
		t.Fatalf("separators: %q", p)
	}

	write("static.json", `{"prefix":"aa","names":["aa001","aa002","aa003"]}`)
	if p := sbsdFormatProblems(dir, b); len(p) != 0 {
		t.Fatalf("plain build: %q", p)
	}

	write("static.json", `{"prefix":"aa","names":["aa001"],"failedSites":2,"arrDebug":["[\"aa001\", x, \"aa002\", y]"]}`)
	if p := strings.Join(sbsdFormatProblems(dir, b), " | "); !strings.Contains(p, "2 strings did not decode") || !strings.Contains(p, "1 name arrays dropped") {
		t.Fatalf("broken read: %q", p)
	}
}

// A build that does not learn is listed with its reason until it learns.
func TestSbsdRecordFailure(t *testing.T) {
	t.Setenv("GOFAST_SBSD_STATIC_DIR", t.TempDir())
	sbsdRecordFailure("b1", errors.New("no source"))
	sbsdRecordFailure("b1", errors.New("no source again"))
	f := sbsdReadFailures()["b1"]
	if f.Count != 2 || f.Reason != "no source again" || f.FirstSeen == "" {
		t.Fatalf("%+v", f)
	}
	sbsdRecordFailure("b1", nil)
	if _, ok := sbsdReadFailures()["b1"]; ok {
		t.Fatal("a build that learned is still listed")
	}
}
