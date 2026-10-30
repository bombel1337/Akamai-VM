# sbsdrot.py <vm dir> <static dir> [ref build]  — PLAN v5 S2a (run from myflow/gofast).
#
# The 3 rotating VM tests per build, read by opcode alignment instead of a decompiler:
#   1. disassemble every program of every build with that build's own handler table (sbsdasm.py);
#   2. align each build's programs with the reference build's: the non-rotating code is the same in every build, so
#      aligned instructions give the build's opcode permutation (votes, majority per opcode);
#   3. cut out each rotating function (sbsdstatic's VMS:FN= name; layout `jmp over; body; CLOSURE …, body; PUSHSTR
#      name; DEFINE`) and rewrite it in the reference numbering, addresses relative to its body, 1-2 char local names
#      renamed in order of first use;
#   4. group identical canonical functions across builds and list the REAL template values of their signals
#      (sbsd_builds.json). Pass: one value class per group on the templated builds.
# Inputs: <vm dir>/<build>.json from sbsdvm.js, <static dir>/<build>.json from sbsdstatic.js.
import json, sys, os, re, base64, collections, difflib, hashlib
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from sbsdasm import Asm

VMD = STD = None
REF = '3ee9ac728d6f'
store = {}
SHORT = re.compile(r'^[A-Za-z_$][\w$]?$')  # per-build local names; digit strings ('0' for btoa) are literals


class Build:
    def __init__(self, bid, vm=None, st=None):
        """vm / st: the sbsdvm.js and sbsdstatic.js outputs (paths); default <vm dir>/<bid>.json, <static dir>/<bid>.json"""
        self.id = bid
        self.dump = json.load(open(vm or os.path.join(VMD, bid + '.json')))
        self.st = json.load(open(st or os.path.join(STD, bid + '.json')))
        self.asm = Asm(self.dump)
        pcv = re.search(r'\[([\w$]+)\.(\w+)\]\+\+\]', self.asm.ops[[k for k, v in self.asm.readers.items() if v == 'b'][0]])
        self.pcreg = pcv.group(1) + '.' + pcv.group(2)
        # u32 operands that are code addresses: the handler moves the pc (`…(R.V, x)`) or makes a closure
        self.addr = {op for op, lay in self.asm.layout.items() if 'u' in lay and (self.pcreg in self.asm.ops.get(op, '') or '.push(function(' in self.asm.ops.get(op, ''))}
        self.progs = []
        for p in self.dump['progs']:
            b = base64.b64decode(p)
            self.progs.append((p, b, self.asm.disasm(b)))
        self.closure = {op for op, lay in self.asm.layout.items() if '.push(function(' in self.asm.ops.get(op, '')}
        self.pushstr = None
        for op, lay in self.asm.layout.items():
            if lay == 's' and re.fullmatch(r'function\(\)\{this\[[\w$]+\]\.push\(this\[[\w$]+\]\(\)\);\}', self.asm.ops[op]):
                self.pushstr = op
        # functions: CLOSURE (…, body) ; PUSHSTR name  -> body = [body, CLOSURE)
        self.funcs = collections.defaultdict(list)
        for pi, (_, b, ins) in enumerate(self.progs):
            for i in range(len(ins) - 1):
                pc, op, args, _ = ins[i]
                if op in self.closure and ins[i + 1][1] == self.pushstr:
                    start = args[-1]
                    body = [x for x in ins if start <= x[0] < pc]
                    self.funcs[ins[i + 1][2][0]].append((pi, start, pc, body))
        # rotating signals: (signal, function name), and what each one reads (the static reader's VMS: features)
        self.rot = []
        self.reads = {}
        for it in [it for g in self.st['pairs'] for it in g['items']] + list(self.st['direct']):
            if 'VMS:ROTATING' in it['features']:
                fn = [f[7:] for f in it['features'] if f.startswith('VMS:FN=')]
                self.rot.append((it['name'], fn[0] if fn else None))
                self.reads[it['name']] = [f[4:] for f in it['features']
                                          if f.startswith('VMS:') and f not in ('VMS:ROTATING',) and not f.startswith(('VMS:FN=', 'VMS:SPAN='))]
        self.values = {}
        if bid in store:
            self.values = json.loads(store[bid]['base'])['signals']

    def token(self, x):
        pc, op, args, _ = x
        lay = self.asm.layout[op]
        t = [lay]
        for r, a in zip(lay, args):
            if r == 'u':
                t.append('@' if op in self.addr else a)
            elif r == 's':
                t.append('~' if SHORT.match(a) else a)
            else:
                t.append(a)
        return tuple(t)


def align(B, R):
    """votes[opB][opR] over all aligned instructions of all program pairs"""
    votes = collections.defaultdict(collections.Counter)
    tr = [[R.token(x) for x in ins] for _, _, ins in R.progs]
    used = set()
    for _, _, ins in B.progs:
        tb = [B.token(x) for x in ins]
        best, bj = 0, None
        for j, t in enumerate(tr):
            r = difflib.SequenceMatcher(None, tb, t, autojunk=False).quick_ratio()
            if r > best:
                best, bj = r, j
        if bj is None or best < 0.6:
            continue
        sm = difflib.SequenceMatcher(None, tb, tr[bj], autojunk=False)
        for blk in sm.get_matching_blocks():
            for k in range(blk.size):
                votes[ins[blk.a + k][1]][R.progs[bj][2][blk.b + k][1]] += 1
    return votes


def perm(B, R):
    """opcode permutation B -> R. A handler class (sbsdasm cls: operator + skeleton) unique in both builds maps
    directly; otherwise the alignment votes decide, among the same-class candidates when there are any."""
    votes = align(B, R)
    rc = collections.defaultdict(list)
    for o in R.asm.layout:
        rc[R.asm.cls(o)].append(o)
    bc = collections.Counter(B.asm.cls(o) for o in B.asm.layout)
    pi, bad = {}, []
    ranked = {}  # ob -> its candidates, best first, as (reference opcode, votes); a unique class match ranks first
    for ob in B.asm.layout:
        c = B.asm.cls(ob)
        cand = rc.get(c, [])
        if len(cand) == 1 and bc[c] == 1:
            pi[ob] = cand[0]
            ranked[ob] = [(cand[0], float('inf'))]
            continue
        v = votes.get(ob, collections.Counter())
        if cand:
            v = collections.Counter({o: n for o, n in v.items() if o in cand})
        if not v:
            continue
        ranked[ob] = v.most_common()
        (orr, n) = ranked[ob][0]
        tot = sum(v.values())
        pi[ob] = orr
        if n < 0.9 * tot:
            bad.append((ob, dict(v)))
    clash = clashes(pi)
    if clash:
        pi = unclash(pi, ranked)
        clash = clashes(pi)
    return pi, bad, clash


def clashes(pi):
    inv = collections.Counter(pi.values())
    return sorted(o for o, n in inv.items() if n > 1)


def unclash(pi, ranked):
    """A permutation is one-to-one. Where two of B's opcodes claim the same reference opcode (build 6a7f922830f9,
    10-26: two on 206), the stronger claim keeps it and the other takes its next-best candidate that is still free;
    with none left it stays unmapped, so only a rotating test that uses it is refused (canon marks it '?'). Builds
    without a clash never reach this, so their mapping is unchanged."""
    pi = dict(pi)
    for _ in range(len(pi)):
        owners = collections.defaultdict(list)
        for ob, orr in pi.items():
            owners[orr].append(ob)
        contested = [(orr, obs) for orr, obs in owners.items() if len(obs) > 1]
        if not contested:
            break
        taken = set(pi.values())
        for orr, obs in contested:
            score = {ob: dict(ranked.get(ob, [])).get(orr, 0) for ob in obs}
            keep = max(obs, key=lambda ob: (score[ob], -ob))
            for ob in obs:
                if ob == keep:
                    continue
                nxt = next((o for o, _ in ranked.get(ob, []) if o not in taken), None)
                if nxt is None:
                    del pi[ob]
                else:
                    pi[ob] = nxt
                    taken.add(nxt)
    return pi


def canon(B, pi, body, start):
    names, out = {}, []
    # try/catch/finally pops its three addresses, pushed by the three `push u32` right before it
    tryop = {op for op in B.asm.layout if 'try{' in B.asm.ops.get(op, '')}
    addr86 = set()
    for i, (_, op, _, _) in enumerate(body):
        if op in tryop:
            addr86.update(range(max(0, i - 3), i))
    for i, (pc, op, args, _) in enumerate(body):
        lay = B.asm.layout[op]
        o = [str(pi.get(op, '?%d' % op))]
        for r, a in zip(lay, args):
            if r == 'u' and (op in B.addr or i in addr86):
                o.append('@%d' % (a - start))
            elif r == 's' and SHORT.match(a):
                o.append('$%d' % names.setdefault(a, len(names)))
            else:
                o.append(repr(a))
        out.append(' '.join(o))
    return out


def pcs(body, start):
    return [pc - start for pc, _, _, _ in body]


def rotating(B, R, uncomputable=None):
    """{signal: (canonical code, relative pcs)} for B's rotating tests in R's opcode numbering.

    A test the emulator cannot run — its function has no body in the VM (build 05ae22d75150, 10-26: `tX` is a flag,
    `xN = new Set(); tX = false`), or it uses an opcode the reference build lacks (same build: a Proxy over the VM's
    own scope, ops 46 and 133) — raises, unless the caller passes `uncomputable`, a dict that collects
    {signal: reason} instead (sbsdtemplate then takes such a test's value from node's own run when it reads nothing
    of the browser)."""
    pi, bad, clash = ({o: o for o in R.asm.layout}, [], []) if B is R else perm(B, R)
    if clash:
        raise ValueError('opcode permutation clashes on %s' % clash)
    out = {}

    def cannot(sig, reason):
        if uncomputable is None:
            raise ValueError('%s: %s' % (sig, reason))
        uncomputable[sig] = reason

    for sig, fn in B.rot:
        f = B.funcs.get(fn) or []
        if len(f) != 1:
            cannot(sig, '%d bodies named %r' % (len(f), fn))
            continue
        _, start, _, body = f[0]
        c = canon(B, pi, body, start)
        missing = sorted({x.split(' ', 1)[0][1:] for x in c if x.startswith('?')})
        if missing:
            cannot(sig, 'opcode not in the reference table (%s)' % ', '.join(missing))
            continue
        out[sig] = (c, pcs(body, start))
    return out


def main():
    global VMD, STD, REF, store
    VMD, STD = sys.argv[1], sys.argv[2]
    REF = sys.argv[3] if len(sys.argv) > 3 else REF
    store = json.load(open('sbsd_builds.json'))
    bids = sorted(f[:-5] for f in os.listdir(VMD) if f.endswith('.json') and os.path.exists(os.path.join(STD, f)))
    R = Build(REF)
    rpi = {o: o for o in R.asm.layout}
    groups = collections.defaultdict(list)
    for bid in bids:
        B = R if bid == REF else Build(bid)
        pi, bad, clash = (rpi, [], []) if B is R else perm(B, R)
        miss = sorted(set(B.asm.layout) - set(pi))
        print('%s  opcodes %d mapped %d  weak %s  clash %s  unmapped %s' % (bid, len(B.asm.layout), len(pi), bad, clash, miss))
        for sig, fn in B.rot:
            f = B.funcs.get(fn) or []
            if len(f) != 1:
                print('   %s fn %s: %d bodies' % (sig, fn, len(f)))
                if not f:
                    continue
            pi_, start, end, body = f[-1]
            c = canon(B, pi, body, start)
            h = hashlib.sha1('\n'.join(c).encode()).hexdigest()[:10]
            unk = sum(1 for x in c if x.startswith('?'))
            groups[h].append((bid, sig, B.values.get(sig, '<no template>') if B.values else '<no template>', len(body), unk, c, pcs(body, start)))
    print()
    ok = True
    for h, g in sorted(groups.items(), key=lambda x: -len(x[1])):
        vals = collections.Counter(json.dumps(v) for _, _, v, _, _, _, _ in g if v != '<no template>')
        strs = [a.split(' ', 1)[1] for a in g[0][5] if "'" in a and not a.split(' ', 1)[1].startswith('$')]
        flag = '' if len(vals) <= 1 else '   <-- SPLIT'
        if len(vals) > 1:
            ok = False
        print('%s  n=%d len=%d unk=%d  values %s  strings %s%s' % (h, len(g), g[0][3], g[0][4], dict(vals), ' '.join(strs)[:160], flag))
        print('    ' + ' '.join('%s:%s' % (b[:4], s) for b, s, _, _, _, _, _ in g))
    print('\nPASS' if ok else '\nFAIL: a canonical function carries two real values')
    if len(sys.argv) > 4:
        json.dump({h: [dict(build=b, signal=s, value=v, code=c, pcs=p) for b, s, v, _, _, c, p in g] for h, g in groups.items()}, open(sys.argv[4], 'w'), indent=1)


if __name__ == '__main__':
    main()
