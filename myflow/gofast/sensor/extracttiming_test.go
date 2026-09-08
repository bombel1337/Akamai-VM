package sensor

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"gofast/pipeline"
)

// extracttiming_test.go breaks ExtractStatic's cold-start cost down by stage.
//
// The target is a first POST under ~2s on a delivery nobody has seen before, and the only honest way to
// get there is to know where the time actually goes. Every previous latency decision on this project was
// a guess about which stage dominated; this prints it.
//
// It is a REPORT, not a gate — it asserts nothing about wall-clock, because CI timing on a shared machine
// would make that flaky. Run it with -v when latency matters:
//
//	go test ./sensor -run StageTiming -v -count=1

func TestExtractStaticStageTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("timing a cold extraction is seconds of AST work per delivery")
	}
	var files []string
	for _, pat := range []string{"../*.json", "../captures/*.json"} {
		hits, _ := filepath.Glob(pat)
		files = append(files, hits...)
	}
	sort.Strings(files)

	seen := map[string]bool{}
	type row struct {
		name                              string
		ver, nums, deob, progs, checks    time.Duration
		din, dvc, total, whole            time.Duration
		numTables, nChecks, nInl, nNested int
	}
	var rows []row

	for _, p := range files {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c struct {
			Script string `json:"script"`
		}
		// De-duplicate by CONTENT, not by prefix: every delivery opens with the same boilerplate, so a
		// prefix key collapses the whole corpus to one row.
		if json.Unmarshal(raw, &c) != nil || c.Script == "" {
			continue
		}
		key := fmt.Sprintf("%d:%x", len(c.Script), sha256.Sum256([]byte(c.Script)))
		if seen[key] {
			continue
		}
		seen[key] = true
		r := row{name: filepath.Base(p)}

		// The three top-level stages, each timed as ExtractStatic calls it.
		t0 := time.Now()
		pipeline.ExtractSection0Static(c.Script)
		r.ver = time.Since(t0)

		t0 = time.Now()
		nums, _ := pipeline.AllNumberConstants(c.Script)
		r.nums = time.Since(t0)
		r.numTables = len(nums)

		// SolveChecks, split into the passes it runs, to see whether the deobfuscation or the parsing
		// downstream of it dominates.
		t0 = time.Now()
		src, acc, err := pipeline.Deobfuscate(c.Script)
		r.deob = time.Since(t0)
		if err != nil {
			t.Logf("%-24s deobfuscate: %v", r.name, err)
			continue
		}
		t0 = time.Now()
		pipeline.DeobfuscatedPrograms(src)
		r.progs = time.Since(t0)

		t0 = time.Now()
		checks, _ := pipeline.ExtractIntegrityChecks(src, acc)
		r.checks = time.Since(t0)
		r.nChecks = len(checks)

		// The solve itself, then each prediction off the shared result.
		solve, err := pipeline.SolveChecks(c.Script)
		if err != nil {
			t.Logf("%-24s SolveChecks: %v", r.name, err)
			continue
		}
		r.nInl, r.nNested = len(solve.Inline), len(solve.Nested)
		t0 = time.Now()
		solve.Din()
		r.din = time.Since(t0)
		t0 = time.Now()
		solve.Dvc()
		r.dvc = time.Since(t0)

		// And the whole thing end to end, which is what a caller pays.
		t0 = time.Now()
		ExtractStatic(c.Script)
		r.whole = time.Since(t0)

		rows = append(rows, r)
	}

	ms := func(d time.Duration) string { return d.Round(time.Millisecond).String() }
	t.Logf("%-24s %-8s %-8s %-8s %-8s %-8s %-8s %-8s | %-8s",
		"DELIVERY", "ver", "nums", "deob", "progs", "checks", "din", "dvc", "TOTAL")
	var sum time.Duration
	for _, r := range rows {
		t.Logf("%-24s %-8s %-8s %-8s %-8s %-8s %-8s %-8s | %-8s",
			r.name, ms(r.ver), ms(r.nums), ms(r.deob), ms(r.progs), ms(r.checks), ms(r.din), ms(r.dvc),
			ms(r.whole))
		sum += r.whole
	}
	if len(rows) > 0 {
		t.Logf("")
		t.Logf("mean end-to-end: %s over %d deliveries", ms(sum/time.Duration(len(rows))), len(rows))
	}
}
