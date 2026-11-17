package sensor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// dinnode_test.go pins ResolveDinLocally (Plan B): the server recovers a hard delivery's din/dvc from the
// sensor its OWN script builds under node, with no wred, no bypass and no human. Two properties matter and
// both are checked here:
//
//   - NEVER WRONG. Over every capture that carries a script and its real din, the resolver must either refuse
//     or return the real din — never a different one. A wrong din permutes the grid so akamai cannot invert
//     it and the session is burned silently, so this is the load-bearing invariant (cf. corpus_test).
//   - IT RESOLVES THE CLASS IT EXISTS FOR. The live izLQ fixture (testdata/dinnode_izlq.json) is a delivery
//     whose din static extraction cannot read; the resolver must return its known din/dvc. This guards
//     against the gate silently always-refusing.
//
// Gated on GOFAST_AKRUN=1 like the other node tests (TestAkrunDinDvcAgainstTruth): it spawns node per script.
func TestResolveDinLocally(t *testing.T) {
	if os.Getenv("GOFAST_AKRUN") != "1" {
		t.Skip("set GOFAST_AKRUN=1 to run deliveries in node")
	}
	type capture struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
		Dvc    string `json:"dvc"`
	}
	ua := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
	const bmsz = "3224898~YAAQxyz~1~ABCDEF"

	run := func(c capture) (ExtractedScriptData, bool, error) {
		ForgetLocalVerMemory()
		return ResolveDinLocally(c.Script, ExtractedScriptData{}, ua, bmsz)
	}

	// 1) The resolve case: the live hard delivery must come back with its real din/dvc.
	t.Run("izLQ_resolves", func(t *testing.T) {
		raw, err := os.ReadFile("testdata/dinnode_izlq.json")
		if err != nil {
			t.Skip(err)
		}
		var c capture
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		st, ran, rerr := run(c)
		if !ran {
			t.Fatalf("resolver refused the izLQ fixture: %v", rerr)
		}
		if !dinEq(st.Data.Din, c.Din) {
			t.Fatalf("din\n got %v\n want %v", st.Data.Din, c.Din)
		}
		if st.Data.Dvc != c.Dvc {
			t.Errorf("dvc got %q want %q", st.Data.Dvc, c.Dvc)
		}
		if !st.Confidence.Din || !st.Confidence.Dvc {
			t.Errorf("confidence not set: din=%v dvc=%v", st.Confidence.Din, st.Confidence.Dvc)
		}
	})

	// 2) Never wrong: over every capture that has a script + real din, a resolution must be correct.
	t.Run("never_wrong", func(t *testing.T) {
		if testing.Short() {
			t.Skip("spawns node per capture")
		}
		var files []string
		for _, d := range []string{"../captures/sandbox", "../akm/data/captures/sandbox"} {
			fs, _ := filepath.Glob(filepath.Join(d, "*.json"))
			files = append(files, fs...)
		}
		resolved, refused := 0, 0
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var c capture
			if json.Unmarshal(raw, &c) != nil || c.Script == "" || len(c.Din) != dinFieldCount {
				continue
			}
			st, ran, _ := run(c)
			if !ran {
				refused++
				continue
			}
			resolved++
			if !dinEq(st.Data.Din, c.Din) {
				t.Errorf("%s: WRONG din\n got %v\n want %v", filepath.Base(f), st.Data.Din, c.Din)
			}
		}
		t.Logf("captures: resolved=%d refused=%d (refusals are allowed; a wrong din is not)", resolved, refused)
	})
}
