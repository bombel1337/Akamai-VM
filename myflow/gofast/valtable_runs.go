package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// valtable_runs.go: `gofast valtable --runs <dir>` — the value table over a whole A/B run, arm against arm.
//
// One pair of flows says little: theirs is another device and another session, so most DIFFs are noise. Over N flows
// per arm the question becomes "does ours send values bypass's flows send": per value, the set ours sent across its
// flows against the set bypass's flows sent. A value both arms keep constant but at different values (split), a
// count ours always keeps below bypass's whole range (ours low), or a value only one arm ever sends is a lead; two
// sets that overlap are not.
//
// Input is what `gofast flow --save-sensors <dir>` writes: flowNN_<arm>[-<exp>]/script.js + pN.json (the sensor
// posts) and flowNN_<arm>/sbsd.har (the SBSD posts). The two folders of one flow are joined by flow number.

var vtFlowDir = regexp.MustCompile(`^flow(\d+)_([a-z]+)`)

type vtSavedFlow struct {
	n        int
	arm      string
	postDirs []string // folders with pN.json + script.js
	sbsdHars []string
}

func loadVtSavedRuns(dir string) (ours, theirs []*vtSide, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	flows := map[string]*vtSavedFlow{}
	for _, e := range entries {
		m := vtFlowDir.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		key := m[1] + "_" + m[2]
		f := flows[key]
		if f == nil {
			f = &vtSavedFlow{n: n, arm: m[2]}
			flows[key] = f
		}
		p := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(p, "p0.json")); err == nil {
			f.postDirs = append(f.postDirs, p)
		}
		if _, err := os.Stat(filepath.Join(p, "sbsd.har")); err == nil {
			f.sbsdHars = append(f.sbsdHars, filepath.Join(p, "sbsd.har"))
		}
	}
	keys := make([]string, 0, len(flows))
	for k := range flows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := flows[k]
		s := newVtSide(fmt.Sprintf("flow%02d_%s", f.n, f.arm))
		for _, pd := range f.postDirs {
			if err := vtSavedPosts(s, pd); err != nil {
				s.notes = append(s.notes, err.Error())
			}
		}
		for _, h := range f.sbsdHars {
			vtSbsd(s, h)
		}
		if len(s.values) == 0 {
			continue
		}
		switch f.arm {
		case "ours":
			ours = append(ours, s)
		case "bypass":
			theirs = append(theirs, s)
		default:
			fmt.Printf("skipped %s: neither arm\n", s.name) // e.g. a real Chrome's flow99_chrome kept beside the run
		}
	}
	if len(ours) == 0 || len(theirs) == 0 {
		return nil, nil, fmt.Errorf("%s: want flows of both arms (flowNN_ours*, flowNN_bypass*), got %d ours and %d theirs", dir, len(ours), len(theirs))
	}
	return ours, theirs, nil
}

// vtSavedPosts reads one flowNN_<arm> folder's posts into s, decoded with the folder's script.
func vtSavedPosts(s *vtSide, dir string) error {
	script, err := os.ReadFile(filepath.Join(dir, "script.js"))
	if err != nil {
		return fmt.Errorf("%s: no script.js", dir)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "p[0-9]*.json"))
	var list []savedPost
	for _, p := range files {
		if strings.HasSuffix(p, ".grid.json") {
			continue
		}
		var sp savedPost
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &sp) == nil {
			list = append(list, sp)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Post < list[j].Post })
	f := &harFlow{name: dir, script: string(script)}
	for _, sp := range list {
		f.posts = append(f.posts, harPost{wire: sp.Wire, abck: sp.Abck})
	}
	f.decode()
	vtPosts(s, f)
	return nil
}

type vtAggRow struct {
	section, post, field, status, class string
	ours, theirs                        []string // one value per flow that sent it
}

// vtAggStatus ranks the statuses, leads first; the markdown lists them in this order.
var vtAggStatus = []string{"split", "ours low", "ours high", "only ours", "only theirs", "ours fixed", "ours varies",
	"disjoint", "overlap", "same"}

func vtAggregate(ours, theirs []*vtSide) []vtAggRow {
	type key struct{ section, post, field string }
	var order []key
	seen := map[key]bool{}
	collect := func(sides []*vtSide) map[key][]string {
		m := map[key][]string{}
		for _, s := range sides {
			for _, sec := range vtSections {
				posts := make([]string, 0, len(s.values[sec]))
				for p := range s.values[sec] {
					posts = append(posts, p)
				}
				sort.Slice(posts, func(i, j int) bool { return vtPostLess(posts[i], posts[j]) })
				for _, p := range posts {
					for _, f := range s.order[sec][p] {
						k := key{sec, p, f}
						if !seen[k] {
							seen[k] = true
							order = append(order, k)
						}
						m[k] = append(m[k], s.values[sec][p][f])
					}
				}
			}
		}
		return m
	}
	a, b := collect(ours), collect(theirs)
	secIdx := map[string]int{}
	for i, s := range vtSections {
		secIdx[s] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		x, y := order[i], order[j]
		if x.section != y.section {
			return secIdx[x.section] < secIdx[y.section]
		}
		if x.post != y.post {
			return vtPostLess(x.post, y.post)
		}
		return x.field < y.field
	})
	rows := make([]vtAggRow, 0, len(order))
	for _, k := range order {
		r := vtAggRow{section: k.section, post: k.post, field: k.field, ours: a[k], theirs: b[k], class: vtClass(k.section, k.field)}
		if k.section == "cookies" {
			r.class = "session"
		}
		r.status = vtAggJudge(r.ours, r.theirs)
		rows = append(rows, r)
	}
	return rows
}

func vtAggJudge(ours, theirs []string) string {
	if len(theirs) == 0 {
		return "only ours"
	}
	if len(ours) == 0 {
		return "only theirs"
	}
	so, st := vtSet(ours), vtSet(theirs)
	all := map[string]bool{}
	for v := range so {
		all[v] = true
	}
	for v := range st {
		all[v] = true
	}
	if len(all) == 1 {
		return "same"
	}
	if lo, hi, ok := vtRange(ours); ok {
		if tlo, thi, ok := vtRange(theirs); ok {
			switch {
			case hi < tlo:
				return "ours low"
			case lo > thi:
				return "ours high"
			case len(so) > 1 && len(st) > 1:
				return "overlap" // two spreads of a count or a clock that cross: no value in common says nothing
			}
		}
	}
	overlap := false
	for v := range so {
		overlap = overlap || st[v]
	}
	switch {
	case len(so) == 1 && len(st) == 1:
		return "split"
	case len(so) == 1 && !overlap:
		return "ours fixed"
	case len(st) == 1 && !overlap:
		return "ours varies"
	case !overlap:
		return "disjoint"
	}
	return "overlap"
}

func vtSet(vs []string) map[string]bool {
	m := map[string]bool{}
	for _, v := range vs {
		m[v] = true
	}
	return m
}

// vtRange is the min and max of values that are all plain numbers (quoted or not).
func vtRange(vs []string) (lo, hi float64, ok bool) {
	for i, v := range vs {
		f, err := strconv.ParseFloat(strings.Trim(v, `"`), 64)
		if err != nil {
			return 0, 0, false
		}
		if i == 0 || f < lo {
			lo = f
		}
		if i == 0 || f > hi {
			hi = f
		}
	}
	return lo, hi, len(vs) > 0
}

// vtSummary is a value set as "v ×n | w ×m", most frequent first, or "min..max (median m)" for a numeric set
// with many distinct values.
func vtSummary(vs []string, cut int) string {
	if len(vs) == 0 {
		return ""
	}
	counts := map[string]int{}
	for _, v := range vs {
		counts[v]++
	}
	if lo, hi, ok := vtRange(vs); ok && len(counts) > 4 {
		ns := make([]float64, 0, len(vs))
		for _, v := range vs {
			f, _ := strconv.ParseFloat(strings.Trim(v, `"`), 64)
			ns = append(ns, f)
		}
		sort.Float64s(ns)
		g := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
		return fmt.Sprintf("%s..%s (median %s, %d distinct)", g(lo), g(hi), g(ns[len(ns)/2]), len(counts))
	}
	type vc struct {
		v string
		n int
	}
	list := make([]vc, 0, len(counts))
	for v, n := range counts {
		list = append(list, vc{v, n})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n || list[i].n == list[j].n && list[i].v < list[j].v })
	var parts []string
	for i, e := range list {
		if i == 4 {
			parts = append(parts, fmt.Sprintf("+%d more", len(list)-4))
			break
		}
		v := e.v
		if cut > 0 && len(v) > cut {
			v = v[:cut] + "…"
		}
		parts = append(parts, fmt.Sprintf("%s ×%d", v, e.n))
	}
	return strings.Join(parts, " | ")
}

func runValTableRuns(dir, out string) error {
	ours, theirs, err := loadVtSavedRuns(dir)
	if err != nil {
		return err
	}
	rows := vtAggregate(ours, theirs)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := writeVtAggCSV(filepath.Join(out, "values.csv"), rows, len(ours), len(theirs)); err != nil {
		return err
	}
	if err := writeVtAggMarkdown(filepath.Join(out, "values.md"), dir, rows, len(ours), len(theirs)); err != nil {
		return err
	}
	for _, s := range append(append([]*vtSide{}, ours...), theirs...) {
		for _, n := range s.notes {
			fmt.Printf("note (%s): %s\n", s.name, n)
		}
	}
	counts := map[string]int{}
	leads := 0
	for _, r := range rows {
		counts[r.status]++
		if r.class == "" && r.status != "same" && r.status != "overlap" {
			leads++
		}
	}
	var parts []string
	for _, st := range vtAggStatus {
		if counts[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[st], st))
		}
	}
	fmt.Printf("%d ours flows vs %d bypass flows, %d values: %s; %d leads (not session-bound, not overlapping)\n",
		len(ours), len(theirs), len(rows), strings.Join(parts, ", "), leads)
	fmt.Printf("-> %s, %s\n", filepath.Join(out, "values.csv"), filepath.Join(out, "values.md"))
	return nil
}

func writeVtAggCSV(path string, rows []vtAggRow, nOurs, nTheirs int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	f.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(f)
	w.Write([]string{"section", "post", "field", "status", "class", "ours flows", "theirs flows", "ours", "theirs"})
	for _, r := range rows {
		w.Write([]string{r.section, r.post, r.field, r.status, r.class,
			fmt.Sprintf("%d/%d", len(r.ours), nOurs), fmt.Sprintf("%d/%d", len(r.theirs), nTheirs),
			vtSummary(r.ours, 0), vtSummary(r.theirs, 0)})
	}
	w.Flush()
	return w.Error()
}

// writeVtAggMarkdown lists the leads only (not session-bound, not same, not overlapping), grouped by status; the CSV
// has every row.
func writeVtAggMarkdown(path, dir string, rows []vtAggRow, nOurs, nTheirs int) error {
	cell := func(s string) string {
		s = strings.NewReplacer("|", `\|`, "\n", " ", "\r", "").Replace(s)
		if s == "" {
			return "·"
		}
		return s
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Value table over runs\n\n`%s`: %d ours flows vs %d bypass flows. Leads only (values.csv has every row).\n\n", dir, nOurs, nTheirs)
	sb.WriteString("**split** both arms constant, different · **ours low/high** ours' whole range outside bypass's · " +
		"**only ours/theirs** one arm never sent it · **ours fixed** ours constant at a value bypass never sent · " +
		"**ours varies** bypass constant, ours never sends it · **disjoint** no value in common\n\n")
	for _, st := range vtAggStatus {
		if st == "same" || st == "overlap" {
			continue
		}
		var in []vtAggRow
		for _, r := range rows {
			if r.status == st && r.class == "" {
				in = append(in, r)
			}
		}
		if len(in) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "## %s (%d)\n\n| section | post | field | ours (flows) | theirs (flows) |\n|---|---|---|---|---|\n", st, len(in))
		for _, r := range in {
			fmt.Fprintf(&sb, "| %s | %s | %s | %d: %s | %d: %s |\n", r.section, r.post, r.field,
				len(r.ours), cell(vtSummary(r.ours, 60)), len(r.theirs), cell(vtSummary(r.theirs, 60)))
		}
		sb.WriteString("\n")
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}
