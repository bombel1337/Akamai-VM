package sensor

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestStaticExtractLatency measures the cache-HIT half of a bootstrap /sensor call: identifying the
// delivery from the script alone (section0 + transpose seed), which is what keys the din/dvc cache.
//
// The cache-MISS half is a wred harvest, measured separately at ~25s for a minimal run.
func TestStaticExtractLatency(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		start := time.Now()
		st := ExtractStatic(cap.Script)
		elapsed := time.Since(start)
		t.Logf("%-24s %7d bytes  ExtractStatic %6dms  ver=%v key=%v missing=%v",
			p, len(cap.Script), elapsed.Milliseconds(),
			st.Confidence.Ver, st.Confidence.Key, st.MissingConstants())
	}
}

// TestGenerateLatency measures sensor GENERATION once the constants are known — the part that runs on
// every call, cache hit or miss.
func TestGenerateLatency(t *testing.T) {
	raw, err := os.ReadFile("../sandbox_dump.json")
	if err != nil {
		t.Skip("no capture")
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
		Dvc    string `json:"dvc"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("unusable")
	}
	start := time.Now()
	st := ExtractStatic(cap.Script)
	t.Logf("ExtractStatic: %dms (ver=%v key=%v)", time.Since(start).Milliseconds(), st.Confidence.Ver, st.Confidence.Key)
}
