import { lines, strips } from '../charts.js';
import { fmt } from '../feed.js';
import { cls, css, list, tag, text } from '../dom.js';

const LINE = 27, share = m => m.mem.total ? 100 * m.mem.used / m.mem.total : 0;   // px, percent
let more = '';

export default {
  title: 'Memory',
  use: m => m.mem.total,
  blocks: [
    { size: 'rows', caption: 'GB right now', columns: ['Used', 'Free'], row: m => [fmt.gb(m.mem.used), fmt.gb(m.mem.total - m.mem.used)] },
    { size: 'chart', prio: 1, caption: 'Used, last 15 minutes', canvas: (el, x) => lines(el, x.recent('mem'), { max: 100 }) },
    { size: 'rows', prio: 2, caption: 'Last 24 hours, each from 0 to 100%', canvas: (el, x) => strips(el, x.day('mem'), { max: 100, row: x.row, who: x.who, marks: x.marks, note: x.recorded('mem') }) },
  ],
  stacked: [   // when it shares a column with another panel
    {
      size: n => Math.min(n, 8) * LINE + 4, prio: 1, caption: () => 'Used right now' + more, markup: '<div class="uses"></div>',
      draw(el, x) {
        const room = Math.max(1, Math.floor(el.clientHeight / LINE)), top = new Set([...x.machines].sort((a, b) => share(b) - share(a)).slice(0, room)), shown = x.machines.filter(m => top.has(m)), limit = x.wall.limits.memory;
        more = x.machines.length > room ? `, the fullest ${room} of ${x.machines.length}` : '';
        list(el.firstChild, shown.length, '<div><span></span><div class="bar"></div><b></b><em></em></div>', (line, [who, bar, much, size], i) => {
          const m = shown[i];
          tag(who, m);
          cls(line, `use mc${m.online ? '' : ' dim'}${limit && share(m) >= limit ? ' warn' : ''}`);
          css(line, '--m', m.color);
          css(bar, '--v', (share(m) / 100).toFixed(3));
          text(much, `${Math.round(share(m))}%`);
          text(size, `${fmt.gb(m.mem.used)} of ${fmt.gb(m.mem.total)} GB`);
        });
      },
    },
    { size: 'rest', prio: 2, caption: 'Last 24 hours', canvas: (el, x) => lines(el, x.day('mem'), { max: 100, marks: x.wholeDay }) },
  ],
};
