import { MANY, arcs, buckets, color, dial, flow, niceMax, ring } from '../charts.js';
import { fmt } from '../feed.js';
import { css, figure, list, tag, text } from '../dom.js';

const MBIT = 8e-6, STEPS = [.5, 1, 2, 5, 10, 20, 30, 50, 75, 100, 150, 200, 300, 500, 1000, 2500, 5000, 10000];
const sum = sets => (sets[0] ?? []).map((_, i) => sets.some(v => v[i] === v[i]) ? sets.reduce((all, v) => all + (v[i] || 0), 0) : NaN);

export default {
  title: 'Network',
  blocks: [
    { size: 'rows', caption: 'Mb/s right now', columns: ['Download', 'Upload'], row: m => m.net ? [fmt.fixed(m.net.rx * MBIT), fmt.fixed(m.net.tx * MBIT)] : [] },
    {
      size: 'chart', prio: 1, caption: x => `Traffic in Mb/s, last 15 minutes${x.machines.length > MANY ? ', all together' : ''}`,
      canvas(el, x) {
        const bars = key => x.machines.map(m => buckets(x.feed.recent(m.id, key), 20, x.sec, 45).map(v => v * MBIT)), down = bars('rx'), up = bars('tx');
        const max = niceMax(Math.max(0, ...[...sum(down), ...sum(up)].filter(v => v === v)), STEPS), look = { max, labels: ['Up', 'Down'] };
        if (x.machines.length > MANY) flow(el, [{ color: color('ink3') }], [sum(up)], [sum(down)], look);   // so many colours on top of each other would be confetti
        else flow(el, x.machines.map(m => ({ color: m.color })), up, down, look);
      },
    },
    {
      size: 'rest', prio: 2, caption: 'Traffic today, down and up', markup: '<div class="pie"><div class="dial"></div><div class="legendlist"></div></div>',
      draw(el, x) {
        const [round, names] = el.firstChild.children, on = x.machines.filter(m => m.net), one = on.length === 1 && on[0];
        let parts = one ? [{ m: one, name: 'Download', v: one.net.rxDay }, { m: one, name: 'Upload', v: one.net.txDay, light: true }]   // a ring of one machine would say nothing
          : on.map(m => ({ m, name: m.short, v: m.net.rxDay + m.net.txDay }));
        const all = parts.reduce((s, p) => s + p.v, 0), h = el.clientHeight, room = Math.max(2, Math.floor((h - 4) / 16));
        if (parts.length > room) {   // the largest, and the others together
          const top = new Set([...parts].sort((a, b) => b.v - a.v).slice(0, room - 1)), rest = parts.filter(p => !top.has(p));
          parts = [...parts.filter(p => top.has(p)), { m: { color: color('ink3') }, name: `${rest.length} others`, v: rest.reduce((s, p) => s + p.v, 0) }];
        }
        if (round._n !== parts.length) { round.innerHTML = dial(parts.length); round._n = parts.length; round._arcs = arcs(round); }
        css(el, '--dial', Math.min(124, h - 2) + 'px');
        css(el, '--line', Math.min(28, Math.floor((h - 4) / Math.max(1, parts.length))) + 'px');
        ring(round._arcs, parts.map(p => [all ? p.v / all : 0, p.m.color, p.light]));
        figure(round.querySelector('b'), on.length ? fmt.split.bytes(all) : ['–', '']);
        list(names, parts.length, '<div><span></span><b></b></div>', (_, [who, much], i) => {
          tag(who, parts[i].m, parts[i].name, parts[i].light ? 'light' : '');
          text(much, fmt.bytes(parts[i].v));
        });
      },
    },
  ],
};
