package main

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"gofast/sbsd"
)

// TestSbsdBasesHaveEpoch uses a real stored template (shape-valid) and a copy with EVERY epoch-shaped signal
// corrupted the way the 2026-12-05 donor-mapping bug did (a 13-digit value that no longer starts with 1), so the
// check is exercised against bodies ParseFirstPost actually accepts. The build is chosen deterministically (sorted
// keys) and every epoch-shaped value is corrupted, because sbsdBasesHaveEpoch passes a base on ANY epoch-shaped
// signal — corrupting only the first would leave a second and make the test order-dependent.
func TestSbsdBasesHaveEpoch(t *testing.T) {
	raw, err := os.ReadFile("sbsd_builds.json")
	if err != nil {
		t.Skipf("no sbsd_builds.json: %v", err)
	}
	var store map[string]sbsd.Build
	if err := json.Unmarshal(raw, &store); err != nil {
		t.Fatalf("parse store: %v", err)
	}
	// any settled build with a per-host template works; pick deterministically (sorted ids) so the test does not
	// depend on Go's randomised map order.
	ids := make([]string, 0, len(store))
	for id := range store {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var good map[string]string
	for _, id := range ids {
		if len(store[id].Bases) > 0 {
			good = store[id].Bases
			break
		}
	}
	if good == nil {
		t.Skip("no build with per-host templates in the store")
	}

	if !sbsdBasesHaveEpoch(good) {
		t.Fatalf("a real stored template should have a valid epoch")
	}

	// corrupt EVERY epoch-shaped value in every host, exactly as the mapping bug did (lead digit 1 -> 4).
	corrupt := map[string]string{}
	changed := false
	for host, txt := range good {
		corrupt[host] = corruptAllEpochs(txt, &changed)
	}
	if !changed {
		t.Skip("could not locate an epoch value to corrupt in the template")
	}
	if sbsdBasesHaveEpoch(corrupt) {
		t.Fatalf("a template with every epoch slot corrupted must be rejected")
	}

	if sbsdBasesHaveEpoch(map[string]string{}) {
		t.Fatalf("empty bases must be rejected")
	}
	if sbsdBasesHaveEpoch(map[string]string{"x": "not json"}) {
		t.Fatalf("unparseable template must be rejected")
	}
}

// corruptAllEpochs rewrites EVERY "1XXXXXXXXXXXX" (13-digit ms epoch) string value to one starting with 4, so no
// epoch-shaped signal survives in the text. sbsdBasesHaveEpoch accepts a base on any single epoch match, so all
// must go for the corrupted copy to be rejected.
func corruptAllEpochs(txt string, changed *bool) string {
	fp, err := sbsd.ParseFirstPost(txt)
	if err != nil {
		return txt
	}
	seen := map[string]bool{}
	for _, kv := range fp.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) == nil && sbsdEpochSignal.MatchString(s) && !seen[s] {
			seen[s] = true
			*changed = true
			txt = strings.ReplaceAll(txt, `"`+s+`"`, `"4`+s[1:]+`"`)
		}
	}
	return txt
}
