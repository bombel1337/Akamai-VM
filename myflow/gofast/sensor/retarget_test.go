package sensor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestRetargetSwapsOnlyTheDevice checks the property the whole idea rests on: a sandbox-built sensor
// can be made to describe the caller's platform while everything the script MEASURED stays exactly as
// it built it. Swapping more than the device would throw away the reason for using the real script.
//
// Runs against a real payload saved by `serve --source wred` (jsrun/debug/post1_sensor.txt) when one is
// present, and needs the delivery's transpose seed in GOFAST_TSEED.
//
//	GOFAST_TSEED=8592986 go test ./sensor -run TestRetargetSwapsOnlyTheDevice -v -count=1
func TestRetargetSwapsOnlyTheDevice(t *testing.T) {
	raw, err := os.ReadFile("../jsrun/debug/post1_sensor.txt")
	if err != nil {
		t.Skip("no saved wred payload at jsrun/debug/post1_sensor.txt")
	}
	seed := 0
	if v := os.Getenv("GOFAST_TSEED"); v != "" {
		_, _ = fmtSscan(v, &seed)
	}
	if seed == 0 {
		t.Skip("set GOFAST_TSEED to the delivery's transpose seed")
	}
	payload := strings.TrimSpace(string(raw))

	before := DecodeV3(payload)
	if !before.OK {
		t.Fatalf("decode: %s", before.Reason)
	}
	canonBefore := InvTransposeGrid(before.Plain, seed)
	if !json.Valid([]byte(canonBefore)) {
		t.Skipf("transpose seed %d does not decode this payload", seed)
	}
	t.Logf("before: platform=%s", DevicePlatformOf(canonBefore))

	out, err := RetargetPayloadToPlatform(payload, seed, "Windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36", "pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7")
	if err != nil {
		t.Fatalf("retarget: %v", err)
	}
	after := DecodeV3(out)
	if !after.OK {
		t.Fatalf("retargeted payload does not decode: %s", after.Reason)
	}
	canonAfter := InvTransposeGrid(after.Plain, seed)
	if !json.Valid([]byte(canonAfter)) {
		t.Fatal("retargeted grid is not valid JSON")
	}
	t.Logf("after : platform=%s", DevicePlatformOf(canonAfter))

	if DevicePlatformOf(canonAfter) != "Windows" {
		t.Errorf("platform is still %s", DevicePlatformOf(canonAfter))
	}
	// the wire envelope must be untouched
	if before.Section0 != after.Section0 || before.Meta != after.Meta || before.Seed != after.Seed {
		t.Errorf("envelope changed: section0/meta/seed %s,%s,%d -> %s,%s,%d",
			before.Section0, before.Meta, before.Seed, after.Section0, after.Meta, after.Seed)
	}

	// Everything that is not a device field must be byte-identical: this is what keeps the script's own
	// measurements intact.
	var a, b map[string]json.RawMessage
	if json.Unmarshal([]byte(canonBefore), &a) != nil || json.Unmarshal([]byte(canonAfter), &b) != nil {
		t.Fatal("unmarshal")
	}
	for k, av := range a {
		if k == "sww" || k == "din" {
			continue
		}
		if string(b[k]) != string(av) {
			t.Errorf("non-device field %q changed", k)
		}
	}
	// and inside sww, only the device members may move
	device := map[string]bool{}
	for _, f := range deviceFields {
		device[f] = true
	}
	var sa, sb map[string]json.RawMessage
	_ = json.Unmarshal(a["sww"], &sa)
	_ = json.Unmarshal(b["sww"], &sb)
	for k, av := range sa {
		if device[k] {
			continue
		}
		if string(sb[k]) != string(av) {
			t.Errorf("non-device sww field %q changed: %s -> %s", k, av, sb[k])
		}
	}
	if ua, _ := GetGridField(canonAfter, "s041"); !strings.Contains(ua, "Windows") {
		t.Errorf("s041 is not a Windows UA: %.60s", ua)
	}
	// The device capture is Chrome 150. After retargeting for a Chrome 152 caller the grid must say 152
	// everywhere, or the contradiction has simply moved from the platform to the browser version.
	if ua, _ := GetGridField(canonAfter, "s041"); !strings.Contains(ua, "Chrome/152") {
		t.Errorf("s041 did not follow the caller's Chrome major: %.70s", ua)
	}
	if brands, _ := GetGridField(canonAfter, "s047"); strings.Contains(brands, `"150"`) {
		t.Errorf("s047 still carries the capture's Chrome 150 brands: %.90s", brands)
	}
	if brands, _ := GetGridField(canonAfter, "s047"); !strings.Contains(brands, `"152"`) {
		t.Errorf("s047 does not carry the caller's Chrome 152: %.90s", brands)
	}
	t.Logf("brands after: %.96s", mustField(canonAfter, "s047"))

	// The ENVIRONMENT must agree with the caller too: a grid saying en-US / Europe/Tallinn behind an
	// Accept-Language of pl-PL is the same class of contradiction as the platform and the version, and
	// the sandbox's own Date string already renders a Polish zone, so Tallinn contradicted the grid itself.
	if lang, _ := GetGridField(canonAfter, "s031"); !strings.Contains(lang, "pl-PL") {
		t.Errorf("s031 does not follow the caller's Accept-Language: %s", lang)
	}
	if langs, _ := GetGridField(canonAfter, "s033"); !strings.Contains(langs, "pl-PL") {
		t.Errorf("s033 does not follow the caller's Accept-Language: %s", langs)
	}
	if tz, _ := GetGridField(canonAfter, "s029"); !strings.Contains(tz, "Warsaw") {
		t.Errorf("s029 timezone is %s, want the capture's Europe/Warsaw (its Date string renders +0200)", tz)
	}
	t.Logf("locale after: s031=%s s033=%s tz=%s",
		mustField(canonAfter, "s031"), mustField(canonAfter, "s033"), mustField(canonAfter, "s029"))
}

func mustField(canon, name string) string {
	v, _ := GetGridField(canon, name)
	return v
}
