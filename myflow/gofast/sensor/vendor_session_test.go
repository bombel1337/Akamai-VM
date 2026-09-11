package sensor

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDeliveryFromPayloadsRejectsShortGridCollision(t *testing.T) {
	raw, err := os.ReadFile("testdata/session-key-collision.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Key          int      `json:"key"`
		CollisionKey int      `json:"collisionKey"`
		Payloads     []string `json:"payloads"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	full := DecodeV3(fixture.Payloads[0])
	short := DecodeV3(fixture.Payloads[1])
	if !json.Valid([]byte(InvTransposeGrid(short.Plain, fixture.CollisionKey))) ||
		json.Valid([]byte(InvTransposeGrid(full.Plain, fixture.CollisionKey))) {
		t.Fatal("fixture no longer demonstrates a short-grid collision")
	}
	sd, _, err := DeliveryFromPayloads(fixture.Payloads)
	if err != nil {
		t.Fatal(err)
	}
	if sd.Key != fixture.Key {
		t.Fatalf("key=%d, want verified key %d", sd.Key, fixture.Key)
	}
	for i, payload := range fixture.Payloads {
		grid := InvTransposeGrid(DecodeV3(payload).Plain, sd.Key)
		if !json.Valid([]byte(grid)) {
			t.Errorf("key cannot decode post%d", i)
		}
	}
}

func TestDeliveryFromPayloadsRejectsMixedDelivery(t *testing.T) {
	for _, payloads := range [][]string{
		nil, {"invalid"},
		{ReEncode("3;0;1;0;42;one;0;unused", `{"ver":"one"}`, 42),
			ReEncode("3;0;1;0;42;two;0;unused", `{"ver":"two"}`, 42)},
	} {
		if _, _, err := DeliveryFromPayloads(payloads); err == nil {
			t.Fatal("accepted unusable session")
		}
	}
}
