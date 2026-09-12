package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestJsrfRelationHoldsOnGenuinePosts is the evidence for jsrf.go: taking each genuine post's OWN jsrf1
// together with that session's sts must reproduce its jsrf2 exactly. If this ever stops holding, the
// relation was coincidence and the derivation should go.
//
//	GOFAST_AB_DUMP=<accept-dump.json> go test ./sensor -run TestJsrfRelation -v -count=1
func TestJsrfRelationHoldsOnGenuinePosts(t *testing.T) {
	path := os.Getenv("GOFAST_AB_DUMP")
	if path == "" {
		t.Skip("set GOFAST_AB_DUMP to a `vendor accept --dump` file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%v", err)
	}
	var dump struct {
		Vendor []string `json:"vendor"`
	}
	if json.Unmarshal(raw, &dump) != nil || len(dump.Vendor) == 0 {
		t.Skip("no vendor payloads")
	}
	sd, _, derr := DeliveryFromPayloads(dump.Vendor)
	if derr != nil {
		t.Fatalf("recover delivery: %v", derr)
	}
	checked := 0
	for i, w := range dump.Vendor {
		d := DecodeV3(w)
		if !d.OK {
			continue
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		num := func(f string) int64 {
			v, ok := GetGridField(g, f)
			if !ok {
				return 0
			}
			n, _ := strconv.ParseInt(strings.Trim(v, `"`), 10, 64)
			return n
		}
		j1, j2, sts := num("jsrf1"), num("jsrf2"), num("sts")
		if j1 == 0 || sts == 0 {
			continue
		}
		got := jsrfDistance(sts, int(j1))
		t.Logf("post%d: sts=%d jsrf1=%d  jsrf2 want %d got %d", i, sts, j1, j2, got)
		if int64(got) != j2 {
			t.Errorf("post%d: jsrf2=%d but sts*jsrf1 gives %d — the relation does not hold", i, j2, got)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no posts carried jsrf1/sts — nothing was verified")
	}
	t.Logf("relation holds on %d/%d posts", checked, checked)
}

// TestGeneratedJsrfIsSelfConsistent checks the generator emits a pair that satisfies its own relation,
// and that jsrf1 spans the range the formula implies (10000..110000) rather than the narrower band that
// could not produce the 19208 and 103793 a genuine session carries.
func TestGeneratedJsrfIsSelfConsistent(t *testing.T) {
	const sts = int64(1789209130180)
	lo, hi := 1<<62, 0
	for seed := int64(0); seed < 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		f, d := jsrfPair(rng, sts)
		if got := jsrfDistance(sts, f); got != d {
			t.Fatalf("seed %d: pair is not self-consistent: factor=%d dis=%d recompute=%d", seed, f, d, got)
		}
		if f < 10000 || f >= 110000 {
			t.Errorf("seed %d: jsrf1=%d outside 10000..110000", seed, f)
		}
		if f < lo {
			lo = f
		}
		if f > hi {
			hi = f
		}
	}
	t.Logf("jsrf1 spanned %d..%d over 300 sessions (genuine session showed 19208..103793)", lo, hi)
	if lo > 25000 || hi < 95000 {
		t.Errorf("jsrf1 range %d..%d is too narrow to cover what the genuine session carries", lo, hi)
	}
}
