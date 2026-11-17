# sbsdcrossval.py <dir of sbsdstatic.js outputs>  - PLAN v5 S3 check (run from myflow/gofast).
# Maps every stored build onto every other one from the static features alone (Hungarian assignment on an
# idf-weighted similarity of the feature multisets; tokens seen in only one build are dropped as per-build noise; the
# six VM-program signals map by their role), then compares the REAL template values of each mapped pair by value class.
# Rotating VM tests (feature VMS:ROTATING) are counted apart: their value needs the program's code (S2).
import json, sys, collections, math, glob, os, re, itertools
import numpy as np
from scipy.optimize import linear_sum_assignment


def load(p):
    d = json.load(open(p))
    F = collections.defaultdict(collections.Counter)
    VMS = collections.defaultdict(set)
    for x in d['direct']:
        c = F[x['name']]; c['K:D'] += 1
        for f in x['features']: c['F:' + f] += 1
        for f in x.get('ctx', []): c['C:' + f] += 1
    for g in d['pairs']:
        n = len(g['items'])
        for i in g['items']:
            c = F[i['name']]; c['K:P%d' % n] += 1
            for f in i['features']:
                if f.startswith('VMS:SPAN=') or f.startswith('VMS:FN='): continue
                c['F:' + f] += 1
                if f == 'VMS:ROTATING': VMS[i['name']].add(f)
            for f in g.get('ctx', []): c['C:' + f] += 1
    return d, F, VMS

GROUP_TIE = 0.01  # a tie-breaker only: below any real similarity gap between two different signals


def mates(d):
    """name -> the other names of its pair group (a Promise.all(...).then(v => assign {A: v[0], B: v[1]}) site)"""
    out = {}
    for g in d['pairs']:
        ns = [i['name'] for i in g['items']]
        for n in ns:
            out[n] = set(ns) - {n}
    return out


def slots(d):
    """name -> (group length, index in the group): items are listed in v[i] order"""
    return {i['name']: (len(g['items']), k) for g in d['pairs'] for k, i in enumerate(g['items'])}


def match(A, B):
    da, Fa, Va = A; db, Fb, Vb = B
    ta = set(k for c in Fa.values() for k in c); tb = set(k for c in Fb.values() for k in c)
    common = ta & tb
    Fa = {n: collections.Counter({k: v for k, v in c.items() if k in common}) for n, c in Fa.items()}
    Fb = {n: collections.Counter({k: v for k, v in c.items() if k in common}) for n, c in Fb.items()}
    df = collections.Counter()
    for F in (Fa, Fb):
        for c in F.values():
            for k in c: df[k] += 1
    N = len(Fa) + len(Fb)
    idf = {k: math.log(N / df[k]) + 0.05 for k in df}
    def sim(a, b):
        num = sum(min(a[k], b[k]) * idf[k] for k in a if k in b)
        den = sum(max(a.get(k, 0), b.get(k, 0)) * idf[k] for k in set(a) | set(b))
        return num / den if den else 0
    na = sorted(Fa); nb = sorted(Fb)
    S = np.array([[sim(Fa[x], Fb[y]) for y in nb] for x in na])
    r, c = linear_sum_assignment(-S)
    # Group consistency, as a tie-breaker. Two signals of the same pair-group shape can have identical features (the
    # per-build VM bytecode token is dropped as noise): 11-12 family Hd302 ('google chrome') and Hd412 (a per-session
    # hash) both scored 1.0 against both donor slots, and the assignment crossed them. Their pair-mates are distinct
    # (Hd302's mate is the memory triple, Hd412's the permission list) and map right, so prefer the donor slot whose
    # pair-mates are where x's pair-mates went in the first pass. Two signals of ONE group with identical features
    # (7814: sN775 the GPU descriptor 's1:-90|s2:discrete|…' and sN231 '48', items 0 and 1 of a 14-item group) are
    # told apart by their index, half as strong: the donor group lists them in the same v[i] order (3d6f ak285, ak697).
    ma, mb = mates(da), mates(db)
    if ma and mb:
        first = {na[i]: nb[j] for i, j in zip(r, c)}
        ib = {y: j for j, y in enumerate(nb)}
        sa, sb = slots(da), slots(db)
        T = np.zeros_like(S)
        for i, x in enumerate(na):
            hit = set()
            for xm in ma.get(x, ()):
                y = first.get(xm)
                for ym in mb.get(y, ()):
                    if ym in ib:
                        T[i, ib[ym]] += 1.0 / len(ma[x])
                        hit.add(ym)
            for ym in hit:
                if sa.get(x) == sb.get(ym):
                    T[i, ib[ym]] += 0.5
        if T.any():
            r, c = linear_sum_assignment(-(S + GROUP_TIE * T))
    out = {}
    for i, j in zip(r, c):
        a, b = na[i], nb[j]
        same_test = not Va.get(a) and not Vb.get(b)
        out[a] = (b, float(S[i, j]), same_test)
    # VM-program signals by role (position in their program)
    def roles(d):
        ps = sorted(d['programs'], key=lambda p: len(p['names']))
        r = {}
        one = [p for p in ps if len(p['names']) == 1][0]['names'][0]
        r['count'] = one
        four = [p for p in ps if len(p['names']) == 4]
        p2 = [p for p in four if 'getCgs' in p['strings'] and p['names'][0] not in [q['names'][0] for q in four if q is not p] ]
        # program 2 starts with ver, program 3 with chain 2; ver's program is the shorter one
        four.sort(key=lambda p: p['len'])
        r['ver'], r['cv'], r['cd'], r['cgs'] = four[0]['names']
        r['chain2'] = four[1]['names'][0]
        return r
    ra, rb = roles(da), roles(db)
    for k in ra: out[ra[k]] = (rb[k], 1.0, True)
    return out

def cls(v):
    if v is None: return 'null'
    s = str(v)
    if s in ('true', 'false'): return 'bool'
    if re.fullmatch(r'-?\d+', s): return 'int' if len(s) < 13 else 'epoch'
    if re.fullmatch(r'-?\d*\.\d+', s): return 'float'
    if re.match(r'\w{3} \w{3} \d\d \d{4} ', s): return 'date'
    if s.startswith('Mozilla/'): return 'ua'
    if s.startswith('5.0 ('): return 'appver'
    if s.startswith('ANGLE'): return 'angle'
    if s.startswith('Google Inc.'): return 'gvendor'
    if re.fullmatch(r'[0-9a-f]{64}', s): return 'hex64'
    if re.fullmatch(r'[0-9a-f]{40}', s): return 'hex40'
    if s.startswith('[{'): return 'jsonobjs'
    if s.startswith('['): return 'jsonlist'
    if re.fullmatch(r'[\d.]+', s): return 'ver'
    if '/' in s and s.isascii() and len(s) > 10 and re.fullmatch(r'[A-Za-z0-9+/=]+', s): return 'b64'
    return 'str:' + re.sub(r'\d+', '9', s)[:24]

def main():
    ST = sys.argv[1]
    store = json.load(open('sbsd_builds.json'))
    builds = {}
    for p in sorted(glob.glob(os.path.join(ST, '*.json'))):
        b = os.path.basename(p)[:-5]
        if b in store: builds[b] = load(p)
    tmpl = {b: json.loads(store[b]['base'])['signals'] for b in builds}
    tot = agree = 0
    diffs = collections.Counter(); difftest = collections.Counter()
    examples = collections.defaultdict(list)
    for A, B in itertools.permutations(sorted(builds), 2):
        m = match(builds[A], builds[B])
        for a, (b, s, same) in m.items():
            if not same: difftest[(A, B)] += 1; continue
            va, vb = tmpl[A].get(a), tmpl[B].get(b)
            tot += 1
            if cls(va) == cls(vb): agree += 1
            else:
                diffs[(cls(va), cls(vb))] += 1
                if len(examples[(cls(va), cls(vb))]) < 3: examples[(cls(va), cls(vb))].append((A, a, str(va)[:40], B, b, str(vb)[:40], round(s, 3)))
    print('pairs', len(builds) * (len(builds) - 1), 'signals compared', tot, 'same value class', agree, '(%.2f%%)' % (100 * agree / tot))
    print('different tests (VM function rotated), per pair:', sorted(collections.Counter(difftest.values()).items()))
    for k, v in diffs.most_common(25): print(v, k, examples[k][:2])


if __name__ == '__main__':
    main()
