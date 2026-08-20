"""login_deobcap.py — attach to the user's real Chrome (--remote-debugging-port), Fetch-intercept the akamai
login sensor script and SERVE the instrumented copy (_live_login_instr.js, which defeats the self-hash and
wraps every RHS with __cap(value,offset)); reload for a FRESH session; then read:
  * __CAPM  = {sourceOffset: decodedString}  -> a (near) COMPLETE decoder map for go-fAST PASS B (deob/)
  * canon/wire of the shuffle (to brute this session's transpose seed offline)
  * bm_sz (num1)
Saves _decoder_map.json (+ copies the exact script to _ak_orig.js) and _deobcap.json.
Prereq: instrument first ->  set WRAP_ARGS=1 & node instrument.js _live_login_script.js _live_login_instr.js
Chrome:  chrome --remote-debugging-port=9222 --remote-allow-origins=* --user-data-dir="%TEMP%\ak_dbg"
"""
import json, sys, time, base64, os, urllib.request
from websocket import create_connection

PORT = sys.argv[1] if len(sys.argv) > 1 else "9222"
INSTR = "_live_login_instr.js"
if not os.path.exists(INSTR):
    raise SystemExit("missing %s — run: WRAP_ARGS=1 node instrument.js _live_login_script.js %s" % (INSTR, INSTR))
INSTR_B64 = base64.b64encode(open(INSTR, "rb").read()).decode()


def pick_target():
    tabs = json.load(urllib.request.urlopen("http://localhost:%s/json" % PORT))
    pages = [t for t in tabs if t.get("type") == "page" and "webSocketDebuggerUrl" in t]
    for t in pages:
        if "accounts.zalando.com" in (t.get("url") or ""):
            return t
    if pages: return pages[0]
    raise SystemExit("no page target on :%s" % PORT)


class CDP:
    def __init__(self, url):
        self.ws = create_connection(url, max_size=None); self.id = 0
    def send(self, method, params=None):
        self.ws.settimeout(None); self.id += 1; mid = self.id
        self.ws.send(json.dumps({"id": mid, "method": method, "params": params or {}}))
        while True:
            m = json.loads(self.ws.recv())
            if m.get("id") == mid: return m.get("result", {})
    def pump(self, handlers, secs):
        end = time.time() + secs
        while time.time() < end:
            self.ws.settimeout(max(0.05, end - time.time()))
            try: m = json.loads(self.ws.recv())
            except Exception: break
            h = handlers.get(m.get("method"))
            if h: h(m.get("params", {}))


t = pick_target(); print("attaching:", (t.get("url") or "")[:90])
c = CDP(t["webSocketDebuggerUrl"])
c.send("Runtime.enable"); c.send("Page.enable"); c.send("Network.enable")
HOOK = (r"(function(){if(globalThis.__HK)return;globalThis.__HK=1;var oS=String.prototype.split,oJ=Array.prototype.join;"
        r"globalThis.__CANON=null;globalThis.__WIRE=null;globalThis.__N=0;"
        r"String.prototype.split=function(sep){var r=oS.apply(this,arguments);try{if(Array.isArray(r)&&String(sep)===':'&&r.length>=150&&r.length<=260&&!globalThis.__CANON){globalThis.__CANON=String(this);globalThis.__N=r.length;}}catch(e){}return r;};"
        r"Array.prototype.join=function(sep){var r=oJ.apply(this,arguments);try{if(this&&String(sep)===':'&&this.length===globalThis.__N&&globalThis.__N>0&&!globalThis.__WIRE)globalThis.__WIRE=r;}catch(e){}return r;};})()")
c.send("Page.addScriptToEvaluateOnNewDocument", {"source": HOOK})

served = {"n": 0}
def on_fetch(p):
    rid = p.get("requestId")
    try:
        rb = c.send("Fetch.getResponseBody", {"requestId": rid})
        body = rb.get("body", "")
        if rb.get("base64Encoded"):
            body = base64.b64decode(body).decode("utf-8", "replace")
        if ("sensor_data" in body or "bmak" in body) and len(body) > 200000:
            if served["n"] == 0:
                open("_ak_orig.js", "w", encoding="utf-8").write(body)  # exact original for deob/ offset alignment
            served["n"] += 1
            c.send("Fetch.fulfillRequest", {"requestId": rid, "responseCode": 200,
                   "responseHeaders": [{"name": "Content-Type", "value": "application/javascript"}], "body": INSTR_B64})
            print("  served instrumented script (#%d)" % served["n"], flush=True); return
        c.send("Fetch.continueResponse", {"requestId": rid})
    except Exception as e:
        try: c.send("Fetch.continueResponse", {"requestId": rid})
        except Exception:
            try: c.send("Fetch.continueRequest", {"requestId": rid})
            except Exception: pass

c.send("Fetch.enable", {"patterns": [{"urlPattern": "https://accounts.zalando.com/*", "requestStage": "Response", "resourceType": "Script"}]})
try: c.send("Network.clearBrowserCookies")
except Exception: pass
try: c.send("Network.clearBrowserCache")
except Exception: pass
c.send("Page.reload", {"ignoreCache": True})
c.pump({"Fetch.requestPaused": on_fetch}, 22)
if served["n"] == 0:
    print("WARN: never served instrumented script (no akamai script fetch seen on reload).", flush=True)

# trigger telemetry for canon/wire, then read __CAPM + canon/wire + bmsz.
c.send("Runtime.evaluate", {"expression":
    "(function(){for(var t=0;t<6&&!globalThis.__WIRE;t++){try{window.bmak&&window.bmak.form_submit&&window.bmak.form_submit();}catch(e){}try{window.bmak&&window.bmak.get_telemetry&&window.bmak.get_telemetry();}catch(e){}}return 1;})()",
    "returnByValue": True})
time.sleep(1.0)

def rd(expr):
    return c.send("Runtime.evaluate", {"expression": expr, "returnByValue": True}).get("result", {}).get("value")
capm = rd(r"""(function(){var M=globalThis.__CAPM||{},m={},n=0;for(var o in M){var v=M[o];if(typeof v==='string'&&v.length>=1&&v.length<=64){m[o]=v;n++;}}return JSON.stringify(m);})()""")
canon = rd("globalThis.__CANON||''"); wire = rd("globalThis.__WIRE||''")
bmsz = rd("(document.cookie.match(/bm_sz=([^;]+)/)||[])[1]||null")
capmLen = rd("Object.keys(globalThis.__CAPM||{}).length")
try: dmap = json.loads(capm) if isinstance(capm, str) else {}
except Exception: dmap = {}
json.dump(dmap, open("_decoder_map.json", "w"))
json.dump({"bmsz": bmsz, "canon": canon, "wire": wire}, open("_deobcap.json", "w"))
print("decoder map: %d entries (of %s __CAPM); canon=%d wire=%d bmsz=%s" % (
    len(dmap), capmLen, len(canon or ""), len(wire or ""), (bmsz or "")[:24]), flush=True)
print("saved _decoder_map.json, _ak_orig.js, _deobcap.json")
