import { color, histogram } from '../charts.js';
import { DAY, fmt } from '../feed.js';
import { cls, figure, text } from '../dom.js';

let last;   // a single lost ping is normal and shows in "lost"

// Whole minutes without any answer, counted only while the hub was watching.
function outages({ feed, state, wall }) {
  if (!state.wan) return '';
  if (!state.wan.up) return { text: 'offline', tone: 'bad' };
  const watched = feed.day('hub', 'on'), rtt = feed.day('wan', 'rtt'), from = watched.findIndex(v => v === 1);
  let down = 0;
  for (let i = 0; i < DAY; i++) if (watched[i] === 1 && rtt[i] !== rtt[i]) down++;
  if (down) return { text: `down ${fmt.dur(down * 60)} in 24 h`, tone: 'late' };
  return from < 0 ? '' : from > 60 ? `no outage since ${fmt.since(state.now - (DAY - 1 - from) * 6e4, wall.tz, state.now)}` : 'no outage in 24 h';
}

export default {
  title: 'Internet',
  height: 192,
  note: outages,
  blocks: [
    {
      size: 36, prio: 1, markup: '<div class="ping"><b></b><span></span></div>',
      draw(el, { state: { wan } }) {
        const [big, facts] = el.firstChild.children;
        if (wan?.rtt != null) last = fmt.ms(wan.rtt);
        cls(big, !wan || wan.up ? '' : 'bad');
        figure(big, !wan ? ['–', 'not watched'] : !wan.up || !last ? ['no answer', ''] : [last, 'ms ping']);
        text(facts, wan ? `${wan.loss.toFixed(wan.loss < 10 ? 1 : 0)}% lost` + (wan.router != null ? `, router ${fmt.ms(wan.router)} ms` : '') : '');
      },
    },
    {
      size: 'rest', prio: 2, caption: 'Ping, last hour',
      canvas(el, { state: { wan } }) {
        const counts = wan?.hist.counts ?? [0], bin = wan?.hist.binMs ?? 1, span = counts.length * bin, now = wan?.rtt == null ? -1 : Math.min(counts.length - 1, Math.floor(wan.rtt / bin));
        histogram(el, counts.map(v => [v]), [i => color(i === now ? 'ink' : 'ink3')], {
          max: Math.max(...counts, 1), tag: now, ticks: [[0, '']], marks: [[0, '0'], [.25, String(span / 4)], [.5, String(span / 2)], [.75, String(span * .75)], [1, span + '+ ms']],
        });
      },
    },
  ],
};
