# sbsdeval.py <rot.json> [profile.json]  — PLAN v5 S2b: compute a rotating VM test's value from its code.
#
# Runs a rotating function's canonical code (sbsdrot.py: opcodes in the reference build's numbering, 3ee9) on a
# small JS value model whose browser objects come from a device profile (browser + page only: these tests read
# navigator / document.location / window natives). Semantics per reference opcode, read off 3ee9's handlers:
#   22 s   push string             231 s  push variable ref       185 b  property ref (b=0: also the next call's this)
#   183 b  push byte               182 b  push bool               86 u   push u32         79  push ref(undefined)
#   150 b  assign / declare        38     arguments preamble      249 / 242  enter / leave block scope
#   9 u    jump                    151 b u  jump if !(peek|pop)   44 b u  jump if (peek|pop)
#   100 v u n  call: fn on top, then n (value, tag) pairs; v: push the result
#   62     a && b (literal: the second operand is not popped when the first is falsy)
#   211 !  76 typeof  54 ===  172 !==  193 +  209 *  229 %  243 >  …   36 END (return: pop)
# Binary handlers are `push(OP(pop(), pop()))`: the left operand is the TOP of the stack.
# Without a profile argument it checks every function in rot.json against its build's real template value.
import json, sys, re, ast, math

UNDEF = type('Undefined', (), {'__repr__': lambda s: 'undefined'})()


class JSObj:
    def __init__(self, props=None, tag='Object'):
        self.props = dict(props or {})
        self.tag = tag


class JSFunc:
    def __init__(self, name, impl=None):
        self.name, self.impl = name, impl

    def __call__(self, this, args):
        if self.impl is None:
            raise RuntimeError('call of ' + self.name)
        return self.impl(this, args)


def num_str(x):
    if isinstance(x, float):
        if math.isnan(x):
            return 'NaN'
        if math.isinf(x):
            return 'Infinity' if x > 0 else '-Infinity'
        if x == int(x) and abs(x) < 1e21:
            return str(int(x))
        return repr(x)
    return str(x)


def js_str(v):
    if v is UNDEF:
        return 'undefined'
    if v is None:
        return 'null'
    if isinstance(v, bool):
        return 'true' if v else 'false'
    if isinstance(v, (int, float)):
        return num_str(v)
    if isinstance(v, str):
        return v
    if isinstance(v, JSFunc):
        return 'function %s() { [native code] }' % v.name
    if isinstance(v, list):
        return ','.join('' if x is UNDEF or x is None else js_str(x) for x in v)
    if isinstance(v, JSObj):
        return '[object %s]' % v.tag
    raise TypeError(repr(v))


def js_num(v):
    if isinstance(v, bool):
        return int(v)
    if isinstance(v, (int, float)):
        return v
    if v is None:
        return 0
    if v is UNDEF:
        return float('nan')
    if isinstance(v, str):
        try:
            return int(v.strip() or '0')
        except ValueError:
            try:
                return float(v)
            except ValueError:
                return float('nan')
    return float('nan')


def truthy(v):
    if v is UNDEF or v is None or v is False:
        return False
    if isinstance(v, (int, float)) and not isinstance(v, bool):
        return not (v == 0 or (isinstance(v, float) and math.isnan(v)))
    if isinstance(v, str):
        return v != ''
    return True


def typeof(v):
    if v is UNDEF:
        return 'undefined'
    if isinstance(v, bool):
        return 'boolean'
    if isinstance(v, (int, float)):
        return 'number'
    if isinstance(v, str):
        return 'string'
    if isinstance(v, JSFunc):
        return 'function'
    return 'object'


def strict_eq(a, b):
    if typeof(a) != typeof(b) or (a is None) != (b is None):
        return False
    if isinstance(a, (JSObj, JSFunc, list)):
        return a is b
    return a == b


def loose_eq(a, b):
    if (a is None or a is UNDEF) and (b is None or b is UNDEF):
        return True
    if typeof(a) == typeof(b) and (a is None) == (b is None):
        return strict_eq(a, b)
    if a is None or a is UNDEF or b is None or b is UNDEF:
        return False
    if isinstance(a, (JSObj, JSFunc, list)) or isinstance(b, (JSObj, JSFunc, list)):
        return js_str(a) == js_str(b)
    return js_num(a) == js_num(b)


def js_add(a, b):
    if isinstance(a, (str, JSObj, JSFunc, list)) or isinstance(b, (str, JSObj, JSFunc, list)):
        return js_str(a) + js_str(b)
    r = js_num(a) + js_num(b)
    return r


def i32(x):
    x = js_num(x)
    if isinstance(x, float) and (math.isnan(x) or math.isinf(x)):
        return 0
    x = int(x) & 0xffffffff
    return x - (1 << 32) if x & 0x80000000 else x


BIN = {
    '+': js_add,
    '-': lambda a, b: js_num(a) - js_num(b),
    '*': lambda a, b: js_num(a) * js_num(b),
    '%': lambda a, b: math.fmod(js_num(a), js_num(b)) if js_num(b) != 0 else float('nan'),
    '/': lambda a, b: js_num(a) / js_num(b) if js_num(b) != 0 else float('nan'),
    '===': strict_eq, '!==': lambda a, b: not strict_eq(a, b),
    '==': loose_eq, '!=': lambda a, b: not loose_eq(a, b),
    '<': lambda a, b: js_num(a) < js_num(b), '>': lambda a, b: js_num(a) > js_num(b),
    '<=': lambda a, b: js_num(a) <= js_num(b), '>=': lambda a, b: js_num(a) >= js_num(b),
    '<<': lambda a, b: i32(i32(a) << (i32(b) & 31)), '|': lambda a, b: i32(i32(a) | i32(b)),
    '^': lambda a, b: i32(i32(a) ^ i32(b)), '&': lambda a, b: i32(i32(a) & i32(b)),
}


def norm(v):
    """ints for integral results of arithmetic (JS has one number type)"""
    if isinstance(v, float) and not math.isnan(v) and not math.isinf(v) and v == int(v):
        return int(v)
    return v


def get_prop(o, k):
    k = js_str(k) if not isinstance(k, str) else k
    if k == 'toString':
        return JSFunc('toString', lambda this, args: js_str(this))
    if isinstance(o, str):
        if k == 'length':
            return len(o)
        if k.isdigit():
            return o[int(k)] if int(k) < len(o) else UNDEF
        if k == 'indexOf':
            return JSFunc('indexOf', lambda this, a: this.find(js_str(a[0])))
        return UNDEF
    if isinstance(o, list):
        if k == 'length':
            return len(o)
        if k.isdigit():
            return o[int(k)] if int(k) < len(o) else UNDEF
        return UNDEF
    if isinstance(o, JSObj):
        return o.props.get(k, UNDEF)
    if isinstance(o, JSFunc):
        if k == 'name':
            return o.name
        return UNDEF
    if o is UNDEF or o is None:
        raise RuntimeError("TypeError: Cannot read properties of %s (reading '%s')" % (js_str(o), k))
    return UNDEF


class Ref:
    def __init__(self, get, set_):
        self.get, self.set = get, set_


def box(v):
    c = [v]
    return Ref(lambda: c[0], lambda x: c.__setitem__(0, x))


def params(code):
    """the names a rotating function's prologue binds from its arguments: after the frame and `arguments` setup
    (249, 38), each `push $n; 150` pops one argument into $n. Builds up to 10-21 took none; 05ae22d75150 (10-26) takes
    three."""
    names, i = [], 2
    while i + 1 < len(code) and code[i].startswith('22 $') and code[i + 1].split(' ', 1)[0] == '150':
        names.append(code[i].split(' ', 1)[1])
        i += 2
    return names


def uses_params(code):
    """whether the body reads any parameter after the prologue: then its value depends on what the script passes,
    which the emulator does not know"""
    names = set(params(code))
    return bool(names) and any(tok in names for line in code[2 + 2 * len(names):] for tok in line.split()[1:])


def run(code, pcs, glob):
    ins = {}
    for line, pc in zip(code, pcs):
        parts = line.split(' ', 1)
        op = int(parts[0])
        args = []
        if len(parts) > 1:
            for a in re.findall(r"@-?\d+|\$\d+|'(?:[^'\\]|\\.)*'|\"(?:[^\"\\]|\\.)*\"|-?\d+", parts[1]):
                if a[0] == '@':
                    args.append(('addr', int(a[1:])))
                elif a[0] == '$':
                    args.append(a)
                elif a[0] in '\'"':
                    args.append(ast.literal_eval(a))
                else:
                    args.append(int(a))
        ins[pc] = (op, args)
    order = sorted(ins)
    nxt = {pc: (order[i + 1] if i + 1 < len(order) else None) for i, pc in enumerate(order)}
    # the caller pushes the arguments, then their count; the prologue pops one per parameter. The body reads none
    # (sbsdtemplate checks uses_params first), so undefined stands in for each. No parameters: the stack is [0], as ever.
    n = len(params(code))
    stack = [box(UNDEF) for _ in range(n)] + [n]
    frames = [{}]
    st = {'this': UNDEF}

    def deref(x):
        return x.get() if isinstance(x, Ref) else x

    def EU(peek=0):
        return deref(stack[-1] if peek else stack.pop())

    def lookup(name):
        for f in reversed(frames):
            if name in f:
                return Ref(lambda f=f: f[name], lambda v, f=f: f.__setitem__(name, v))
        return Ref(lambda: get_prop(glob, name) if name in glob.props else _unbound(name),
                   lambda v: glob.props.__setitem__(name, v))

    def _unbound(name):
        raise RuntimeError('ReferenceError: %s is not defined' % name)

    def go(pc):
        while pc is not None:
            op, a = ins[pc]
            n = nxt[pc]
            if op == 36:
                return
            elif op == 22:
                stack.append(a[0])
            elif op == 231:
                stack.append(lookup(a[0]))
            elif op == 183:
                stack.append(a[0])
            elif op == 182:
                stack.append(bool(a[0]))
            elif op == 86:
                stack.append(a[0][1] if isinstance(a[0], tuple) else a[0])
            elif op == 79:
                stack.append(box(UNDEF))
            elif op == 185:
                k = EU(); o = EU()
                stack.append(Ref(lambda o=o, k=k: get_prop(o, k), lambda v, o=o, k=k: o.props.__setitem__(js_str(k), v)))
                if a[0] == 0:
                    st['this'] = o
            elif op == 150:
                tgt = stack.pop(); v = EU()
                if isinstance(tgt, Ref):
                    tgt.set(v)
                    if a[0]:
                        stack.append(v)
                else:
                    frames[-1][tgt] = v
            elif op == 249:
                frames.append({})
            elif op == 242:
                frames.pop()
            elif op == 38:
                cnt = stack.pop()
                frames[-1]['arguments'] = [deref(stack[-1 - i]) for i in range(cnt)]
            elif op == 9:
                n = a[0][1]
            elif op == 151:
                if not truthy(EU(a[0])):
                    n = a[1][1]
            elif op == 44:
                if truthy(EU(a[0])):
                    n = a[1][1]
            elif op == 62:
                x = EU()
                stack.append(EU() if truthy(x) else x)
            elif op == 215:
                x = EU()
                stack.append(x if truthy(x) else EU())
            elif op == 211:
                stack.append(not truthy(EU()))
            elif op == 76:
                x = stack.pop()
                try:
                    x = deref(x)
                except RuntimeError:
                    x = UNDEF
                stack.append(typeof(x))
            elif op in OPS:
                x = EU(); y = EU()
                stack.append(norm(BIN[OPS[op]](x, y)))
            elif op == 100:
                vl, _, cnt = a
                f = EU()
                args = []
                for _ in range(cnt):
                    tag = stack.pop()
                    if tag == 0:
                        args.append(EU())
                    else:
                        args.extend(reversed(EU()))
                this, st['this'] = st['this'], UNDEF
                if not isinstance(f, JSFunc):
                    raise RuntimeError('TypeError: not a function: %r' % (f,))
                r = f(this, list(reversed(args)))
                if vl:
                    stack.append(box(r))
            elif op == 48:
                _ = a[0]
                t_, c_, f_ = stack.pop(), stack.pop(), stack.pop()
                try:
                    go(t_)
                except RuntimeError as e:
                    stack.append(box(str(e)))
                    go(c_)
                finally:
                    go(f_)
            else:
                raise NotImplementedError('opcode %d' % op)
            pc = n

    go(0)
    return EU()


# reference (3ee9) binary handlers: push(OP(top, second))
OPS = {54: '===', 172: '!==', 193: '+', 190: '-', 209: '*', 229: '%', 243: '>', 84: '<', 218: '>=', 177: '<=',
       65: '<<', 114: 'in', 9999: ''}
OPS.pop(114); OPS.pop(9999)

# SYNTHETIC opcodes (sentinel ids > 255, so they can never collide with a genuine reference instruction, which is
# a byte): the binary operators BIN implements but the reference build never used, so they have no reference opcode
# of their own. They exist ONLY as candidates for resolve_unmapped (sbsdtemplate) to pin a NEW build opcode akamai
# rotated in that maps to one of them — e.g. a division or a bitwise op the 3ee9 reference lacks. run() dispatches
# them through the same `op in OPS` binary path. Adding candidates is strictly conservative: an extra operator can
# only make a pin AMBIGUOUS (two ops reproduce node's one value -> refused), never make a wrong pin win. Division is
# non-commutative, so both operand orders are offered ('/r' = second/top); if both fit the test is refused.
BIN['/r'] = lambda a, b: js_num(b) / js_num(a) if js_num(a) != 0 else float('nan')
OPS.update({1001: '/', 1002: '/r', 1003: '==', 1004: '!=', 1005: '|', 1006: '^', 1007: '&'})


def native(name):
    return JSFunc(name, None)


def profile_globals(p):
    """window/document/navigator from a device profile dict (browser + page)"""
    loc = JSObj({'origin': p['origin'], 'host': p['host'], 'href': p.get('href', p['origin'] + '/'),
                 'hostname': p['host'], 'protocol': p['origin'].split(':')[0] + ':'}, 'Location')
    doc = JSObj({'location': loc, 'addEventListener': native('addEventListener')}, 'HTMLDocument')
    brands = [JSObj({'brand': b, 'version': v}) for b, v in p['brands']]
    uad = JSObj({'brands': brands, 'mobile': False, 'platform': p.get('platform', 'Windows')}, 'NavigatorUAData')
    plugins = JSObj({'length': p['plugins']}, 'PluginArray')
    nav = JSObj({'userAgent': p['userAgent'], 'appCodeName': 'Mozilla', 'productSub': p.get('productSub', '20030107'),
                 'plugins': plugins, 'userAgentData': uad, 'languages': p['languages'], 'language': p['languages'][0]},
                'Navigator')

    def btoa(this, a):
        import base64
        return base64.b64encode(js_str(a[0]).encode('latin1')).decode()
    g = JSObj({'document': doc, 'navigator': nav, 'location': loc, 'btoa': JSFunc('btoa', btoa)}, 'Window')
    g.props['window'] = g
    return g


CHROME = {
    'userAgent': 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36',
    'brands': [('Chromium', '154'), ('Google Chrome', '154'), ('Not A(Brand', '99')],
    'plugins': 5, 'languages': ['pl-PL', 'pl', 'en-US', 'en'],
}


def page(url):
    m = re.match(r'(https?://([^/?#]+))', url)
    return {'origin': m.group(1), 'host': m.group(2)}


def main():
    g = json.load(open(sys.argv[1]))
    store = json.load(open('sbsd_builds.json'))
    if len(sys.argv) > 2:
        prof = json.load(open(sys.argv[2]))
        for h, rows in g.items():
            r = rows[0]
            try:
                v = js_str(run(r['code'], r['pcs'], profile_globals(prof)))
            except Exception as e:
                v = 'ERROR %s' % e
            print(h, v, ' '.join(x['build'][:4] + ':' + x['signal'] for x in rows))
        return
    ok = bad = 0
    for h, rows in sorted(g.items()):
        for r in rows:
            b = store.get(r['build'])
            if not b:
                continue
            bases = b.get('bases') or {}
            pages = {}
            if isinstance(bases, dict) and bases:
                for host, base in bases.items():
                    pages['https://' + host] = json.loads(base)['signals'].get(r['signal'])
            else:
                try:
                    url = page(open('captures/sbsd/builds/%s.url' % r['build']).read().strip())['origin']
                except OSError:
                    url = 'https://www.zalando.pl'
                pages[url] = r['value']
            for url, real in pages.items():
                prof = dict(CHROME, **page(url))
                try:
                    v = js_str(run(r['code'], r['pcs'], profile_globals(prof)))
                except Exception as e:
                    v = 'ERROR %s' % e
                same = v == real
                ok += same; bad += not same
                print('%s %s %-22s %-28s real %-12s computed %-12s %s' % (h, r['build'][:4], r['signal'], url[8:], json.dumps(real), json.dumps(v), '' if same else '<-- DIFF'))
    print('\n%d agree, %d differ' % (ok, bad))


if __name__ == '__main__':
    main()
