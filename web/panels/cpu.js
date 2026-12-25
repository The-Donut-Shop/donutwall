import { MANY, PERCENT, distribution, histogram, lines, niceMax, peak, strips } from '../charts.js';

let top = 100;   // the 24-hour lines and the hours below are drawn from 0 to this

export default {
  title: 'CPU',
  blocks: [
    {
      size: 'rows', caption: () => `Last 24 hours, each from 0 to ${top}%`,
      canvas(el, x) {
        const s = x.day('cpu');
        top = niceMax(peak(s), PERCENT);
        strips(el, s, { max: top, row: x.row, who: x.who, marks: x.marks, note: x.recorded('cpu') });
      },
    },
    {
      size: 'chart', prio: 1, caption: x => 'Last 15 minutes' + (x.machines.length > MANY ? ', the 3 busiest in colour' : ''),
      canvas(el, x) { const s = x.recent('cpu'); lines(el, s, { max: niceMax(peak(s), PERCENT) }); },
    },
    {
      size: 'rest', prio: 2, caption: x => `${x.machines.length > 4 ? 'Machine hours' : 'Hours'} spent at each load, last 24 hours`,
      canvas(el, x) {
        const all = x.machines.map(m => distribution(x.feed.day(m.id, 'cpu'), 10, 0, top).map(v => v / 60)), stacked = all.length > 4;   // side by side the bars would get too thin
        const groups = Array.from({ length: 10 }, (_, i) => all.map(h => h[i])), high = Math.max(...groups.map(g => stacked ? g.reduce((a, b) => a + b, 0) : Math.max(0, ...g)));
        const max = niceMax(high, [1, 2, 4, 8, 12, 16, 24, 48, 72, 96, 144]);
        histogram(el, groups, x.machines.map(m => m.color), {
          max, stacked, gap: 5, ticks: [[0, '0'], [max / 2, ''], [max, max + ' h']], marks: [[0, '0%'], [.5, top / 2 + '%'], [1, top === 100 ? '100%' : top + '+ %']],
        });
      },
    },
  ],
};
