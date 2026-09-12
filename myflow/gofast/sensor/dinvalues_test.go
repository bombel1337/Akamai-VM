package sensor

import (
	"encoding/json"
	"testing"
)

// TestApplyScriptDataPreservesDinValues guards the Windows rebase against a silent device leak.
//
// serve recovers the per-delivery `din` ORDER by running the delivery in the wred sandbox — and that
// sandbox is a MAC. The grid's own `din` block also carries device values (ua, swi, she, wiw, nal), so
// if the per-delivery rewrite ever carried values as well as order, it would quietly put Mac device data
// back into a Windows grid: precisely the contradiction the rebase exists to remove, reintroduced by the
// one code path that reaches into the sandbox.
//
// The rewrite is documented as order-only. This asserts it: after applying every rotation of a din
// order, the key->value mapping must be identical and din.ua must still be the Windows agent.
func TestApplyScriptDataPreservesDinValues(t *testing.T) {
	before := dinPairs(t, loginCanonRaw)
	if len(before) == 0 {
		t.Fatal("canonical has no din block")
	}
	if ua, _ := before["ua"].(string); ua == "" || !contains(ua, "Windows NT") {
		t.Fatalf("canonical din.ua is not a Windows agent: %q", ua)
	}

	// a few distinct orderings, including a rotation and a reversal
	orders := [][]int{}
	identity := make([]int, dinFieldCount)
	for i := range identity {
		identity[i] = i
	}
	orders = append(orders, identity)
	rot := make([]int, dinFieldCount)
	for i := range rot {
		rot[i] = (i + 7) % dinFieldCount
	}
	orders = append(orders, rot)
	rev := make([]int, dinFieldCount)
	for i := range rev {
		rev[i] = dinFieldCount - 1 - i
	}
	orders = append(orders, rev)

	// a REAL section0, from the delivery serve resolved on the run this test was written for. A placeholder
	// fails Valid() and every arm would skip, which passes while checking nothing.
	const realVer = "iL7YX+y8v9sGZMigRsG8RNrBcI/jDErfLETF3+4zgzs="
	applied := 0
	for oi, order := range orders {
		sd := ScriptData{Din: order, Dvc: "a+b+c+d+e+f+g+h+i+j+k+l+", Key: 5427464, Ver: realVer}
		if err := sd.Valid(); err != nil {
			t.Fatalf("order %d: ScriptData rejected (%v) — the test cannot check anything", oi, err)
		}
		applied++
		out, err := ApplyScriptData(loginCanonRaw, sd)
		if err != nil {
			t.Fatalf("order %d: ApplyScriptData: %v", oi, err)
		}
		after := dinPairs(t, out)
		if len(after) != len(before) {
			t.Errorf("order %d: din key count changed %d -> %d", oi, len(before), len(after))
		}
		for k, v := range before {
			got, ok := after[k]
			if !ok {
				t.Errorf("order %d: din lost key %q", oi, k)
				continue
			}
			if !jsonEqual(v, got) {
				t.Errorf("order %d: din[%q] VALUE changed %v -> %v — the per-delivery rewrite is not order-only",
					oi, k, v, got)
			}
		}
		if ua, _ := after["ua"].(string); !contains(ua, "Windows NT") {
			t.Errorf("order %d: din.ua is no longer Windows: %q", oi, ua)
		}
	}
	if applied != len(orders) {
		t.Fatalf("only %d of %d orderings were actually applied — the rest checked nothing", applied, len(orders))
	}
	t.Logf("din values preserved across %d applied orderings; ua stayed Windows", applied)
}

// dinPairs flattens the grid's din array-of-single-key-objects into a map.
func dinPairs(t *testing.T, grid string) map[string]any {
	t.Helper()
	var g struct {
		Din []map[string]any `json:"din"`
	}
	if err := json.Unmarshal([]byte(grid), &g); err != nil {
		t.Fatalf("grid json: %v", err)
	}
	out := map[string]any{}
	for _, m := range g.Din {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func jsonEqual(a, b any) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(ab) == string(bb)
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
