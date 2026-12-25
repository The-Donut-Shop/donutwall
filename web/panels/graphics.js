import { PERCENT, lines, niceMax, peak, strips } from '../charts.js';

const watts = v => v == null ? null : `${Math.round(v)} W`, degrees = v => v == null ? null : `${Math.round(v)} °C`;

export default {
  title: 'Graphics',
  use: m => m.gpu,
  blocks: [
    { size: 'rows', caption: 'Right now', columns: ['Load', 'Heat', 'Power'], row: m => m.gpu ? [`${Math.round(m.gpu.pct)}%`, degrees(m.gpu.temp), watts(m.gpu.watts)] : [] },
    { size: 'chart', prio: 1, caption: 'Load, last 15 minutes', canvas(el, x) { const s = x.recent('gpu'); lines(el, s, { max: niceMax(peak(s), PERCENT) }); } },
    { size: 'rows', prio: 2, caption: 'Load, last 24 hours, each from 0 to 100%', canvas: (el, x) => strips(el, x.day('gpu'), { max: 100, row: x.row, who: x.who, marks: x.marks, note: x.recorded('gpu') }) },
  ],
};
