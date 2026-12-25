import { textWidth } from '../charts.js';
import { fmt } from '../feed.js';
import { css, list, tag, text } from '../dom.js';

const LINE = 27;   // px
const docker = machines => machines.filter(m => m.ctr);
// The machines beside the title, if there is room for them; else every line says where it belongs.
const legend = machines => docker(machines).reduce((w, m) => w + textWidth(m.short) + 28, 0) <= 208;

export default {
  title: 'Containers',
  note: x => legend(x.machines) ? docker(x.machines) : '',
  blocks: [{
    size: 'rest', columns: ['CPU', 'Memory'], markup: '<div class="boxes"></div>',
    caption({ machines, wall }) {
      const on = docker(machines).filter(m => m.online), all = on.flatMap(m => m.ctr.list), silent = on.filter(m => !m.ctr.ready);
      if (!all.length) return !silent.length ? 'None to show' : silent.some(m => m.uptime > 0 && m.uptime < wall.limits.boot) ? 'Docker is still loading' : 'Docker does not answer';
      return all.some(c => c.mem != null) ? 'Using the most memory' : 'Using the most CPU';   // not every system counts the memory
    },
    draw(el, { machines }) {
      const all = docker(machines).flatMap(m => m.online ? m.ctr.list.map(c => ({ ...c, m })) : []), key = all.some(c => c.mem != null) ? 'mem' : 'cpu';
      const top = all.sort((a, b) => (b[key] ?? -1) - (a[key] ?? -1)).slice(0, Math.floor((el.clientHeight - 3) / LINE)), big = top[0]?.[key] || 1, plain = legend(machines);
      list(el.firstChild, top.length, '<div class="box"><span></span><div class="bar"></div><em></em><b></b></div>', (_, [name, bar, cpu, mem], i) => {
        const c = top[i];
        tag(name, c.m, c.name, plain ? 'plain' : '');
        css(bar, '--c', c.m.color);
        css(bar, '--v', ((c[key] ?? 0) / big).toFixed(3));
        text(cpu, c.cpu == null ? '–' : `${c.cpu.toFixed(1)}%`);
        text(mem, c.mem == null ? '–' : fmt.bytes(c.mem));
      });
    },
  }],
};
