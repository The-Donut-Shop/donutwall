// The page: header, cards, panels. It is drawn for a screen of 1366 x 768 and scaled as a whole to any other.

import { connect, fmt } from './feed.js';
import { setZoom, textWidth } from './charts.js';
import { arrangeCards, boxes, drawCards, shape } from './cards.js';
import { arrange, drawPanels } from './layout.js';
import { list, text } from './dom.js';

const $ = id => document.getElementById(id), WIDTH = 1366, HEIGHT = 768;

function fit() {
  const zoom = Math.min(innerWidth / WIDTH, innerHeight / HEIGHT);
  setZoom(zoom);
  document.body.style.transform = Math.abs(zoom - 1) < .002 ? '' : `translate(${(innerWidth - WIDTH * zoom) / 2}px, ${(innerHeight - HEIGHT * zoom) / 2}px) scale(${zoom})`;
}
addEventListener('resize', fit);
fit();
document.documentElement.classList.toggle('screen', new URLSearchParams(location.search).has('screen'));   // no mouse pointer on the wall

// ---------- header ----------

// What is going on, in one line: [level, words] for each pill, and plain words after them.
function status({ state: s, wall, all }) {
  if (s.link === 'lost') return [[['crit', `No connection to the hub since ${fmt.since(s.now, wall.tz)}, these are the last known numbers`]]];
  if (s.alerts.length) return [s.alerts.slice(0, 2).map(a => [a.level, a.text]), s.alerts.length > 2 ? `+${s.alerts.length - 2} more` : ''];
  const docker = all.filter(m => m.online && m.ctr).map(m => boxes(m, wall.limits)), sum = key => docker.reduce((n, c) => n + c[key], 0), sick = sum('sick'), running = sum('running');
  if (sick) return [[['info', sick === 1 ? '1 container just became unhealthy' : `${sick} containers just became unhealthy`]]];   // the hub waits 3 minutes before it raises an alert
  const n = all.length, on = all.filter(m => m.online).length;
  const machines = n === 1 ? (on && all[0].uptime ? `Up ${fmt.dur(all[0].uptime)}` : '') : on < n ? `${on} of ${n} machines on` : n === 2 ? 'Both machines on' : `All ${n} machines on`;
  return [[['good', 'All good']], [machines, docker.length && `${running} container${running === 1 ? '' : 's'} running`].filter(Boolean).join(', ')];
}
const ICON = { good: '✓', info: 'i', warn: '!', crit: '!' };

function drawStatus([pills, words = '']) {
  list($('pills'), pills.length, '<span><i></i><span></span></span>', (el, [icon, say], i) => {
    const [level, what] = pills[i];
    el.className = 'pill ' + level;
    text(icon, ICON[level]);
    text(say, what);
  });
  text($('words'), words);
}

function clock(now, tz) {
  const t = fmt.clock(now, tz);
  text($('clock'), `${t.h}:${t.m}`);
  text($('date'), t.date);
}

// ---------- everything ----------

// Without "panels" in hub.json: what is useful for these machines.
function columns({ state: s, wall, all }) {
  if (wall.panels?.length) return wall.panels;
  return [['cpu'], ['storage'], ['network'], [...s.wan ? ['internet'] : [], all.some(m => m.ctr) ? 'containers' : 'memory']];
}

let cards = [], panels = [], built = '';

const feed = connect(state => {
  const all = state.order.map(id => state.m[id]), wall = state.wall, x = { state, wall, all, feed };
  document.title = wall.title;
  text($('title'), wall.title);
  document.body.classList.toggle('lost', state.link === 'lost');
  clock(state.link === 'lost' ? Date.now() : state.now, wall.tz);
  if (!all.length) return welcome(state);
  document.body.classList.remove('empty');
  drawStatus(status(x));
  x.who = Math.max(44, Math.min(72, Math.ceil(Math.max(...all.map(m => textWidth(m.short))))));   // room for names in tables and lists
  $('panels').style.setProperty('--who', x.who + 'px');

  const want = columns(x), key = JSON.stringify([want, shape(all)]);
  if (key !== built) {   // the first time, and when a machine joins or leaves
    built = key;
    cards = arrangeCards($('machines'), all);
    arrange($('panels'), want, all.length, () => { built = ''; }).then(made => { if (key === built) { panels = made; drawPanels(panels, x); } });
  }
  drawCards(cards, x);
  if (panels.length) drawPanels(panels, x);
});

function welcome(s) {
  const here = ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname) ? location.origin.replace(location.hostname, 'ADDRESS-OF-THE-SERVER') : location.origin;
  text($('how'), 'docker exec donutwall-hub donutwall add -hub ' + here);
  built = '';
  panels = [];
  document.body.classList.add('empty');
  drawStatus([s.link === 'lost' ? [['crit', 'No connection to the hub']] : s.alerts.slice(0, 2).map(a => [a.level, a.text])]);
}

let waited = 0;
setInterval(() => {
  if (feed.state?.link === 'lost') clock(Date.now(), feed.state.wall.tz);   // the clock keeps running without the hub
  if (!feed.state && ++waited > 5) drawStatus([[['crit', 'No connection to the hub yet']]]);
}, 1000);
document.fonts.load('13px Geist');
