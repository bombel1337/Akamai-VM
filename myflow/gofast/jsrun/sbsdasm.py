# sbsdasm.py — PLAN v5 S2a: disassemble a build's SBSD VM programs with that build's OWN handler table.
#
# Input: the dump `jsrun/sbsdvm.js` writes ({opcodes: {byte: handler source}, symbols: {name: {val, …}}}).
# The handlers name their operand readers through per-build closure symbols (`this[mf]()`), whose numeric values
# are the readers' handler keys. So each opcode's operand layout is read off its own source:
#   readByte  `return this[A][this[B][X.V]++]`           1 byte
#   readU32   four readByte calls                         4 bytes, big endian
#   readStr   readByte×2 = length, then that many bytes   (String.fromCharCode)
#   readF64   readByte in a loop that pads to binary      8 bytes
# An opcode's operands are the reader calls in its source, in order. Nothing here is a value of the build: only its
# code. Usage as a module (Asm(dump).disasm(bytes)) or `python sbsdasm.py <vm.json> [prog-index]` to print.
import json, re, sys, base64

CALL = re.compile(r'([\w$]+)\[([\w$]+)\]\(\)')


class Asm:
    def __init__(self, dump):
        self.ops = {int(k): v for k, v in dump['opcodes'].items()}
        self.sym = {}
        self.symfull = dump['symbols']
        for k, v in dump['symbols'].items():
            val = v.get('val')
            if isinstance(val, (int, float)) and not isinstance(val, bool) and val == int(val):
                self.sym[k] = int(val)
        rb = [k for k, s in self.ops.items() if re.fullmatch(r'function\(\)\{return this\[[\w$]+\]\[this\[[\w$]+\]\[[\w$]+\.\w+\]\+\+\];\}', s)]
        if len(rb) != 1:
            raise ValueError('readByte handler: %r' % rb)
        self.readers = {rb[0]: 'b'}
        for k, s in self.ops.items():
            if k in self.readers or not s.startswith('function(){'):
                continue
            n = sum(1 for m in CALL.finditer(s) if self.sym.get(m.group(2)) == rb[0])
            if not n or '.push(' in s:
                continue
            if 'fromCharCode' in s:
                self.readers[k] = 's'
            elif 'padStart' in s:
                self.readers[k] = 'f'
            elif n == 4 and s.startswith('function(){var') and s.rstrip('}').rstrip(';').split(';')[-1].startswith('return'):
                self.readers[k] = 'u'
        # the run loop `var X=this[rb]();while(ne(X,R.n)){this[X](this);…}`: R.n is the END opcode, which has no
        # handler (it returns from the current body); the loop itself is not an opcode
        self.end, self.run = None, None
        for k, s in self.ops.items():
            m = re.search(r'while\([\w$]+\([\w$]+,([\w$]+)\.(\w+)\)\)\{this\[[\w$]+\]\(this\)', s)
            if m:
                self.run = k
                self.end = (dump['symbols'].get(m.group(1), {}).get('props') or {}).get(m.group(2))
        if self.end is None:
            raise ValueError('run loop / END opcode not found')
        # opcodes: argument-less handlers that are not readers; operand layout from their reader calls
        self.layout = {self.end: ''}
        for k, s in self.ops.items():
            if k in self.readers or k == self.run or not s.startswith('function(){'):
                continue
            lay = ''
            for m in CALL.finditer(s):
                r = self.readers.get(self.sym.get(m.group(2)))
                if r:
                    lay += r
            self.layout[k] = lay

    TOK = re.compile(r'[A-Za-z_$][\w$]*|\d+(?:\.\d+)?|\.\.\.|[^\s\w$]')
    OPFN = re.compile(r'function [\w$]+\(([\w$]+)(?:,([\w$]+))?\)\{return (.+);\}')

    def sig(self, k, depth=2):
        """A build-independent signature of handler k: per-build names replaced by what they stand for —
        helpers `function(a,b){return a OP b;}` by OP, `this[X]` by the reader kind / the referenced handler's own
        signature (depth-limited) / D for data slots, small constants by value, everything else by x."""
        memo = self.__dict__.setdefault('_sig', {})
        if (k, depth) in memo:
            return memo[(k, depth)]
        toks = self.TOK.findall(self.ops.get(k, ''))
        out, prev = [], ''
        for i, t in enumerate(toks):
            if prev == '.' or not re.match(r'[A-Za-z_$]', t) or t in ('function', 'return', 'var', 'let', 'this', 'for',
                    'while', 'if', 'else', 'switch', 'case', 'break', 'typeof', 'new', 'try', 'catch', 'finally',
                    'throw', 'of', 'in', 'default', 'undefined', 'Object', 'Error', 'Proxy', 'String', 'atob',
                    'parseInt', 'get', 'set', 'Math'):
                out.append(t)
            else:
                s = self.symfull.get(t)
                if s and s.get('fn'):
                    m = self.OPFN.fullmatch(s['fn'])
                    if m:
                        e = m.group(3).replace(m.group(1), 'A')
                        if m.group(2):
                            e = e.replace(m.group(2), 'B')
                        out.append('`' + e.replace(' ', '_') + '`')
                    else:
                        out.append('fn')
                elif t in self.sym:
                    v = self.sym[t]
                    inbr = prev == '[' and i >= 2 and toks[i - 2] == 'this'
                    if inbr and v in self.readers:
                        out.append('R' + self.readers[v])
                    elif inbr and v in self.ops:
                        out.append('H(' + (self.sig(v, depth - 1) if depth > 0 else '') + ')')
                    elif inbr:
                        out.append('D')
                    else:
                        out.append(str(v))
                else:
                    out.append('x')
            prev = t
        r = ' '.join(out)
        memo[(k, depth)] = r
        return r

    PUREOP = re.compile(r'`(!A|-A|A(\+|-|\*|/|%|<<|>>>?|<=?|>=?|===?|!==?|&|\||\^|_in_|_instanceof_)B)`')
    KEEP = {'push', 'pop', 'typeof', 'new', 'try', 'catch', 'finally', 'while', 'switch', 'for', 'function', 'throw',
            'Proxy', 'get', 'set', 'length', 'reverse', 'defineProperty', 'apply', 'call', '...', 'Rb', 'Ru', 'Rs',
            'Rf', 'D', '=', '?', '++', 'H()', '&&', '||'}

    def cls(self, k):
        """A coarse, build-independent class of handler k: its operand layout and the skeleton of its own source
        (pure operators of its helper calls, stack/reader/handler uses, control keywords). Locals, constants and
        the string-decoder calls (whose arguments change per build) are dropped."""
        s = self.sig(k, 0).replace('+ +', '++').replace('H( )', 'H()')
        out = [self.layout.get(k, '')]
        for t in re.findall(r'`[^`]*`|H\(\)|\S+', s):
            if t.startswith('`'):
                if self.PUREOP.fullmatch(t):
                    out.append(t)
            elif t in self.KEEP:
                out.append(t)
        # runs of the same token collapse: `true` is written `!![]`, `!!{}` or `!0` depending on the build
        return ' '.join(t for i, t in enumerate(out) if i == 0 or t != out[i - 1] or t != '`!A`')

    def disasm(self, b, start=0, end=None):
        """Linear sweep: [(pc, op, [operands], raw bytes)]. Stops (raises) on an unknown opcode."""
        end = len(b) if end is None else end
        out, pc = [], start
        while pc < end:
            op = b[pc]
            if op not in self.layout:
                raise ValueError('unknown opcode %d at %d' % (op, pc))
            p, args = pc + 1, []
            for r in self.layout[op]:
                if r == 'b':
                    args.append(b[p]); p += 1
                elif r == 'u':
                    args.append(int.from_bytes(b[p:p + 4], 'big')); p += 4
                elif r == 'f':
                    args.append(b[p:p + 8].hex()); p += 8
                elif r == 's':
                    L = (b[p] << 8) | b[p + 1]
                    args.append(b[p + 2:p + 2 + L].decode('latin1')); p += 2 + L
            out.append((pc, op, args, b[pc:p]))
            pc = p
        return out


if __name__ == '__main__':
    d = json.load(open(sys.argv[1]))
    a = Asm(d)
    print('readers', a.readers)
    print('layouts', {k: v for k, v in sorted(a.layout.items()) if v})
    idx = [int(sys.argv[2])] if len(sys.argv) > 2 else range(len(d['progs']))
    for i in idx:
        b = base64.b64decode(d['progs'][i])
        try:
            ins = a.disasm(b)
            print('prog', i, len(b), 'bytes,', len(ins), 'instructions OK')
            if len(idx) == 1:
                for pc, op, args, _ in ins:
                    print('%5d  %3d  %s' % (pc, op, args))
        except ValueError as e:
            print('prog', i, len(b), 'bytes: FAIL', e)
