# sbsdops.py — PLAN v5 S2: a build-independent identity for every SBSD VM opcode.
#
# Input: the dump `jsrun/sbsdvm.js` writes for a build ({opcodes: {byte: handler source}, symbols: {name: {val, fn, …}}}).
# Each handler's source names closure symbols that are renamed per build (`this[VX].push(E(this[EU](),this[EU]()))`).
# canon() rewrites a handler into a form without per-build names:
#   - `this[X]` where X's value is another handler's byte -> that handler's canonical form (readers, pop, …), inlined
#   - `this[X]` for the data slots -> STK (the array most pushed to), BYTES/REGS (from the read-byte handler), D
#   - free helper functions -> their operator when they are `function(a,b){return a OP b;}`, else their own canon
#   - numeric constants -> their value; local names -> v1, v2, … in order of appearance
# Two builds' handlers with the same canonical form do the same thing, so a program can be rewritten into canonical
# opcodes and compared across builds (S2a), or lifted with one table for all builds (S2b).
import json, re, sys, hashlib

KW = set('''function return var let const if else for while do switch case default break continue new typeof
this throw try catch finally in of instanceof void delete true false null undefined get set arguments Object Error
String parseInt Proxy atob Math Array JSON Number Boolean Symbol Reflect toString push pop length apply call
reverse slice indexOf padStart fromCharCode charCodeAt getOwnPropertyDescriptor defineProperty configurable
enumerable writable value'''.split())

TOK = re.compile(r'[A-Za-z_$][\w$]*|\d+(?:\.\d+)?|\.\.\.|[^\s\w$]')


class Build:
    def __init__(self, dump):
        self.ops = {int(k): v for k, v in dump['opcodes'].items()}
        self.sym = dump['symbols']
        self.num = {}
        for k, v in self.sym.items():
            val = v.get('val')
            if isinstance(val, (int, float)) and not isinstance(val, bool):
                self.num[k] = val
        # the stack: the slot most often pushed to
        cnt = {}
        for src in self.ops.values():
            for m in re.finditer(r'this\[([\w$]+)\]\.push', src):
                cnt[m.group(1)] = cnt.get(m.group(1), 0) + 1
        self.stack = max(cnt, key=cnt.get) if cnt else None
        # bytes / regs: from the read-byte handler `return this[A][this[B][Br.V]++]`
        self.bytes = self.regs = self.pcobj = None
        for src in self.ops.values():
            m = re.search(r'return this\[([\w$]+)\]\[this\[([\w$]+)\]\[([\w$]+)\.\w+\]\+\+\]', src)
            if m:
                self.bytes, self.regs, self.pcobj = m.