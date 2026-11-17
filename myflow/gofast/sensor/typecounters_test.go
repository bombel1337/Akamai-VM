package sensor

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestTypeCountersMatchesBypass: te = sum of every tcd count, and K keydowns give _k=_i=K, _c=1 — the exact
// relation read off six bypass references (runs\ab-2026-11-05 flow04/30/46/48/68_bypass): K=7 -> te 15, K=5 ->
// 11, K=4 -> 9.
func TestTypeCountersMatchesBypass(t *testing.T) {
	mkRows := func(k int) []keyRow {
		var rows []keyRow
		tt := 1000
		for i := 0; i < k; i++ {
			rows = append(rows, keyRow{kind: 1, t: tt, code: -2}, keyRow{kind: 3, t: tt, code: -2}, keyRow{kind: 2, t: tt + 80, code: -2})
			tt += 200
		}
		return rows
	}
	for _, c := range []struct{ k, wantTe int }{{7, 15}, {5, 11}, {4, 9}, {10, 21}, {1, 3}} {
		te, tcd, iff := typeCounters(mkRows(c.k), 1_000_000, "3a4e9327", "query_8", 864)
		if te != c.wantTe {
			t.Errorf("K=%d: te=%d, want %d", c.k, te, c.wantTe)
		}
		// te must equal the sum of every count in tcd (the defining invariant)
		var m map[string][]int
		if err := json.Unmarshal([]byte(tcd), &m); err != nil {
			t.Fatalf("K=%d: tcd not JSON: %v (%s)", c.k, err, tcd)
		}
		sum := 0
		for _, v := range m {
			sum += v[0]
		}
		if sum != te {
			t.Errorf("K=%d: tcd counts sum to %d, te=%d", c.k, sum, te)
		}
		if m["3a4e9327_k"][0] != c.k || m["3a4e9327_i"][0] != c.k || m["3a4e9327_c"][0] != 1 {
			t.Errorf("K=%d: tcd counts wrong: %v", c.k, m)
		}
		if !strings.HasPrefix(iff, "864,query_8,") || !strings.HasSuffix(iff, ",20;") {
			t.Errorf("K=%d: if shape wrong: %q", c.k, iff)
		}
	}
	// no keystrokes yet -> everything empty, as bypass carries on its pre-typing posts
	if te, tcd, iff := typeCounters(nil, 1000, "h", "n", 864); te != 0 || tcd != "{}" || iff != "" {
		t.Errorf("empty case: te=%d tcd=%q if=%q", te, tcd, iff)
	}
}

// TestTypeFieldStableAcrossPosts: the field hash and name are the same for a session's every post (seeded by the
// anchor), different across sessions.
func TestTypeFieldStableAcrossPosts(t *testing.T) {
	h1, n1 := typeField(1793000000000)
	h2, n2 := typeField(1793000000000)
	if h1 != h2 || n1 != n2 {
		t.Errorf("same anchor gave different field: %s/%s vs %s/%s", h1, n1, h2, n2)
	}
	if len(h1) != 8 {
		t.Errorf("hash not 8 hex: %q", h1)
	}
	h3, _ := typeField(1793000009999)
	if h3 == h1 {
		t.Error("different anchors gave the same field hash")
	}
}
