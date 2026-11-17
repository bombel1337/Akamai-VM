package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"

	"gofast/sensor"
)

// TestServeResolvesHardDeliveryViaNode proves the serve wiring of Plan B end to end: a delivery whose din
// static extraction CANNOT read (izLQ) is answered 200 by /sensor through the local node run (ResolveDinLocally),
// with NO wred sandbox call — the case that used to 422 (and then 504 on the sandbox). Deterministic, no network.
//
// Gated on GOFAST_AKRUN=1 like the other node tests: it spawns node for the delivery's own script (~3s).
func TestServeResolvesHardDeliveryViaNode(t *testing.T) {
	if os.Getenv("GOFAST_AKRUN") != "1" {
		t.Skip("set GOFAST_AKRUN=1 to run the delivery in node")
	}
	raw, err := os.ReadFile("sensor/testdata/dinnode_izlq.json")
	if err != nil {
		t.Skip(err)
	}
	var c struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
	}
	if err := json.Unmarshal(raw, &c); err != nil || c.Script == "" {
		t.Skipf("fixture: %v", err)
	}

	isolateServe(t)
	sensor.ForgetLocalVerMemory()
	// The sandbox must NOT be what resolves it — node must. handleSensor is modeStatic (never calls the
	// sandbox), and this makes a regression into the sandbox path loud.
	calls := stubSandbox(t, func(string, string) (sensor.WredDelivery, error) {
		return sensor.WredDelivery{}, fmt.Errorf("sandbox must not be used for a node-resolvable delivery")
	})

	body := map[string]any{
		"script":    c.Script,
		"scriptUrl": "https://www.zalando.pl/x?v=00000000-0000-4000-8000-000000000000",
		"pageUrl":   "https://accounts.zalando.com/authenticate",
		"bmsz":      "3224898~YAAQxyz~1~ABCDEF",
		"userAgent": win153UA,
	}
	w := postSensor(t, handleSensor, body)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /sensor = %d, want 200 (resolved via node): %s", w.Code, w.Body.String())
	}
	if *calls != 0 {
		t.Errorf("wred sandbox was called %d time(s); node should have resolved it", *calls)
	}
}
