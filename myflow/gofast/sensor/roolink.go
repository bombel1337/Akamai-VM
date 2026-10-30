package sensor

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"gofast/akamai/config"
)

// roolink.go fetches a delivery's ScriptData from RooLink's /parse endpoint.
//
// WHY THIS EXISTS: din/dvc/key/ver are decoded by the akamai script at runtime and are not literals
// in its source, so recovering them offline means running the script (jsrun/). RooLink's /parse does
// that server-side and hands back all four. This client is the ground-truth ORACLE we build the
// local extractor against — run `gofast parse` on a delivery, then compare a local extraction to it.
//
// Per-delivery, not per-sensor: one /parse call covers every POST of every session on that script,
// so results are cached in memory and on disk (scriptdata_cache.json) and the request path never
// needs to call out once the cache is warm.

const (
	roolinkDefaultBase = "https://web.roolink.io/api/v1"
	scriptDataCacheDef = "sensor/scriptdata_cache.json"
)

var (
	scriptDataMem sync.Map // scriptSHA256 -> ScriptData
	scriptDataMu  sync.Mutex
)

// scriptHash keys the caches: the ScriptData is a constant of the script delivery.
// ScriptFingerprint is a short, stable name for one delivery's bytes, for callers that need to file a
// script away without inventing a naming scheme (serve's GOFAST_SAVE_SCRIPTS).
func ScriptFingerprint(script string) string { return scriptHash(script)[:12] }

func scriptHash(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

func roolinkBase() string {
	if v := config.Get("ROOLINK_BASE_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return roolinkDefaultBase
}

func scriptDataCachePath() string {
	if v := config.Get("GOFAST_SCRIPTDATA_CACHE"); v != "" {
		return v
	}
	return scriptDataCacheDef
}

// cachedScriptData reads the on-disk cache. Returns ok=false when the file or the entry is absent,
// or when the stored entry no longer validates.
func cachedScriptData(hash string) (ScriptData, bool) {
	raw, err := os.ReadFile(scriptDataCachePath())
	if err != nil {
		return ScriptData{}, false
	}
	var m map[string]ScriptData
	if json.Unmarshal(raw, &m) != nil {
		return ScriptData{}, false
	}
	sd, ok := m[hash]
	if !ok || sd.Valid() != nil {
		return ScriptData{}, false
	}
	return sd, true
}

// PersistScriptData merges one entry into the on-disk cache so later posts, sessions and processes
// reuse it without another /parse call.
func PersistScriptData(hash string, sd ScriptData) error {
	path := scriptDataCachePath()
	m := map[string]ScriptData{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	if existing, ok := m[hash]; ok && sameScriptData(existing, sd) {
		return nil
	}
	m[hash] = sd
	out, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0644)
}

// sameScriptData compares two ScriptData values; ScriptData holds a slice, so it is not comparable
// with ==.
func sameScriptData(a, b ScriptData) bool {
	if a.Dvc != b.Dvc || a.Key != b.Key || a.Ver != b.Ver || len(a.Din) != len(b.Din) {
		return false
	}
	// An entry that gains its ajr format must be rewritten, not skipped as unchanged.
	if (a.Ajr == nil) != (b.Ajr == nil) || (a.Ajr != nil && *a.Ajr != *b.Ajr) {
		return false
	}
	for i := range a.Din {
		if a.Din[i] != b.Din[i] {
			return false
		}
	}
	return true
}

// ImportScriptData records a known-good ScriptData for a script delivery you already have, keyed the
// same way ParseScript keys its results. Use it to seed the cache from a capture (see `gofast parse
// --import`) so that delivery never costs an API call.
func ImportScriptData(script string, sd ScriptData) error {
	if strings.TrimSpace(script) == "" {
		return fmt.Errorf("import scriptdata: empty script")
	}
	if err := sd.Valid(); err != nil {
		return fmt.Errorf("import scriptdata: %w", err)
	}
	hash := scriptHash(script)
	scriptDataMem.Store(hash, sd)
	return PersistScriptData(hash, sd)
}

// ForgetScriptDataMemory drops the in-process cache layer, for tests that point the disk cache elsewhere.
func ForgetScriptDataMemory() {
	scriptDataMem.Range(func(k, _ any) bool { scriptDataMem.Delete(k); return true })
}

// ScriptDataFor returns a delivery's ScriptData from cache ONLY — no network. Use this on the
// request path so serving a sensor never depends on a third-party API being reachable.
func ScriptDataFor(script string) (ScriptData, bool) {
	hash := scriptHash(script)
	if v, ok := scriptDataMem.Load(hash); ok {
		return v.(ScriptData), true
	}
	if sd, ok := cachedScriptData(hash); ok {
		scriptDataMem.Store(hash, sd)
		return sd, true
	}
	return ScriptData{}, false
}

// ScriptDataForFingerprint finds a cached delivery by the constants static extraction CAN read when
// section0 is not one of them.
//
// WHY. akamai re-randomises a delivery's bytes per fetch, so the script-hash key misses on the next
// session, and the section0 index needs the very value this class of delivery hides (RE_STATE
// 2026-09-17: its section0 is not a 44-character literal anywhere in the script). Priming such a version
// would then help exactly one session.
//
// din, dvc and the transpose key ARE readable on these deliveries, and all three are per-delivery
// constants, so together they identify the version. A 23-element permutation, a letter permutation and a
// seed agreeing by accident across two different versions is not a plausible collision.
//
// It is deliberately strict: all three must match, and the caller must have all three. A near-miss
// returns nothing rather than a guess, because a wrong ver is a sensor the edge rejects outright.
func ScriptDataForFingerprint(din []int, dvc string, key int) (ScriptData, bool) {
	if len(din) != dinFieldCount || dvc == "" || key <= 0 {
		return ScriptData{}, false
	}
	same := func(sd ScriptData) bool {
		if sd.Ver == "" || sd.Key != key || sd.Dvc != dvc || len(sd.Din) != len(din) {
			return false
		}
		for i := range din {
			if sd.Din[i] != din[i] {
				return false
			}
		}
		return true
	}
	var out ScriptData
	found := false
	scriptDataMem.Range(func(_, v any) bool {
		if sd := v.(ScriptData); same(sd) {
			out, found = sd, true
			return false
		}
		return true
	})
	if found {
		return out, true
	}
	raw, err := os.ReadFile(scriptDataCachePath())
	if err != nil {
		return ScriptData{}, false
	}
	var m map[string]ScriptData
	if json.Unmarshal(raw, &m) != nil {
		return ScriptData{}, false
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic pick if the same delivery was cached twice
	for _, k := range keys {
		if same(m[k]) {
			return m[k], true
		}
	}
	return ScriptData{}, false
}

// ScriptDataForSection0 finds a cached ScriptData by its section0 (ver) instead of the script bytes,
// for callers that carry section0 but not the script (later POSTs in a session).
func ScriptDataForSection0(section0 string) (ScriptData, bool) {
	if section0 == "" {
		return ScriptData{}, false
	}
	// Several scripts can share one section0 (the obfuscation re-randomises per fetch). Prefer an entry
	// that carries the ajr format, since /sensor cannot derive it otherwise.
	found := false
	var out ScriptData
	scriptDataMem.Range(func(_, v any) bool {
		if sd := v.(ScriptData); sd.Ver == section0 {
			if !found || (out.Ajr == nil && sd.Ajr != nil) {
				out, found = sd, true
			}
			return out.Ajr == nil
		}
		return true
	})
	if found && out.Ajr != nil {
		return out, true
	}
	raw, err := os.ReadFile(scriptDataCachePath())
	if err != nil {
		return out, found
	}
	var m map[string]ScriptData
	if json.Unmarshal(raw, &m) != nil {
		return out, found
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic pick if a ver somehow appears twice
	for _, k := range keys {
		if m[k].Ver == section0 && m[k].Valid() == nil {
			if !found || (out.Ajr == nil && m[k].Ajr != nil) {
				out, found = m[k], true
			}
		}
	}
	return out, found
}

// ParseScript fetches the delivery's ScriptData from RooLink's /parse, caching the result in memory
// and on disk. apiKey falls back to $ROOLINK_API_KEY. Returns a cached value without calling out.
func ParseScript(script, apiKey string) (ScriptData, error) {
	if strings.TrimSpace(script) == "" {
		return ScriptData{}, fmt.Errorf("roolink parse: empty script")
	}
	hash := scriptHash(script)
	if sd, ok := ScriptDataFor(script); ok {
		return sd, nil
	}
	if apiKey == "" {
		apiKey = config.Get("ROOLINK_API_KEY")
	}
	if apiKey == "" {
		return ScriptData{}, fmt.Errorf("roolink parse: no API key (pass one or set ROOLINK_API_KEY)")
	}

	// serialise misses so concurrent first-POSTs for the same delivery make one call, not N.
	scriptDataMu.Lock()
	defer scriptDataMu.Unlock()
	if sd, ok := ScriptDataFor(script); ok {
		return sd, nil
	}

	url := roolinkBase() + "/parse"
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(script))
	if err != nil {
		return ScriptData{}, err
	}
	req.Header.Set("content-type", "text/plain")
	req.Header.Set("x-api-key", apiKey)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ScriptData{}, fmt.Errorf("roolink parse: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ScriptData{}, fmt.Errorf("roolink parse: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return ScriptData{}, fmt.Errorf("roolink parse: HTTP %s: %s", resp.Status, truncateBody(body, 300))
	}

	sd, err := ParseScriptData(bytes.TrimSpace(body))
	if err != nil {
		return ScriptData{}, fmt.Errorf("roolink parse: %w (body: %s)", err, truncateBody(body, 300))
	}
	if err := sd.Valid(); err != nil {
		return ScriptData{}, fmt.Errorf("roolink parse: %w (body: %s)", err, truncateBody(body, 300))
	}

	scriptDataMem.Store(hash, sd)
	if perr := PersistScriptData(hash, sd); perr != nil {
		fmt.Fprintf(os.Stderr, "gofast: warning: could not persist scriptdata cache: %v\n", perr)
	}
	return sd, nil
}

func truncateBody(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
