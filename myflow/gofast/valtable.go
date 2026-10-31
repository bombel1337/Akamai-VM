package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/sbsd"
)

// valtable.go: every value two flows sent, decoded and side by side in one table.
//
// harcompare answers "what differs" and hides what it calls noise; this answers "what did each side send" with
// nothing hidden: every decoded sensor field of every post, the wire header (meta, field 3), every SBSD first-post
// signal, the input each side gave its sensor API, the headers of the sensor POST and of the protected request,
// and the cookie names. A row per value, with a status (same / DIFF / only ours / only theirs) and a class saying
// whether that value is session-bound (it differs between any two sessions and says nothing on its own).
//
//	gofast valtable --ours our.har --theirs their.har --out runs\vt
//	gofast valtable --ours jsrun\debug --theirs their.har --out runs\vt   # ours from serve's debug dump
//
// Writes <out>/values.csv (full values) and <out>/values.md (cells cut to 120 chars), and prints the counts.
//
//	gofast valtable --runs runs\ab --out runs\vt-ab   # every flow of a `flow --alternate --save-sensors runs\ab` run
//
// --runs compares the arms instead of two flows: per value, what the ours flows sent against what the bypass flows
// sent (valtable_runs.go).

type vtRow struct {
	section, post, field, ours, theirs, status, class string
}

// vtSide is one flow's values: section -> post -> field -> value, plus each section's field order per post.
type vtSide struct {
	name   string
	values map[string]map[string]map[string]string
	order  map[string]map[string][]string
	notes  []string
	calls  map[string]int // solver calls per mode and host, for the api-input keys
}

func newVtSide(name string) *vtSide {
	return &vtSide{name: name, values: map[string]map[string]map[string]string{}, order: map[string]map[string][]string{}}
}

func (s *vtSide) set(section, post, field, value string) {
	if s.values[section] == nil {
		s.values[section], s.order[section] = map[string]map[string]string{}, map[string][]string{}
	}
	if s.values[section][post] == nil {
		s.values[section][post] = map[string]string{}
	}
	if _, ok := s.values[section][post][field]; !ok {
		s.order[section][post] = append(s.order[section][post], field)
	}
	s.values[section][post][field] = value
}

// vtSessionBound are fields that differ between any two sessions by construction (identity, clocks, the
// per-delivery script constants and the values hashed over them). A DIFF there is expected; the class column
// says so instead of hiding the row.
var vtSessionBound = map[string]bool{
	"ver": true, "din.ran": true, "din.hal": true, "ffl": true, "mst.tid": true, "mst.sts": true,
	"mst.jsrf1": true, "mst.jsrf2": true, "mst.dvc": true, "ajr": true, "mst.dd2": true, "mst.hz1": true,
	"mst.ww8": true, "din.dvc": true, "pur": true, "cookie": true, "content-length": true, "x-akm-key": true,
	"wire.cipherseed": true, // keys are lower case: vtClass looks them up lowered
}

func vtClass(section, field string) string {
	f := strings.ToLower(field)
	if vtSessionBound[f] || vtSessionBound[strings.TrimPrefix(f, "din.")] || vtSessionBound[strings.TrimPrefix(f, "mst.")] {
		return "session"
	}
	if section == "headers" && (strings.HasSuffix(f, "cookie") || strings.HasSuffix(f, "content-length") ||
		strings.Contains(f, "csrf") || strings.Contains(f, "xsrf") || f == "referer") {
		return "session"
	}
	return ""
}

func runValTable(args []string) error {
	usage := errors.New("usage: gofast valtable --ours <our.har | serve debug dir> --theirs <their.har | dir> --out <dir>\n" +
		"       gofast valtable --runs <flow --save-sensors dir> --out <dir>")
	var ours, theirs, out, runs string
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return usage
		}
		switch args[i] {
		case "--ours":
			ours = args[i+1]
		case "--theirs":
			theirs = args[i+1]
		case "--out":
			out = args[i+1]
		case "--runs":
			runs = args[i+1]
		default:
			return usage
		}
		i++
	}
	if runs != "" && out != "" {
		return runValTableRuns(runs, out)
	}
	if ours == "" || theirs == "" || out == "" {
		return usage
	}
	a, err := loadVtSide(ours)
	if err != nil {
		return err
	}
	b, err := loadVtSide(theirs)
	if err != nil {
		return err
	}
	rows := vtCompare(a, b)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := writeVtCSV(filepath.Join(out, "values.csv"), rows); err != nil {
		return err
	}
	if err := writeVtMarkdown(filepath.Join(out, "values.md"), a, b, rows); err != nil {
		return err
	}
	counts := map[string]int{}
	real := 0
	for _, r := range rows {
		counts[r.status]++
		if r.status != "same" && r.class == "" {
			real++
		}
	}
	for _, s := range []*vtSide{a, b} {
		for _, n := range s.notes {
			fmt.Printf("note (%s): %s\n", s.name, n)
		}
	}
	fmt.Printf("%d values: %d same, %d DIFF, %d only ours, %d only theirs; %d of the differences are not session-bound\n",
		len(rows), counts["same"], counts["DIFF"], counts["only ours"], counts["only theirs"], real)
	fmt.Printf("-> %s, %s\n", filepath.Join(out, "values.csv"), filepath.Join(out, "values.md"))
	return nil
}

func loadVtSide(path string) (*vtSide, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return loadVtDebugDir(path)
	}
	return loadVtHar(path)
}

// vtPosts puts a decoded flow's posts into the table: the wire header, then every grid field. Posts are keyed
// "s<session> p<post>", a session being a run of posts with the same start epoch (mst.sts), so a flow that loaded
// the page twice is paired session by session rather than by raw index.
func vtPosts(s *vtSide, f *harFlow) {
	session, inSession, lastSts := -1, 0, "\x00"
	for _, p := range f.posts {
		if sts := p.flat["mst.sts"]; p.flat == nil || sts != lastSts {
			session, inSession, lastSts = session+1, 0, sts
		}
		post := fmt.Sprintf("s%d p%d", session, inSession)
		inSession++
		h := strings.SplitN(p.wire, ";", 6)
		if len(h) == 6 {
			s.set("wire", post, "wire.version", strings.Join(h[:3], ";"))
			s.set("wire", post, "wire.field3", h[3])
			s.set("wire", post, "wire.cipherSeed", h[4])
		}
		s.set("wire", post, "wire.meta", p.meta)
		s.set("wire", post, "wire.length", strconv.Itoa(len(p.wire)))
		if p.status != 0 {
			s.set("wire", post, "http.status", strconv.Itoa(p.status))
		}
		if p.abck != "" {
			s.set("wire", post, "_abck.after", "~"+p.abck+"~")
		}
		if p.flat == nil {
			s.notes = append(s.notes, "post "+post+" did not decode")
			continue
		}
		keys := make([]string, 0, len(p.flat))
		for k := range p.flat {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s.set("sensor", post, k, p.flat[k])
		}
	}
	s.notes = append(s.notes, f.notes...)
}

func loadVtHar(path string) (*vtSide, error) {
	f, err := loadHarFlow(path)
	if err != nil {
		return nil, err
	}
	s := newVtSide(path)
	vtPosts(s, f)

	// headers: the first sensor POST and the protected request, in order (position is a value too)
	if len(f.sensorReqs) > 0 {
		vtHeaders(s, "sensor POST", f.sensorReqs[0].headers)
	}
	if r := f.protected; r != nil {
		u, _ := url.Parse(r.url)
		s.set("protected", "-", "request", "POST "+u.Path)
		s.set("protected", "-", "status", strconv.Itoa(r.status))
		vtHeaders(s, "protected", r.headers)
		var body map[string]any
		if json.Unmarshal([]byte(r.body), &body) == nil {
			vtFlattenJSON(s, "protected", "body", "", body)
		}
	}

	// the input this side gave its sensor API, call by call
	if raw, err := os.ReadFile(path); err == nil {
		var h harFile
		if json.Unmarshal(raw, &h) == nil {
			entries := h.Log.Entries
			sort.SliceStable(entries, func(i, j int) bool { return entries[i].StartedDateTime < entries[j].StartedDateTime })
			for _, e := range entries {
				u, err := url.Parse(e.Request.URL)
				if err != nil || e.Request.Method != "POST" || !vtProviderHost(u.Host) || strings.HasPrefix(u.Path, "/v1/r") {
					continue // /v1/report and /v1/runs/events are the app's run telemetry, not a solver input
				}
				var m map[string]any
				if json.Unmarshal([]byte(harBody(e.Request.PostData.Text)), &m) != nil {
					continue
				}
				vtAPIInput(s, m)
			}
		}
	}
	vtSbsd(s, path)
	return s, nil
}

// vtAPIAlias maps our /sensor and /sbsd field names onto bypass's, so the same input lines up in one row.
var vtAPIAlias = map[string]string{
	"acceptLanguage": "accept_language", "userAgent": "ua", "pageUrl": "url", "scriptUrl": "script_url", "bmsz": "bm_sz",
}

// vtAPIInput adds one solver call's input, keyed "<mode> <host> <n>" (n counts that mode and host), so ours and
// theirs pair call by call whatever else the flow called in between.
func vtAPIInput(s *vtSide, m map[string]any) {
	for k, v := range m {
		if a, ok := vtAPIAlias[k]; ok {
			delete(m, k)
			m[a] = v
		}
	}
	mode, _ := m["mode"].(string)
	if mode == "" {
		mode = "sensor"
	}
	host := ""
	for _, k := range []string{"script_url", "url"} {
		if v, _ := m[k].(string); v != "" {
			if u, err := url.Parse(v); err == nil {
				host = u.Host
				break
			}
		}
	}
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	key := mode + " " + host
	vtFlattenJSON(s, "api-input", fmt.Sprintf("%s %d", key, s.calls[key]), "", m)
	s.calls[key]++
}

func vtProviderHost(h string) bool {
	return strings.Contains(h, "bypass") || strings.Contains(h, "hypersolutions") || strings.Contains(h, "localhost") ||
		strings.Contains(h, "127.0.0.1") || strings.Contains(h, "kubap")
}

func vtHeaders(s *vtSide, post string, headers [][2]string) {
	var names []string
	for _, h := range headers {
		name := strings.ToLower(h[0])
		v := h[1]
		switch {
		case name == "cookie":
			var cs []string
			for _, c := range strings.Split(v, ";") {
				kv := strings.SplitN(strings.TrimSpace(c), "=", 2)
				cs = append(cs, kv[0])
				if len(kv) == 2 {
					s.set("cookies", post, kv[0], kv[1])
				}
			}
			v = strings.Join(cs, ", ")
		case strings.Contains(name, "key") || name == "authorization":
			v = "<masked>"
		}
		names = append(names, name)
		s.set("headers", post, name, v)
	}
	s.set("headers", post, "(order)", strings.Join(names, " "))
}

func vtFlattenJSON(s *vtSide, section, post, prefix string, v any) {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			vtFlattenJSON(s, section, post, p, t[k])
		}
	case []any:
		for i, e := range t {
			vtFlattenJSON(s, section, post, prefix+"["+strconv.Itoa(i)+"]", e)
		}
	case string:
		lk := strings.ToLower(prefix)
		switch {
		case strings.Contains(lk, "key") || lk == "authorization":
			t = "<masked>"
		case len(t) > 2000: // a script: its size and head say which one it was
			t = fmt.Sprintf("<%d chars> %s", len(t), t[:60])
		}
		s.set(section, post, prefix, t)
	default:
		b, _ := json.Marshal(t)
		s.set(section, post, prefix, string(b))
	}
}

// vtSbsd adds every SBSD first-post signal in the HAR (a browser's post, or a solver's answer; a body seen both
// ways is counted once), decoded under its build's constants.
func vtSbsd(s *vtSide, har string) {
	builds, err := harSbsdSamples(har)
	if err != nil || len(builds) == 0 {
		return
	}
	st, err := openSbsdStore("")
	if err != nil {
		s.notes = append(s.notes, "sbsd store: "+err.Error())
		return
	}
	ids := make([]string, 0, len(builds))
	for id := range builds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	perHost := map[string]int{}
	for _, id := range ids {
		bs := builds[id]
		b, ok := st.Get(id)
		if !ok {
			if b, err = sbsd.LearnBuild(bs.script, bs.samples, bs.from, time.Now()); err != nil {
				s.notes = append(s.notes, fmt.Sprintf("sbsd build %s not learned: %v", id, err))
				continue
			}
		}
		for _, smp := range bs.samples {
			if seen[smp.Body] {
				continue
			}
			seen[smp.Body] = true
			cs, err := sbsd.CipherSeed(smp.ScriptURL)
			if err != nil {
				continue
			}
			plain, err := sbsd.Decode(smp.Body, cs, b.Constants.TransposeSeed)
			if err != nil {
				continue
			}
			fp, err := sbsd.ParseFirstPost(plain)
			if err != nil {
				continue // a later post carries no signals
			}
			host := ""
			if u, err := url.Parse(smp.ScriptURL); err == nil {
				host = u.Host
			}
			// the build is part of the key: signal names and what they carry rotate per build, so only the
			// same build's posts may share a row
			post := fmt.Sprintf("%s %s %d", host, id[:min(len(id), 4)], perHost[host+id])
			perHost[host+id]++
			s.set("sbsd", post, "ver", fp.Ver)
			for _, kv := range fp.Signals {
				s.set("sbsd", post, kv.Key, string(kv.Raw))
			}
		}
	}
}

var vtPostFile = regexp.MustCompile(`^post(\d+)_sensor\.txt$`)

// loadVtDebugDir reads serve's debug dump (jsrun\debug): script.js and the post<N>_sensor.txt / _input.json written
// with it. Older posts from earlier sessions stay in that folder, so only files at least as new as script.js count.
func loadVtDebugDir(dir string) (*vtSide, error) {
	sfi, err := os.Stat(filepath.Join(dir, "script.js"))
	if err != nil {
		return nil, fmt.Errorf("%s: no script.js (not a serve debug dump?)", dir)
	}
	script, err := os.ReadFile(filepath.Join(dir, "script.js"))
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	byIdx := map[int]string{}
	maxIdx := -1
	for _, e := range entries {
		m := vtPostFile.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().Before(sfi.ModTime().Add(-time.Second)) {
			continue
		}
		i, _ := strconv.Atoi(m[1])
		byIdx[i] = filepath.Join(dir, e.Name())
		if i > maxIdx {
			maxIdx = i
		}
	}
	f := &harFlow{name: dir, script: string(script)}
	for i := 0; i <= maxIdx; i++ {
		p, ok := byIdx[i]
		if !ok {
			break
		}
		wire, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		f.posts = append(f.posts, harPost{wire: strings.TrimSpace(string(wire))})
	}
	if len(f.posts) == 0 {
		return nil, fmt.Errorf("%s: no post<N>_sensor.txt as new as script.js", dir)
	}
	f.decode()
	s := newVtSide(dir)
	vtPosts(s, f)
	for i := range f.posts {
		raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("post%d_input.json", i)))
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			vtAPIInput(s, m)
		}
	}
	s.notes = append(s.notes, "a debug dump has no headers, cookies, SBSD bodies or protected request: those rows show as only theirs")
	return s, nil
}

var vtSections = []string{"wire", "sensor", "sbsd", "api-input", "headers", "cookies", "protected"}

func vtCompare(a, b *vtSide) []vtRow {
	var rows []vtRow
	for _, sec := range vtSections {
		posts := map[string]bool{}
		for p := range a.values[sec] {
			posts[p] = true
		}
		for p := range b.values[sec] {
			posts[p] = true
		}
		pl := make([]string, 0, len(posts))
		for p := range posts {
			pl = append(pl, p)
		}
		sort.Slice(pl, func(i, j int) bool { return vtPostLess(pl[i], pl[j]) })
		for _, p := range pl {
			fields := append([]string{}, a.order[sec][p]...)
			have := map[string]bool{}
			for _, f := range fields {
				have[f] = true
			}
			for _, f := range b.order[sec][p] {
				if !have[f] {
					fields = append(fields, f)
				}
			}
			if sec == "sensor" || sec == "sbsd" || sec == "cookies" || sec == "api-input" {
				sort.Strings(fields)
			}
			for _, f := range fields {
				va, oka := a.values[sec][p][f]
				vb, okb := b.values[sec][p][f]
				st := "same"
				switch {
				case !okb:
					st = "only ours"
				case !oka:
					st = "only theirs"
				case va != vb:
					st = "DIFF"
				}
				class := vtClass(sec, f)
				if sec == "cookies" && oka && okb {
					class = "session" // every cookie value is issued per session; a name only one side sent is not
				}
				rows = append(rows, vtRow{sec, p, f, va, vb, st, class})
			}
		}
	}
	return rows
}

var vtDigits = regexp.MustCompile(`\d+`)

// vtPostLess is a natural order: "s0 p2" before "s0 p10".
func vtPostLess(x, y string) bool {
	pad := func(s string) string {
		return vtDigits.ReplaceAllStringFunc(s, func(d string) string { return fmt.Sprintf("%012s", d) })
	}
	return pad(x) < pad(y)
}

func writeVtCSV(path string, rows []vtRow) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	f.WriteString("\xEF\xBB\xBF") // Excel opens UTF-8 as UTF-8 only with a BOM
	w := csv.NewWriter(f)
	w.Write([]string{"section", "post", "field", "status", "class", "ours", "theirs"})
	for _, r := range rows {
		w.Write([]string{r.section, r.post, r.field, r.status, r.class, r.ours, r.theirs})
	}
	w.Flush()
	return w.Error()
}

func writeVtMarkdown(path string, a, b *vtSide, rows []vtRow) error {
	cell := func(s string) string {
		s = strings.NewReplacer("|", `\|`, "\n", " ", "\r", "").Replace(s)
		if len(s) > 120 {
			s = s[:120] + "…"
		}
		if s == "" {
			return "·"
		}
		return "`" + s + "`"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Value table\n\nours: `%s`  \ntheirs: `%s`\n\n", a.name, b.name)
	sb.WriteString("status: **DIFF** differs, *only ours / only theirs* sent by one side. class `session` = differs between any two sessions by construction.\n\n")
	for _, sec := range vtSections {
		var in []vtRow
		for _, r := range rows {
			if r.section == sec {
				in = append(in, r)
			}
		}
		if len(in) == 0 {
			continue
		}
		diff := 0
		for _, r := range in {
			if r.status != "same" && r.class == "" {
				diff++
			}
		}
		fmt.Fprintf(&sb, "## %s (%d values, %d differences not session-bound)\n\n| post | field | status | class | ours | theirs |\n|---|---|---|---|---|---|\n", sec, len(in), diff)
		for _, r := range in {
			st := r.status
			if st == "DIFF" {
				st = "**DIFF**"
			} else if st != "same" {
				st = "*" + st + "*"
			}
			fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s | %s |\n", r.post, r.field, st, r.class, cell(r.ours), cell(r.theirs))
		}
		sb.WriteString("\n")
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}
