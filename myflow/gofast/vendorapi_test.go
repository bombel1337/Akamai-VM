package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAcceptAPIContinuation(t *testing.T) {
	var requests []sensorRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Error("incorrect HTTP contract")
		}
		var input sensorRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		requests = append(requests, input)
		_ = json.NewEncoder(w).Encode(map[string]string{"sensorData": "sensor", "context": fmt.Sprintf("context-%d", len(requests)), "userAgent": input.UserAgent})
	}))
	defer server.Close()
	cookie := "initial"
	build := acceptAPIBuilder(server.URL, sensorRequest{Script: "script", UserAgent: "ua", PageUrl: "https://example.test", AnchorMs: 123}, func() (string, string) { return cookie, cookie }, server.Client())
	for i := 0; i < 3; i++ {
		cookie = fmt.Sprintf("cookie-%d", i)
		if _, err := build(i, 999); err != nil {
			t.Fatal(err)
		}
	}
	for i, input := range requests {
		if input.Abck != fmt.Sprintf("cookie-%d", i) || input.Bmsz != input.Abck {
			t.Errorf("post%d stale cookies", i)
		}
		if input.AnchorMs != 123 || input.SendTimeMs != 0 || input.ScriptData != nil || input.RefSensor != "" {
			t.Errorf("post%d supplied unexpected clock or constants", i)
		}
		if i == 0 {
			if input.Script != "script" || input.Context != "" {
				t.Error("incorrect initial request")
			}
		} else if input.Script != "" || input.Context != fmt.Sprintf("context-%d", i) {
			t.Errorf("post%d lost rolling context", i)
		}
	}
}
