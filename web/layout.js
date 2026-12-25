// Puts the panels on the page. A panel is one file in panels/, or in your own config/panels/: a title and a few blocks.
// The layout decides how high they are and which of them fit, so that lines and captions of all full-height panels stay
// in step, whether there is one machine or sixteen. docs/panels.md explains how to write one.

import { css, list, make, tag, text } from './dom.js';
import { DAY, fmt } from './feed.js';
import { smooth } from './charts.js';

const HEIGHT = 496, GAP = 10, FRAME = 26, TITLE = 20, CAPTION = 24;   // px; FRAME = padding and border of a panel

// A full-height panel has three bands: one line per machine, a chart, and the rest. From seven machines on the lines
// need so much room that only one more band fits.
function bands(n) {
  const three = n <= 6, row = three ? [28, 28, 28, 28, 28, 24, 22][n] : Math.min(28, Math.floor(256 / n)), rows = n * row + 18;   // 18: the labels of a time axis
  return { three, row, rows, chart: Math.round(.449 * (374 - rows)) };
}
const figure = row => row >= 28 ? 20 : row >= 21 ? 16 : 13;   // type size of the numbers in a line

// ---------- building ----------

async function load(name) {
  try {
    const panel = (await import(`./panels/${name}.js`)).default;
    if (!Array.isArray(panel?.blocks)) throw new Error('it needs "export default { title, blocks: [...] }"');
    return { ...panel, name };
  } catch (e) {
    console.error(`panel ${name}:`, e);
    return { name, title: name, blocks: [{ size: 'rest', markup: '<p class="broken"></p>', draw: el => text(el.firstChild, `This panel does not work: ${e.message}`) }] };
  }
}

// The others do not wait for a panel that takes long, because of an "await" in its file or a busy computer. `again` is
// called when it is there.
async function soon(name, again) {
  const panel = load(name), there = await Promise.race([panel, new Promise(ok => setTimeout(ok, 5000))]);
  if (!there) panel.then(again);
  return there ?? { name, title: name, blocks: [{ size: 'rest', markup: '<p class="broken">This panel is still loading</p>' }] };
}

const byPrio = blocks => [...blocks].sort((a, b) => (a.prio ?? 9) - (b.prio ?? 9));
const captionHeight = b => b.caption || b.columns ? CAPTION : 0;

// Which blocks are shown, each with its height in px; undefined = everything that is left.
function measure(panel, height, n) {
  const { three, row, rows, chart } = bands(n), full = height === HEIGHT;
  const blocks = !full && panel.stacked || panel.blocks, room = height - FRAME - TITLE;
  const size = b => typeof b.size === 'function' ? b.size(n) : typeof b.size === 'number' ? b.size : b.size === 'rows' ? rows : undefined;
  let shown;
  if (full && three) shown = blocks.slice(0, 3);
  else if (full) {
    const lines = blocks.find(b => b.size === 'rows'), others = byPrio(blocks.filter(b => b.size !== 'rows'));
    shown = lines ? [lines, others[0]] : others.slice(0, 2);
  } else {   // two panels share a column: the most important block, and more as long as there is room
    let left = room;
    shown = byPrio(blocks).filter((b, i) => {
      const need = captionHeight(b) + (size(b) ?? b.min ?? 80);
      if (i && need > left) return false;
      left -= need;
      return true;
    });
  }
  shown = blocks.filter(b => shown.includes(b));
  const last = shown.findLast(b => size(b) === undefined) ?? shown.at(-1);
  return shown.map((b, i) => ({
    b, row, caption: captionHeight(b) && (full && i === 2 ? CAPTION + 4 : CAPTION),
    height: b === last ? undefined : size(b) ?? (full ? chart : Math.round(room * .45) - CAPTION),
  }));
}

function build(panel, height, n) {
  const el = make('section', 'panel topic', '<h2></h2><p class="note"></p>'), parts = measure(panel, height, n), tracks = [TITLE + 'px'];
  el.dataset.panel = panel.name;
  for (const p of parts) {
    const { b } = p;
    if (p.caption) {
      p.cap = el.appendChild(make('h3', b.columns ? 'columns' : ''));
      tracks.push(p.caption + 'px');
    }
    tracks.push(p.height === undefined ? 'minmax(0, 1fr)' : p.height + 'px');
    const body = el.appendChild(make('div', 'block', b.markup));
    p.inner = b.canvas ? body.appendChild(make('canvas')) : body;
    for (const part of [p.cap, body]) if (part) css(part, '--columns', b.columns?.length ?? 1);
    css(body, '--row', p.row + 'px');
    css(body, '--figure', Math.min(figure(p.row), b.columns?.length > 2 ? 16 : 99) + 'px');   // three numbers side by side need more room
  }
  el.style.gridTemplateRows = tracks.join(' ');
  return { panel, el, parts, title: el.children[0], note: el.children[1] };
}

// One panel gets the whole column. Of two, one may say how high it wants to be.
function heights([a, b]) {
  if (!b) return [HEIGHT];
  const free = HEIGHT - GAP, first = !a.height === !b.height ? free / 2 : a.height ?? free - b.height;
  return [first, free - first];
}

export async function arrange(root, columns, n, again) {
  const made = [], cols = [];
  for (const panels of await Promise.all(columns.map(names => Promise.all(names.map(name => soon(name, again)))))) {
    const col = make('div', 'column'), h = heights(panels);
    col.style.gridTemplateRows = h.map(v => v + 'px').join(' ');
    panels.forEach((p, i) => { const one = build(p, h[i], n); made.push(one); col.append(one.el); });
    cols.push(col);
  }
  root.style.gridTemplateColumns = `repeat(${cols.length}, minmax(0, 1fr))`;
  root.replaceChildren(...cols);
  return made;
}

// ---------- drawing, once a second ----------

// Labels for a time axis of 24 hours: every six hours on the clock. [[0..1 from left to right, label]]
export function dayMarks(now, tz) {
  const c = fmt.clock(now, tz), out = [], local = DAY + +c.h * 60 + +c.m + now / 60000 % 1;
  for (let m = Math.ceil((local - DAY + 1) / 360) * 360; m <= local; m += 360) {
    const p = 1 - (local - m) / (DAY - 1);
    if (p > .05 && p < .77) out.push([p, String(Math.floor(m / 60) % 24).padStart(2, '0') + ':00']);
  }
  return [...out, [1, 'now']];
}

// The same for a chart that also says where it begins; a mark that would touch that label is left out.
export const wholeDay = (now, tz) => [[0, '24 h ago'], ...dayMarks(now, tz).filter(([p]) => p > .3)];

// What every function of a panel gets as x.
function context(panel, base) {
  const { state, feed, all, wall } = base, machines = panel.use ? all.filter(panel.use) : all;
  const sec = Math.floor(state.now / 1000), min = Math.floor(sec / 60);
  const series = from => machines.map(m => ({ points: from(m.id), color: m.color, dashed: m.alt, name: m.short, id: m.id }));
  return { ...base, machines, sec, min,
    recent: key => series(id => smooth(feed.recent(id, key), 10, sec % 10)),   // the last 15 minutes, a point every 10 seconds
    day: key => series(id => smooth(feed.day(id, key), 10, min % 10, 15)),     // the last 24 hours, a point every 10 minutes
    marks: dayMarks(state.now, wall.tz), wholeDay: wholeDay(state.now, wall.tz),
    recorded(key) {   // words for a chart over 24 hours in which there is little to see yet
      const begin = Math.min(DAY, ...machines.map(m => feed.day(m.id, key).findIndex(v => v === v)).filter(i => i >= 0));
      return begin === DAY ? 'Nothing recorded yet' : begin > 1200 ? `Recording since ${fmt.since(state.now - (DAY - 1 - begin) * 6e4, wall.tz, state.now)}` : '';
    },
  };
}

export function drawPanels(made, base) {
  for (const p of made) {
    try {
      const x = context(p.panel, base), value = v => typeof v === 'function' ? v(x) : v;
      text(p.title, value(p.panel.title) ?? p.panel.name);
      note(p.note, value(p.panel.note));
      for (const { b, cap, inner, row } of p.parts) {
        const y = { ...x, row };
        if (b.row) table(inner, y, b);
        else if (b.canvas) b.canvas(inner, y);
        else b.draw?.(inner, y);
        if (cap) {   // after the drawing, so that it can say what was drawn
          const all = [].concat(value(b.caption) ?? '', b.columns ?? []);
          list(cap, all.length, '<span></span>', (el, _, i) => text(el, all[i]));
        }
      }
    } catch (e) { console.error(`panel ${p.panel.name}:`, e?.stack || e); }   // one broken panel must not stop the others
  }
}

// The words at the top right: a text, { text, tone: 'late' or 'bad' }, or a list of machines for a legend.
function note(el, v) {
  if (Array.isArray(v)) list(el, v.length, '<span></span>', (item, _, i) => tag(item, v[i]));
  else list(el, v ? 1 : 0, '<span></span>', item => { item.className = v.tone ?? ''; text(item, v.text ?? v); });
}

// One line per machine with a few numbers. row(m, x) returns them; what is not known gets a dash.
function table(el, x, b) {
  list(el, x.machines.length, '<div><span></span></div>', (line, [who], i) => {
    const m = x.machines[i], values = m.online ? b.row(m, x) : [];
    line.className = m.online ? 'line' : 'line dim';
    tag(who, m);
    while (line.childElementCount <= b.columns.length) line.append(make('b'));
    b.columns.forEach((_, k) => text(line.children[k + 1], values[k] ?? (m.online || !k ? '–' : '')));
  });
}
