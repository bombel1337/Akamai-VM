package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A synthetic two-flow HAR: flow 1 is ours and clears on post 3, flow 2 is bypass.fast's and never clears.
// It pins the session split, the per-post states, provider attribution, the anchor and gap columns, and the
// streaming decoder (bodies are base64, the way powhttp writes some of them).
func TestGradeHarSynthetic(t *testing.T) {
	base := time.Date(2026, 10, 2, 8, 0, 0, 0, time.UTC)
	at := func(ms int) string { return base.Add(time.Duration(ms) * time.Millisecond).Format(time.RFC3339Nano) }
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	type hdr struct{ Name, Value string }
	type ent map[string]any
	entry := func(ms int, method, u, body string, status int, reqHdr, respHdr []hdr, resp string) ent {
		if reqHdr == nil {
			reqHdr = []hdr{}
		}
		if respHdr == nil {
			respHdr = []hdr{}
		}
		return ent{
			"startedDateTime": at(ms),
			"request":         ent{"method": method, "url": u, "headers": reqHdr, "postData": ent{"text": body}},
			"response":        ent{"status": status, "headers": respHdr, "content": ent{"text": resp}},
		}
	}
	abck := func(state string) []hdr {
		return []hdr{{"set-cookie", "_abck=AAAA~" + state + "~YAAQ~-1~-1~-1; Path=/"}}
	}
	sent := func(state string) []hdr {
		return []hdr{{"cookie", "bm_sz=x"}, {"cookie", "_abck=AAAA~" + state + "~YAAQ~-1~-1~-1"}}
	}
	sd := func(n int) string { return "3;0;1;0;1234;VERSION0abc=;0,0,0,0,1,0;payload" + string(rune('a'+n)) }
	sensorPost := func(ms, n int, state string) ent {
		return entry(ms, "POST", "https://accounts.zalando.com/S/C/R", b64(`{"sensor_data":"`+sd(n)+`"}`), 201, nil, abck(state), "")
	}

	var es []ent
	// flow 1: ours, script GET at 1000, anchorMs = 1000, clears on post 3, lookup 200
	es = append(es,
		entry(0, "GET", "https://accounts.zalando.com/authorize?client_id=x", "", 302, nil, nil, ""),
		entry(1000, "GET", "https://accounts.zalando.com/S/C/R", "", 200, nil, nil, ""),
		entry(1100, "POST", "http://localhost:8080/sensor", b64(`{"bmsz":"1","anchorMs":`+jsonInt(base.Add(time.Second).UnixMilli())+`}`), 200, nil, nil, `{"sensorData":"`+sd(0)+`","context":"c"}`),
		sensorPost(1500, 0, "-1"),
		entry(1600, "POST", "http://localhost:8080/sensor", b64(`{"context":"c"}`), 200, nil, nil, `{"sensorData":"`+sd(1)+`"}`),
		sensorPost(1700, 1, "-1"),
		entry(1800, "POST", "http://localhost:8080/sensor", b64(`{"context":"c"}`), 200, nil, nil, `{"sensorData":"`+sd(2)+`"}`),
		sensorPost(1900, 2, "0"),
		entry(2500, "POST", "https://accounts.zalando.com/api/sso/username-lookup", b64(`{"email":"a"}`), 200, sent("0"), nil, ""),
	)
	// flow 2: bypass.fast, no clear, lookup 403
	es = append(es,
		entry(10000, "GET", "https://accounts.zalando.com/authorize?client_id=x", "", 302, nil, nil, ""),
		entry(10500, "GET", "https://accounts.zalando.com/S/C/R", "", 200, nil, nil, ""),
	)
	for i := 0; i < 3; i++ {
		es = append(es,
			entry(11000+i*200, "POST", "https://api.bypass.fast/v1/solve/akamai", `{"mode":"sensor"}`, 200, nil, nil, `{"sensor_data":"`+sd(10+i)+`"}`),
			sensorPost(11100+i*200, 10+i, "-1"))
	}
	es = append(es, entry(12000, "POST", "https://accounts.zalando.com/api/sso/username-lookup", `{"email":"a"}`, 403, sent("-1"), nil, ""))

	raw, err := json.Marshal(ent{"log": ent{"version": "1.2", "creator": ent{"name": "test"}, "entries": es}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "x.har")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	ss, err := gradeHar(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 {
		t.Fatalf("sessions = %d, want 2", len(ss))
	}
	s1, s2 := ss[0], ss[1]
	if s1.provider() != "ours" || s1.clearedAt != 3 || s1.ver != "VERSION0abc=" {
		t.Errorf("S1 = provider %s cleared p%d ver %q; want ours p3 VERSION0abc=", s1.provider(), s1.clearedAt, s1.ver)
	}
	if s1.gap != 500*time.Millisecond || s1.anchor != "+0.0s" {
		t.Errorf("S1 gap=%v anchor=%q; want 500ms +0.0s", s1.gap, s1.anchor)
	}
	if got := s1.timeline[len(s1.timeline)-1]; got != "L200@0" {
		t.Errorf("S1 last timeline item %q, want L200@0", got)
	}
	if s2.provider() != "bypass" || s2.clearedAt != 0 || len(s2.lookups) != 1 || s2.lookups[0] != 403 {
		t.Errorf("S2 = provider %s cleared p%d lookups %v; want bypass never [403]", s2.provider(), s2.clearedAt, s2.lookups)
	}
	if s2.anchor != "" {
		t.Errorf("S2 anchor %q: bypass sessions carry no anchor column", s2.anchor)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestAbckState(t *testing.T) {
	for in, want := range map[string]string{
		"AAAA~0~YAAQ~-1~-1~-1":  "0",
		"AAAA~-1~YAAQ~-1~-1~-1": "-1",
		"":                      "-",
	} {
		if got := abckState(in); got != want {
			t.Errorf("abckState(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewerSource(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	f := filepath.Join(dir, "a.go")
	if err := os.WriteFile(f, []byte("package a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := newerSource(dir, time.Now().Add(time.Minute)); got != "" {
		t.Errorf("binary newer than every source: got %q, want \"\"", got)
	}
	if got := newerSource(dir, old); got != "a.go" {
		t.Errorf("binary older than a.go: got %q, want a.go", got)
	}
}
