package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAjrProbe reads the `ajr` digest out of the LIVE script instead of guessing its preimage.
//
// ajr's head is base64 of a 64-char hex sha256 (form confirmed against captures and against
// fxnatic/abck-tools' MN_S/ATS). Every plain-field and simple-concatenation preimage was tried offline
// and none matched, so the input is computed. wred's `eval` runs JavaScript in the realm the sensor
// script is mounted in, which means the value can be observed rather than inferred: hook the hashing
// primitive, let the script build a payload, and read what it was handed.
//
//	WREDPAGE=<login url> go test ./sensor -run TestAjrProbe -v -count=1 -timeout 20m
func TestAjrProbe(t *testing.T) {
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

	eval := func(label, expr string) string {
		raw, cerr := w.Call("eval", map[string]any{"expression": expr}, id, 60*time.Second)
		if cerr != nil {
			t.Logf("%-22s ERROR %v", label, cerr)
			return ""
		}
		var out struct {
			Value json.RawMessage `json:"value"`
			Error *string         `json:"error"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Error != nil {
			t.Logf("%-22s threw: %s", label, *out.Error)
			return ""
		}
		s := string(out.Value)
		if len(s) > 400 {
			s = s[:400] + "…"
		}
		t.Logf("%-22s %s", label, s)
		return string(out.Value)
	}

	// `eval` needs a mounted realm, so solve FIRST — it loads the page and runs the script — and only
	// then install the tap and make the script build one more payload.
	if _, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, id, wredSolveTimeout); serr != nil {
		t.Fatalf("solve: %v (%s)", serr, w.Stderr(6))
	}
	eval("typeof bmak", `typeof bmak`)
	eval("bmak keys", `typeof bmak==="object"?Object.keys(bmak).slice(0,60):null`)
	// bmak exposes listFunctions/applyFunc — the script's own internals, by name. If ajr is built by one
	// of them, that is the formula rather than another guess at a preimage.
	eval("listFunctions", `(function(){try{var l=bmak.listFunctions();return (typeof l==="string")?l.slice(0,900):JSON.stringify(l).slice(0,900);}catch(e){return "threw: "+e}})()`)
	eval("startTs", `String(bmak.startTs)`)
	// listFunctions/applyFunc are the script's own handle on its internals. listFunctions() is not
	// callable, so find out what it actually IS before dismissing it.
	eval("listFunctions type", `[typeof bmak.listFunctions, Object.prototype.toString.call(bmak.listFunctions), (bmak.listFunctions&&bmak.listFunctions.length)||null]`)
	eval("listFunctions value", `(function(){var v=bmak.listFunctions; try{return JSON.stringify(v).slice(0,600);}catch(e){return String(v).slice(0,600);}})()`)
	eval("applyFunc type", `[typeof bmak.applyFunc, String(bmak.applyFunc).slice(0,200)]`)

	// The sha256 round constants are NOT in the script's numeric tables, so the VM is probably not
	// computing the hash itself. The obvious alternative is the native WebCrypto digest — which returns
	// a Promise<ArrayBuffer>, not a hex string, which is exactly why the string-returning tap below saw
	// nothing. Hook it directly and record what it is asked to hash.
	eval("crypto present", `[typeof crypto, typeof (crypto&&crypto.subtle), typeof (crypto&&crypto.subtle&&crypto.subtle.digest), typeof TextEncoder]`)
	eval("hook subtle", `(function(){
	  globalThis.__dig = [];
	  if (!(globalThis.crypto && crypto.subtle && crypto.subtle.digest)) return "no subtle";
	  var orig = crypto.subtle.digest.bind(crypto.subtle);
	  crypto.subtle.digest = function(alg, data){
	    try {
	      var bytes = new Uint8Array(data && data.buffer ? data.buffer : data);
	      var asText = "";
	      try { asText = new TextDecoder().decode(bytes); } catch(e){}
	      globalThis.__dig.push({alg: (alg && alg.name) || String(alg), len: bytes.length, text: asText.slice(0,300)});
	    } catch(e){ globalThis.__dig.push({err:String(e)}); }
	    return orig(alg, data);
	  };
	  return "hooked";
	})()`)

	// NOTE: a blanket tap that wrapped every reachable function BROKE the script — get_telemetry threw
	// "BJ[...] is not a function", because the VM stores and compares function identities. Only surgical
	// hooks are safe here. Left behind the env guard as a record of what not to do.
	if os.Getenv("AJR_BLANKET_TAP") == "1" {
		eval("install tap", `(function(){
	  globalThis.__ajrTap = [];
	  var seen = new Set();
	  function wrap(obj, name, path){
	    var f = obj[name];
	    if (typeof f !== "function" || seen.has(f)) return;
	    seen.add(f);
	    try {
	      obj[name] = function(){
	        var r = f.apply(this, arguments);
	        try {
	          if (typeof r === "string" && /^[0-9a-f]{64}$/.test(r)) {
	            globalThis.__ajrTap.push({fn: path+"."+name, args: Array.prototype.slice.call(arguments).map(String).slice(0,4), out: r});
	          }
	        } catch(e){}
	        return r;
	      };
	    } catch(e){}
	  }
	  function scan(obj, path, depth){
	    if (!obj || depth > 2) return;
	    var ks; try { ks = Object.keys(obj); } catch(e){ return; }
	    for (var i=0;i<ks.length && i<200;i++){
	      var k = ks[i], v;
	      try { v = obj[k]; } catch(e){ continue; }
	      if (typeof v === "function") wrap(obj, k, path);
	      else if (v && typeof v === "object" && depth < 2) scan(v, path+"."+k, depth+1);
	    }
	  }
	  scan(globalThis, "g", 0);
	  if (typeof bmak === "object") scan(bmak, "bmak", 0);
	  return "tapped";
	})()`)
	}

	// Make the script build ONE more payload with the tap in place.
	raw, perr := w.Call("payload", map[string]any{"nudge_ms": 2500}, id, 90*time.Second)
	if perr != nil {
		t.Fatalf("payload: %v (%s)", perr, w.Stderr(6))
	}
	var built struct {
		Payload string `json:"payload"`
	}
	_ = json.Unmarshal(raw, &built)
	solved := struct {
		Posts []struct{ Payload string }
	}{Posts: []struct{ Payload string }{{Payload: built.Payload}}}

	eval("subtle.digest calls", `JSON.stringify((globalThis.__dig||[]).slice(0,10))`)
	tap := eval("tap hits", `JSON.stringify((globalThis.__ajrTap||[]).slice(0,12))`)
	if strings.Contains(tap, "fn") {
		t.Logf("TAP CAPTURED HASH CALLS — the args above are the preimage candidates")
	}

	// And the ajr the script actually emitted this round, to match against the tap.
	for i, p := range solved.Posts {
		if p.Payload == "" {
			continue
		}
		d := DecodeV3(p.Payload)
		if !d.OK {
			continue
		}
		sd, _, derr := DeliveryFromPayloads([]string{p.Payload})
		if derr != nil {
			continue
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		if v, ok := GetGridField(g, "ajr"); ok {
			head := strings.SplitN(strings.Trim(v, `"`), "|", 2)[0]
			t.Logf("post%d ajr head: %s", i, head)
			fmt.Sscan("", new(int))
		}
	}
}
