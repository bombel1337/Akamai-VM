package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"gofast/sbsd"
)

// TestSbsdWorkerMatchesSpawn is the D1 harness: it runs the SAME checksum input through (a) the per-request node
// spawn and (b) the warm persistent worker, proves the corrected bodies and the checksum pair are byte-identical,
// and prints the latency of each path so the warm worker's win is on the record. Skips cleanly without node or the
// capture. Not a server run — it only calls the offline oracle.
func TestSbsdWorkerMatchesSpawn(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	raw, err := os.ReadFile("captures/sbsd/cfi_20261016_progs_calls.json")
	if err != nil {
		t.Skip("capture not present: ", err)
	}
	script, err := os.ReadFile("captures/sbsd/cfi_20261016_sbsd_a7c7ec47.js")
	if err != nil {
		t.Skip("capture not present: ", err)
	}
	var capt struct {
		Body string `json:"body"`
		Cc   string `json:"cc"`
	}
	if err := json.Unmarshal(raw, &capt); err != nil {
		t.Fatal(err)
	}
	fp, err := sbsd.ParseFirstPost(capt.Body)
	if err != nil {
		t.Fatal(err)
	}
	for i, kv := range fp.Signals {
		if kv.Key == "cg294" || kv.Key == "cg488" { // blank the two checksum signals; the oracle must refill them
			fp.Signals[i].Raw = sbsd.JSString("1")
		}
	}
	const scriptURL = "https://www.zalando.pl/abc/def?v=4fb2f296-1160-a860-72d2-27d35df90210"
	cs, _ := sbsd.CipherSeed(scriptURL)
	const ts = 12345
	body := sbsd.Encode(fp.Marshal(), cs, ts)

	fix := func() (string, sbsdCfi) {
		fixed, info, err := sbsdFixChecksums(script, scriptURL, "https://www.zalando.pl/robots.txt", "", capt.Cc, body, ts)
		if err != nil {
			t.Fatalf("%v (oracle said %+v)", err, info)
		}
		return fixed, info
	}
	timed := func(label string) (string, sbsdCfi, time.Duration) {
		t0 := time.Now()
		fixed, info := fix()
		d := time.Since(t0)
		t.Logf("%-24s %6d ms  (chain1 %s=%s chain2 %s=%s)", label, d.Milliseconds(), info.Chain1Key, info.Chain1, info.Chain2Key, info.Chain2)
		return fixed, info, d
	}

	// (a) per-request spawn — flag off.
	os.Unsetenv("GOFAST_NODE_WORKER")
	var spawnBody string
	var spawnInfo sbsdCfi
	var spawnTotal time.Duration
	const n = 3
	for i := 0; i < n; i++ {
		b, info, d := timed("spawn")
		if i == 0 {
			spawnBody, spawnInfo = b, info
		} else if b != spawnBody {
			t.Fatal("spawn path is not deterministic across runs")
		}
		spawnTotal += d
	}

	// (b) warm worker — flag on. First call pays node startup (cold), the rest are warm.
	t.Setenv("GOFAST_NODE_WORKER", "1")
	t.Cleanup(func() { sbsdOracleWorker.mu.Lock(); sbsdOracleWorker.stop(); sbsdOracleWorker.mu.Unlock() })
	coldBody, coldInfo, coldD := timed("worker (cold, 1st)")
	var warmTotal time.Duration
	warmBody := coldBody
	for i := 0; i < n; i++ {
		b, _, d := timed("worker (warm)")
		if b != warmBody {
			t.Fatal("worker path is not deterministic across runs")
		}
		warmTotal += d
	}

	// Correctness: the warm worker must reproduce the spawn path exactly.
	if coldBody != spawnBody {
		t.Fatalf("worker body != spawn body")
	}
	if coldInfo.Chain1 != spawnInfo.Chain1 || coldInfo.Chain2 != spawnInfo.Chain2 ||
		coldInfo.Chain1Key != spawnInfo.Chain1Key || coldInfo.Chain2Key != spawnInfo.Chain2Key {
		t.Fatalf("worker checksums != spawn checksums: worker %+v spawn %+v", coldInfo, spawnInfo)
	}

	t.Logf("IDENTICAL output across both paths. spawn avg %d ms/call, worker cold %d ms, worker warm avg %d ms/call",
		(spawnTotal / n).Milliseconds(), coldD.Milliseconds(), (warmTotal / n).Milliseconds())
}
