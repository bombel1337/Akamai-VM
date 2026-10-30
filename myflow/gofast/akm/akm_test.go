package akm

import (
	"net/http/httptest"
	"testing"
)

func TestWithAttemptID(t *testing.T) {
	for in, want := range map[string]string{
		`{"sensorData":"x"}` + "\n": `{"sensorData":"x","attemptId":7}` + "\n",
		`{}`:                        `{"attemptId":7}` + "\n",
		"plain text 422\n":          "plain text 422\n", // not JSON: unchanged, the id is in X-Akm-Attempt
	} {
		if got := string(withAttemptID([]byte(in), 7)); got != want {
			t.Errorf("withAttemptID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAbckState(t *testing.T) {
	for in, want := range map[string]string{"AB~0~YAAQ~-1~": "0", "AB~-1~YAAQ": "-1", "": "", "nope": ""} {
		if got := abckState(in); got != want {
			t.Errorf("abckState(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsLocalIgnoresProxiedCalls(t *testing.T) {
	r := httptest.NewRequest("POST", "/sensor", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	if !isLocal(r) {
		t.Error("a loopback call is local")
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.9") // came in through Caddy
	if isLocal(r) {
		t.Error("a call through the reverse proxy is not local, whatever its socket address")
	}
}
