import { lines, niceMax, peak, strips } from '../charts.js';

const degrees = v => v == null ? null : `${Math.round(v)} °C`;

export default {
  title: 'Temperature',
  use: m => m.temp != null || m.gpu?.temp != null,
  blocks: [
    { size: 'rows', caption: 'Right now', columns: ['Processor', 'Graphics'], row: m => [degrees(m.temp), degrees(m.gpu?.temp)] },
    { size: 'chart', prio: 1, caption: 'Last 15 minutes', canvas(el, x) { const s = x.recent('temp'); lines(el, s, { min: 20, max: niceMax(peak(s), [40, 60, 80, 100, 120]), unit: '°' }); } },
    { size: 'rows', prio: 2, caption: 'Last 24 hours, each from 20 to 100 °C', canvas: (el, x) => strips(el, x.day('temp'), { min: 20, max: 100, row: x.row, who: x.who, marks: x.marks, note: x.recorded('temp') }) },
  ],
};
