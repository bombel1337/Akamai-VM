package sbsd

import (
	"math/rand"
	"sort"
	"strings"
	"testing"
)

// rawRoleValues reads a body's device values straight from its signals, one entry per distinct NON-constant
// value of each role. It replaces DeviceOf for freshness checks: DeviceOf keeps a role only when the body has
// exactly ONE non-constant value of it, and a rotated donor identity (renderer/vendor/media/platform) can land
// on a value that shares another role's shape, so DeviceOf reads the real fresh value as empty. That is a lens
// artifact — the served bytes still carry the fresh value — so the test reads the raw signals instead.
func rawRoleValues(f *FirstPost, consts map[string]bool) map[role][]string {
	out := map[role][]string{}
	enc := f.EncodesValues()
	seen := map[string]bool{}
	for _, kv := range f.Signals {
		sh, ok := shapeOf(kv.Raw, enc)
		if !ok || sh.role == roleNet || consts[constKey(sh.role, sh.parts)] {
			continue
		}
		v := strings.Join(sh.parts, "|")
		k := string(sh.role) + "\x00" + v
		if seen[k] {
			continue
		}
		seen[k] = true
		out[sh.role] = append(out[sh.role], v)
	}
	for r := range out {
		sort.Strings(out[r])
	}
	return out
}

// TestWithDonorGeneratesSessionUnique: the session-unique device values (JS heap figures, the 6-digit list, the
// two hashes) are GENERATED fresh on every body — distinct session to session, and never equal to a pool donor's
// value. Copying them verbatim is what penalty-boxed the first rotation (serve_sbsd.go), so this is the guard
// that keeps rotation safe to serve by default.
func TestWithDonorGeneratesSessionUnique(t *testing.T) {
	st, err := OpenStore("../sbsd_builds.json")
	if err != nil || len(st.m) == 0 {
		t.Skip("no ../sbsd_builds.json")
	}
	pool := EmbeddedDonors()
	if len(pool.Devices) < 10 {
		t.Skipf("embedded pool has %d devices", len(pool.Devices))
	}
	consts := pool.constSet()

	// every pool donor's session-unique values, to prove ours never hands one of them back out ("|"-joined
	// to match rawRoleValues' parts join)
	poolHeap, poolList, poolHash := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, d := range pool.Devices {
		if len(d.Heap) > 0 {
			poolHeap[strings.Join(d.Heap, "|")] = true
		}
		if len(d.List) > 0 {
			poolList[strings.Join(d.List, "|")] = true
		}
		if d.Hash != "" {
			poolHash[d.Hash] = true
		}
	}

	rng := rand.New(rand.NewSource(7))
	checked := 0
	for id, b := range st.m {
		bases := b.Bases
		if len(bases) == 0 {
			bases = map[string]string{"any": b.Base}
		}
		for host, plain := range bases {
			tpl, err := ParseFirstPost(plain)
			if err != nil {
				continue
			}
			t0 := rawRoleValues(tpl, consts)
			if len(t0[roleHeap]) == 0 && len(t0[roleList]) == 0 && len(t0[roleHash]) == 0 {
				continue // nothing session-unique to check on this template
			}
			heaps, lists, hashes := map[string]bool{}, map[string]bool{}, map[string]bool{}
			nHeap, nList, nHash := 0, 0, 0
			n := 0
			for i := 0; i < 30; i++ {
				m, d := tpl.WithDonor(pool, rng, rng)
				if d == nil {
					break
				}
				v := rawRoleValues(m, consts)
				if hv := v[roleHeap]; len(hv) > 0 {
					for _, h := range hv {
						if poolHeap[h] {
							t.Errorf("%s %s: replayed a pool donor's heap %q", id, host, h)
						}
					}
					heaps[strings.Join(hv, "##")] = true
					nHeap++
				}
				if lv := v[roleList]; len(lv) > 0 {
					for _, l := range lv {
						if poolList[l] {
							t.Errorf("%s %s: replayed a pool donor's 6-digit list %q", id, host, l)
						}
					}
					lists[strings.Join(lv, "##")] = true
					nList++
				}
				if hv := v[roleHash]; len(hv) > 0 {
					for _, h := range hv {
						if poolHash[h] {
							t.Errorf("%s %s: replayed a pool donor's hash %q", id, host, h)
						}
					}
					hashes[strings.Join(hv, "##")] = true
					nHash++
				}
				n++
			}
			if n < 10 {
				continue
			}
			checked++
			// generated -> essentially every session differs (count only the bodies that carried the role)
			if nHeap >= 10 && len(heaps) < nHeap*9/10 {
				t.Errorf("%s %s: heap not fresh per session: %d distinct of %d bodies", id, host, len(heaps), nHeap)
			}
			if nList >= 10 && len(lists) < nList*9/10 {
				t.Errorf("%s %s: 6-digit list not fresh per session: %d distinct of %d bodies", id, host, len(lists), nList)
			}
			if nHash >= 10 && len(hashes) < nHash {
				t.Errorf("%s %s: hash not fresh per session: %d distinct of %d bodies", id, host, len(hashes), nHash)
			}
		}
	}
	if checked == 0 {
		t.Skip("no stored template carries session-unique device values to check")
	}
	t.Logf("checked %d templates for fresh per-session device values", checked)
}
