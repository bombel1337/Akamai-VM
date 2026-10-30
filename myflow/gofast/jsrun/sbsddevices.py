# sbsddevices.py — the devices in real SBSD first posts (10-29): bypass.fast's answers and browser posts in our HARs.
#
#   sbsddevices.py --bodies <dir>/bodies.jsonl --statics <dir of static reads> [--via api.bypass.fast] --out <dir>
#
# Input: `gofast sbsd bodies --out <dir> <hars>` (decoded first posts + the build scripts), and sbsdstatic.js run on
# each script (<build>.json). A signal's meaning comes from what its write site reads (static features): the
# collector's own keys (`data.gpu.gpuRenderer`, `data.hc`, `data.uad.platformVersion`, …) or the browser property
# (`window.screen.width`). A build that encodes its device values (since ~d7b9, static `encoders`) is decoded with its
# own page/worker shifts first (sbsdtemplate.Encoding), so every device reads plain.
# Output: <out>/devices.jsonl (one line per body: {har, via, build, host, device}) and <out>/devices.json (the
# distinct devices, with how many bodies and sessions sent each), plus a summary on stdout.
import json, sys, os, re, argparse, collections
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import sbsdtemplate as st

IDENT = re.compile(r'^[A-Za-z_$][\w$]*$')
# the collector's object keys that hold one more level (data.gpu.gpuRenderer, data.uad.platformVersion)
NESTED = {'gpu', 'uad'}
# browser properties read directly (window.screen.width, navigator.maxTouchPoints), each with the look of its value:
# an encoding build's tests answer in codes ("48D") and read some of the same names, so a code is never one of these
NUM = re.compile(r'^-?\d+(\.\d+)?$')
PROPS = [(p, NUM) for p in ['screen width', 'screen height', 'screen availWidth', 'screen availHeight', 'screen availTop',
                            'screen availLeft', 'screen colorDepth', 'screen pixelDepth', 'devicePixelRatio', 'innerWidth',
                            'innerHeight', 'outerWidth', 'outerHeight', 'navigator maxTouchPoints', 'history length']] + \
        [('screen orientation type', re.compile(r'^[a-z]+-[a-z]+$'))]
# collector keys that are no device value
NOT_DEVICE = {'data.uad.data', 'data.abrupt'}
# tests whose answer is a device fingerprint, by a feature they read and the value's look
TESTS = [('canvas', 'canvas', re.compile(r'^[0-9a-f]{64}$')),
         ('voices', 'getVoices', re.compile(r'^[0-9a-f]{64}-\d+-\d+$')),
         ('navigatorHash', 'getPrototypeOf', st.NAV_HASH),
         ('mediaDevices', None, re.compile(r'^(audio|video)(input|output)')),
         ('memory', None, re.compile(r'^\d{9,11}[,&!^$%#@]\d+[,&!^$%#@]\d+[,&!^$%#@]\d+$'))]
# what changes per page load, not per device (memory: the heap in use; its limit is kept as jsHeapSizeLimit)
SESSION = {'data.ts', 'resources', 'history.length', 'memory'}


def features(d):
    out = collections.defaultdict(list)
    for x in d.get('direct', []) + [i for g in d.get('pairs', []) for i in g['items']]:
        out[x['name']] += [f for f in x['features'] if IDENT.match(f) and not f.startswith('PARAM')]
    return out


def label(fs, v):
    """the meaning of a signal from what it reads (fs) and its value, or None"""
    j = ' '.join(fs)
    if 'data' in fs:
        i = fs.index('data')
        rest = fs[i + 1:i + 3]
        if rest:
            k = 'data.' + '.'.join(rest[:2] if rest[0] in NESTED and len(rest) > 1 else rest[:1])
            return None if k in NOT_DEVICE else k
    s = v if isinstance(v, str) else None
    if s is not None:
        for name, need, pat in TESTS:
            if (need is None or need in fs) and pat.match(s):
                return name
        if 'getEntriesByType' in fs:
            return 'resources'
    for p, pat in PROPS:
        if re.search(r'(^| )%s( |$)' % re.escape(p), j) and (v is None or (s is not None and pat.match(s))):
            return p.replace(' ', '.')
    return None


class Build:
    def __init__(self, path):
        d = json.load(open(path, encoding='utf-8'))
        self.feat = features(d)
        self.enc = st.Encoding(d)

    def device(self, signals):
        dev = {}
        for n, v in signals.items():
            if self.enc.seen and self.enc.source(n):
                v = self.enc.decode(n, v)
                if isinstance(v, str) and v[:1] in '[{':
                    try:
                        v = json.loads(v)
                    except ValueError:
                        pass
            if isinstance(v, str) and v[:1] in '[{':
                try:
                    v = json.loads(v)
                except ValueError:
                    pass
            k = label(self.feat.get(n, []), v)
            if k is None:
                continue
            if k == 'memory':
                dev['jsHeapSizeLimit'] = re.match(r'\d+', v).group(0)
            # the page's and the worker's copy of a collector key: keep the second only when it differs
            if k in dev:
                if dev[k] != v:
                    dev[k + '@2'] = v
                continue
            dev[k] = v
        return dev


# what makes one device another: everything but the per-load values
def device_key(dev):
    return json.dumps({k: v for k, v in sorted(dev.items()) if k not in SESSION}, sort_keys=True, ensure_ascii=False)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--bodies', required=True)
    ap.add_argument('--statics', required=True)
    ap.add_argument('--via', action='append', help='keep bodies from these solvers ("browser" for browser posts)')
    ap.add_argument('--out', required=True)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    builds, missing = {}, collections.Counter()
    seen = set()
    devs = collections.OrderedDict()
    per = collections.Counter()
    # a browser post that only forwards a solver's answer decodes to the same signals: it is that solver's body, so
    # one forwarded from a solver left out (our own server's) is left out too
    lines = [json.loads(line) for line in open(a.bodies, encoding='utf-8')]
    other = {json.dumps(j['signals'], sort_keys=True) for j in lines if a.via and j['via'] != 'browser' and j['via'] not in a.via}
    with open(os.path.join(a.out, 'devices.jsonl'), 'w', encoding='utf-8') as f:
        for j in lines:
            if a.via and j['via'] not in a.via:
                continue
            sig = json.dumps(j['signals'], sort_keys=True)
            if sig in seen or sig in other:
                continue
            seen.add(sig)
            bid = j['build']
            if bid not in builds:
                p = os.path.join(a.statics, bid + '.json')
                builds[bid] = Build(p) if os.path.exists(p) else None
            if builds[bid] is None:
                missing[bid] += 1
                continue
            dev = builds[bid].device(j['signals'])
            f.write(json.dumps({'har': j['har'], 'via': j['via'], 'build': bid, 'host': j['host'], 'device': dev}, ensure_ascii=False) + '\n')
            k = device_key(dev)
            if k not in devs:
                devs[k] = {'device': {kk: vv for kk, vv in dev.items() if kk not in SESSION}, 'bodies': 0, 'builds': set(), 'vias': set()}
            devs[k]['bodies'] += 1
            devs[k]['builds'].add(bid)
            devs[k]['vias'].add(j['via'])
            per[j['via']] += 1
    out = [dict(v, builds=sorted(v['builds']), vias=sorted(v['vias'])) for v in devs.values()]
    json.dump(out, open(os.path.join(a.out, 'devices.json'), 'w', encoding='utf-8'), ensure_ascii=False, indent=1)
    print('bodies (distinct):', dict(per), ' builds without a static read:', dict(missing))
    print('distinct devices:', len(out))
    fields = collections.defaultdict(collections.Counter)
    for v in out:
        for k, x in v['device'].items():
            fields[k][json.dumps(x, ensure_ascii=False)[:90]] += 1
    for k in sorted(fields):
        c = fields[k]
        print('  %-28s %3d values  %s' % (k, len(c), ' | '.join('%s x%d' % (x, n) for x, n in c.most_common(3))[:150]))


if __name__ == '__main__':
    main()
