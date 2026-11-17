package akm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func reqJSON(t *testing.T, m map[string]any) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	for k, v := range m {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s: %v", k, err)
		}
		out[k] = b
	}
	return out
}

func TestSaveSensorCaptureRiskyPostOnly(t *testing.T) {
	s := &Service{opt: Options{DataDir: t.TempDir()}}
	resp := []byte(`{"sensorData":"3;0;1;SENSORBODY","context":"ctx-out"}`)

	// A session's first post on accounts.zalando.com is retained...
	a := &Attempt{ID: 49283, At: time.Now(), Host: sensorCaptureHost, PageURL: "https://accounts.zalando.com/authenticate", SessionKey: "deadbeef", Seq: 0, Build: "sec0", HTTPStatus: 200}
	s.saveSensorCapture(a, reqJSON(t, map[string]any{
		"context": "", "bmsz": "BM", "abck": "x~-1~y", "scriptUrl": "https://accounts.zalando.com/s.js",
		"anchorMs": int64(1731200000000), "script": "SCRIPTBYTES",
	}), resp)
	raw, err := os.ReadFile(filepath.Join(s.sensorDir(), "49283.json"))
	if err != nil {
		t.Fatalf("expected a capture for the risky post: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["sensorData"] != "3;0;1;SENSORBODY" || got["context"] != "ctx-out" {
		t.Fatalf("emitted sensor/context not retained: %v", got)
	}
	if got["script"] == "" {
		t.Fatalf("script should be deduped beside the capture: %v", got["script"])
	}
	if _, err := os.Stat(filepath.Join(s.sensorDir(), got["script"].(string))); err != nil {
		t.Fatalf("deduped script file missing: %v", err)
	}

	// ...a later post (context set) on the same host is NOT.
	a2 := &Attempt{ID: 49284, Host: sensorCaptureHost, HTTPStatus: 200}
	s.saveSensorCapture(a2, reqJSON(t, map[string]any{"context": "ctx-out", "script": "SCRIPTBYTES"}), resp)
	if _, err := os.Stat(filepath.Join(s.sensorDir(), "49284.json")); !os.IsNotExist(err) {
		t.Fatalf("a later post must not be captured")
	}

	// ...and a first post on a different host is NOT.
	a3 := &Attempt{ID: 49285, Host: "www.zalando.pl", HTTPStatus: 200}
	s.saveSensorCapture(a3, reqJSON(t, map[string]any{"context": "", "script": "SCRIPTBYTES"}), resp)
	if _, err := os.Stat(filepath.Join(s.sensorDir(), "49285.json")); !os.IsNotExist(err) {
		t.Fatalf("a non-accounts host must not be captured")
	}
}

func TestPruneSensorCapturesRingAndScriptGC(t *testing.T) {
	s := &Service{opt: Options{DataDir: t.TempDir()}}
	resp := []byte(`{"sensorData":"body","context":"c"}`)
	total := maxSensorCaptures + 20
	for i := 0; i < total; i++ {
		a := &Attempt{ID: int64(1000 + i), At: time.Now(), Host: sensorCaptureHost, HTTPStatus: 200}
		// each capture carries a unique script so GC has something to collect
		s.saveSensorCapture(a, reqJSON(t, map[string]any{"context": "", "script": fmt.Sprintf("SCRIPT-%d", i)}), resp)
	}
	ents, err := os.ReadDir(s.sensorDir())
	if err != nil {
		t.Fatal(err)
	}
	jsons := 0
	for _, e := range ents {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			jsons++
		}
	}
	if jsons != maxSensorCaptures {
		t.Fatalf("ring not bounded: got %d json captures, want %d", jsons, maxSensorCaptures)
	}
	// oldest must be gone, newest kept
	if _, err := os.Stat(filepath.Join(s.sensorDir(), "1000.json")); !os.IsNotExist(err) {
		t.Fatalf("oldest capture should have been pruned")
	}
	if _, err := os.Stat(filepath.Join(s.sensorDir(), fmt.Sprintf("%d.json", 1000+total-1))); err != nil {
		t.Fatalf("newest capture should be kept: %v", err)
	}
	// scripts of pruned captures must be GC'd (only survivors' scripts remain)
	scripts, _ := os.ReadDir(filepath.Join(s.sensorDir(), "scripts"))
	if len(scripts) != maxSensorCaptures {
		t.Fatalf("unreferenced scripts not collected: got %d, want %d", len(scripts), maxSensorCaptures)
	}
}
