"""login_seedcap.py — attach to a USER-RUN real Chrome (--remote-debugging-port) and capture, in ONE
telemetry generation on the accounts.zalando.com login page:
  * every akamai murmur n0(input, seed) -> output triple  (via non-stalling conditional breakpoints, the
    sec0_n0cap.py technique: log into globalThis.__N0, return false so it never pauses)
  * the transpose shuffle's canon (pre) / wire (post) grids (via a split/join hook) so we can brute the
    transpose seed offline and find which n0 output equals it.
Saves _seedcap.json. No spawned browser: connects to the user's real (non-flagged) Chrome.

USAGE:
  1) close Chrome, then launch:  chrome.exe --remote-debugging-port=9222 --remote-allow-origins=* --user-data-dir="%TEMP%\ak_dbg"
     (the --remote-allow-origins=* flag is REQUIRED or Chrome returns 403 on the debugger WebSocket)
  2) navigate to the login page (accounts.zalando.com/authenticate...), stay on it
  3) run:  python login_seedcap.py            (optional arg: ws port, default 9222)
"""
import json, re, sys, time, urllib.request
try:
    from websocket import create_connection
except Exception:
    print("need websocket-client: pip install websocket-client"); sys.exit(1)

PORT = sys.argv[1] if len(sys.argv) > 1 else "9222"
N0CORE = re.compile(r"while\(!?([A-Za-z0-9_$]+)\.[A-Za-z0-9_$]+\(\)\);return \1\[[^\]]+\]>>>0")
FNHEAD = re.compile(r"function ([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)")


def pick_target():
    tabs = json.load(urllib.request.urlopen("http://localhost:%s/json" % PORT))
    pages = [t for t in tabs if t.get("type") == "page" and "webSocketDebuggerUrl" in t]
    for t in pages:
        if "accounts.zalando.com" in (t.get("url") or ""):
            return t
    if pages:
        print("WARN: no accounts.zalando.com tab; using", pages[0].get("url")); return pages[0]
    raise SystemExit("no page target on port %s (is Chrome running with --remote-debugging-port=%s?)" % (PORT, PORT))


class CDP:
    def __init__(self, url):
        self.ws = create_connection(url, max_size=None); self.id = 0; self.evbuf = []; self.scripts_seen = {}
    def send(self, method, params=None):
        self.ws.settimeout(None)  # blocking; pump() may have left a short timeout
        self.id += 1; mid = self.id
        self.ws.send(json.dumps({"id": mid, "method": method, "params": params or {}}))
        while True:
            m = json.loads(self.ws.recv())
            if m.get("id") == mid:
                return m.get("result", {})
            if "method" in m:
                self.evbuf.append(m)
    def drain(self, secs):
        end = time.time() + secs
        while time.time() < end:
            self.ws.settimeout(max(0.05, end - time.time()))
            try:
                m = json.loads(self.ws.recv())
                if "method" in m:
                    self.evbuf.append(m)
            except Exception:
                break

    def pump(self, on_paused, secs):
        end = time.time() + secs
        while time.time() < end:
            self.ws.settimeout(max(0.05, end - time.time()))
            try:
                m = json.loads(self.ws.recv())
            except Exception:
                break
            if m.get("method") == "Debugger.paused":
                on_paused(m.get("params", {}))
            elif m.get("method") == "Debugger.scriptParsed":
                p = m["params"]; self.scripts_seen[p["scriptId"]] = (p.get("url", ""), p.get("endColumn", 0))


t = pick_target()
print("attaching to:", (t.get("url") or "")[:90])
c = CDP(t["webSocketDebuggerUrl"])
c.send("Runtime.enable"); c.send("Debugger.enable"); c.send("Page.enable")

# split/join capture hook, installed at document-start so it catches the shuffle of the INIT sensor too.
HOOK = (r"(function(){if(globalThis.__HOOKED)return;globalThis.__HOOKED=1;var oS=String.prototype.split,oJ=Array.prototype.join;"
        r"globalThis.__CANON=null;globalThis.__WIRE=null;globalThis.__N=0;"
        r"String.prototype.split=function(sep){var r=oS.apply(this,arguments);try{if(Array.isArray(r)&&String(sep)===':'&&r.length>=150&&r.length<=260&&!globalThis.__CANON){globalThis.__CANON=String(this);globalThis.__N=r.length;}}catch(e){}return r;};"
        r"Array.prototype.join=function(sep){var r=oJ.apply(this,arguments);try{if(this&&String(sep)===':'&&this.length===globalThis.__N&&globalThis.__N>0&&!globalThis.__WIRE)globalThis.__WIRE=r;}catch(e){}return r;};})()")
c.send("Page.addScriptToEvaluateOnNewDocument", {"source": HOOK})
_instr = c.send("Debugger.setInstrumentationBreakpoint", {"instrumentation": "beforeScriptExecution"}).get("breakpointId")

state = {"armed": False, "scid": None}

def arm(scid, src):
    open("_live_login_script.js", "w", encoding="utf-8").write(src)
    n = 0
    for m in N0CORE.finditer(src):
        fh = FNHEAD.match(src, src.rfind("function ", 0, m.start()))
        if not fh:
            continue
        obj = m.group(1); fn, wt, BT = fh.groups()
        fld = m.group(0)[m.group(0).rindex("[") + 1:m.group(0).rindex("]")]
        col = src.index("return", m.start())
        cond = ("(function(){try{var A=globalThis.__N0||(globalThis.__N0=[]);if(A.length<20000)"
                "A.push([%r,typeof %s==='string'?%s.slice(0,6000):String(%s),%s,%s[%s]>>>0]);}catch(e){}return false})()"
                % (fn, wt, wt, wt, BT, obj, fld))
        r = c.send("Debugger.setBreakpoint",
                   {"location": {"scriptId": scid, "lineNumber": 0, "columnNumber": col}, "condition": cond})
        if r.get("breakpointId"):
            n += 1
    print("armed %d murmur-runner breakpoints on scid=%s (len=%d)" % (n, scid, len(src)), flush=True)
    return n

def on_paused(p):
    try:
        if p.get("reason") == "instrumentation" and not state["armed"]:
            scid = (p.get("data") or {}).get("scriptId") or p["callFrames"][0]["location"]["scriptId"]
            url, ec = c.scripts_seen.get(scid, ("", 0))
            if (ec or 0) > 200000 or "zalando" in url:
                src = c.send("Debugger.getScriptSource", {"scriptId": scid}).get("scriptSource", "")
                if "bmak" in src and "0xcc9e2d51" in src:
                    arm(scid, src); state["armed"] = True; state["scid"] = scid
                    if _instr:
                        try: c.send("Debugger.removeBreakpoint", {"breakpointId": _instr})
                        except Exception: pass
    finally:
        try: c.send("Debugger.resume")
        except Exception: pass

# FRESH session: clear cookies/cache so section0 + the transpose seed RE-compute on load (n0 fires).
c.send("Network.enable")
try: c.send("Network.clearBrowserCookies")
except Exception: pass
try: c.send("Network.clearBrowserCache")
except Exception: pass
# reload so the sensor script re-parses (pauses on instrumentation -> we arm) then runs its init (n0 fires).
c.send("Page.reload", {"ignoreCache": True})
c.pump(on_paused, 30)
if not state["armed"]:
    print("WARN: never armed (sensor script not seen). Is the login page loaded?", flush=True)

# nudge a couple more telemetry generations for canon/wire (seed n0 already captured at init).
c.send("Runtime.evaluate", {"expression":
    "(function(){for(var t=0;t<6&&!globalThis.__WIRE;t++){try{window.bmak&&window.bmak.form_submit&&window.bmak.form_submit();}catch(e){}try{window.bmak&&window.bmak.get_telemetry&&window.bmak.get_telemetry();}catch(e){}}return 1;})()",
    "returnByValue": True})
c.drain(1.0)

def rd(expr):
    return c.send("Runtime.evaluate", {"expression": expr, "returnByValue": True}).get("result", {}).get("value")
n0 = rd("JSON.stringify(globalThis.__N0||[])")
canon = rd("globalThis.__CANON||''"); wire = rd("globalThis.__WIRE||''")
bmsz = rd("(document.cookie.match(/bm_sz=([^;]+)/)||[])[1]||null")
try: n0 = json.loads(n0) if isinstance(n0, str) else []
except Exception: n0 = []
out = {"bmsz": bmsz, "n_n0": len(n0), "canon": canon, "wire": wire, "n0": n0}
json.dump(out, open("_seedcap.json", "w"))
print("captured %d n0 triples; canon=%d wire=%d bmsz=%s -> saved _seedcap.json" % (len(n0), len(canon or ""), len(wire or ""), (bmsz or "")[:20]), flush=True)
from collections import Counter
byfn = Counter(cc[0] for cc in n0 if isinstance(cc, list) and cc)
print("n0 calls by fn:", dict(byfn))
for cc in n0[:10]:
    if isinstance(cc, list) and len(cc) >= 4:
        w = cc[1] if isinstance(cc[1], str) else str(cc[1])
        print("  fn=%-5s seed=%-12s out=%-12s in=%r" % (cc[0], cc[2], cc[3], w[:50]))
