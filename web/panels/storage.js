import { MANY, PERCENT, lines, niceMax, peak } from '../charts.js';
import { fmt } from '../feed.js';
import { css, list, paint, tag, text } from '../dom.js';

const LINE = 18;   // px; the least that a disk needs
let more = '';

export default {
  title: 'Storage',
  blocks: [
    { size: 'rows', caption: 'MB/s right now', columns: ['Reading', 'Writing'], row: m => m.io ? [fmt.fixed(m.io.rd / 1e6), fmt.fixed(m.io.wr / 1e6)] : [] },
    {
      size: 'chart', prio: 2, caption: 'Disks busy, last 15 minutes',
      canvas(el, x) { const s = x.recent('busy'); lines(el, s, { max: niceMax(peak(s), PERCENT) }); },
    },
    {
      size: 'rest', prio: 1, caption: () => ['Space used' + more, 'Free'], markup: '<div class="disks"></div>',
      draw(el, x) {
        // A disk without a size should be there and is not: that is worse than a full one.
        const all = x.machines.flatMap(m => m.disks.map(d => ({ ...d, m, p: d.total ? 100 * d.used / d.total : 101 })));
        const room = Math.min(x.machines.length > MANY ? 10 : 8, Math.floor(el.clientHeight / LINE)), { diskWarn, diskFull } = x.wall.limits;
        const top = new Set([...all].sort((a, b) => b.p - a.p).slice(0, room)), shown = all.filter(d => top.has(d));
        more = all.length > room ? `, the fullest ${room} of ${all.length}` : '';
        list(el.firstChild, shown.length, '<div><span></span><em></em><div class="bar"></div><b></b><span class="free"></span></div>', (line, [who, name, bar, share, free], i) => {
          const d = shown[i], again = shown[i - 1]?.m.id === d.m.id, bad = diskFull && d.p >= diskFull ? ' crit' : diskWarn && d.p >= diskWarn ? ' warn' : '';
          paint(line, d.m, `disk${d.m.online ? '' : ' dim'}${bad}${again ? ' again' : ''}`);
          tag(who, d.m);
          text(name, d.name);
          css(bar, '--v', d.total ? (d.p / 100).toFixed(3) : 0);
          text(share, d.total ? `${Math.round(d.p)}%` : '!');
          text(free, d.total ? fmt.bytes(d.total - d.used) : 'missing');
        });
      },
    },
  ],
};
