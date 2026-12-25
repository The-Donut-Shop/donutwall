// Made-up machines, for working on the page and for pictures: open the page with ?mock.
//
//   ?mock=8       so many machines, 0 to 16 (default 3)     &seed=N   another run
//   &off=nas      this machine is off                       &fresh    installed four minutes ago
//   &storm=nas    it has just started: disk busy, containers unhealthy or still starting
//   &game         the first machine has a lot to do         &alerts   internet down, a disk nearly full, a sick container
//   &lost         the hub does not answer any more          &plain    no machine runs Docker
//   &panels=cpu,memory|network   columns and panels         &long     the longest names and the largest numbers

import { KEYS, RECENT, DAY } from './feed.js';

const M = 1e6, G = 2 ** 30;
const COLORS = ['#2ca9e4', '#d951a2', '#8c6ffb', '#979c0a', '#ff96ae', '#6fdde3', '#ac6e5b', '#bab4ff'];

// load and mem in percent, ram in GB, disks: [name, GB used, GB in total, kind], ctr: [running, stopped]
const MACHINES = [
  { id: 'desk', name: 'Desktop', cpuModel: 'Ryzen 7 7700X', gpuModel: 'RTX 4070', threads: 16, ghz: 4.5, load: 14, mem: 48, ram: 32, up: 0.36, disks: [['C:', 412, 931, 'ssd'], ['D:', 1304, 1863, 'hdd']] },
  { id: 'server', name: 'Home Server', cpuModel: 'Core i5-12500T', threads: 12, ghz: 3.9, load: 11, mem: 37, ram: 32, up: 41.2, disks: [['System', 97, 233, 'ssd'], ['media', 5960, 7452, 'hdd']], ctr: [26, 3] },
  { id: 'nas', name: 'NAS', cpuModel: 'Celeron N5105', threads: 4, ghz: 2.8, load: 23, mem: 61, ram: 8, up: 12.9, disks: [['System', 31, 58, 'ssd'], ['tank', 9310, 14900, 'hdd'], ['backup', 2980, 3726, 'hdd']], ctr: [11, 1] },
  { id: 'pi', name: 'Raspberry Pi', cpuModel: 'Raspberry Pi 4 Model B', threads: 4, ghz: 1.8, load: 9, mem: 44, ram: 3.7, up: 88.5, disks: [['System', 11, 29, 'ssd']], ctr: [5, 0] },
  { id: 'laptop', name: 'Laptop', cpuModel: 'Core i7-1260P', threads: 16, ghz: 2.1, load: 12, mem: 57, ram: 16, up: 1.7, disks: [['System', 288, 476, 'ssd']] },
  { id: 'media', name: 'Media Server', cpuModel: 'Ryzen 5 5600G', threads: 12, ghz: 3.9, load: 31, mem: 52, ram: 16, up: 23.1, disks: [['System', 66, 233, 'ssd'], ['films', 6310, 7452, 'hdd']], ctr: [31, 2] },
  { id: 'backup', name: 'Backup Server', cpuModel: 'Core i3-10100', threads: 8, ghz: 3.6, load: 4, mem: 18, ram: 8, up: 60.3, disks: [['System', 14, 119, 'ssd'], ['vault', 4100, 7452, 'hdd']] },
  { id: 'router', name: 'Router', cpuModel: 'Intel N100', threads: 4, ghz: 0.8, load: 7, mem: 29, ram: 8, up: 102.4, disks: [['System', 6, 58, 'ssd']] },
  { id: 'dev', name: 'Workstation', cpuModel: 'Ryzen 9 7950X', gpuModel: 'RTX 4090', threads: 32, ghz: 5.1, load: 18, mem: 39, ram: 64, up: 5.6, disks: [['System', 702, 1863, 'ssd']], ctr: [9, 4] },
  { id: 'cam', name: 'Camera Server', cpuModel: 'Core i5-8500', threads: 6, ghz: 3.0, load: 42, mem: 55, ram: 16, up: 33.8, disks: [['System', 40, 233, 'ssd'], ['video', 3260, 3726, 'hdd']], ctr: [6, 0] },
  { id: 'games', name: 'Game Server', cpuModel: 'Ryzen 7 5800X', threads: 16, ghz: 4.2, load: 27, mem: 63, ram: 32, up: 8.2, disks: [['System', 310, 931, 'ssd']], ctr: [7, 1] },
  { id: 'kitchen', name: 'Kitchen Pi', cpuModel: 'Raspberry Pi 3 Model B', threads: 4, ghz: 1.2, load: 6, mem: 51, ram: 0.9, up: 140.0, disks: [['System', 6, 15, 'ssd']] },
  { id: 'garage', name: 'Garage Pi', cpuModel: 'Raspberry Pi Zero 2 W', threads: 4, ghz: 1.0, load: 5, mem: 47, ram: 0.4, up: 140.1, disks: [['System', 4, 15, 'ssd']] },
  { id: 'office', name: 'Office PC', cpuModel: 'Core i5-9400', threads: 6, ghz: 2.9, load: 8, mem: 66, ram: 16, up: 0.2, disks: [['C:', 180, 238, 'ssd']] },
  { id: 'build', name: 'Build Server', cpuModel: 'Xeon E5-2680 v4', threads: 56, ghz: 2.4, load: 35, mem: 34, ram: 128, up: 19.5, disks: [['System', 512, 1863, 'ssd']], ctr: [14, 6] },
  { id: 'test', name: 'Test VM', cpuModel: 'QEMU Virtual CPU', threads: 2, ghz: 2.4, load: 3, mem: 35, ram: 2, up: 3.3, disks: [['System', 9, 32, '']], ctr: [2, 9] },
];
const SOFTWARE = ('immich_server jellyfin home-assistant nextcloud postgres frigate paperless-ngx gitea grafana vaultwarden sonarr radarr '
  + 'prometheus audiobookshelf navidrome uptime-kuma traefik adguard-home syncthing mosquitto n8n freshrss redis minio homepage '
  + 'mealie prowlarr qbittorrent zigbee2mqtt node-red influxdb watchtower ntfy dozzle searxng wireguard caddy portainer registry').split(' ');

export function simulate(q, init, tick) {
  const n = q.get('mock') === '' ? 3 : Math.max(0, Math.min(MACHINES.length, +q.get('mock') || 0));
  const long = q.has('long') && { cpuModel: 'Xeon Platinum 8592+ Engineering Sample', load: 100, mem: 96, ram: 1511.6, up: 1999.9, ghz: 6.2, disks: [['Backup-of-everything-2019', 88200, 89400, 'hdd'], ['System', 930, 931, 'ssd']], ctr: [388, 120] };
  const list = MACHINES.slice(0, n).map((m, i) => ({ ...m, ...long, ...long && { name: `Virtualization-Host-In-The-Basement-${i + 10}`, short: `Virtualization-Host-${i + 10}` }, ...q.has('plain') && { ctr: null } })), order = list.map(m => m.id);
  const off = q.get('off')?.split(',') ?? [], storm = q.get('storm'), game = q.has('game'), fresh = q.has('fresh'), alerts = q.has('alerts');

  let seed = +(q.get('seed') || 7);
  const rnd = () => {
    seed = seed + 0x6D2B79F5 | 0;
    let t = Math.imul(seed ^ seed >>> 15, 1 | seed);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
  const clamp = (v, a, b) => Math.min(b, Math.max(a, v)), ease = (from, to, r) => from + (to - from) * r;

  // ---------- one machine ----------
  const sims = Object.fromEntries(list.map((p, i) => {
    const first = game && i === 0, line = p.threads > 4 ? 110 * M : 12 * M;
    const boxes = p.ctr && Array.from({ length: p.ctr[0] }, (_, k) => ({
      name: (long ? 'company-name-development-' : '') + SOFTWARE[(k * 5 + i * 7) % SOFTWARE.length] + (k >= SOFTWARE.length ? '-2' : ''), mem: p.ram * G * p.mem / 100 * .17 * .84 ** k * (.7 + rnd() * .6),
      hot: rnd() < .25 ? 3 : .3, health: rnd() < .45 ? 'healthy' : '',
    }));
    return [p.id, { p, first, line, boxes, burst: { cpu: 0, rx: 0, tx: 0, io: 0 }, cores: new Array(p.threads).fill(5),
      cpu: p.load, gpu: 6, mem: p.mem, rx: 0, tx: 0, rd: 0, wr: 0, busy: p.load / 2, temp: 35, rxDay: (1 + rnd() * 14) * G, txDay: (.4 + rnd() * 8) * G }];
  }));
  function step(s, activity = 1) {
    const { p, burst: b } = s, boot = storm === p.id;
    if (rnd() < .012) b.cpu = 25 + rnd() * 55;
    if (rnd() < .01) b.rx = rnd() * s.line * .8;
    if (rnd() < .008) b.tx = rnd() * s.line * .5;
    if (rnd() < .015) b.io = 20 + rnd() * 70;
    for (const k in b) b[k] *= .93;
    s.cpu = clamp(ease(s.cpu, (s.first ? 62 : p.load) * activity + b.cpu + (boot ? 45 : 0) + (rnd() - .5) * 9, .35), .4, 100);
    s.gpu = clamp(ease(s.gpu, (s.first ? 88 : 6) * activity + (rnd() - .5) * (s.first ? 14 : 7), .3), 0, 100);
    s.mem = clamp(ease(s.mem, p.mem + (s.first ? 18 : 0) + (rnd() - .5) * 2, .08), 5, 97);
    s.rx = clamp(ease(s.rx, s.line * .01 * activity * (.4 + rnd() * 1.2) + b.rx, .4), 800, s.line);
    s.tx = clamp(ease(s.tx, s.line * .006 * activity * (.4 + rnd() * 1.2) + b.tx, .4), 600, s.line);
    s.busy = boot ? 97 + rnd() * 3 : clamp(ease(s.busy, p.load / 3 * activity + b.io + (rnd() - .5) * 8, .3), 0, 100);
    s.rd = clamp(.6 * M * rnd() * 2 + s.busy * .5 * M * rnd(), 0, 160 * M);
    s.wr = clamp(.9 * M * rnd() * 2 + s.busy * .2 * M * rnd(), 0, 120 * M);
    s.temp = ease(s.temp, 31 + s.cpu * .42, .06);
  }
  const values = s => ({ cpu: s.cpu, mem: s.mem, gpu: s.p.gpuModel ? s.gpu : null, temp: s.p.gpuModel ? 44 + s.gpu * .3 : s.temp, rx: s.rx, tx: s.tx, rd: s.rd, wr: s.wr, busy: s.busy });

  // ---------- history ----------
  const blank = () => Object.fromEntries(KEYS.map(k => [k, []]));
  const recent = { wan: { rtt: [] } }, day = { wan: { rtt: [] }, hub: { on: [] } };
  for (const id of order) { recent[id] = blank(); day[id] = blank(); }
  const ping = () => rnd() < .004 ? null : 4.6 + (rnd() + rnd() + rnd()) * .8 + (rnd() < .06 ? rnd() * 4 : 0);
  const hourNow = (Date.now() / 3.6e6 - new Date().getTimezoneOffset() / 60) % 24;
  for (let i = 0; i < DAY; i++) {
    const h = (hourNow - (DAY - i) / 60 + 24) % 24, awake = h > 9 && h < 24 ? 1.5 : h < 2 ? 1 : .35, before = fresh && i < DAY - 4;
    for (const id of order) {
      for (let j = 0; j < 4; j++) step(sims[id], awake);
      const v = values(sims[id]), gone = id === 'desk' && h > 2 && h < 8.5 || before;
      for (const k of KEYS) day[id][k].push(gone ? null : v[k]);
    }
    day.wan.rtt.push(before ? null : 6.5 + rnd());
    day.hub.on.push(before ? null : 1);
  }
  for (let i = 0; i < RECENT; i++) {
    const before = fresh && i < RECENT - 240;
    for (const id of order) {
      step(sims[id]);
      const v = values(sims[id]), gone = off.includes(id) && i > 700 || before;
      for (const k of KEYS) recent[id][k].push(gone ? null : v[k]);
    }
    recent.wan.rtt.push(before ? null : ping());
  }
  const t0 = Date.now(), counts = new Array(40).fill(0);
  const count = v => { if (v != null) counts[Math.min(39, Math.floor(v / .25))]++; };
  for (let i = 0; i < (fresh ? 240 : 3600); i++) count(ping());

  // ---------- what the hub would send ----------
  const shorten = name => name.length <= 8 ? name : name.replace(/ (Server|Pi)$/, '').replace(/^(.{11}).*/, '$1');
  function machine(id, now) {
    const s = sims[id], { p } = s, i = order.indexOf(id), online = !off.includes(id), boot = storm === id, el = (now - t0) / 1000, ram = p.ram * G;
    s.cores = s.cores.map((v, k) => ease(v, clamp(s.cpu * (.35 + 1.3 * ((k * 7 % 5) / 4)) + (rnd() - .5) * 26, 0, 100), .4));
    if (online) { s.rxDay += s.rx; s.txDay += s.tx; }
    const used = s.mem / 100 * ram;
    const m = {
      id, name: p.name, short: p.short ?? shorten(p.name), color: COLORS[i % 8], alt: i >= 8, always: i > 0, online, lastSeen: online ? now : t0 - 199e3,
      cpuModel: p.cpuModel, gpuModel: p.gpuModel, uptime: (boot ? 240 : p.up * 86400) + el,
      cpu: s.cpu, cores: s.cores, mhz: 1000 * p.ghz * (.7 + s.cpu / 330), temp: p.gpuModel ? null : s.temp, load: p.gpuModel ? null : s.cpu / 25,
      mem: { used, cached: Math.min(ram - used, ram * .3), total: ram }, swap: { used: ram * .04, total: ram * .25 },
      disks: p.disks.map(([name, u, t, kind], k) => ({ name, used: (alerts && i === 1 && k === 0 ? t * .92 : u) * G, total: t * G, kind })),
      io: { rd: s.rd, wr: s.wr, busy: s.busy }, net: { rx: s.rx, tx: s.tx, link: s.line > 20 * M ? 1000 : 100, rxDay: s.rxDay, txDay: s.txDay },
      gpu: p.gpuModel ? { pct: s.gpu, memUsed: (1.1 + s.gpu * .055) * G, memTotal: 12 * G, temp: 44 + s.gpu * .3, watts: 28 + s.gpu * 1.55, wattsMax: 200, fan: s.gpu > 30 ? 30 + s.gpu * .4 : 0 } : null,
      psi: null, ctr: null,
    };
    if (s.boxes) {
      let sum = 0;
      for (const b of s.boxes) sum += b.now = b.hot * (.3 + rnd());
      const all = s.boxes.map((b, k) => ({
        name: b.name, cpu: s.cpu * .75 * b.now / sum, mem: b.mem * (.98 + rnd() * .04),
        health: boot ? (k % 4 === 0 ? 'unhealthy' : k % 3 === 0 ? 'starting' : b.health) : alerts && i === 2 && k === 1 ? 'unhealthy' : b.health,
      })).sort((a, b) => b.mem - a.mem);
      const how = h => all.filter(x => x.health === h).length;
      m.ctr = { running: all.length, stopped: p.ctr[1], ready: true, unhealthy: how('unhealthy'), starting: how('starting'), list: all };
    }
    return m;
  }
  function state() {
    const now = Date.now(), rtt = alerts ? null : ping(), m = Object.fromEntries(order.map(id => [id, machine(id, now)])), texts = [];
    count(rtt);
    if (alerts) {
      texts.push({ level: 'crit', id: 'wan', text: 'The internet is down' });
      if (n > 1) texts.push({ level: 'warn', id: order[1], text: `Disk System on ${m[order[1]].name} is 92% full` });
      if (m[order[2]]?.ctr) texts.push({ level: 'warn', id: order[2], text: `${m[order[2]].ctr.list.find(c => c.health === 'unhealthy').name} on ${m[order[2]].name} is unhealthy` });
    }
    for (const id of off) if (m[id]?.always) texts.push({ level: 'crit', id, text: `${m[id].name} has not answered since 12:34` });
    if (m[storm]?.ctr) texts.push({ level: 'info', id: storm, text: `${m[storm].name} is still starting: ${m[storm].ctr.running - m[storm].ctr.unhealthy - m[storm].ctr.starting} of ${m[storm].ctr.running} apps ready` });
    return {
      now, build: 'mock', link: q.has('lost') ? 'lost' : 'mock', order, m, alerts: texts,
      wall: { title: 'Donut Wall', tz: undefined, panels: q.get('panels')?.split('|').map(c => c.split(',')) ?? null, limits: { boot: 2700, memory: 93, cpuTemp: 85, gpuTemp: 88, diskWarn: 90, diskFull: 95 } },
      wan: { up: !alerts, rtt, jitter: .4, loss: alerts ? 100 : .4, router: .5, hist: { binMs: .25, counts: [...counts] } },
    };
  }
  init(state(), recent, day);
  let ticks = 0;
  setInterval(() => {
    for (const id of order) step(sims[id]);
    const minute = ++ticks % 60 ? null : { wan: { rtt: 6.8 }, hub: { on: 1 }, ...Object.fromEntries(order.map(id => [id, off.includes(id) ? {} : values(sims[id])])) };
    tick(state(), minute);
  }, 1000);
}
