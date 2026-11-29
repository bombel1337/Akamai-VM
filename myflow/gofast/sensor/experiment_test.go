package sensor

import (
	"encoding/json"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// experimentSession posts three login sensors with the given experiment arm, 3 s apart, and returns each
// post's flattened grid.
func experimentSession(t *testing.T, exp string, anchor int64) []map[string]string {
	t.Helper()
	return experimentSessionGap(t, exp, anchor, 3000)
}

// experimentSessionGap is experimentSession with the caller posting gapMs apart (a fast client: ~300).
func experimentSessionGap(t *testing.T, exp string, anchor, gapMs int64) []map[string]string {
	t.Helper()
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_EXP", "")
	t.Setenv("GOFAST_INF", "")
	const (
		cipherSeed = 4342068
		tseed      = 5198923
		section0   = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: section0, Ajr: &AjrEncoding{Kind: "sha256-sum"},
	}
	norm, unknown := NormalizeExperiment(exp)
	if len(unknown) > 0 {
		t.Fatalf("unknown toggles %v", unknown)
	}
	activity := &LoginActivity{Exp: norm}
	var out []map[string]string
	for post := 0; post < 4; post++ {
		rng := rand.New(rand.NewSource(anchor + int64(post)*7919))
		wire := GenerateLoginSensor(cipherSeed, tseed, sd, section0,
			"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/x/y", ua,
			"pl-PL,pl;q=0.9", anchor+int64(post)*gapMs, anchor, post, rng, activity)
		r := DecodeV3(wire)
		if !r.OK {
			t.Fatalf("post %d: %s", post, r.Reason)
		}
		flat, err := FlattenGrid(InvTransposeGrid(r.Plain, tseed))
		if err != nil {
			t.Fatalf("post %d: %v", post, err)
		}
		out = append(out, flat)
	}
	return out
}

func flatStr(f map[string]string, k string) string { return strings.Trim(f[k], `"`) }
func flatInt(f map[string]string, k string) int {
	n, _ := strconv.Atoi(flatStr(f, k))
	return n
}

// TestExperimentRidesInContext: the arm is fixed on the first call — the request's, else $GOFAST_EXP — and
// later calls keep it whatever the environment says by then.
func TestExperimentRidesInContext(t *testing.T) {
	t.Setenv("GOFAST_POOL", "0")
	t.Setenv("GOFAST_ANCHOR", "")
	t.Setenv("GOFAST_TSEED", "")
	fx := loadFixtureForTest(t)
	delivery, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	const send int64 = 1789478595839
	in := SensorInput{
		PageUrl: "https://accounts.zalando.com/authenticate", ScriptUrl: fx.Endpoint,
		UserAgent: CanonicalLoginUA(), Bmsz: "x~4471110~y", Section0: delivery.Ver,
		TransposeSeed: delivery.Key, ScriptData: delivery, SendTimeMs: send,
	}
	for _, c := range []struct{ req, env, want string }{
		{"tst_ratio,no_type", "", "no_type,tst_ratio"},
		{"", "perf_draw", "perf_draw"},
		{"", "", DefaultLoginExperiment},
		{"none", "", ""},
		{"", "none", ""},
	} {
		t.Setenv("GOFAST_EXP", c.env)
		in.Experiment = c.req
		in.SendTimeMs = send
		_, ctx, err := GenerateSession(in, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOFAST_EXP", "click_end")
		in.Experiment = ""
		in.SendTimeMs = send + 2000
		_, ctx, err = GenerateSession(in, ctx)
		if err != nil {
			t.Fatal(err)
		}
		if info, _ := DescribeContext(ctx); info.Exp != c.want || info.Key != delivery.Key {
			t.Errorf("req %q env %q: second post carries arm %q key %d, want %q key %d", c.req, c.env, info.Exp, info.Key, c.want, delivery.Key)
		}
	}
}

// TestMouseStaysInsideTheWindow: every mev row's clientX/clientY lies inside the grid's own viewport
// (din wiw/wih). apa.har posted x up to 1615 against innerWidth 1249 on 3 sessions, all of which failed.
func TestMouseStaysInsideTheWindow(t *testing.T) {
	for _, anchor := range []int64{1791618815651, 1791618900000, 1791619000123, 1791619100777, 1791619222222} {
		for _, exp := range []string{"", "click_end", "device_pool", "mouse_pool", "mouse_pool_c"} {
			posts := experimentSession(t, exp, anchor)
			for i, p := range posts {
				w, h := flatInt(p, "din.wiw"), flatInt(p, "din.wih")
				for _, row := range strings.Split(strings.TrimSuffix(flatStr(p, "mev"), ";"), ";") {
					f := strings.Split(row, ",")
					if len(f) < 5 {
						continue
					}
					x, _ := strconv.Atoi(f[3])
					y, _ := strconv.Atoi(f[4])
					if x < 0 || y < 0 || x >= w || y >= h {
						t.Fatalf("anchor %d arm %q post %d: row %q outside the %dx%d viewport", anchor, exp, i, row, w, h)
					}
				}
			}
		}
	}
}

// TestExperimentDevicePool: the session describes one pool machine on every full post, the default arm keeps
// the canonical's, and everything that reads the device (mouse viewport, dme -> dmvl, tovl) follows it.
func TestExperimentDevicePool(t *testing.T) {
	if DevicePoolSize() == 0 {
		t.Skip("device_pool.json is empty — run `gofast devicepool <hars>` and rebuild")
	}
	def := experimentSession(t, "", 1791618815651)
	machines := map[string]bool{}
	for _, anchor := range []int64{1791618815651, 1791618900000, 1791619000123, 1791619100777, 1791619222222, 1791619333333} {
		posts := experimentSession(t, "device_pool", anchor)
		p := posts[2]
		var match *PoolDevice
		for i := range devicePool {
			d := &devicePool[i]
			if flatStr(p, "din.swi") == strings.Trim(string(d.Fields["swi"]), `"`) &&
				flatStr(p, "din.wiw") == strings.Trim(string(d.Fields["wiw"]), `"`) &&
				flatStr(p, "fwd.ssh") == strings.Trim(string(d.Fields["ssh"]), `"`) {
				match = d
				break
			}
		}
		if match == nil {
			t.Fatalf("anchor %d: post 2 (swi %s wiw %s) matches no pool machine", anchor, flatStr(p, "din.swi"), flatStr(p, "din.wiw"))
		}
		machines[match.Name] = true
		for _, k := range []string{"din.swi", "din.wiw", "dsi.wre", "fwd.ssh", "s150", "dme"} {
			if flatStr(posts[1], k) != flatStr(posts[3], k) {
				t.Errorf("anchor %d: %s changes within the session (%q -> %q)", anchor, k, posts[1][k], posts[3][k])
			}
		}
		dme := strings.Split(flatStr(p, "dme"), ",")
		if len(dme) < 2 || dme[1] != flatStr(p, "mst.dmvl") {
			t.Errorf("anchor %d: dme %q but dmvl %s", anchor, flatStr(p, "dme"), flatStr(p, "mst.dmvl"))
		}
		if flatStr(posts[0], "fwd.ssh") != "0" {
			t.Errorf("anchor %d: post 0 ssh %q, want \"0\"", anchor, flatStr(posts[0], "fwd.ssh"))
		}
	}
	if len(devicePool) > 2 && len(machines) < 2 {
		t.Errorf("six sessions all drew the same machine %v", machines)
	}
	if flatStr(def[2], "din.wiw") != "1249" {
		t.Errorf("default arm wiw = %s, want the canonical's 1249", flatStr(def[2], "din.wiw"))
	}
}

// TestExperimentPoolGroups: each pool_* toggle carries its own group of the session's machine and leaves every
// other group's fields at the default arm's values.
func TestExperimentPoolGroups(t *testing.T) {
	if DevicePoolSize() == 0 {
		t.Skip("device_pool.json is empty")
	}
	const anchor = 1791618815651
	def := experimentSession(t, "", anchor)[2]
	whole := experimentSession(t, "device_pool", anchor)[2]
	find := func(f map[string]string, key string) string {
		for k, v := range f {
			if k == key || strings.HasSuffix(k, "."+key) {
				return v
			}
		}
		var sww map[string]json.RawMessage
		raw := f["sww"]
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			raw = s
		}
		if json.Unmarshal([]byte(raw), &sww) == nil {
			if v, ok := sww[key]; ok {
				return string(v) // an sww member
			}
		}
		return "<absent>"
	}
	for name, keys := range devicePoolGroups {
		p := experimentSession(t, name, anchor)[2]
		mine := map[string]bool{}
		for _, k := range keys {
			mine[k] = true
			if find(p, k) != find(whole, k) {
				t.Errorf("%s: %s = %.60s, want the machine's %.60s", name, k, find(p, k), find(whole, k))
			}
		}
		for other, okeys := range devicePoolGroups {
			if other == name {
				continue
			}
			for _, k := range okeys {
				if mine[k] {
					continue
				}
				if find(p, k) != find(def, k) {
					t.Errorf("%s changed %s (a %s field): %.60s vs default %.60s", name, k, other, find(p, k), find(def, k))
				}
			}
		}
	}
}

// TestClockCountersFollowTheSession: hz1/dd2/ww8 come from the session's clock and ucs from its UA — the values
// a real Chrome, bypass and node all report at the same moment (2026-10-10 06:20Z: 440821/19166/3194).
func TestClockCountersFollowTheSession(t *testing.T) {
	const at = int64(1791613244000) // 2026-10-10T06:20:44Z, the 8F4 browser capture
	posts := experimentSession(t, "", at)
	for i, p := range posts {
		if flatStr(p, "din.hz1") != "440821" || flatStr(p, "mst.dd2") != "19166" {
			t.Errorf("post %d: hz1 %s dd2 %s, want 440821 19166", i, flatStr(p, "din.hz1"), flatStr(p, "mst.dd2"))
		}
		if want := map[bool]string{true: "0", false: "3194"}[i == 0]; flatStr(p, "mst.ww8") != want {
			t.Errorf("post %d: ww8 %s, want %s", i, flatStr(p, "mst.ww8"), want)
		}
		if got := flatStr(p, "din.ucs"); got != strconv.Itoa(uaCharSum(flatStr(p, "din.ua"))) {
			t.Errorf("post %d: ucs %s is not the UA's char sum %d", i, got, uaCharSum(flatStr(p, "din.ua")))
		}
	}
	// the Chrome 154 UA every source reported 8107 for
	if n := uaCharSum("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"); n != 8107 {
		t.Errorf("uaCharSum(Chrome 154 UA) = %d, want 8107", n)
	}
}

// TestExperimentBypassShape: bypass_shape posts the shape bypass sends on the same delivery (runs ip-1/ip-2) —
// no typing, one click, short ages, tst/tovl ~0.7, empty ffs/inf, s017/s171/ajt/s024 as bypass — and keeps
// every invariant the default arm keeps (tovl, mevl, mouse inside the window).
func TestExperimentBypassShape(t *testing.T) {
	for _, anchor := range []int64{1791618815651, 1791619000123, 1791619222222} {
		posts := experimentSessionGap(t, "bypass_shape", anchor, 300)
		p1, p := posts[1], posts[2]
		if d := flatInt(p1, "mst.delt"); d < 1100 || d > 1700 {
			t.Errorf("anchor %d: post 1 delt %d, want ~1.2-1.6 s", anchor, d)
		}
		if d := flatInt(p, "mst.delt"); d < 3000 || d > 5300 {
			t.Errorf("anchor %d: post 2 delt %d, want ~3.1-5.1 s", anchor, d)
		}
		if flatInt(p, "mst.kc") != 0 || flatInt(p, "mst.pc") != 1 {
			t.Errorf("anchor %d: kc %d pc %d, want 0 and 1", anchor, flatInt(p, "mst.kc"), flatInt(p, "mst.pc"))
		}
		r := float64(flatInt(p, "mst.tst")) / float64(flatInt(p, "mst.tovl"))
		if r < 0.59 || r > 0.8 {
			t.Errorf("anchor %d: tst/tovl %.2f", anchor, r)
		}
		for k, want := range map[string]string{"s017": "0,0,0,0", "s171": "c:0", "ajt": "1,2", "ffs": "", "inf": ""} {
			if got := flatStr(p, k); got != want {
				t.Errorf("anchor %d: %s = %q, want %q", anchor, k, got, want)
			}
		}
		if !strings.Contains(p["sww"], `"s024":0`) && !strings.Contains(p["sww"], `\"s024\":0`) {
			t.Errorf("anchor %d: sww s024 not 0", anchor)
		}
		// tovl invariant: (kevl-1) + (mevl-32) + devl + dmvl
		if want := (flatInt(p, "mst.kevl") - 1) + (flatInt(p, "mst.mevl") - 32) + flatInt(p, "mst.devl") + flatInt(p, "mst.dmvl"); flatInt(p, "mst.tovl") != want {
			t.Errorf("anchor %d: tovl %d, components sum to %d", anchor, flatInt(p, "mst.tovl"), want)
		}
	}
	// the default arm is untouched by the shape toggles
	def := experimentSession(t, "", 1791618815651)[2]
	if flatStr(def, "s017") == "0,0,0,0" || flatStr(def, "ajt") == "1,2" || flatInt(def, "mst.kc") == 0 {
		t.Errorf("default arm changed: s017 %q ajt %q kc %d", flatStr(def, "s017"), flatStr(def, "ajt"), flatInt(def, "mst.kc"))
	}
}

// TestExperimentMouse60: rows ~16-17 ms apart, never a repeat of the previous position; default unchanged.
func TestExperimentMouse60(t *testing.T) {
	stats := func(p map[string]string) (median, repeats, n int) {
		var prev []string
		var dts []int
		for _, row := range strings.Split(strings.TrimSuffix(flatStr(p, "mev"), ";"), ";") {
			f := strings.Split(row, ",")
			if len(f) < 5 || f[1] != "1" {
				continue
			}
			if prev != nil {
				a, _ := strconv.Atoi(prev[2])
				b, _ := strconv.Atoi(f[2])
				dts = append(dts, b-a)
				if f[3] == prev[3] && f[4] == prev[4] {
					repeats++
				}
			}
			prev = f
			n++
		}
		sort.Ints(dts)
		if len(dts) > 0 {
			median = dts[len(dts)/2]
		}
		return
	}
	for _, anchor := range []int64{1791618815651, 1791619000123} {
		m, rep, n := stats(experimentSession(t, "mouse60", anchor)[2])
		if n < 20 || m < 14 || m > 19 || rep != 0 {
			t.Errorf("anchor %d mouse60: %d rows, median gap %d ms, %d repeats; want ~16-17 ms and 0", anchor, n, m, rep)
		}
		if m, _, _ := stats(experimentSession(t, "", anchor)[2]); m > 11 {
			t.Errorf("anchor %d default: median gap %d ms changed", anchor, m)
		}
	}
}

// TestExperimentGridClone: grid_clone posts a pool session's grids with our identity: our ver/pur/sts/tid,
// clock counters from our anchor, a charsum ajr over the clone's own delt and our UA, and a dvc prefix the
// formula reproduces — while the device and behaviour stay the provider's.
func TestExperimentGridClone(t *testing.T) {
	if GridPoolSize() == 0 {
		t.Skip("grid_pool.json is empty")
	}
	t.Setenv("GOFAST_POOL", "0")
	const (
		tseed    = 5198923
		section0 = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		ua       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"
		anchor   = int64(1791613244000)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: section0, Ajr: &AjrEncoding{Kind: "charsum"},
	}
	// the bisection toggles change exactly their own part of the clone
	{
		act := &LoginActivity{Exp: "clone_device_ours,clone_meta_ours,clone_sww_odd,grid_clone"}
		var wires []string
		for post := 0; post < 3; post++ {
			wires = append(wires, GenerateLoginSensor(4342068, tseed, sd, section0, "https://accounts.zalando.com/authenticate",
				"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor+int64(post)*300, anchor, post,
				rand.New(rand.NewSource(int64(post))), act))
		}
		f := strings.Split(wires[1], ";")
		if f[3] != "0" || !strings.HasPrefix(f[6], "8,") {
			t.Errorf("clone_meta_ours: f3 %s meta %s, want our 0 / 8,B,0,0,2,F", f[3], f[6])
		}
		if f0 := strings.Split(wires[0], ";"); f0[3] != "2048" || f0[6] != "4,0,0,0,0,0" {
			t.Errorf("clone_meta_ours post 0: f3 %s meta %s", f0[3], f0[6])
		}
		g := InvTransposeGrid(DecodeV3(wires[1]).Plain, tseed)
		if strings.Contains(g, `"s026":`) {
			t.Error("clone_sww_odd left the even sww keys")
		}
		if v, _ := GetGridField(g, "swi"); v != "2560" {
			t.Errorf("clone_device_ours: swi %s, want the canonical's 2560", v)
		}
	}

	// clone_mouse_ours: our move rows inside the clone, the clone's clicks kept, the counters consistent
	{
		gen := func(exp string) map[string]string {
			act := &LoginActivity{Exp: exp}
			var last string
			for post := 0; post < 3; post++ {
				last = GenerateLoginSensor(4342068, tseed, sd, section0, "https://accounts.zalando.com/authenticate",
					"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor+int64(post)*300, anchor, post,
					rand.New(rand.NewSource(int64(post))), act)
			}
			f, err := FlattenGrid(InvTransposeGrid(DecodeV3(last).Plain, tseed))
			if err != nil {
				t.Fatal(err)
			}
			return f
		}
		if shifted := gen("clone_mouse_shift,grid_clone"); true {
			p0 := gen("grid_clone")
			a := strings.Split(strings.TrimSuffix(flatStr(p0, "mev"), ";"), ";")
			b := strings.Split(strings.TrimSuffix(flatStr(shifted, "mev"), ";"), ";")
			if len(a) != len(b) || flatStr(p0, "mev") == flatStr(shifted, "mev") {
				t.Errorf("clone_mouse_shift: %d rows -> %d, changed=%v", len(a), len(b), flatStr(p0, "mev") != flatStr(shifted, "mev"))
			}
			if flatInt(p0, "mst.tovl")-flatInt(p0, "mst.mevl") != flatInt(shifted, "mst.tovl")-flatInt(shifted, "mst.mevl") {
				t.Error("clone_mouse_shift: tovl did not follow mevl")
			}
		}
		plain, mine := gen("grid_clone"), gen("clone_mouse_ours,grid_clone")
		if flatStr(plain, "mev") == flatStr(mine, "mev") {
			t.Fatal("clone_mouse_ours left the provider's mev")
		}
		sum := 32
		clicks := func(f map[string]string) int { return strings.Count(";"+flatStr(f, "mev"), ",3,") }
		for _, row := range strings.Split(strings.TrimSuffix(flatStr(mine, "mev"), ";"), ";") {
			for _, c := range strings.Split(row, ",") {
				sum += atoiOr(c, 0)
			}
			if f := strings.Split(row, ","); atoiOr(f[2], 0) > flatInt(mine, "mst.delt") || atoiOr(f[3], 0) >= flatInt(mine, "din.wiw") {
				t.Errorf("row %q outside the clone's age %d / window %d", row, flatInt(mine, "mst.delt"), flatInt(mine, "din.wiw"))
			}
		}
		if sum != flatInt(mine, "mst.mevl") {
			t.Errorf("mevl %d, rows sum to %d", flatInt(mine, "mst.mevl"), sum)
		}
		if flatInt(plain, "mst.tovl")-flatInt(plain, "mst.mevl") != flatInt(mine, "mst.tovl")-flatInt(mine, "mst.mevl") {
			t.Error("tovl did not follow mevl")
		}
		if clicks(plain) != clicks(mine) {
			t.Errorf("clicks %d -> %d", clicks(plain), clicks(mine))
		}
	}

	// the augmented clone (pool machine + shifted path): one machine per session, rows inside its window,
	// ajr and dvc still consistent
	for _, a := range []int64{anchor, anchor + 77777, anchor + 155555, anchor + 233333} {
		act := &LoginActivity{Exp: "clone_device_pool,clone_mouse_shift,grid_clone"}
		var swi []string
		for post := 0; post < 3; post++ {
			wire := GenerateLoginSensor(4342068, tseed, sd, section0, "https://accounts.zalando.com/authenticate",
				"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", a+int64(post)*300, a, post,
				rand.New(rand.NewSource(int64(post))), act)
			grid := InvTransposeGrid(DecodeV3(wire).Plain, tseed)
			f, err := FlattenGrid(grid)
			if err != nil {
				t.Fatalf("augmented post %d: %v", post, err)
			}
			swi = append(swi, flatStr(f, "din.swi")+"x"+flatStr(f, "din.wiw"))
			for _, row := range strings.Split(strings.TrimSuffix(flatStr(f, "mev"), ";"), ";") {
				if c := strings.Split(row, ","); len(c) >= 5 && (atoiOr(c[3], 0) >= flatInt(f, "din.wiw") || atoiOr(c[4], 0) >= flatInt(f, "din.wih")) {
					t.Errorf("anchor %d post %d: row %q outside %sx%s", a, post, row, flatStr(f, "din.wiw"), flatStr(f, "din.wih"))
				}
			}
			if err := charsumOnly(flatStr(f, "ajr"), grid); err != nil {
				t.Errorf("anchor %d post %d: %v", a, post, err)
			}
		}
		if swi[0] != swi[1] || swi[1] != swi[2] {
			t.Errorf("anchor %d: the machine changed within the session: %v", a, swi)
		}
	}

	activity := &LoginActivity{Exp: "grid_clone"}
	for post := 0; post < 3; post++ {
		wire := GenerateLoginSensor(4342068, tseed, sd, section0, "https://accounts.zalando.com/authenticate",
			"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor+int64(post)*300, anchor, post,
			rand.New(rand.NewSource(int64(post))), activity)
		d := DecodeV3(wire)
		if !d.OK {
			t.Fatalf("post %d: %s", post, d.Reason)
		}
		grid := InvTransposeGrid(d.Plain, tseed)
		f, err := FlattenGrid(grid)
		if err != nil {
			t.Fatalf("post %d: %v", post, err)
		}
		if flatStr(f, "ver") != section0 || flatStr(f, "mst.sts") != strconv.FormatInt(anchor, 10) || flatStr(f, "din.hz1") != "440821" {
			t.Errorf("post %d: ver %s sts %s hz1 %s", post, flatStr(f, "ver"), flatStr(f, "mst.sts"), flatStr(f, "din.hz1"))
		}
		if err := charsumOnly(flatStr(f, "ajr"), grid); err != nil {
			t.Errorf("post %d: %v", post, err)
		}
		ajt := strings.Split(flatStr(f, "ajt"), ",")
		want, _ := synthDvcPrefix(flatInt(f, "mst.tovl"), atoiOr(ajt[len(ajt)-1], post), flatInt(f, "mst.delt"), flatStr(f, "ajr"), anchor, flatStr(f, "din.ua"))
		if got := strings.Split(flatStr(f, "mst.dvc"), ",")[0]; got != want {
			t.Errorf("post %d: dvc prefix %s, formula says %s", post, got, want)
		}
		if !strings.HasSuffix(flatStr(f, "mst.dvc"), sd.Dvc) {
			t.Errorf("post %d: dvc perm not this delivery's: %s", post, flatStr(f, "mst.dvc"))
		}
	}
}

// TestCloneF3Open: the opening post's f3 is Chrome's 2048 only when clone_f3_open is on; the default arm keeps
// the recorded value (the body that cleared 10/10). HALT_INVESTIGATION.md "Fix A".
func TestCloneF3Open(t *testing.T) {
	if GridPoolSize() == 0 {
		t.Skip("grid_pool.json is empty")
	}
	t.Setenv("GOFAST_POOL", "0")
	const (
		tseed    = 5198923
		section0 = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		ua       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"
		anchor   = int64(1791613244000)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: section0, Ajr: &AjrEncoding{Kind: "charsum"},
	}
	post0F3 := func(exp string) string {
		act := &LoginActivity{Exp: exp}
		wire := GenerateLoginSensor(4342068, tseed, sd, section0, "https://accounts.zalando.com/authenticate",
			"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor, anchor, 0,
			rand.New(rand.NewSource(0)), act)
		return strings.Split(wire, ";")[3]
	}
	recorded := post0F3("clone_f3_closed,grid_clone") // the pool recording's own f3 (opt-out restores it)
	if recorded == "2048" {
		t.Fatalf("the drawn recording already carries f3 2048; the test cannot tell the toggle apart")
	}
	norm, unknown := NormalizeExperiment(DefaultLoginExperiment)
	if len(unknown) > 0 {
		t.Fatalf("unknown toggles in default arm: %v", unknown)
	}
	// Default now sends Chrome's/the vendor fixture's opening-post 2048 (was the donor's recorded value);
	// bypass.har (a passing login) sends 2048 too. clone_f3_closed restores the donor's recorded value.
	if def := post0F3(norm); def != "2048" {
		t.Errorf("default arm post 0 f3 = %s, want 2048 (vendor/Chrome opening-post; donor recorded %s)", def, recorded)
	}
	if on := post0F3("clone_f3_open,grid_clone"); on != "2048" {
		t.Errorf("clone_f3_open (now a no-op) post 0 f3 = %s, want 2048", on)
	}
}

// TestExperimentMousePool: mouse_pool posts a recorded path — inside the window, after the idle opening,
// no later than the claimed age — with mc, mevl, pc and tovl consistent with it.
func TestExperimentMousePool(t *testing.T) {
	if MousePoolSize() == 0 {
		t.Skip("no recorded paths")
	}
	seen := map[string]bool{}
	for _, anchor := range []int64{1791618815651, 1791619000123, 1791619222222, 1791619333331} {
		posts := experimentSession(t, "mouse_pool", anchor)
		p := posts[2]
		rows := strings.Split(strings.TrimSuffix(flatStr(p, "mev"), ";"), ";")
		if len(rows) < 10 {
			t.Fatalf("anchor %d: %d rows", anchor, len(rows))
		}
		seen[rows[0]] = true
		sum, clicks := 32, 0
		for i, row := range rows {
			f := strings.Split(row, ",")
			for _, c := range f {
				sum += atoiOr(c, 0)
			}
			if atoiOr(f[0], -1) != i {
				t.Errorf("anchor %d: row %d carries idx %s", anchor, i, f[0])
			}
			if f[1] == "3" {
				clicks++
			}
			if atoiOr(f[3], 0) >= flatInt(p, "din.wiw") || atoiOr(f[4], 0) >= flatInt(p, "din.wih") ||
				atoiOr(f[2], 0) > flatInt(p, "mst.ssts") || atoiOr(f[2], 0) <= flatInt(posts[1], "mst.ssts") {
				t.Errorf("anchor %d: row %q outside window/age (p1 age %d, p2 age %d)", anchor, row, flatInt(posts[1], "mst.ssts"), flatInt(p, "mst.ssts"))
			}
		}
		if sum != flatInt(p, "mst.mevl") || flatInt(p, "mst.mc") != len(rows) {
			t.Errorf("anchor %d: mevl %d (rows %d), mc %d (rows %d)", anchor, flatInt(p, "mst.mevl"), sum, flatInt(p, "mst.mc"), len(rows))
		}
		if clicks > 0 && flatInt(p, "mst.pc") < 1 {
			t.Errorf("anchor %d: %d clicks but pc %d", anchor, clicks, flatInt(p, "mst.pc"))
		}
		if want := (flatInt(p, "mst.kevl") - 1) + (flatInt(p, "mst.mevl") - 32) + flatInt(p, "mst.devl") + flatInt(p, "mst.dmvl"); flatInt(p, "mst.tovl") != want {
			t.Errorf("anchor %d: tovl %d, components %d", anchor, flatInt(p, "mst.tovl"), want)
		}
	}
	if len(seen) < 2 {
		t.Error("four sessions posted the same path start")
	}
}

// TestExperimentAgeAtEvent: with age_at_event the active post claims an age just after its last mouse/key
// event, and nothing it reports lies after that age.
func TestExperimentAgeAtEvent(t *testing.T) {
	lastEvent := func(p map[string]string) int {
		last := 0
		for _, field := range []string{"mev", "kev"} {
			for _, row := range strings.Split(strings.TrimSuffix(flatStr(p, field), ";"), ";") {
				if f := strings.Split(row, ","); len(f) >= 3 {
					last = max(last, atoiOr(f[2], 0))
				}
			}
		}
		return last
	}
	for _, exp := range []string{"age_at_event,mouse_pool_c,no_type", "age_at_event,mouse_pool_c"} {
		for _, anchor := range []int64{1791618815651, 1791619000123, 1791619222222} {
			posts := experimentSessionGap(t, exp, anchor, 300)
			p := posts[2]
			gap := flatInt(p, "mst.delt") - lastEvent(p)
			if gap < 3 || gap > 60 || flatInt(p, "mst.ssts") != flatInt(p, "mst.delt") {
				t.Errorf("%s anchor %d: delt %d ssts %d, last event %d (gap %d)", exp, anchor, flatInt(p, "mst.delt"), flatInt(p, "mst.ssts"), lastEvent(p), gap)
			}
			if flatInt(p, "mst.delt") <= flatInt(posts[1], "mst.delt") {
				t.Errorf("%s anchor %d: post 2 age %d not after post 1's %d", exp, anchor, flatInt(p, "mst.delt"), flatInt(posts[1], "mst.delt"))
			}
		}
	}
}

// TestClonePin (Plan v3 S0/S1): clone_pin_<n> implies grid_clone and replays pool session n whatever the anchor;
// without it the pick follows the anchor. The session's activity records the pick and counts fallbacks.
func TestClonePin(t *testing.T) {
	if GridPoolSize() < 2 {
		t.Skip("grid_pool.json has fewer than 2 sessions")
	}
	t.Setenv("GOFAST_POOL", "0")
	if got, unknown := NormalizeExperiment("clone_pin_1,clone_mouse_shift"); got != "clone_mouse_shift,clone_pin_1" || len(unknown) != 0 {
		t.Fatalf("normalise = %q %v", got, unknown)
	}
	for _, bad := range []string{"clone_pin_", "clone_pin_x", "clone_pin_01", "clone_pin_-1", "clone_pin_" + strconv.Itoa(GridPoolSize())} {
		if _, unknown := NormalizeExperiment(bad); len(unknown) != 1 {
			t.Errorf("%q accepted", bad)
		}
	}
	const tseed = 5198923
	ua := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE=",
		Ajr: &AjrEncoding{Kind: "charsum"},
	}
	session := func(exp string, anchor int64, posts int) *LoginActivity {
		act := &LoginActivity{Exp: exp}
		for post := 0; post < posts; post++ {
			GenerateLoginSensor(4342068, tseed, sd, sd.Ver, "https://accounts.zalando.com/authenticate",
				"https://accounts.zalando.com/x/y", ua, "pl-PL,pl;q=0.9", anchor+int64(post)*300, anchor, post,
				rand.New(rand.NewSource(int64(post))), act)
		}
		return act
	}
	drawn := map[int]bool{}
	for i := int64(0); i < 6; i++ {
		anchor := 1791613244000 + i*77777
		if act := session("clone_pin_1", anchor, 3); act.Clone != 2 || act.Fallback != 0 {
			t.Errorf("anchor %d: pinned clone=%d fb=%d, want pool #1 and no fallback", anchor, act.Clone-1, act.Fallback)
		}
		act := session("grid_clone", anchor, 3)
		if want := clonePick(anchor, nil); act.Clone != want+1 {
			t.Errorf("anchor %d: drawn clone=%d, want %d", anchor, act.Clone-1, want)
		}
		drawn[act.Clone] = true
	}
	if len(drawn) < 2 {
		t.Error("six anchors drew the same pool session")
	}
	// a post past the recorded session's last one continues the recording (10-28: the generator there was another
	// machine mid-session), so nothing falls back
	pinned := session("clone_pin_1", 1791613244000, len(gridPool[1].Posts)+2)
	if pinned.Fallback != 0 || pinned.Clone != 2 {
		t.Errorf("clone=%d fallback=%d after %d posts, want pool #1 and none", pinned.Clone-1, pinned.Fallback, len(gridPool[1].Posts)+2)
	}
}

// TestCloneRich: clone_rich draws only recordings whose last post has mc >= richCloneMc, so the passcode submit
// (post 3, a quiet continuation of that post) carries a mature session; the draw still varies with the anchor.
func TestCloneRich(t *testing.T) {
	if len(richClones) < 2 {
		t.Skipf("grid_pool.json has %d rich sessions", len(richClones))
	}
	drawn := map[int]bool{}
	for i := int64(0); i < 20; i++ {
		anchor := 1791613244000 + i*77777
		pick := clonePick(anchor, []*LoginActivity{{Exp: "clone_mouse_shift,clone_rich,grid_clone"}})
		p := gridPool[pick].Posts
		if mc := gridInt(p[len(p)-1].Canon, "mc"); mc < richCloneMc {
			t.Errorf("anchor %d: pool #%d ends at mc %d", anchor, pick, mc)
		}
		drawn[pick] = true
	}
	if len(drawn) < 2 {
		t.Error("twenty anchors drew the same rich session")
	}
	t.Logf("%d of %d pool sessions are rich; 20 anchors drew %d", len(richClones), GridPoolSize(), len(drawn))
}

// A post past the recording keeps the machine and the session constants and only moves time and counters, like
// Chrome's quiet posts (lock.har posts 4-5).
func TestCloneContinuationIsQuiet(t *testing.T) {
	g := `{"kev":"1,1,10,65,-2,0;","oev":"0,1,,,,,682,864;","if":"864,username,33;","mst":[{"kevl":7282},{"delt":1088},{"kc":4},{"mc":101},{"pc":2},{"ssts":1088},{"tst":76960}],"ajt":"10,3","dme":"0,132,-1;"}`
	c := quietContinuation(g, 4, 1, rand.New(rand.NewSource(1)))
	for k, want := range map[string]string{"kev": `""`, "oev": `""`, "if": `""`, "kevl": "1", "kc": "0", "mc": "101", "pc": "3", "tst": "76960", "ajt": `"1,4"`, "dme": `"0,132,-1;"`} {
		if got, _ := GetGridField(c, k); got != want {
			t.Errorf("%s = %s, want %s", k, got, want)
		}
	}
	if d := gridInt(c, "delt"); d <= 1088 || d > 1088+70 || gridInt(c, "ssts") != d {
		t.Errorf("age %d / %d after one quiet post from 1088", d, gridInt(c, "ssts"))
	}
	if m := quietMeta("6,28,0,0,3,88"); m != "4,28,0,0,1,88" {
		t.Errorf("meta %s", m)
	}
}

func TestExperimentNamesAreChecked(t *testing.T) {
	if got, unknown := NormalizeExperiment(" tst_ratio,perf_draw,tst_ratio,"); got != "perf_draw,tst_ratio" || len(unknown) != 0 {
		t.Fatalf("normalise = %q %v", got, unknown)
	}
	if _, unknown := NormalizeExperiment("perf_drwa"); len(unknown) != 1 {
		t.Fatal("a misspelt toggle was accepted")
	}
}

// TestOpeningPostSendsZeroSsh is A1 (default, no toggle): fwd.ssh is "0" on post 0 and the hash after.
func TestOpeningPostSendsZeroSsh(t *testing.T) {
	posts := experimentSession(t, "", 1791618815651)
	if got := flatStr(posts[0], "fwd.ssh"); got != "0" {
		t.Errorf("post 0 fwd.ssh = %q, want \"0\"", got)
	}
	if got := flatStr(posts[1], "fwd.ssh"); len(got) < 32 {
		t.Errorf("post 1 fwd.ssh = %q, want the hash", got)
	}
}

func TestExperimentPerfDraw(t *testing.T) {
	def := experimentSession(t, "", 1791618815651)
	a := experimentSession(t, "perf_draw", 1791618815651)
	b := experimentSession(t, "perf_draw", 1791618900000)
	keys := []string{"s148", "s150", "s151", "s153", "dme", "doe"}
	for _, k := range keys {
		if flatStr(def[2], k) == flatStr(a[2], k) && flatStr(a[2], k) == flatStr(b[2], k) {
			t.Errorf("%s is %q in the default arm and in both perf_draw sessions", k, flatStr(a[2], k))
		}
		if flatStr(a[1], k) != flatStr(a[2], k) || flatStr(a[2], k) != flatStr(a[3], k) {
			t.Errorf("%s changes within a perf_draw session: %q %q %q", k, a[1][k], a[2][k], a[3][k])
		}
	}
	dme := strings.Split(flatStr(a[2], "dme"), ",")[1]
	if d, _ := strconv.Atoi(dme); d < 32 || d > 191 || flatInt(a[2], "mst.dmvl") != d {
		t.Errorf("dme %s / dmvl %d outside 32..191 or disagreeing", dme, flatInt(a[2], "mst.dmvl"))
	}
	// The default arm keeps the canonical's measured values.
	if flatStr(def[2], "s148") != "4223" || flatStr(def[2], "s150") != "891" {
		t.Errorf("default arm s148/s150 = %s/%s, want the canonical's 4223/891", def[2]["s148"], def[2]["s150"])
	}
}

func TestExperimentTstRatio(t *testing.T) {
	for _, exp := range []string{"", "tst_ratio"} {
		p := experimentSession(t, exp, 1791618815651)[2]
		r := float64(flatInt(p, "mst.tst")) / float64(flatInt(p, "mst.tovl"))
		lo, hi := 0.89, 1.15
		if exp != "" {
			lo, hi = 0.59, 0.80
		}
		if r < lo || r > hi {
			t.Errorf("arm %q: tst/tovl %.2f outside %.2f..%.2f", exp, r, lo, hi)
		}
	}
}

func TestExperimentNoType(t *testing.T) {
	def := experimentSession(t, "", 1791618815651)
	if flatInt(def[2], "mst.kc") == 0 {
		t.Fatal("default arm typed nothing; the test needs a typing session")
	}
	for i, p := range experimentSession(t, "no_type", 1791618815651) {
		if flatInt(p, "mst.kc") != 0 || flatStr(p, "kev") != "" || flatInt(p, "mst.kevl") != 1 {
			t.Errorf("post %d: kc %d kevl %d kev %q, want no typing", i, flatInt(p, "mst.kc"), flatInt(p, "mst.kevl"), flatStr(p, "kev"))
		}
	}
}

func TestExperimentClickEnd(t *testing.T) {
	posts := experimentSession(t, "click_end", 1791618815651)
	def := experimentSession(t, "", 1791618815651)
	var click string
	for i, p := range posts[2:] {
		var clicks []string
		rows := strings.Split(strings.TrimSuffix(flatStr(p, "mev"), ";"), ";")
		mevl := 32
		for _, row := range rows {
			f := strings.Split(row, ",")
			for _, c := range f {
				n, _ := strconv.Atoi(c)
				mevl += n
			}
			if f[1] == "3" {
				clicks = append(clicks, row)
			}
		}
		if len(clicks) != 1 {
			t.Fatalf("post %d: %d click rows, want 1", i+2, len(clicks))
		}
		if click == "" {
			click = clicks[0]
		} else if clicks[0] != click {
			t.Errorf("post %d click %q, post 2 had %q — the click moved", i+2, clicks[0], click)
		}
		if flatInt(p, "mst.pc") < 1 {
			t.Errorf("post %d: pc %d with a click row", i+2, flatInt(p, "mst.pc"))
		}
		if mevl != flatInt(p, "mst.mevl") {
			t.Errorf("post %d: mevl %d, rows sum to %d", i+2, flatInt(p, "mst.mevl"), mevl)
		}
		if mc := flatInt(p, "mst.mc"); mc < len(rows) || mc != flatInt(def[i+2], "mst.mc")+1 {
			t.Errorf("post %d: mc %d (rows %d, default arm %d) — the click must count once", i+2, mc, len(rows), flatInt(def[i+2], "mst.mc"))
		}
		f := strings.Split(click, ",")
		if at, _ := strconv.Atoi(f[2]); at > flatInt(p, "mst.ssts") {
			t.Errorf("post %d: click at %d after the session age %d", i+2, at, flatInt(p, "mst.ssts"))
		}
	}
	if flatInt(def[2], "mst.pc") != 0 {
		t.Errorf("default arm post 2 pc = %d, want 0", flatInt(def[2], "mst.pc"))
	}
}

func TestExperimentSwwAndFfs(t *testing.T) {
	def := experimentSession(t, "", 1791618815651)
	// sww.s024 default is now 0 (the cleared recordings + Hyper; 2026-11-26 same-delivery A/B had 300 failing
	// username-lookup 4/5, 0 passing 5/5). The canonical's baked 300 is opt-in via sww_s024_300.
	if !strings.Contains(def[1]["sww"], `"s024":0`) && !strings.Contains(def[1]["sww"], `\"s024\":0`) {
		t.Fatalf("default sww does not carry s024 0: %.80s", def[1]["sww"])
	}
	p300 := experimentSession(t, "sww_s024_300", 1791618815651)
	if !strings.Contains(p300[1]["sww"], `"s024":300`) && !strings.Contains(p300[1]["sww"], `\"s024\":300`) {
		t.Errorf("sww_s024_300: sww = %.80s", p300[1]["sww"])
	}
	p := experimentSession(t, "ffs_empty", 1791618815651)
	if flatStr(p[1], "ffs") != "" || flatStr(p[1], "inf") != "" || flatStr(def[1], "ffs") == "" {
		t.Errorf("ffs_empty: ffs %q inf %q (default ffs %q)", flatStr(p[1], "ffs"), flatStr(p[1], "inf"), flatStr(def[1], "ffs"))
	}
}
