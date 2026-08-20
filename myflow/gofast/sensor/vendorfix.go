package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// vendorfix.go loads a VENDOR FIXTURE: a session captured from Akamai's own sensor script running in
// the web-re-toolkit sandbox (a V8 realm with a native browser surface), where every payload was
// computed by the vendor's script rather than reimplemented.
//
// WHY THIS EXISTS. Sessions 12 cont.2-4 calibrated gofast against sensor/debug.json, which is RooLink's
// GENERATED output — another solver's imitation, not a browser's. Seven "fixes" made against it were
// refuted the moment the vendor script's own output was read. A fixture captured from the vendor script
// is the only reference that cannot be wrong about what the script does.
//
// The fixture in sensor/vendor/ CLEARED (_abck ~0~) from this machine and IP, which also proves the
// gate is the sensor bytes and not transport/IP (RE_STATE Session 13, step 0).

// VendorFixture is one captured vendor session.
type VendorFixture struct {
	Note          string       `json:"note"`
	CapturedAt    string       `json:"capturedAt"`
	Cleared       bool         `json:"cleared"`
	AbckStatus    string       `json:"abckStatus"`
	Section0      string       `json:"section0"`
	TransposeSeed int          `json:"transposeSeed"`
	Endpoint      string       `json:"endpoint"`
	Page          string       `json:"page"`
	Bmsz          string       `json:"bmsz"`
	Caveats       []string     `json:"caveats"`
	FieldClass    FieldClasses `json:"fieldClass"`
	Posts         []VendorPost `json:"posts"`
}

// FieldClasses is how the vendor script treats each field across a session. Derived by diffing the
// fixture's own posts, so it is measured rather than assumed.
type FieldClasses struct {
	// PerPost fields legitimately change between posts (counters, event streams, timing).
	PerPost []string `json:"perPost"`
	// SessionConst fields are chosen once and repeated byte-identically on every post. gofast
	// re-randomising any of these per post is the systemic defect this table exists to catch.
	SessionConst []string `json:"sessionConst"`
	// OmittedOnFirstPost are absent from the reduced first post (the f3=2048 one).
	OmittedOnFirstPost []string `json:"omittedOnFirstPost"`
}

// VendorPost is one payload the vendor script built, with its decoded grid.
type VendorPost struct {
	Index      int    `json:"index"`
	Prefix     string `json:"prefix"`
	F3         int    `json:"f3"`
	CipherSeed int    `json:"cipherSeed"`
	Section0   string `json:"section0"`
	Meta       string `json:"meta"`
	Status     int    `json:"status"`
	KeyCount   int    `json:"keyCount"`
	SensorData string `json:"sensorData"`
	// Canonical is the decoded pre-transpose grid stored VERBATIM. It must stay byte-exact: the grid
	// scanners (findJSONArray, dinPermFromCanonical) match on exact sequences like `"din":[`, which
	// re-serialising or pretty-printing would break.
	Canonical string `json:"canonical"`
}

// vendorDir is where fixtures live; override for tests.
func vendorDir() string {
	if v := os.Getenv("GOFAST_VENDOR_DIR"); v != "" {
		return v
	}
	return filepath.Join("sensor", "vendor")
}

// LoadVendorFixture reads one fixture by path.
func LoadVendorFixture(path string) (*VendorFixture, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("vendor fixture: %w", err)
	}
	var f VendorFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("vendor fixture %s: %w", path, err)
	}
	if len(f.Posts) == 0 {
		return nil, fmt.Errorf("vendor fixture %s: no posts", path)
	}
	return &f, nil
}

// VendorFixtures lists every fixture in dir (or the default location when dir is empty).
func VendorFixtures(dir string) ([]*VendorFixture, error) {
	if dir == "" {
		dir = vendorDir()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []*VendorFixture
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // deterministic order
	for _, n := range names {
		f, err := LoadVendorFixture(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// FullPosts returns the posts carrying the complete grid (i.e. excluding the reduced first post).
func (f *VendorFixture) FullPosts() []VendorPost {
	var out []VendorPost
	for _, p := range f.Posts {
		if p.KeyCount > 40 {
			out = append(out, p)
		}
	}
	return out
}

// FirstPost returns the reduced first post (the f3=2048 one), or nil when the fixture has none.
func (f *VendorFixture) FirstPost() *VendorPost {
	for i, p := range f.Posts {
		if p.KeyCount <= 40 {
			return &f.Posts[i]
		}
	}
	return nil
}

// ScriptData reconstructs the delivery constants the fixture implies. din/dvc come from the decoded
// grid, key from the brute recorded at capture, ver from the payload prefix.
func (f *VendorFixture) ScriptData() (ScriptData, error) {
	sd := ScriptData{Key: f.TransposeSeed, Ver: f.Section0}
	full := f.FullPosts()
	if len(full) == 0 {
		return sd, fmt.Errorf("vendor fixture: no full post to read din/dvc from")
	}
	canon := full[0].Canonical
	perm, ok := dinPermFromCanonical(canon)
	if !ok {
		return sd, fmt.Errorf("vendor fixture: din not readable")
	}
	sd.Din = perm
	if v, ok := dvcPermFromCanonical(canon); ok {
		sd.Dvc = normalizeDvcPerm(v)
	}
	return sd, sd.Valid()
}

// DeliveryFromPayload recovers a delivery's constants from ONE payload the vendor script built: the
// cipher seed and section0 come from the prefix, the transpose key is bruted, and din/dvc are read off
// the decoded grid. That is everything needed to generate a matching sensor for the same delivery
// without a /parse call.
func DeliveryFromPayload(payload string) (ScriptData, string, error) {
	m := vendorPrefixRe.FindStringSubmatch(payload)
	if m == nil {
		return ScriptData{}, "", fmt.Errorf("delivery: payload has no v3 prefix")
	}
	r := DecodeV3(payload)
	if !r.OK {
		return ScriptData{}, "", fmt.Errorf("delivery: decode: %s", r.Reason)
	}
	seed, canon, ok := bruteTransposeSeedFor(r.Plain, r.Section0)
	if !ok {
		return ScriptData{}, "", fmt.Errorf("delivery: transpose seed not found for section0 %s", r.Section0)
	}
	sd := ScriptData{Key: seed, Ver: r.Section0}
	perm, ok := dinPermFromCanonical(canon)
	if !ok {
		return ScriptData{}, canon, fmt.Errorf("delivery: din not readable")
	}
	sd.Din = perm
	if v, ok := dvcPermFromCanonical(canon); ok {
		sd.Dvc = normalizeDvcPerm(v)
	}
	return sd, canon, sd.Valid()
}

// FlattenGrid turns a canonical grid into flat "block.field" -> json-value pairs, so two grids can be
// compared field by field. Arrays of single-key objects (din, mst, dsi, fwd) are expanded; everything
// else is kept whole.
func FlattenGrid(canon string) (map[string]string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canon), &top); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(top)*2)
	for k, raw := range top {
		var arr []map[string]json.RawMessage
		if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 && allSingleKey(arr) {
			for _, e := range arr {
				for kk, vv := range e {
					out[k+"."+kk] = string(vv)
				}
			}
			continue
		}
		out[k] = string(raw)
	}
	return out, nil
}

func allSingleKey(arr []map[string]json.RawMessage) bool {
	for _, e := range arr {
		if len(e) != 1 {
			return false
		}
	}
	return true
}
