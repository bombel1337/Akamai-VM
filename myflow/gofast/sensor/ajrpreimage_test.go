package sensor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAjrPreimage recovers what the `ajr` digest hashes, by construction rather than by guessing.
//
// Static read of the delivery (RE_STATE cont.27) located the hash: `ZA(Fd)` is a textbook sha256 (its K
// table and H0..H7 are hex literals in the source), `Aj7` hex-encodes it, and the caller is
//
//	var Ow7 = function(){
//	  var tWY = <...>.performance.getEntries();
//	  if (tWY.length > 0) {
//	    var s0Y = "";
//	    for (i...) s0Y += "".concat(tWY[i][propA], SEP).concat(tWY[i][propB]);
//	    VK7 = tWY.length;
//	    Np7 = Aj7(ZA(s0Y));
//	  }
//	};
//
// The two property names and the separator are behind the string-table obfuscation, so this test
// determines them EMPIRICALLY: it reads the live performance entries out of the realm, rebuilds the
// string for every plausible (propA, SEP, propB), hashes each, and compares against the digest the
// script itself put in a payload built at that same moment. A match is proof; nothing is assumed.
//
//	WREDPAGE=<login url> go test ./sensor -run TestAjrPreimage -v -count=1 -timeout 20m
func TestAjrPreimage(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	id, err := w.Open("akamai", map[string]any{
		"page_url": page, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer w.Call("close", map[string]any{}, id, 20*time.Second)
	if _, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, id, wredSolveTimeout); serr != nil {
		t.Fatalf("solve: %v (%s)", serr, w.Stderr(6))
	}

	// The entries, with every field that could plausibly take part.
	raw, err := w.Call("eval", map[string]any{"expression": `JSON.stringify(
	  (performance.getEntries()||[]).map(function(e){
	    return {name:String(e.name), entryType:String(e.entryType),
	            startTime:e.startTime, duration:e.duration,
	            rStart:e.responseStart, rEnd:e.responseEnd, tSize:e.transferSize,
	            initiatorType: e.initiatorType===undefined?null:String(e.initiatorType)};
	  }))`}, id, 60*time.Second)
	if err != nil {
		t.Fatalf("eval entries: %v", err)
	}
	var wrapped struct {
		Value json.RawMessage `json:"value"`
	}
	_ = json.Unmarshal(raw, &wrapped)
	var s string
	_ = json.Unmarshal(wrapped.Value, &s)
	type entry struct {
		Name          string   `json:"name"`
		EntryType     string   `json:"entryType"`
		StartTime     float64  `json:"startTime"`
		Duration      float64  `json:"duration"`
		RStart        float64  `json:"rStart"`
		REnd          float64  `json:"rEnd"`
		TSize         float64  `json:"tSize"`
		InitiatorType *string  `json:"initiatorType"`
	}
	var entries []entry
	if uerr := json.Unmarshal([]byte(s), &entries); uerr != nil {
		t.Fatalf("entries: %v (%.200s)", uerr, s)
	}
	t.Logf("performance entries: %d", len(entries))
	for i, e := range entries {
		if i < 4 {
			t.Logf("  [%d] type=%s start=%.4f dur=%.4f name=%.70s", i, e.EntryType, e.StartTime, e.Duration, e.Name)
		}
	}
	if len(entries) == 0 {
		t.Skip("no performance entries in this realm — nothing to hash")
	}

	// The digest the script itself produced, from a payload built right now.
	praw, perr := w.Call("payload", map[string]any{}, id, 90*time.Second)
	if perr != nil {
		t.Fatalf("payload: %v", perr)
	}
	var built struct {
		Payload string `json:"payload"`
	}
	_ = json.Unmarshal(praw, &built)
	sd, _, derr := DeliveryFromPayloads([]string{built.Payload})
	if derr != nil {
		t.Fatalf("delivery: %v", derr)
	}
	d := DecodeV3(built.Payload)
	g := InvTransposeGrid(d.Plain, sd.Key)
	ajr, _ := GetGridField(g, "ajr")
	head := strings.SplitN(strings.Trim(ajr, `"`), "|", 2)[0]
	wantHex := ""
	if b, berr := base64.StdEncoding.DecodeString(head); berr == nil {
		wantHex = string(b)
	}
	t.Logf("target digest: %s", wantHex)
	t.Logf("ajr as emitted: %.90s", strings.Trim(ajr, `"`))

	num := func(f float64) []string {
		// JS number-to-string for both the raw value and common roundings
		return []string{
			strconv.FormatFloat(f, 'f', -1, 64),
			strconv.Itoa(int(f)),
			strconv.FormatFloat(f, 'f', 0, 64),
		}
	}
	fieldsOf := func(e entry) map[string][]string {
		m := map[string][]string{
			"name": {e.Name}, "entryType": {e.EntryType},
			"startTime": num(e.StartTime), "duration": num(e.Duration),
			"responseStart": num(e.RStart), "responseEnd": num(e.REnd), "transferSize": num(e.TSize),
		}
		if e.InitiatorType != nil {
			m["initiatorType"] = []string{*e.InitiatorType}
		}
		return m
	}
	seps := []string{"|", ",", ";", "-", "_", ":", "", " "}
	names := []string{"name", "entryType", "startTime", "duration", "responseStart", "responseEnd", "transferSize", "initiatorType"}

	tried := 0
	for _, a := range names {
		for _, b := range names {
			for _, sep := range seps {
				// variant index over the numeric formattings of each side
				for ai := 0; ai < 3; ai++ {
					for bi := 0; bi < 3; bi++ {
						var sb strings.Builder
						ok := true
						for _, e := range entries {
							fa, fb := fieldsOf(e)[a], fieldsOf(e)[b]
							if len(fa) == 0 || len(fb) == 0 {
								ok = false
								break
							}
							sb.WriteString(fa[min(ai, len(fa)-1)])
							sb.WriteString(sep)
							sb.WriteString(fb[min(bi, len(fb)-1)])
						}
						if !ok {
							continue
						}
						tried++
						sum := sha256.Sum256([]byte(sb.String()))
						if hex.EncodeToString(sum[:]) == wantHex {
							t.Logf("*** MATCH: s0Y += concat(%s, %q).concat(%s)  [numfmt a=%d b=%d]", a, sep, b, ai, bi)
							t.Logf("    preimage begins: %.160s", sb.String())
							return
						}
					}
				}
			}
		}
	}
	t.Logf("no match over %d (propA, sep, propB, numeric-format) combinations", tried)
	t.Logf("entries may have changed between the eval and the payload build; that is the first thing to rule out")
	_ = fmt.Sprint()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
