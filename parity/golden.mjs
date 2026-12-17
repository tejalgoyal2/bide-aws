// Writes testdata/golden.json: what bide's JavaScript returns for fixed inputs,
// so Go unit tests can check the port function by function.
// Usage: node parity/golden.mjs > testdata/golden.json
import fs from 'node:fs';
import { decodeVehicles, decodeTripUpdates } from './reference/shared/gtfsrt.js';
import { bideAt, plusAt, featuresAt, blendParams } from './reference/shared/model.js';

const root = new URL('../testdata/', import.meta.url);
let seed = 42;
const rand = () => ((seed = (seed * 1103515245 + 12345) % 2 ** 31) / 2 ** 31);

// Numbers that stress rounding: ties, near-ties, negatives, binary fractions.
const nums = [0.125, 0.375, 2.5, -2.5, 0.45, 1.005, 2.675, 0.049999999999999996, 1e-7, -0.0004, 123.456789, 80.25, 0.95, 1.0000000000000002];
for (let i = 0; i < 300; i++) nums.push((rand() - 0.5) * 2000 / (1 + Math.floor(rand() * 1000)));
const rounding = nums.map((x) => ({ x, round10: Math.round(x * 10) / 10, f2: +x.toFixed(2), f3: +x.toFixed(3), f4: +x.toFixed(4) }));

// TZ edges: the spring-forward and the 2026-11-01 switch to permanent UTC-7.
const TZ = 'America/Vancouver';
function tzOffset(t) {
  const p = Object.fromEntries(new Intl.DateTimeFormat('en-CA', { timeZone: TZ, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }).formatToParts(new Date(t)).map((x) => [x.type, x.value]));
  return Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute, +p.second) - t;
}
function localTime(date, hour) {
  const [y, m, d] = date.split('-').map(Number);
  let t = Date.UTC(y, m - 1, d, hour); t -= tzOffset(t); t = Date.UTC(y, m - 1, d, hour) - tzOffset(t);
  return t / 1000;
}
const dates = ['2026-03-07', '2026-03-08', '2026-03-09', '2026-10-31', '2026-11-01', '2026-11-02', '2026-12-17', '2027-03-14', '2027-11-07'];
const windows = dates.map((d) => ({ date: d, from: Math.floor(localTime(d, 3)) }));
const hours = [];
for (let i = 0; i < 50; i++) { const t = 1772000000 + Math.floor(rand() * 40000000) + (rand() < 0.5 ? 0.5 : 0); hours.push({ t, hour: new Date(t * 1000).toLocaleString('en-CA', { timeZone: TZ, hour: 'numeric', hourCycle: 'h23' }) % 24 }); }

// The models on random but plausible inputs.
const p = { rho: 0.85, gamma: 0.6, beta: 4, c: 0.1, w: [[5, 0.9, 0.1, 0.02], null, [10, 0.7, 0.2, 0.1], [12, 0.6, 0.3, 0.1], [0, 1, 0, 0], [20, 0.5, 0.4, 0.05]] };
const models = [];
for (let i = 0; i < 400; i++) {
  const made = 1797000000 + Math.floor(rand() * 86400);
  const s = made + Math.floor(rand() * 1800) - 120;
  const has = rand() < 0.8 ? 1 : 0;
  const ps = made - Math.floor(rand() * 900);
  const prevA = ps + Math.floor((rand() - 0.3) * 600) + (rand() < 0.5 ? 0.5 : 0);
  const nextS = rand() < 0.2 ? 0 : made + Math.floor((rand() - 0.5) * 600);
  const official = s + Math.floor((rand() - 0.5) * 300);
  const pp = rand() < 0.2 ? { ...p, w: undefined } : p;
  const bide = bideAt(made, s, has, prevA, ps, nextS, pp);
  models.push({ made, s, has, prevA, ps, nextS, official, noW: !pp.w, bide, plus: plusAt(made, official, bide, s, pp), features: featuresAt(made, official, bide, s) });
}
const days = [
  { date: '2026-12-15', feedClockOffset: 0, params: { fitted: { rho: 0.85, gamma: 0.4, beta: 4, w: [[1.11119, 0.5, 0.5, 0], null, [3, 0.33335, 0.2, 0.1], null, null, null] } } },
  { date: '2026-12-14', feedClockOffset: 0.5, params: { fitted: { rho: 0.7, gamma: 1, beta: 0 } } },
  { date: '2026-12-13', feedClockOffset: 0, params: { fitted: { rho: 0.9, gamma: 0.2, beta: 2, c: 0.3 } } },
  { date: '2026-12-12', feedClockOffset: 0, params: { fitted: { rho: 0.95, gamma: 0.6, beta: 6, w: [[2, 0.4, 0.6, 0.1], null, [1, 0.3, 0.3, 0.3], null, null, null] } } },
  { date: '2026-12-11', feedClockOffset: 0, params: { fitted: { rho: 0.75, gamma: 0.8, beta: 8 } } },
];
const blend = blendParams(days, { rho: 0.95, gamma: 0.5, beta: 0, c: 0 });

const vp = decodeVehicles(new Uint8Array(fs.readFileSync(new URL('vehicles.pb', root))));
const tu = decodeTripUpdates(new Uint8Array(fs.readFileSync(new URL('trips.pb', root))));
const compact = tu.trips.map((t) => {
  const s = t.stops, d = []; let ps = 0, pt = 0, pd = 0;
  for (let i = 0; i < s.length; i += 3) { d.push(s[i] - ps, s[i + 1] - pt, s[i + 2] - pd); ps = s[i]; pt = s[i + 1]; pd = s[i + 2]; }
  return [t.tripId, t.routeId, t.startDate, t.vehicle, t.ts, d];
});
const vehicles = vp.vehicles.map((v) => [v.id, v.tripId, v.routeId, v.startDate, v.seq, v.status, v.ts]);

process.stdout.write(JSON.stringify({ rounding, windows, hours, params: p, models, days, blend, vpTs: vp.ts, vehicles, tuTs: tu.ts, compact: JSON.stringify(compact) }));
