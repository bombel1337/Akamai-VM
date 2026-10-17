package sensor

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

// devicepool.go is the `device_pool` experiment (experiment.go): each session describes a DIFFERENT real
// Windows/Chrome machine instead of the canonical's one.
//
// WHY (RE_STATE 2026-10-10 cont., PLAN.md Plan v2 A2). Every session we post carries the same screen, GPU,
// heap limit, core/memory counts, sensor-collection durations and perf timings, from one IP — and our
// clear rate decays over an evening (8/10 → 0/10 on 10-10, 6/10 → 0/7 on 10-04) while bypass, from the same
// IP and minute, stays at 100% sending a new machine per session. perf_draw alone (the timings) did nothing,
// so this swaps the whole machine.
//
// Each pool entry is a device block taken WHOLE from one real post (`gofast devicepool harvest`), so its
// screen, GPU, ssh hash, memory and timings belong to one machine. Only fields that describe the machine are
// taken; the UA, brands and full build (the caller's), the locale and Date strings (the request's), the page
// URL, the delivery constants and all behaviour stay ours.

// devicePoolKeys are the grid keys a pool entry carries — each unique in the login grid, so it is set by
// key. din: screen + window; dsi: WebGL vendor/renderer + extension counts; fwd.ssh: the device hash;
// sww: memory, cores, connection, OS version, WebGL pairs; perf timings, sensor durations, and the small
// capability blocks that differ between machines.
var devicePoolKeys = []string{
	"ash", "asw", "she", "swi", "wih", "wiw", "wow",
	"wev", "wre", "xof", "xot",
	"ssh",
	"s035", "s037", "s039", "s059", "s067", "s069", "s071", "s073",
	"s148", "s150", "s151", "s153",
	"dme", "doe",
	"s157", "s171", "s017",
	"wsl",
}

// The pool split into groups, for isolating which part of a foreign machine breaks our sensor:
// device_pool alone went 0/10 against the default's 6/10 on 2026-10-11 (PLAN.md).
var devicePoolGroups = map[string][]string{
	"pool_screen": {"ash", "asw", "she", "swi", "wih", "wiw", "wow"},
	"pool_gpu":    {"wev", "wre", "xof", "xot", "s067", "s069", "s071", "s073"},
	"pool_hw":     {"ssh", "s035", "s037", "s039", "s059", "s157", "s171", "s017", "wsl"},
	"pool_perf":   {"s148", "s150", "s151", "s153", "dme", "doe"},
}

// PoolDevice is one harvested machine: the raw JSON text of each devicePoolKeys field.
type PoolDevice struct {
	Name   string                     `json:"name"`
	Source string                     `json:"source,omitempty"`
	Fields map[string]json.RawMessage `json:"fields"`
}

//go:embed device_pool.json
var devicePoolRaw []byte

var devicePool = func() []PoolDevice {
	var out []PoolDevice
	if err := json.Unmarshal(devicePoolRaw, &out); err != nil {
		panic("sensor: bad embedded device_pool.json: " + err.Error())
	}
	return out
}()

// DevicePoolSize is how many machines the embedded pool holds (for logs and flow output).
func DevicePoolSize() int { return len(devicePool) }

// ExtractPoolDevice reads a device block out of a decoded FULL login grid (post 1 or later — the opening
// post carries a reduced grid). It refuses anything that is not a Windows machine with a window big enough
// for the login page, or that lacks any of the keys.
func ExtractPoolDevice(grid, name, source string) (PoolDevice, error) {
	d := PoolDevice{Name: name, Source: source, Fields: map[string]json.RawMessage{}}
	for _, k := range devicePoolKeys {
		if strings.Count(grid, `"`+k+`":`) != 1 {
			return d, fmt.Errorf("key %s missing or ambiguous", k)
		}
		v, ok := GetGridField(grid, k)
		if !ok || !json.Valid([]byte(v)) {
			return d, fmt.Errorf("key %s unreadable", k)
		}
		d.Fields[k] = json.RawMessage(v)
	}
	if p, _ := GetGridField(grid, "s045"); strings.Trim(p, `"`) != "Win32" {
		return d, fmt.Errorf("not a Windows machine (platform %s)", p)
	}
	if w, h := gridInt(grid, "wiw"), gridInt(grid, "wih"); w < 1000 || h < 600 {
		return d, fmt.Errorf("window %dx%d too small for the login page", w, h)
	}
	if dme := strings.Trim(string(d.Fields["dme"]), `"`); dme == "" {
		return d, fmt.Errorf("empty dme (an opening post?)")
	}
	return d, nil
}

// applyPoolDevice swaps the grid's device block for one pool machine, chosen per session from the anchor so
// every post of a session describes the same machine. Returns the grid unchanged with an empty pool.
func applyPoolDevice(g string, anchorMs int64, keys ...string) (string, string) {
	if len(devicePool) == 0 {
		return g, ""
	}
	if len(keys) == 0 {
		keys = devicePoolKeys
	}
	d := devicePool[rand.New(rand.NewSource(anchorMs^0x706f6f6c)).Intn(len(devicePool))] // "pool"
	for _, k := range keys {
		v, ok := d.Fields[k]
		if !ok || strings.Count(g, `"`+k+`":`) != 1 {
			continue
		}
		g = SetGridField(g, k, string(v))
	}
	return g, d.Name
}

// PoolDeviceLabel is a short description for logs: screen, GPU.
func PoolDeviceLabel(d PoolDevice) string {
	sw, _ := strconv.Unquote(string(d.Fields["s069"]))
	return fmt.Sprintf("%sx%s %s", d.Fields["swi"], d.Fields["she"], sw)
}
