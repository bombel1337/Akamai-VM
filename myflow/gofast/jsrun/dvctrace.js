// Run the captured akam source through akrun (instrumented to expose the VM) to dump the matched opcode
// table. Then we can lift the 140 captured programs (login_progs.json) with matched opcodes.
const { spawnSync } = require('child_process');
const fs = require('fs');
const SCRIPT = process.env.AKS || 'login_akam_src.js';
const r = spawnSync('node', ['akrun.js', SCRIPT], { cwd: __dirname, encoding: 'utf8', maxBuffer: 3e8 });
const stderr = (r.stderr || '') + (r.stdout || '');
console.log('akrun exit:', r.status, 'signal:', r.signal);
// akrun writes to stderr; grab the VM-DUMP + evalErr lines
const lines = String(stderr).split('\n').filter(l => /VM DUMP|evalErr=|__VM|PROGS|bmak=/.test(l));
lines.forEach(l => console.log(l));
try {
  const d = JSON.parse(fs.readFileSync('_dvc_corpus/vm_dump.json', 'utf8'));
  console.log('=> vm_dump.json: opcodes=' + Object.keys(d.opcodes).length + ' slots=' + Object.keys(d.symbols).length);
} catch (e) { console.log('=> no vm_dump.json (' + e.message + ')'); }
