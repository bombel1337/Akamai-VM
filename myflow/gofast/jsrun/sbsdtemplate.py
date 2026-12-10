# sbsdtemplate.py — PLAN v5 S4: a new SBSD build's template, built statically (no provider, no browser).
#
#   build:  sbsdtemplate.py build --static <new static.json> --vm <new vm.json> --ver <ver> --host <host>[,<host>...]
#                               [--all-hosts] [--donor <id>] [--exclude <id>] [--store sbsd_builds.json]
#                               --donors <static dir> --refvm <3ee9 vm.json> --out <out.json>
#   check:  sbsdtemplate.py check --donors <static dir> --vms <vm dir> --refvm <3ee9 vm.json>
#           (leave-one-out on the templated builds: rebuild each from another build's template, diff with its real one)
#
# A template is a decoded first post {"ver", "signals", "perf", "s", "tid"}. Here:
#   names    the new build's 120 signal names, read statically (sbsdstatic.js; S1)
#   order    sorted by name, then the chain-2 checksum last (every stored template, and node's own posts)
#   values   a donor template's (a stored build: a real device on the same page), mapped by meaning (sbsdcrossval.match;
#            S3) — so the device is the donor's
#   rotating the 3 rotating VM tests, computed from their code on the donor's browser + the page (sbsdrot + sbsdeval; S2)
#   ver      the build's own (the `ver` field and the ver signal)
#   perf/s/tid the donor's; the server refreshes times, tid and the two checksums per body as for any template
# Output: {"donor", "bases": {host: template}, "mapped", "rotating": {signal: value}, "warnings"}.
import json, sys, os, re, argparse, collections, glob
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import sbsdcrossval as xv
import sbsdrot
import sbsdeval

STORE = 'sbsd_builds.json'
# stored templates known to hold a wrong value: 79f7's rotating test sF819 is "36" where its own code gives "true"
# (RE_STATE 10-19 S2a)
BAD_DONORS = {'79f71c0fb7d2'}


def bases_of(entry):
    b = entry.get('bases') or {}
    if b:
        return {h: json.loads(p) for h, p in b.items()}
    return {'': json.loads(entry['base'])}


def donor_base(entry, host):
    bs = bases_of(entry)
    return bs.get(host) or bs.get('') or None


def profile_from(signals, host):
    """the browser inputs of the rotating tests, from the donor's own values (its UA, UA-CH brands, languages)"""
    p = dict(sbsdeval.CHROME)
    p.update(sbsdeval.page('https://' + host))
    for v in signals.values():
        if not isinstance(v, str):
            continue
        if v.startswith('Mozilla/5.0'):
            p['userAgent'] = v
        elif v.startswith('[{"brand"') and '.' not in v:
            p['brands'] = [(x['brand'], x['version']) for x in json.loads(v)]
        elif re.fullmatch(r'[a-z]{2,3}(-[A-Za-z]{2,4})?(,[a-z]{2,3}(-[A-Za-z]{2,4})?)+', v):
            p['languages'] = v.split(',')
    return p


# What a rotating test may read and still give the same value in node as in a browser: the language itself, nothing of
# the page, the device or the clock (no navigator, document, location, screen, Date, Math.random, performance).
PURE_JS = {'arguments', 'Set', 'Map', 'WeakMap', 'WeakSet', 'Array', 'Object', 'String', 'Number', 'Boolean', 'Symbol',
           'Function', 'function', 'length', 'toString', 'valueOf', 'prototype', 'constructor', 'call', 'apply', 'bind',
           'push', 'join', 'indexOf', 'keys', '[', '{'}


def node_values(B, rot, uncomputable, node):
    """{signal: value} for the rotating tests the emulator cannot run (sbsdrot.rotating's `uncomputable`): node's own
    value, taken only when the test reads nothing of the browser, so node's run of the real script IS the browser's
    value (build 05ae22d75150, 10-26: a Proxy over the VM's own scope, and a flag beside a Set). A test that reads the
    browser, or one node has no value for, is refused with the reason."""
    out = {}
    for n, why in sorted(uncomputable.items()):
        # a name the test reads; a punctuation literal (9fae's `"`) is a string it builds, not something it reads
        browser = sorted({r for r in B.reads.get(n, []) if r not in PURE_JS and re.match(r'^[A-Za-z_$][\w$]*$', r)})
        if browser:
            raise ValueError('%s: %s, and it reads the browser (%s), so node cannot stand in' % (n, why, ', '.join(browser)))
        if node is None or n not in node:
            raise ValueError("%s: %s, and node's run has no value for it" % (n, why))
        out[n] = node[n]
    return out


# The reference operations the emulator can execute and whose result resolve_unmapped can match against node's
# value: the binary OPS table — the operators the reference build itself uses (+, -, *, %, ===, <, …) PLUS the
# synthetic sentinels for the operators BIN implements but the reference lacks (/, ==, !=, |, ^, &, and division's
# reversed operand order) — the two short-circuit ops (62 &&, 215 ||), and the two unary value producers
# (211 !, 76 typeof). A new opcode the reference build lacks is pinned only if exactly one of these reproduces
# node's observed value across every test that uses it. An arity mismatch (e.g. a unary candidate for a binary op)
# misaligns the stack and fails to match, so a wrong arity can never be chosen; and widening this set can only make
# a pin ambiguous (two operators fit node's one value -> refused), never make a wrong operator win.
RESOLVABLE_OPS = sorted(set(sbsdeval.OPS) | {62, 215, 211, 76})


def node_host_profile(node):
    """A browser+page profile for the host node ran the real script on, so a resolved opcode is checked against
    node's value on the SAME page node measured it on. node emits the page URL verbatim (unshifted), so the
    first https value in its run names the host; default accounts.zalando.com when none is found."""
    import urllib.parse
    host = None
    for v in (node or {}).values():
        if isinstance(v, str) and v.startswith('https://'):
            h = urllib.parse.urlparse(v).netloc
            if h:
                host = h
                break
    p = dict(sbsdeval.CHROME)
    p.update(sbsdeval.page('https://' + (host or 'accounts.zalando.com') + '/'))
    return sbsdeval.profile_globals(p), (host or 'accounts.zalando.com')


def resolve_unmapped(B, R, rot, uncomputable, node):
    """Rescue rotating tests left uncomputable because they use an opcode the REFERENCE build lacks — a new VM
    operation akamai rotated in (build 3ad1f1fa81a2, 2026-12-10: opcode 14 = `+`, which the reference has no
    simple push-form of, so alignment left it unmapped and the test `document.location.origin.length +
    document.location.host.length` could not be read).

    node ran THIS build's real script, so node[sig] is the test's TRUE value on node's page. The reference
    operation that reproduces it under that page IS the opcode's operation. We pin opcodes ITERATIVELY: in each
    pass, an opcode is mapped when a SINGLE candidate op (RESOLVABLE_OPS — binary, short-circuit or unary)
    reproduces node's value for EVERY rotating test whose only remaining unknown is that opcode (cross-test
    consistency); resolving one opcode can drop another test to a single unknown, so the next pass may pin more.
    A pinned test then computes in reference numbering, per host, by the emulator — like any aligned rotating
    test (so Gu285 is 48 on accounts, 36 on www, not a baked constant). Anything not uniquely pinned — several
    operators fit, the operands are device/clock data node's mock cannot match, or a test keeps two-plus
    unknowns that never reduce to one — stays uncomputable and is refused as before. Never guessed: a wrong
    checksum is worse than a refused build.

    Returns {opB: opR} resolved, and moves every now-computable test from `uncomputable` into `rot`."""
    if not node:
        return {}
    pi, _, _ = sbsdrot.perm(B, R)
    G, _host = node_host_profile(node)
    rotfn = dict(B.rot)

    def body_of(sig):
        f = B.funcs.get(rotfn.get(sig)) or []
        return f[0] if len(f) == 1 else None

    resolved = {}
    pending = [sig for sig, reason in uncomputable.items()
               if reason.startswith('opcode not in the reference table') and sig in node]

    def missing_for(sig):
        """Opcodes `sig`'s test still can't name GIVEN what is resolved so far (and the test body), or None."""
        fb = body_of(sig)
        if not fb:
            return None, None
        _, start, _, body = fb
        c = sbsdrot.canon(B, {**pi, **resolved}, body, start)
        return sorted({int(x.split(' ', 1)[0][1:]) for x in c if x.startswith('?')}), fb

    def reproduces(sig, op, cand):
        _, start, _, body = body_of(sig)
        v = sbsdeval.js_str(sbsdeval.run(sbsdrot.canon(B, {**pi, **resolved, op: cand}, body, start),
                                         sbsdrot.pcs(body, start), G))
        return str(v) == str(sbsdeval.js_str(node[sig]))

    # Iterate: each pass pins any opcode for which a SINGLE candidate op reproduces node's value for EVERY
    # test whose only remaining unknown is that opcode (cross-test consistency). Resolving one opcode can drop
    # another test to a single unknown, so loop until a pass pins nothing new. A test with two or more unknowns
    # that never reduce to one stays unresolved (refused) — never a joint guess.
    changed = True
    while changed:
        changed = False
        constraints = {}  # op -> [sigs whose ONLY remaining unknown is this op]
        for sig in pending:
            miss, fb = missing_for(sig)
            if fb is not None and len(miss) == 1 and miss[0] not in resolved:
                constraints.setdefault(miss[0], []).append(sig)
        for op, sigs in constraints.items():
            good = []
            for cand in RESOLVABLE_OPS:
                try:
                    if all(reproduces(sig, op, cand) for sig in sigs):
                        good.append(cand)
                except Exception:
                    pass
            if len(good) == 1:
                resolved[op] = good[0]
                changed = True

    # Move every test that now canons clean (no unmapped opcode left) into rot.
    for sig in list(pending):
        _, start, _, body = body_of(sig)
        c = sbsdrot.canon(B, {**pi, **resolved}, body, start)
        if any(x.startswith('?') for x in c):
            continue
        rot[sig] = (c, sbsdrot.pcs(body, start))
        del uncomputable[sig]
    return resolved


def build_template(new_static, new_vm, ver, hosts, donor_id, donor_static, store, ref, node=None):
    new = xv.load(new_static)
    don = xv.load(donor_static)
    m = xv.match(new, don)  # new name -> (donor name, similarity, same test)
    roles = xv_roles(new[0])
    # the plain-JS names plus the VM programs' (count, ver, Cv, Cd, Cgs, chain 2): 120
    names = sorted(set(new[0]['names']) | {n for p in new[0]['programs'] for n in p['names']})
    B = sbsdrot.Build('new', vm=new_vm, st=new_static)
    uncomputable = {}
    rot = sbsdrot.rotating(B, ref, uncomputable)
    for n in [n for n, (code, _) in rot.items() if sbsdeval.uses_params(code)]:
        uncomputable[n] = 'reads the arguments the script passes it'
        del rot[n]
    # Self-heal a new VM opcode the reference build lacks: pin it from node's observed value and compute the
    # test per host, instead of refusing the whole build. Strictly additive — only moves tests OUT of
    # uncomputable, never changes an already-computable one (resolve_unmapped docstring).
    resolvedOps = resolve_unmapped(B, ref, rot, uncomputable, node)
    fixed = node_values(B, rot, uncomputable, node)
    # a signal whose value is an object of other signals (f2b6: EU583 = {EU227, EU474, EU655}, three tests every
    # older build sends at the top level): it is made of its parts, which are not sent on their own
    nested = nested_signals(new[0])
    inner = {n for parts in nested.values() for n in parts}
    same = node_tests(new[0], node, set(nested))
    names = [n for n in names if n not in inner]
    unsourced = [n for n in sorted(set(names) - set(nested) | inner) if n not in rot and n not in fixed and n not in same and n != roles['ver'] and n not in m]
    enc, denc = Encoding(new[0]), Encoding(don[0])
    # a test no donor has (3fbb, 10-29: 126 signals where every real body has 114/115 — WebNN and WebMCP presence, an
    # AccentColor style, a focus watcher …): node's run of the script answers it, unless it sends device data (an
    # encoder's value: the donor's device, never node's mock). Chrome agreed with node on the presence tests; the
    # style one needed sbsdrun.js getComputedStyle.
    newtests = {n: node[n] for n in unsourced if node and n in node and not enc.source(n)}
    unsourced = [n for n in unsourced if n not in newtests]
    if unsourced:
        why = collections.OrderedDict()
        for n in unsourced:
            why.setdefault(where(new[0], n), []).append(n)
        raise ValueError('%d signals have no source: %s' % (len(unsourced), '; '.join('%s %s' % (','.join(ns), w) for w, ns in why.items())))
    warnings = []
    missing = [n for n in names if n not in m and n not in nested and n not in newtests]
    if missing:
        warnings.append('unmapped: %s' % missing)
    if enc.partial():
        raise ValueError('this build encodes its device values, but the static read found %s' % enc.partial())
    out = {'donor': donor_id, 'bases': {}, 'rotating': {}, 'fromNode': sorted(fixed), 'nodeTests': sorted(same),
           'newTests': sorted(newtests), 'overruled': [], 'mapped': len(m), 'warnings': warnings,
           'resolvedOps': {str(k): v for k, v in resolvedOps.items()}}
    for host in hosts:
        dbase = donor_base(store[donor_id], host)
        if dbase is None:
            raise ValueError('donor %s has no template' % donor_id)
        dsig = dbase['signals']
        prof = profile_from(dsig, host)
        def value(n):
            if n in nested:
                return collections.OrderedDict((p, value(p)) for p in nested[n])
            if n in rot:
                code, pcs = rot[n]
                v = sbsdeval.js_str(sbsdeval.run(code, pcs, sbsdeval.profile_globals(prof)))
                out['rotating'].setdefault(host, {})[n] = v
                return v
            if n in fixed:
                out['rotating'].setdefault(host, {})[n] = fixed[n]
                return fixed[n]
            if n in same and isinstance(same[n], list):
                # the donor sends the navigator hash alone, where this build sends the array it belongs to
                donor = dsig.get(m[n][0]) if n in m else None
                if isinstance(donor, (list, dict)):  # an encoding donor sends the same array (or object) form
                    donor = next((x for x in (donor.values() if isinstance(donor, dict) else donor)
                                  if isinstance(x, str) and NAV_HASH.match(x)), None)
                if not (isinstance(donor, str) and NAV_HASH.match(donor)):
                    # the mapped donor signal carries no hash (4490/Oj602: it paired to a scalar like '48'). The
                    # navigator hash is the BROWSER's and identical across every signal that carries it, so take
                    # it from anywhere in this donor (the same fallback the weak-pairing path uses below).
                    donor = next((x for x in dsig.values() if isinstance(x, str) and NAV_HASH.match(x)), None)
                if not (isinstance(donor, str) and NAV_HASH.match(donor)):
                    # this donor carries no hash at all: keep node's own array (node ran THIS build, so same[n]
                    # is the right shape with node's navigator hash) rather than fail-closing the whole build.
                    # A hashless-but-well-shaped body beats no SBSD at all (which halts the protected action).
                    out.setdefault('fromNodeHash', []).append(n)
                    return same[n]
                return [donor if NAV_HASH.match(e) else e for e in same[n]]
            if n in same:
                return same[n]
            if n in newtests:
                return newtests[n]
            if n == roles['ver']:
                # xv_roles names this (the shortest 4-name VM program's first signal) the ver slot STRUCTURALLY.
                # Normally it echoes the build's ver, and node's run of the build emits exactly that. On the 11-12
                # family it computes a device blob instead (the build echoes the ver in no signal), and node has it
                # (node's value == the reference here). Trust node when it ran the signal and got something other
                # than the ver; otherwise keep the ver as before.
                nv = (node or {}).get(n)
                if node_answered(nv) and isinstance(nv, str) and nv != ver:
                    out.setdefault('fromNodeVer', []).append(n)
                    return nv
                return ver
            d = m[n][0]
            if d not in dsig:
                raise ValueError('donor %s lacks %s (mapped from %s)' % (donor_id, d, n))
            # the donor's plain device value, in this build's encoding
            if enc.source(n):
                return enc.encode(n, denc.decode(d, dsig[d]))
            # a test answer: in this build's codes and separators, when the donor is a plain build
            v = dsig[d]
            if enc.seen and not denc.seen:
                v = restyle(v, enc.features.get(n, []), (node or {}).get(n), enc.separators)
            elif enc.seen and denc.seen:
                v = recode(v, denc.features.get(d, []), enc.features.get(n, []), denc.separators, enc.separators)
            nv = (node or {}).get(n)
            # 11-12 family list signals (see CODED_SEP): node's answer carries this build's own codes and inline
            # separator, where the donor-derived value came out plain. Prefer node when its answer has a separator
            # and real content and differs in shape from the donor value. Non-source only (device-encoder signals
            # returned above via enc.encode, keeping the donor's real value for per-session rotation).
            if enc.seen and node_answered(nv) and isinstance(nv, str) and CODED_SEP.search(nv) \
                    and HAS_ALNUM.search(nv) and form(v) != form(nv):
                out.setdefault('fromNodeList', []).append(n)
                return nv
            # node produced ONLY the separator(s) for a list — it ran this build but could not read the list's items
            # (e.g. mediaDevices permission states), so its answer is a run of one separator char and no payload. The
            # separator is this build's; keep the donor's items, re-joined with it. (Hd851: donor "fine,fine", node
            # "$" -> "fine$fine".)
            if enc.seen and isinstance(nv, str) and nv and not HAS_ALNUM.search(nv) and len(set(nv)) == 1 \
                    and CODED_SEP.search(nv) and isinstance(v, str):
                for joiner in (',', ';'):
                    if joiner in v and len(v.split(joiner)) - 1 == len(nv):
                        out.setdefault('fromNodeSep', []).append(n)
                        return nv[0].join(v.split(joiner))
                # the donor's items were themselves joined by the DONOR's own coded separator (a cross-build donor
                # whose inline separator differs from this build's, e.g. "fine@fine" where node ran THIS build and
                # gave "^"): split on the donor's separator and re-join with node's. Without this the value falls
                # through to the foreign donor separator (ad106 shipped "fine@fine" vs the build's "fine^fine").
                # Guarded by the exact item-count match, so a value that merely contains a stray separator is left be.
                for joiner in sorted(set(CODED_SEP.findall(v))):
                    if len(v.split(joiner)) - 1 == len(nv):
                        out.setdefault('fromNodeSep', []).append(n)
                        return nv[0].join(v.split(joiner))
            if m[n][1] < WEAK_MATCH and node_answered(nv) and form(v) != form(nv):
                # a weak pairing that node contradicts (cf80, 10-29): the build has tests no donor has, and the
                # assignment hands each of them some leftover donor signal ("000" where node sends a six-code
                # list). node's answer is the script's own; a navigator hash in it is node's navigator, so the
                # donor's hash stands in.
                out['overruled'].append(n)
                if isinstance(nv, str) and NAV_HASH.match(nv):
                    return next((x for x in dsig.values() if isinstance(x, str) and NAV_HASH.match(x)), nv)
                return nv
            if m[n][1] < WEAK_MATCH and isinstance(v, (list, dict)) and node_errored(nv):
                # A weak pairing handed this signal a donor ARRAY/OBJECT (the [code, test, navigator-hash] form,
                # 66e9), and node RAN it but errored ("e"/"n"), so its shape is unconfirmed. An array landing on a
                # signal the build sends plain is the 1b03/yo437 case, and the edge 503s a mis-shaped body
                # (check_shapes). A weak, node-unconfirmed complex value is not trusted: fall back to the
                # navigator hash it carries — the plain form the nav-hash signal takes, the same value a donor
                # pool without this stray array produces for it. No hash to fall back on: leave it to check_shapes.
                hashes = [x for x in (v.values() if isinstance(v, dict) else v) if isinstance(x, str) and NAV_HASH.match(x)]
                if hashes:
                    out['overruled'].append(n)
                    return hashes[0]
            return v
        sig = collections.OrderedDict()
        for n in sorted(x for x in names if x != roles['chain2']) + [roles['chain2']]:
            sig[n] = value(n)
        check_shapes(sig, node)
        t = collections.OrderedDict([('ver', ver), ('signals', sig)])
        for k, v in dbase.items():
            if k not in ('ver', 'signals'):
                t[k] = v
        out['bases'][host] = json.dumps(t, separators=(',', ':'), ensure_ascii=False)
    return out


# Tests whose answer is one of the build's own codes and comes out in node as in Chrome, so the donor (another build,
# other codes) is no source for them (f2b6, 10-27). The stack test answers <code><sep><the automation words found in
# new Error().stack>: node's stack shows "anonymous" (the script runs in a vm context), a page's shows none, so
# Chrome's answer is node's cut before the first word (the older "true|<words>" form cuts to the donor's "true|"). The
# console test answers `flag.toString() ? A : B`, always A (a string is truthy), whatever the browser does.
STACK_WORDS = 'puppeteer,playwright,evaluate,anonymous,headless,Script.runInContext,Object.eval,at eval,processTicksAndRejections,webdriver,runInNewContext,__playwright_evaluation_script__,puppeteer_evaluation_script'


NAV_HASH = re.compile(r'^[0-9a-f]{8}-\d+$')  # the navigator-properties hash: "5fe01643-84" (hash-count)

# The 11-12 build family builds each LIST signal INLINE from this build's own codes joined by a per-signal
# separator (^ $ ! # % & @ |), instead of defining separators once as global constants — so restyle/recode cannot
# code a cross-build donor's plain value, and the signal comes out plain (the `encoding` class of `sbsd diffref`).
# node ran THIS build, so its answer already has the build's codes AND the inline separator: a node answer that
# carries a separator is preferred over the donor. CODED_SEP matches such an answer; HAS_ALNUM drops a bare
# separator node produced with no payload (a device list node could not read, e.g. mediaDevices), which stays with
# the donor rather than becoming empty. Requiring the separator keeps single-value signals (no separator) on the
# donor/recode path, where node's differently-shaped scalar is not an improvement.
CODED_SEP = re.compile(r'[\^$!#%&@]')
HAS_ALNUM = re.compile(r'[0-9A-Za-z]')

# A donor pairing below this similarity is a guess (sbsdcrossval.match pairs every signal, however unalike); on the
# builds of 10-19..28 every right pairing of a test scored above it, the leftovers of cf80's new tests below it.
WEAK_MATCH = 0.3


def node_answered(v):
    """node's run gave a real answer: not an error ("e"), a not-run marker ("n"), empty or missing"""
    # "<hash>-0": node's Object.prototype enumeration, where our own hook leaks (N4) and Chrome answers a code
    return isinstance(v, str) and v not in ('', 'e', 'n', 'NaN', 'undefined') and not re.match(r'^[0-9a-f]{8}-0$', v)


def node_errored(v):
    """node RAN the signal and could not produce a value: the "e"/"n"/NaN/undefined markers, or the Object.proto
    leak "<hash>-0". Distinct from missing/empty (no run) and from a real answer — so a shape read off it is
    meaningless, which is why a weak donor pairing is not trusted to give it a complex value (see value())."""
    return isinstance(v, str) and (v in ('e', 'n', 'NaN', 'undefined') or re.match(r'^[0-9a-f]{8}-0$', v) is not None)


def form(v):
    """a value's shape: its letters and digits folded ("T2^T2" -> "x^x", "000" -> "x")"""
    if not isinstance(v, str):
        return type(v).__name__
    return re.sub(r'[0-9A-Za-z.]+', 'x', v)


def stack_cut(v):
    cuts = [v.find(w) for w in STACK_WORDS.split(',') if w in v]
    return v[:min(cuts)] if cuts else v


def node_tests(d, node, skip):
    """{name: Chrome's value} for the build-coded tests above, from node's run (node.json)"""
    if not node:
        return {}
    flat = {}
    for k, v in node.items():
        flat[k] = v
        if isinstance(v, dict):  # a nested signal's parts
            flat.update(v)
    out = {}
    items = list(d.get('direct', [])) + [x for g in d.get('pairs', []) for x in g['items']]
    for x in items:
        n, f = x['name'], set(x['features'])
        if n in skip or n not in flat:
            continue
        v = flat[n]
        if isinstance(v, list) and STACK_WORDS in f and all(isinstance(e, str) for e in v):
            # the array form (d7b9, 66e9): [navigator hash, stack test, console test]. The hash is the browser's, so
            # build_template puts the donor's in (NAV_HASH); the tests are node's, the stack one cut as below.
            out[n] = [e if NAV_HASH.match(e) else stack_cut(e) for e in v]
            continue
        if not isinstance(v, str):
            continue
        if STACK_WORDS in f:
            out[n] = stack_cut(v)
        elif {'Proxy', 'ownKeys', 'groupEnd'} <= f and v not in ('true', 'false'):
            # the older form answers the flag itself ("false" in Chrome, the donor's): only the coded form is node's
            out[n] = v
    return out


class Encoding:
    """A build's device-value encoders (sbsdstatic.js valueEncoders, 10-27): its page and its worker each send the
    device data they collect with every character shifted in a 68-letter alphabet ("Win32" -> "Vhm21"), each at its
    own shift. Which encoder wrote a signal follows from the variable its expression starts with (`NYI["data"]["pl"]`
    page, `jmI["data"]["pl"]` worker). A build without them (every donor before d7b9) encodes nothing."""

    def __init__(self, d):
        e = d.get('encoders') or {}
        self.maps = {k: dict(zip(v['from'], v['to'])) for k, v in e.items() if k in ('page', 'worker')}
        self.unmaps = {k: {b: a for a, b in mp.items()} for k, mp in self.maps.items()}
        self.root = {v: src for src, vs in (e.get('roots') or {}).items() for v in vs}
        items = d.get('direct', []) + [i for g in d.get('pairs', []) for i in g['items']]
        self.expr = {x['name']: x['expr'] for x in items}
        self.features = {}  # every write site's, in order (a signal is often written twice: its answer, and "e")
        for x in items:
            self.features.setdefault(x['name'], []).extend(x['features'])
        self.seen = bool(e)
        # what this build joins lists with where a plain build used "," ";" "|" (they change per build)
        self.separators = dict(NEW_SEP, **(e.get('separators') or {}))

    def partial(self):
        """what is missing when the build encodes but not every part was read ('' when complete or not encoding)"""
        if not self.seen:
            return ''
        miss = [k for k in ('page', 'worker') if k not in self.maps] + ([] if self.root else ['which signals each encoder writes'])
        return ', '.join('no %s encoder' % k if k in ('page', 'worker') else k for k in miss)

    def source(self, n):
        mm = re.match(r'([\w$]+)\[', self.expr.get(n, ''))
        return self.root.get(mm.group(1)) if mm else None

    def _apply(self, n, v, maps):
        mp = maps.get(self.source(n))
        if mp is None or v is None:
            return v
        s = v if isinstance(v, str) else json.dumps(v, separators=(',', ':'), ensure_ascii=False)
        return ''.join(mp.get(c, c) for c in s)

    def encode(self, n, v):
        return self._apply(n, v, self.maps)

    def decode(self, n, v):
        return self._apply(n, v, self.unmaps)


# The same builds answer their tests in codes, not words (3720: pdfViewerEnabled ? "1V" : "4Q", where a plain build
# sends "true"), and join a list with other characters where a plain build used ",", ";" or "|" (3720: & $ %, 38e7:
# ^ $ !; read per build by sbsdstatic.js, encoders.separators). The codes are the literals the test concatenates, in
# its source order (the true answer first); a list's separator is one the test itself uses.
NEW_SEP = {'|': '%', ';': '$', ',': '&'}  # 3720's, when a static read has none
# 1V, 8k, q4 (3720), 2UIU, U5Tx (d0e6: four characters), zL0c, 70cf (cf80): a letter AND a digit in each (a status
# "260" is no code, nor is a method name the test concatenates, "join" in cf80's)
CODE = re.compile(r'^(?=.*[A-Za-z])(?=.*[0-9])[0-9A-Za-z]{2,4}$')
TRUTH = {'true': True, '1': True, 'false': False, '0': False}


def codes_of(features):
    out = []
    for i in range(2, len(features)):
        if features[i - 2] == '' and features[i - 1] == 'concat' and CODE.match(features[i]) and features[i] not in out:
            out.append(features[i])
    return out


def restyle(v, features, node_v, seps=None):
    """a plain build's test answer v in the codes and separators (seps: old -> new) of the build the features are
    from"""
    if not isinstance(v, str):
        return v
    seps = seps or NEW_SEP
    used = set(features) | (set(node_v) if isinstance(node_v, str) else set())
    parts, sep = [v], None
    for old in ('|', ';', ','):
        if old in v and seps[old] in used:
            parts, sep = v.split(old), seps[old]
            break
    codes = codes_of(features)
    if all(p in TRUTH for p in parts):
        if len(codes) == 2 * len(parts):  # one true/false pair per answer
            parts = [codes[2 * i] if TRUTH[p] else codes[2 * i + 1] for i, p in enumerate(parts)]
        elif isinstance(node_v, str) and node_v:
            # a lookup table of codes (cx(18) in 3720: a type -> one of 7 codes): node's answer is at least one of
            # them, where the donor's "1" is none
            ns = node_v.split(sep) if sep else [node_v]
            if len(ns) == len(parts) and all(CODE.match(x) for x in ns):
                return node_v
    return sep.join(parts) if sep else parts[0]


def recode(v, dfeat, nfeat, dseps, nseps):
    """an encoding donor's test answer v in the new build's codes and separators (10-30: the 126-signal builds have
    real bodies only from encoding builds). A code is replaced by the new build's code at the same position in the
    test's source (codes_of), a separator by the new build's for the same plain one; anything else is kept."""
    if not isinstance(v, str) or '://' in v or ' ' in v:
        return v
    dcodes, ncodes = codes_of(dfeat), codes_of(nfeat)
    sep = {dseps[k]: nseps[k] for k in dseps if k in nseps}
    if not any(c in v for c in sep) and v not in dcodes:
        return v
    out, tok = [], ''
    def flush():
        if tok in dcodes and dcodes.index(tok) < len(ncodes):
            out.append(ncodes[dcodes.index(tok)])
        else:
            out.append(tok)
    for ch in v:
        if ch in sep:
            flush()
            tok = ''
            out.append(sep[ch])
        else:
            tok += ch
    flush()
    return ''.join(out)


def check_shapes(sig, node):
    """refuse a template whose signal is another kind of value than the script's own (node's) for it: the edge does
    not refuse such a body, the site answers it with a 503 page (66e9, 10-27: an array test sent as a string)"""
    kind = lambda v: 'array' if isinstance(v, list) else 'object' if isinstance(v, dict) else 'scalar'
    bad = ['%s (%s, node: %s)' % (n, kind(v), kind(node[n])) for n, v in sig.items()
           if node and node.get(n) is not None and v is not None and kind(v) != kind(node[n])]
    if bad:
        raise ValueError('template signals of another shape than the script sends: %s' % ', '.join(bad))


def nested_signals(d):
    """{outer: [inner names in order]} for the pair items whose value is another pair list: `cW(1, ["EU227", …])`"""
    groups = {tuple(x['name'] for x in g['items']) for g in d.get('pairs', [])}
    out = {}
    for g in d.get('pairs', []):
        for x in g['items']:
            parts = tuple(re.findall(r'"(%s\d{3})"' % re.escape(d['prefix']), x['expr']))
            if parts and parts in groups:
                out[x['name']] = list(parts)
    return out


def where(d, n):
    """what the static read knows of a signal the donor match missed: its write site, or why it has none"""
    for x in d.get('direct', []):
        if x['name'] == n:
            return '(direct: %s)' % x['expr'][:60]
    for g in d.get('pairs', []):
        for x in g['items']:
            if x['name'] == n:
                return '(pair %s: no donor signal reads the same)' % x['expr'][:60]
    for a in d.get('arrDebug', []):
        if '"%s"' % n in a:
            return '(in a name array the reader dropped: its other names did not decode, a decoder trap ran?)'
    return '(no write site found)'


def xv_roles(d):
    """the VM-program signals by role (as sbsdcrossval.match does)"""
    ps = d['programs']
    one = [p for p in ps if len(p['names']) == 1][0]['names'][0]
    four = sorted([p for p in ps if len(p['names']) == 4], key=lambda p: p['len'])
    r = {'count': one, 'chain2': four[1]['names'][0]}
    r['ver'], r['cv'], r['cd'], r['cgs'] = four[0]['names']
    return r


def plain_values(base):
    """a template of a build that sends its values plain: its user agent reads as one (an encoding build sends
    "Lnyhkk'/4[9 …" where a plain one sends "Mozilla/5.0 …")"""
    return any(isinstance(v, str) and v.startswith('Mozilla/5.0') for v in base['signals'].values())


def signal_count(static_path):
    try:
        d = json.load(open(static_path, encoding='utf-8'))
    except (OSError, ValueError):
        return 0
    return len(set(d.get('names', [])) | {n for p in d.get('programs', []) for n in p['names']})


def pick_donor(store, statics, host, exclude=(), want=0, encodes=None):
    """the stored real template closest to the new build: the same number of signals first (one generation of the
    script: 114/115 until 10-28, 126 since 10-29 — a donor of another generation leaves tests unpaired), then one that
    encodes as the new build does (an encoding donor's codes and separators map position for position, recode; a plain
    one goes through restyle), then the most pages, then the most recent. want = the new build's signal count,
    encodes = whether it encodes (None, 0: no preference; then plain donors first, as before 10-30)."""
    def key(bid):
        e = store[bid]
        plain = plain_values(donor_base(e, host))
        same = bool(want) and signal_count(statics[bid]) == want
        kind = plain if encodes is None else (plain != encodes)
        return (same, kind, len(e.get('bases') or {}), e.get('learnedAt', ''))
    best = None
    for bid, e in store.items():
        if bid in exclude or bid not in statics:
            continue
        if e.get('from', '').startswith('static'):
            continue  # a template built here is not a real device's
        if bid in BAD_DONORS:
            continue
        if donor_base(e, host) is None:
            continue
        if not plain_values(donor_base(e, host)) and not Encoding(json.load(open(statics[bid], encoding='utf-8'))).seen:
            continue  # an encoding build's body whose static read found no encoders cannot be decoded
        if best is None or key(bid) > key(best):
            best = bid
    return best


def donor_statics(d):
    """{build: its static read}: <d>/<build>.json, else the read the server kept when it met the build
    (<d>/learned/<build>/static.json). A build pushed as `learn` before the donor cache existed (10-30: the six
    126-signal references) has only the latter, and without it the donor fell back to a 118-signal build whose array
    test landed on a scalar signal (1b03: yo437)."""
    out = {os.path.basename(os.path.dirname(p)): p for p in glob.glob(os.path.join(d, 'learned', '*', 'static.json'))}
    out.update({os.path.basename(p)[:-5]: p for p in glob.glob(os.path.join(d, '*.json'))})
    return out


def cmd_build(a):
    store = json.load(open(a.store, encoding='utf-8'))
    statics = donor_statics(a.donors)
    hosts = a.host.split(',')
    nd = json.load(open(a.static, encoding='utf-8'))
    donor = a.donor or pick_donor(store, statics, hosts[0], exclude=set(a.exclude or []),
                                  want=signal_count(a.static), encodes=Encoding(nd).seen)
    if not donor:
        raise SystemExit('no donor build with a static read and a template for %s' % hosts[0])
    if a.all_hosts:
        # every page the donor has a template for, the requested one first
        hosts += [h for h in (store[donor].get('bases') or {}) if h not in hosts]
    ref = sbsdrot.Build('ref', vm=a.refvm, st=statics.get(sbsdrot.REF) or a.static)
    node = json.load(open(a.node, encoding='utf-8')) if a.node else None
    out = build_template(a.static, a.vm, a.ver, hosts, donor, statics[donor], store, ref, node)
    js = json.dumps(out, ensure_ascii=False)
    if a.out:
        open(a.out, 'w', encoding='utf-8').write(js)
    else:
        sys.stdout.write(js + '\n')


# device: values that differ between real devices of the same browser (bypass's bodies draw them per session)
DEVICE = re.compile(r'^(ANGLE \(|Google Inc\. \(|[0-9a-f]{64}(-\d+-\d+)?$|\d{9,11},\d+,\d+,\d+$|\d{6}(\|\d{6})+$)')


def cmd_check(a):
    store = json.load(open(STORE))
    statics = {os.path.basename(p)[:-5]: p for p in glob.glob(os.path.join(a.donors, '*.json'))}
    ref = sbsdrot.Build('ref', vm=a.refvm, st=statics[sbsdrot.REF])
    tb = sorted(b for b in statics if b in store)
    loaded = {b: xv.load(statics[b]) for b in tb}
    tot = collections.Counter()
    diffcls = collections.Counter()
    ex = collections.defaultdict(list)
    for T in tb:
        e = store[T]
        # a signal is DEVICE-INDEPENDENT on a page when every other stored template (mapped onto T) has T's value
        maps = {X: xv.match(loaded[T], loaded[X]) for X in tb if X != T}
        for host, real in bases_of(e).items():
            h = host or 'www.zalando.pl'
            D = pick_donor(store, statics, h, exclude={T})
            out = build_template(statics[T], os.path.join(a.vms, T + '.json'), e['constants']['ver'], [h], D,
                                 statics[D], store, ref)
            got = json.loads(out['bases'][h])
            order = list(got['signals']) == list(real['signals'])
            n = eq = indep = bad = 0
            for k, rv in real['signals'].items():
                gv = got['signals'].get(k, '<missing>')
                others = []
                for X, mx in maps.items():
                    xb = donor_base(store[X], h)
                    if xb is not None and k in mx and mx[k][2]:
                        others.append(xb['signals'].get(mx[k][0]))
                constant = bool(others) and all(o == rv for o in others)
                n += 1
                eq += gv == rv
                if constant or k in out['rotating'].get(h, {}):
                    indep += 1
                    if gv != rv:
                        bad += 1
                        c = xv.cls(rv)
                        diffcls[c] += 1
                        ex[c].append('%s:%s real=%.40r got=%.40r' % (T[:4], k, rv, gv))
            tot['signals'] += n; tot['equal'] += eq; tot['independent'] += indep; tot['independent wrong'] += bad
            print('%s %-22s donor %s  equal %3d/%d  device-independent %3d, wrong %d  order %s' % (
                T[:12], h, D[:4], eq, n, indep, bad, 'ok' if order else 'DIFF'))
    print('\n', dict(tot))
    for c, k in diffcls.most_common():
        print(k, c, ex[c])


def main(argv=None):
    """Run one sbsdtemplate command. argv defaults to sys.argv[1:]; the warm worker (sbsdtemplateworker.py) passes
    an explicit list so one long-lived process serves many builds without paying python + numpy/scipy startup each
    time. Every path dispatched here takes its inputs from explicit file arguments and mutates no module state, so a
    worker call is identical to a fresh `python sbsdtemplate.py` spawn."""
    ap = argparse.ArgumentParser()
    sp = ap.add_subparsers(dest='cmd', required=True)
    b = sp.add_parser('build')
    b.add_argument('--static', required=True); b.add_argument('--vm', required=True)
    b.add_argument('--ver', required=True); b.add_argument('--host', required=True)
    b.add_argument('--donor'); b.add_argument('--exclude', action='append')
    b.add_argument('--donors', required=True); b.add_argument('--refvm', required=True); b.add_argument('--out')
    b.add_argument('--store', default=STORE); b.add_argument('--all-hosts', action='store_true')
    b.add_argument('--node', help="node's own signal values for this build (node.json), for rotating tests the emulator cannot run")
    c = sp.add_parser('check')
    c.add_argument('--donors', required=True); c.add_argument('--vms', required=True); c.add_argument('--refvm', required=True)
    a = ap.parse_args(argv)
    {'build': cmd_build, 'check': cmd_check}[a.cmd](a)


if __name__ == '__main__':
    main()
