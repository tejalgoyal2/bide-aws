// Deep-compare two scoreboard summaries; print every differing path.
import fs from 'node:fs';
const [a, b] = process.argv.slice(2).map((f) => JSON.parse(fs.readFileSync(f, 'utf8')));
const diffs = [];
function walk(x, y, path) {
  if (path === '.generated') return;
  if (typeof x !== typeof y || Array.isArray(x) !== Array.isArray(y) || (x === null) !== (y === null)) {
    diffs.push(`${path}: ${JSON.stringify(x)} vs ${JSON.stringify(y)}`);
    return;
  }
  if (x && typeof x === 'object') {
    const keys = new Set([...Object.keys(x), ...Object.keys(y)]);
    for (const k of keys) walk(x[k], y[k], `${path}.${k}`);
    return;
  }
  if (!Object.is(x, y) && !(x === 0 && y === 0)) diffs.push(`${path}: ${JSON.stringify(x)} vs ${JSON.stringify(y)}`);
}
walk(a, b, '');
let leaves = 0;
(function count(x) { if (x && typeof x === 'object') Object.values(x).forEach(count); else leaves++; })(a);
if (diffs.length) {
  console.log(`${diffs.length} of ${leaves} fields differ:`);
  for (const d of diffs.slice(0, 40)) console.log('  ' + d);
  process.exit(1);
}
console.log(`identical: all ${leaves} fields match (ignoring .generated)`);
