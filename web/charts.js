// The charts, drawn on canvas once a second. Every function takes the <canvas> it draws on. docs/panels.md has examples.
//
// A "series" is { points, color, dashed, name }. points are [0..1 from left to right, value]; NaN is a gap, not a zero.

const css = getComputedStyle(document.documentElement);
export const color = name => css.getPropertyValue('--' + name).trim();
const INK = color('ink'), INK2 = color('ink2'), INK3 = color('ink3'), GRID = color('grid');
const FONT = '12px Geist, sans-serif', NAME = '13px Geist, sans-serif';
const LEFT = 40;   // room for the labels of the vertical axis

let zoom = 1;
export const setZoom = z => { zoom = z; };   // the page is scaled as a whole; the charts stay sharp

function begin(el) {
  const r = (devicePixelRatio || 1) * zoom, w = el.clientWidth, h = el.clientHeight;
  if (el.width !== Math.round(w * r) || el.height !== Math.round(h * r)) { el.width = Math.round(w * r); el.height = Math.round(h * r); }
  const g = el.getContext('2d');
  g.setTransform(r, 0, 0, r, 0, 0);
  g.clearRect(0, 0, w, h);
  g.font = FONT;
  g.textBaseline = 'alphabetic';
  return [g, w, h];
}

// ---------- numbers ----------

// The first of the steps that is not below v: axes jump between a few round numbers instead of moving all the time.
export const niceMax = (v, steps) => steps.find(s => v <= s) ?? steps[steps.length - 1];
export const PERCENT = [10, 25, 50, 75, 100];
export const peak = series => Math.max(0, ...series.flatMap(s => s.points.map(p => p[1]).filter(v => v === v)));

// Running average over `win` values, taken every `per` values at fixed moments, so that a point keeps its height
// while it travels to the left. The last point is always "now"; a fixed point just before it is left out, because the
// two would sit on top of each other and draw a vertical hook.
export function smooth(a, per, phase, win = per) {
  const out = [], n = a.length;
  const at = i => {
    let sum = 0, k = 0;
    for (let j = Math.max(0, i - win + 1); j <= i; j++) if (a[j] === a[j]) { sum += a[j]; k++; }
    return a[i] === a[i] && k ? sum / k : NaN;
  };
  for (let i = 0; i < n - per / 2; i++) if ((i + 1 + phase) % per === 0) out.push([i / (n - 1), at(i)]);
  out.push([1, at(n - 1)]);
  return out;
}

// Averages over `per` values at fixed moments, oldest first; the last one is still filling up.
export function buckets(a, per, phase, n) {
  const out = [];
  for (let end = a.length - 1, start = end - phase % per; out.length < n; end = start - 1, start -= per) {
    let sum = 0, k = 0;
    for (let j = Math.max(0, start); j <= end; j++) if (a[j] === a[j]) { sum += a[j]; k++; }
    out.unshift(k ? sum / k : NaN);
  }
  return out;
}

// How many values fall into each of `bins` equal parts of min..max. The last part also takes everything above.
export function distribution(a, bins, min, max) {
  const c = new Array(bins).fill(0), w = (max - min) / bins;
  for (const v of a) if (v === v) c[Math.max(0, Math.min(bins - 1, Math.floor((v - min) / w)))]++;
  return c;
}

// ---------- lines ----------

// A smooth curve through all points that never swings past them (monotone cubic).
function curve(p) {
  const d = new Path2D(), n = p.length, slope = i => (p[i + 1][1] - p[i][1]) / (p[i + 1][0] - p[i][0]);
  const m = p.map((_, i) => { const a = slope(Math.max(0, i - 1)), b = slope(Math.min(n - 2, i)); return a * b > 0 ? 2 * a * b / (a + b) : 0; });
  d.moveTo(...p[0]);
  for (let i = 1; i < n; i++) {
    const h = (p[i][0] - p[i - 1][0]) / 3;
    d.bezierCurveTo(p[i - 1][0] + h, p[i - 1][1] + m[i - 1] * h, p[i][0] - h, p[i][1] - m[i] * h, p[i][0], p[i][1]);
  }
  return d;
}

// One line, with a soft fill down to `base` when `alpha` is given.
function trace(g, points, col, { dashed, width = 1.75, top, base, alpha } = {}) {
  let run = [];
  const flush = () => {
    if (run.length > 1) {
      const p = curve(run);
      if (alpha) {
        const f = new Path2D(p), gr = g.createLinearGradient(0, top, 0, base);
        f.lineTo(run[run.length - 1][0], base); f.lineTo(run[0][0], base); f.closePath();
        gr.addColorStop(0, col + alpha); gr.addColorStop(1, col + '06');
        g.fillStyle = gr; g.fill(f);
      }
      g.setLineDash(dashed ? [6, 4] : []);
      g.strokeStyle = col; g.lineWidth = width; g.lineJoin = g.lineCap = 'round'; g.stroke(p);
      g.setLineDash([]);
    } else if (run.length) { g.fillStyle = col; g.fillRect(run[0][0] - .9, run[0][1] - .9, 1.8, 1.8); }   // a single value between two gaps
    run = [];
  };
  for (const q of points) q[1] === q[1] ? run.push(q) : flush();
  flush();
}

// The labels below: [[0..1 from left to right, label]].
const QUARTER = [[0, '15 min ago'], [1 / 3, '10'], [2 / 3, '5'], [1, 'now']];

// An empty chart. rules: [[height 0..1, label]]. All charts share it, so they line up across the panels.
function frame(el, rules, marks = QUARTER) {
  const [g, w, h] = begin(el), L = LEFT, R = w - 5, T = 6, B = h - 18, x = p => L + (R - L) * p, y = f => B - (B - T) * f;
  g.strokeStyle = GRID; g.lineWidth = 1; g.fillStyle = INK3; g.textAlign = 'right';
  for (const [f, label] of rules) {
    const yy = Math.round(y(f)) + .5;
    g.beginPath(); g.moveTo(L, yy); g.lineTo(R, yy); g.stroke();
    g.fillText(label, L - 6, yy + 4);
  }
  for (const [p, label] of marks) {
    g.textAlign = p ? p < 1 ? 'center' : 'right' : 'left';
    g.fillText(label, p < 1 ? x(p) : w - 1, h - 3);
  }
  return { g, L, R, T, B, x, y };
}

// With many lines only the three highest keep their colour. They are chosen once a minute, and one of them stays until
// another is clearly higher, because lines that change their colour all the time are worse than any order.
const LIT = 3, QUIET = '#4c485c';
export const MANY = 6;   // so many lines can still be told apart
function highest(el, series) {
  const minute = Math.floor(performance.now() / 6e4), was = el._lit;
  if (was?.minute !== minute || was.n !== series.length) {
    const mean = s => { const v = s.points.map(p => p[1]).filter(v => v === v); return v.reduce((a, b) => a + b, 0) / (v.length || 1); };
    const score = new Map(series.map(s => [s, mean(s) * (was?.ids.has(s.id) ? 1.1 : 1)]));
    el._lit = { minute, n: series.length, ids: new Set([...series].sort((a, b) => score.get(b) - score.get(a)).slice(0, LIT).map(s => s.id)) };
  }
  return el._lit.ids;
}

// One line per series, all on the same scale from min to max.
export function lines(el, series, { max, min = 0, unit = '%', marks }) {
  const { g, R, x, y } = frame(el, [[0, min ? min + unit : '0'], [.5, ''], [1, max + unit]], marks);
  const at = v => y((Math.max(min, Math.min(v, max)) - min) / (max - min)), draw = (s, look) => trace(g, s.points.map(([p, v]) => [x(p), at(v)]), s.color, { ...s, ...look });
  let lit = series;
  if (series.length > MANY) {
    const ids = highest(el, series);
    for (const s of series) if (!ids.has(s.id)) draw({ ...s, color: QUIET }, { dashed: false, width: 1.25 });
    lit = series.filter(s => ids.has(s.id));
  }
  for (const s of lit) draw(s);
  for (const s of lit) {
    const v = s.points[s.points.length - 1][1];
    if (v === v) { g.beginPath(); g.arc(R, at(v), 3, 0, 7); g.fillStyle = s.color; g.fill(); }
  }
}

// The same measure for each series, one row each, in line with the rows of the tables in the panels beside it.
// marks: [[0..1, label]] below; note: words in the middle when there is little to see yet.
export function strips(el, series, { max, min = 0, row, marks = [], note, who = 44 }) {
  const [g, w, h] = begin(el), L = Math.max(72, who + 24), R = w - 5;
  series.forEach((s, i) => {
    const top = i * row + 3, base = (i + 1) * row - Math.min(5.5, row / 5), mid = i * row + row / 2;
    if (row >= 20) { g.strokeStyle = GRID; g.lineWidth = 1; g.beginPath(); g.moveTo(L, base); g.lineTo(R, base); g.stroke(); }
    const drop = row >= 28 ? 6 : 5;   // from the middle of the row to the line the letters stand on
    square(g, 0, mid + drop - 9, s);
    g.fillStyle = INK; g.textAlign = 'left'; g.font = NAME; g.fillText(shorten(g, s.name, L - 20), 16, mid + drop); g.font = FONT;
    trace(g, s.points.map(([p, v]) => [L + (R - L) * p, base - (base - top) * (Math.max(min, Math.min(v, max)) - min) / (max - min)]), s.color, { top, base, alpha: '55' });
  });
  g.fillStyle = INK3;
  for (const [p, label] of marks) { g.textAlign = p < 1 ? 'center' : 'right'; g.fillText(label, p < 1 ? L + (R - L) * p : w - 1, h - 3); }
  if (note && series.length) { g.textAlign = 'center'; g.fillText(note, (L + R) / 2, series.length * row / 2 + 4); }
}

// The small square in a machine's colour; hollow when two machines have to share a colour.
function square(g, x, y, s) {
  g.beginPath();
  if (s.dashed) { g.roundRect(x + 1, y + 1, 7, 7, 1.5); g.strokeStyle = s.color; g.lineWidth = 2; g.stroke(); return; }
  g.roundRect(x, y, 9, 9, 2); g.fillStyle = s.color; g.fill();
}

function shorten(g, text, width) {
  if (g.measureText(text).width <= width) return text;
  while (text.length > 1 && g.measureText(text + '…').width > width) text = text.slice(0, -1);
  return text.trimEnd() + '…';
}

export function textWidth(text) {
  const g = document.createElement('canvas').getContext('2d');
  g.font = NAME;
  return g.measureText(text).width;
}

// ---------- bars ----------

// Two directions in bars that grow up and down from one zero line, the series stacked. up, down: one array of values per series.
export function flow(el, series, up, down, { max, labels }) {
  const end = max < 1e4 ? String(max) : max / 1000 + 'k', { g, L, R, T, B, y } = frame(el, [[0, end], [.5, '0'], [1, end]]), n = up[0]?.length ?? 0, zero = Math.round(y(.5)), H = (B - T) / 2;
  g.fillStyle = INK2; g.textAlign = 'right';
  g.fillText(labels[0], L - 6, y(.75) + 4); g.fillText(labels[1], L - 6, y(.25) + 4);
  for (const [sets, dir] of [[up, -1], [down, 1]]) for (let i = 0; i < n; i++) {
    const x0 = Math.round(L + (R - L) * i / n), x1 = Math.round(L + (R - L) * (i + 1) / n) - 1;
    let sum = 0;
    if (sets.some(v => v[i] === v[i])) { g.fillStyle = INK3; g.fillRect(x0, zero, x1 - x0 + 1, 1); }   // quiet, but not missing
    sets.forEach((vals, k) => {
      const from = Math.round(H * Math.min(1, sum / max)), to = Math.round(H * Math.min(1, (sum += vals[i] || 0) / max));
      if (to > from) { g.fillStyle = series[k].color + (series[k].dashed ? '70' : 'cc'); g.fillRect(x0, dir < 0 ? zero - to : zero + 1 + from, x1 - x0, to - from); }
    });
  }
}

// groups: for every place on the horizontal axis the values of all series, side by side or stacked.
// ticks: [[value, label]], marks: [[0..1, label]], tag: this group gets the word "now".
export function histogram(el, groups, colors, { max, ticks, marks, gap = 1, stacked = false, tag = -1 }) {
  const [g, w, h] = begin(el), L = ticks.some(t => t[1]) ? LEFT : 0, T = tag < 0 ? 6 : 16, B = 18, pw = w - L - 5, ph = h - T - B, n = groups.length;
  g.lineWidth = 1; g.textAlign = 'right';
  for (const [v, label] of ticks) {
    const yy = Math.round(T + ph * (1 - v / max)) + .5;
    g.strokeStyle = GRID; g.beginPath(); g.moveTo(L, yy); g.lineTo(w - 5, yy); g.stroke();
    g.fillStyle = INK3;
    if (label) g.fillText(label, L - 6, yy + 4);
  }
  const slot = pw / n, k = stacked ? 1 : colors.length, bw = (slot - gap - (k - 1)) / k, round = Math.min(2, bw / 2);
  groups.forEach((vals, i) => {
    let sum = 0;
    vals.forEach((v, j) => {
      if (!(v > 0)) return;
      const bh = Math.max(1, ph * Math.min(1, v / max)), x = L + i * slot + gap / 2 + (stacked ? 0 : j * (bw + 1));
      g.fillStyle = typeof colors[j] === 'function' ? colors[j](i) : colors[j];
      g.beginPath();
      if (stacked) { g.rect(x, T + ph * (1 - Math.min(1, (sum + v) / max)), bw, Math.max(1, ph * v / max - 1)); sum += v; }
      else g.roundRect(x, T + ph - bh, bw, bh, [round, round, 0, 0]);
      g.fill();
    });
  });
  g.fillStyle = INK3;
  for (const [p, label] of marks) { g.textAlign = p < .03 ? 'left' : p > .97 ? 'right' : 'center'; g.fillText(label, p > .97 ? w - 1 : L + pw * p, h - 3); }
  if (tag >= 0) {
    const high = Math.max(...groups.slice(Math.max(0, tag - 3), tag + 4).flat());
    g.fillStyle = INK; g.textAlign = 'center';
    g.fillText('now', Math.max(13, Math.min(L + (tag + .5) * slot, w - 13)), T + ph * (1 - high / max) - 5);
  }
}

// ---------- rings ----------

const R0 = 45.5, ROUND = 2 * Math.PI * R0;

// The markup of a ring with room for `n` parts; ring() finds its circles and fills them.
export const dial = n => `<svg viewBox="0 0 100 100">${`<circle cx="50" cy="50" r="${R0}"/>`.repeat(n + 1)}</svg><b></b>`;

export function arcs(box) {
  return [...box.querySelectorAll('circle')].slice(1).map(c => { c.setAttribute('transform', 'rotate(-90 50 50)'); c.setAttribute('stroke-dasharray', '0 999'); return c; });
}

// parts: [[share 0..1, colour, see-through?]]
export function ring(circles, parts) {
  let at = 0;
  const gap = parts.filter(p => p[0] > 0).length > 1 ? 2 : 0;
  circles.forEach((c, i) => {
    const [share, col, light] = parts[i] ?? [0, 'none'], len = Math.max(0, Math.min(1, share) * ROUND - gap);
    c.setAttribute('stroke-dasharray', `0 ${(at * ROUND).toFixed(1)} ${len.toFixed(1)} 999`);
    c.style.stroke = col;
    c.style.opacity = share > 0 ? light ? .5 : 1 : 0;
    at += share;
  });
}
