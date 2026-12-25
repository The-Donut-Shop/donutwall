// The row of cards at the top, one per machine. The more machines, the simpler the card: up to 4 get dials and pictures,
// 5 and 6 two dials and a line of text, and from 7 on there are two rows of small cards with the same three bars each.

import { arcs, dial, lines, ring, smooth } from './charts.js';
import { css, figure, html, list, make, paint, tag, text } from './dom.js';
import { fmt } from './feed.js';
import { wholeDay } from './layout.js';

const over = (v, limit) => limit > 0 && v >= limit;   // a limit of 0 is switched off
const memory = m => m.mem.total ? 100 * m.mem.used / m.mem.total : null;
const fullest = m => m.disks.filter(d => d.total).map(d => ({ ...d, p: 100 * d.used / d.total })).sort((a, b) => b.p - a.p)[0];
const level = (d, limits) => over(d.p, limits.diskFull) ? 'crit' : over(d.p, limits.diskWarn) ? 'warn' : '';
const heat = (t, limit) => ({ text: `${Math.round(t)} °C`, tone: over(t, limit) ? 'late' : '' });

// What Docker is doing. For a while after a start "unhealthy" only means "still loading"; the hub's alerts know that too.
export function boxes(m, limits) {
  const c = m.ctr, booting = m.uptime > 0 && m.uptime < limits.boot, sick = booting ? 0 : c.unhealthy, wait = c.starting + c.unhealthy - sick;
  const note = !c.ready ? (booting ? { text: 'Docker loading', tone: 'busy' } : { text: 'no answer', tone: 'late' }) : sick ? { text: `▲ ${sick} unhealthy`, tone: 'late' }
    : wait ? { text: `${wait} still loading`, tone: 'busy' } : c.stopped ? { text: `${c.stopped} stopped` } : c.running ? { text: 'all running' } : null;
  return { running: c.running, stopped: c.stopped, sick, wait, fine: Math.max(0, c.running - sick - wait), note, word: c.running === 1 ? 'container' : 'containers' };
}

// Pieces of text one after the other, each a string or { text, tone }.
function pieces(el, all) {
  all = all.filter(Boolean);
  list(el, all.length, '<span></span>', (s, _, i) => { s.className = all[i].tone ?? ''; text(s, all[i].text ?? all[i]); });
}

// ---------- the parts of a large card ----------

const dialBox = '<div class="fig"><div class="dial"></div></div>';
function drawDial(g, share, col) {
  if (!g.arcs) { g.box = g.el.querySelector('.dial'); g.box.innerHTML = dial(1); g.arcs = arcs(g.box); }
  ring(g.arcs, [[(share ?? 0) / 100, col]]);
  figure(g.box.lastElementChild, share == null ? ['–', ''] : [Math.round(share), '%']);
}

// has: whether the machine can show it. draw: draws it and returns its name and the pieces of text below.
const PARTS = {
  cpu: {
    has: m => m.cpu != null, markup: dialBox,
    draw(g, m, limits, brief) {
      drawDial(g, m.cpu, m.color);
      const temp = m.temp != null && heat(m.temp, limits.cpuTemp), ghz = m.mhz && `${(m.mhz / 1000).toFixed(1)} GHz`;
      return ['CPU', brief ? [temp || ghz] : [temp, ghz]];
    },
  },
  threads: {
    has: m => m.cores.length > 1, markup: '<div class="fig"><div class="cores"></div></div>',
    draw(g, m) {
      const box = g.el.querySelector('.cores'), n = Math.min(m.cores.length, 128), wide = box.clientWidth / n;
      list(box, n, '<i></i>', (bar, _, i) => css(bar, '--v', (m.cores[i] / 100).toFixed(2)));
      css(box, '--gap', wide < 3 ? '0px' : wide < 4 ? '1px' : wide < 10 ? '2px' : '10px');
      return [`${m.cores.length} threads`, []];
    },
  },
  memory: {
    has: m => m.mem.total, markup: dialBox,
    draw(g, m, limits, brief) {
      const p = memory(m);
      drawDial(g, p, over(p, limits.memory) ? 'var(--warn)' : m.color);
      return ['Memory', [brief ? `${fmt.gb(m.mem.used)} GB` : `${fmt.gb(m.mem.used)} of ${fmt.gb(m.mem.total)} GB`]];
    },
  },
  disk: {
    has: fullest, markup: dialBox,
    draw(g, m, limits) {
      const d = fullest(m), bad = level(d, limits);
      drawDial(g, d.p, bad ? `var(--${bad})` : m.color);
      return [m.disks.length > 1 ? `Disk ${d.name}` : 'Disk', [`${fmt.bytes(d.total - d.used)} free`]];
    },
  },
  graphics: {
    has: m => m.gpu, markup: dialBox,
    draw(g, m, limits, brief) {
      drawDial(g, m.gpu.pct, m.color);
      return ['Graphics', [m.gpu.temp != null && heat(m.gpu.temp, limits.gpuTemp), !brief && m.gpu.watts != null && `${Math.round(m.gpu.watts)} W`]];
    },
  },
  containers: {   // one square per container, trouble first
    has: m => m.ctr, markup: '<div class="fig"><div class="cells"></div></div>',
    draw(g, m, limits) {
      const c = boxes(m, limits), box = g.el.querySelector('.cells'), n = Math.min(400, c.running + c.stopped), cols = Math.max(4, Math.ceil(Math.sqrt(n))), size = Math.max(1, Math.floor(87 / cols) - 3);
      const kinds = [['sick', c.sick], ['wait', c.wait], ['', c.fine], ['stop', c.stopped]].flatMap(([kind, k]) => new Array(Math.min(400, k)).fill(kind)).slice(0, n);
      html(box, kinds.map(kind => `<i class="${kind}"></i>`).join(''));
      css(box, 'grid', `auto-flow ${size}px / repeat(${cols}, ${size}px)`);
      return [c.running ? `${c.running} ${c.word}` : 'Containers', [c.note]];
    },
  },
};
const SHOWN = ['cpu', 'threads', 'memory', 'disk', 'graphics', 'containers'], WANTED = ['cpu', 'memory', 'containers', 'graphics', 'disk', 'threads'];

// How many parts have room, by number of machines, and in which order they are chosen. Three cards in a row show the
// threads rather than one more disk, because the storage panel below shows every disk anyway.
const SLOTS = [6, 6, 6, 4, 3];
const wanted = n => n === 3 ? ['cpu', 'memory', 'containers', 'graphics', 'threads', 'disk'] : WANTED;

function large(el, keys, brief) {
  const shown = SHOWN.filter(k => keys.includes(k)).map(k => {
    const g = { k, el: make('div', 'g ' + k, PARTS[k].markup + '<div class="name"></div><div class="sub"></div>') };
    [g.name, g.sub] = [...g.el.children].slice(1);
    return g;
  });
  el.querySelector('.gauges').replaceChildren(...shown.map(g => g.el));
  return (m, limits) => {
    for (const g of shown) {
      const there = PARTS[g.k].has(m);
      css(g.el, 'visibility', there ? '' : 'hidden');   // its place stays free until it is back
      if (!there) continue;
      const [name, sub] = PARTS[g.k].draw(g, m, limits, brief);
      text(g.name, name);
      pieces(g.sub, sub);
    }
  };
}

// Two dials, and the most useful of the rest as a line of text.
function medium(el, m) {
  const foot = el.appendChild(make('p', 'foot')), dials = large(el, ['cpu', 'memory'].filter(k => seen.get(m.id).has(k)), true);
  return (m, limits) => {
    dials(m, limits);
    const d = fullest(m), bold = text => ({ text, tone: 'bold' });
    if (m.ctr) { const c = boxes(m, limits), more = c.note?.text !== 'all running' && c.note; pieces(foot, [bold(c.running), c.word + (more ? ',' : ''), more]); }
    else if (m.gpu) pieces(foot, ['Graphics', bold(`${Math.round(m.gpu.pct)}%`), ...m.gpu.temp != null ? ['·', heat(m.gpu.temp, limits.gpuTemp)] : []]);
    else pieces(foot, d ? ['Disk', d.name, bold(`${Math.round(d.p)}%`), 'full'] : []);
  };
}

// The same three bars for everybody, so that the cards can be compared.
function small(el) {
  const box = el.lastElementChild;
  return (m, limits) => {
    const d = fullest(m), p = memory(m);
    const bars = [['CPU', m.cpu], ['Memory', p, over(p, limits.memory) ? 'warn' : ''], ['Disk', d?.p, d && level(d, limits)]];
    list(box, 3, '<div><span></span><div class="bar"></div><b></b></div>', (row, [name, bar, value], i) => {
      const [label, v, bad] = bars[i];
      row.className = bad ? 'meter ' + bad : 'meter';
      text(name, label);
      css(bar, '--v', ((v ?? 0) / 100).toFixed(3));
      text(value, v == null ? '–' : `${Math.round(v)}%`);
    });
  };
}

// ---------- all of them ----------

const seen = new Map();   // what a machine has ever shown: the card must not change its shape when a driver has a bad day

// Changes when the cards have to be built anew.
export const shape = all => all.map(m => {
  if (!seen.has(m.id)) seen.set(m.id, new Set());
  for (const k of SHOWN) if (PARTS[k].has(m)) seen.get(m.id).add(k);
  return m.id + ':' + [...seen.get(m.id)];
}).join();

export function arrangeCards(root, all) {
  const n = all.length, cols = n > 6 ? Math.ceil(n / 2) : Math.max(2, n), kind = n > 6 ? 'small' : n > 4 ? 'medium' : 'large';
  root.className = kind;
  root.style.gridTemplateColumns = `repeat(${cols}, minmax(0, 1fr))`;
  root.dataset.columns = cols;
  const cards = all.map(m => {
    const el = make('section', '', '<header><h2></h2><span class="model"></span><span class="up"></span></header><div class="gauges"></div>'), [title, model, up] = el.firstChild.children;
    return { el, title, model, up, draw: kind === 'small' ? small(el) : kind === 'medium' ? medium(el, m) : large(el, wanted(n).filter(k => seen.get(m.id).has(k)).slice(0, SLOTS[n]), n > 3) };
  });
  root.replaceChildren(...cards.map(c => c.el));
  if (n === 1) root.append(cards.day = make('section', 'panel topic', '<h2>Last 24 hours</h2><p class="note"><span></span><span></span></p><div class="block"><canvas></canvas></div>'));
  return cards;
}

export function drawCards(cards, x) {
  const { state, wall, all } = x, n = all.length;
  all.forEach((m, i) => {
    const c = cards[i], own = state.alerts.filter(a => a.id === m.id && a.level !== 'info'), alert = own.find(a => a.level === 'crit') ?? own[0];
    paint(c.el, m, `panel card${m.online ? '' : ' off'}${alert ? ' ' + alert.level : ''}`);
    c.el.dataset.off = m.online ? '' : m.lastSeen ? `Offline since ${fmt.since(m.lastSeen, wall.tz, state.now)}` : 'No data yet';
    tag(c.title, m, m.name);
    text(c.model, m.cpuModel ?? '');
    const up = m.online && m.uptime ? fmt.dur(m.uptime) : '';   // the days are enough where there is little room
    text(c.up, up && `up ${n === 5 || n > 8 ? up.split(' ')[0] : up}`);
    if (m.online) try { c.draw(m, wall.limits); } catch (e) { console.error(`card ${m.id}:`, e?.stack || e); }
  });
  if (cards.day) {   // one machine alone leaves room for its whole day
    const [, note, block] = cards.day.children, m = all[0], grey = { color: '#aeabba', short: 'Memory' };
    const day = (key, color) => ({ id: key, color, points: smooth(x.feed.day(m.id, key), 10, Math.floor(state.now / 6e4) % 10, 15) });
    tag(note.children[0], m, 'CPU');
    tag(note.children[1], grey);
    lines(block.firstChild, [day('mem', grey.color), day('cpu', m.color)], { max: 100, marks: wholeDay(state.now, wall.tz) });
  }
}
