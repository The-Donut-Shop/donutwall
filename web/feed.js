// The data behind the page: one `state` object a second, and the history for the graphs. docs/panels.md describes both.
// It comes from the hub or, with ?mock in the address, from the simulator in mock.js.

export const RECENT = 900, DAY = 1440;   // seconds and minutes of history
export const KEYS = ['cpu', 'mem', 'gpu', 'temp', 'rx', 'tx', 'rd', 'wr', 'busy'];

// ---------- formatting, so that units look the same everywhere ----------

function scale(n, base, units) {
  let i = 0;
  n = Math.max(0, n || 0);
  while (n >= base * 0.9995 && i < units.length - 1) { n /= base; i++; }
  return [i === 0 || n >= 99.95 ? String(Math.round(n)) : n.toFixed(1), units[i]];
}
const split = {   // [number, unit], so that the unit can be drawn smaller
  bits: b => scale(b * 8 / 1000, 1000, ['kb/s', 'Mb/s', 'Gb/s']),
  rate: b => scale(b / 1000, 1000, ['kB/s', 'MB/s', 'GB/s']),
  bytes: b => scale(b / 1048576, 1024, ['MB', 'GB', 'TB', 'PB']),   // counted like Windows and "df -h" do, so 16 GB of memory reads as 16 GB
};
let clockFmt, clockTz;
export const fmt = {
  split,
  bits: b => split.bits(b).join(' '),
  rate: b => split.rate(b).join(' '),
  bytes: b => split.bytes(b).join(' '),
  fixed: v => v >= 99.95 ? String(Math.round(v)) : v >= 9.995 ? v.toFixed(1) : v.toFixed(2),   // for tables: one unit, so that numbers can be compared by size
  ms: v => v >= 99.95 ? String(Math.round(v)) : v.toFixed(1),
  gb: n => (n /= 2 ** 30) >= 99.95 ? String(Math.round(n)) : n.toFixed(1),
  dur(s) {
    s = Math.max(0, Math.floor(s || 0));
    const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
    return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : m ? `${m}m` : `${s}s`;
  },
  clock(ms, tz) {
    if (!clockFmt || clockTz !== tz) {
      clockTz = tz;
      clockFmt = new Intl.DateTimeFormat('en-GB', { timeZone: tz, hour: '2-digit', minute: '2-digit', second: '2-digit', weekday: 'short', day: 'numeric', month: 'short', hourCycle: 'h23' });
    }
    const p = Object.fromEntries(clockFmt.formatToParts(ms).map(x => [x.type, x.value]));
    return { h: p.hour, m: p.minute, s: p.second, date: `${p.weekday} ${p.day} ${p.month}` };
  },
  // "23:50", or "Wed 23:50", or "18 Dec 23:50"
  since(ms, tz, now = Date.now()) {
    const c = fmt.clock(ms, tz), today = fmt.clock(now, tz).date === c.date;
    const day = today ? '' : (now - ms < 6 * 864e5 ? c.date.split(' ')[0] : c.date.slice(4)) + ' ';
    return `${day}${c.h}:${c.m}`;
  },
};

// ---------- history ----------

class Store {   // one array per machine and key, oldest value first; NaN = no data
  constructor(length) { this.length = length; this.rows = new Map(); }
  row(id, key) {
    const name = id + ' ' + key;
    let r = this.rows.get(name);
    if (!r) this.rows.set(name, r = { id, key, a: new Float32Array(this.length).fill(NaN) });
    return r.a;
  }
  load(data) {
    this.rows.clear();
    for (const id in data) for (const key in data[id]) {
      const src = data[id][key], a = this.row(id, key), n = Math.min(a.length, src.length);
      for (let i = 1; i <= n; i++) a[a.length - i] = src[src.length - i] ?? NaN;
    }
  }
  push(value) {   // every row moves on together, so that they stay in step
    for (const { id, key, a } of this.rows.values()) { a.copyWithin(0, 1); a[a.length - 1] = value(id, key) ?? NaN; }
  }
}

// What a machine adds to the graphs this second. A short silence is bridged, a real one is a gap. The hub does the same.
function sampleOf(m, now) {
  if (!m?.online || now - m.lastSeen > (m.every || 1) * 1000 + 2000) return {};
  return { cpu: m.cpu, mem: m.mem?.total ? 100 * m.mem.used / m.mem.total : null, gpu: m.gpu?.pct, temp: m.temp ?? m.gpu?.temp,
    rx: m.net?.rx, tx: m.net?.tx, rd: m.io?.rd, wr: m.io?.wr, busy: m.io?.busy };
}

// ---------- the connection ----------

// Calls onTick(state) at once when data is there and then once a second.
export function connect(onTick) {
  const q = new URLSearchParams(location.search), recent = new Store(RECENT), day = new Store(DAY);
  const feed = { state: null, recent: (id, key) => recent.row(id, key), day: (id, key) => day.row(id, key) };
  const draw = () => {
    try { onTick(feed.state); return true; } catch (e) { console.error(e?.stack || String(e)); return false; }   // a drawing bug must not stop the feed
  };
  const init = (state, r, d) => { feed.state = state; recent.load(r); day.load(d); draw(); };
  const tick = (state, minute) => {
    feed.state = state;
    const now = {};
    for (const id of state.order) {
      now[id] = sampleOf(state.m[id], state.now);
      for (const k of KEYS) { recent.row(id, k); day.row(id, k); }   // a machine that has just joined
    }
    recent.push((id, key) => id === 'wan' ? state.wan?.rtt : now[id]?.[key]);
    if (minute) day.push((id, key) => minute[id]?.[key]);
    return draw();
  };
  if (q.has('mock')) { import('./mock.js').then(m => m.simulate(q, init, tick)); return feed; }

  // A kiosk opens the page with ?screen. It must hear every few seconds that the page is still drawing, or it starts the
  // browser again (kiosk/browser.sh).
  const screen = q.has('screen');
  let drawn = 0;
  const alive = () => {
    if (screen && drawn++ % 10 === 0) requestAnimationFrame(() => fetch('/api/alive', { method: 'POST' }).catch(() => {}));
  };
  // Loading the page while the hub is just being restarted would end on an error page, from which nothing leads back.
  let leaving = false;
  const reload = async () => {
    if (leaving) return;
    leaving = true;
    while (!await fetch('/', { cache: 'no-store' }).then(r => r.ok, () => false)) await new Promise(ok => setTimeout(ok, 1000));
    location.reload();
  };
  let es, last = 0, wait = 1000, build;
  const open = () => {
    es?.close();
    last = performance.now();
    es = new EventSource('/api/stream');
    es.addEventListener('init', e => {
      last = performance.now(); wait = 1000;
      const d = JSON.parse(e.data);
      if (build && build !== d.state.build) return reload();   // a new version of the page was installed
      build = d.state.build;
      init({ ...d.state, link: 'live' }, d.recent, d.day);
    });
    es.addEventListener('tick', e => {
      last = performance.now();
      const d = JSON.parse(e.data);
      if (tick({ ...d.state, link: 'live' }, d.minute)) alive();
    });
    es.addEventListener('reload', reload);
    es.onerror = () => es.close();
  };
  open();
  setInterval(() => {
    const silent = performance.now() - last;
    if (silent < 5000) return;
    if (feed.state && feed.state.link !== 'lost') { feed.state = { ...feed.state, link: 'lost' }; draw(); }
    if (silent > 5000 + wait) { wait = Math.min(wait * 2, 15000); open(); }
  }, 1000);
  return feed;
}
