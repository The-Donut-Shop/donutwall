// Opens the page in Chrome and looks for what must not happen on a wall: errors, text that is cut off or too small,
// anything outside the screen, and files from elsewhere.
import fs from 'node:fs';
import puppeteer from 'puppeteer-core';

const CHROME = [process.env.CHROME, 'C:/Program Files/Google/Chrome/Application/chrome.exe', 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'];

export function launch() {
  const executablePath = CHROME.find(f => f && fs.existsSync(f));
  if (!executablePath) throw new Error('no Chrome found; set CHROME=/path/to/chrome');
  return puppeteer.launch({ executablePath, headless: true, args: ['--hide-scrollbars', '--mute-audio', '--force-color-profile=srgb', ...process.getuid?.() === 0 || process.env.CI ? ['--no-sandbox'] : []] });
}

export async function open(browser, url, { width = 1366, height = 768, sharp = 1, wait = 2500 } = {}) {
  const page = await browser.newPage(), errors = new Set(), base = new URL(url).origin;
  await page.setViewport({ width, height, deviceScaleFactor: sharp });
  page.on('pageerror', e => errors.add('error: ' + e.message));
  page.on('console', m => { if (m.type() === 'error') errors.add('console: ' + m.text()); });
  page.on('requestfailed', r => { if (!r.url().includes('/api/stream')) errors.add('failed: ' + r.url()); });
  page.on('response', r => { if (r.status() >= 400) errors.add(`${r.status()} ${r.url()}`); });
  page.on('request', r => { if (!r.url().startsWith(base) && !/^(data|blob):/.test(r.url())) errors.add('from elsewhere: ' + r.url()); });
  await page.goto(url, { waitUntil: 'load', timeout: 30000 });
  await new Promise(r => setTimeout(r, wait));
  return { page, errors };
}

// What is wrong with how it looks. Text may be cut only where the page does so on purpose: with an ellipsis.
export const audit = page => page.evaluate(() => {
  const wrong = new Set(), say = (what, el) => wrong.add(`${what}: "${el.textContent.trim().slice(0, 40)}"`);
  const scale = document.body.getBoundingClientRect().width / 1366;
  if (document.documentElement.scrollWidth > innerWidth + 1 || document.documentElement.scrollHeight > innerHeight + 1) wrong.add('the page scrolls');
  for (const el of document.querySelectorAll('body *')) {
    if (![...el.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())) continue;
    const s = getComputedStyle(el), r = el.getBoundingClientRect();
    if (s.visibility === 'hidden' || s.display === 'none' || !r.width || el.closest('.off .gauges')) continue;
    if (parseFloat(s.fontSize) < 12) say('smaller than 12px', el);
    if (r.left < -1 || r.top < -1 || r.right > innerWidth + 1 || r.bottom > innerHeight + 1) say('outside the screen', el);
    const panel = el.closest('.panel')?.getBoundingClientRect();
    if (panel && (r.left < panel.left - 1 || r.right > panel.right + 1 || r.top < panel.top - 1 || r.bottom > panel.bottom + 1)) say('outside its panel', el);
    if (el.scrollWidth > el.clientWidth + 1 && el.clientWidth && s.overflowX !== 'visible' && s.textOverflow !== 'ellipsis') say('cut off', el);
  }
  // Two pieces of text in one card or panel must not lie on top of each other.
  const seen = (el, box) => {   // the part of its text that can be seen
    const range = document.createRange();
    range.selectNodeContents(el);
    let { left, top, right, bottom } = range.getBoundingClientRect();
    for (let e = el; e && e !== box; e = e.parentElement) if (getComputedStyle(e).overflowX !== 'visible') {
      const c = e.getBoundingClientRect();
      left = Math.max(left, c.left); top = Math.max(top, c.top); right = Math.min(right, c.right); bottom = Math.min(bottom, c.bottom);
    }
    return { left, top, right, bottom, width: right - left };
  };
  for (const box of document.querySelectorAll('.panel, .top')) {
    const all = [...box.querySelectorAll('*')].filter(el => [...el.childNodes].some(n => n.nodeType === 3 && n.textContent.trim()) && getComputedStyle(el).visibility !== 'hidden').map(el => [el, seen(el, box)]).filter(([, r]) => r.width > 0);
    for (let i = 0; i < all.length; i++) for (let j = 0; j < i; j++) {
      const [a, p] = all[i], [b, q] = all[j];
      if (a.contains(b) || b.contains(a)) continue;
      const w = Math.min(p.right, q.right) - Math.max(p.left, q.left), h = Math.min(p.bottom, q.bottom) - Math.max(p.top, q.top);
      if (w > 1.5 * scale && h > 5 * scale) wrong.add(`on top of each other: "${b.textContent.trim().slice(0, 24)}" and "${a.textContent.trim().slice(0, 24)}"`);
    }
  }
  return [...wrong];
});

// Percent of one processor core that the page's own thread needs.
export async function load(page, seconds) {
  const c = await page.createCDPSession();
  await c.send('Performance.enable');
  const read = async () => Object.fromEntries((await c.send('Performance.getMetrics')).metrics.map(x => [x.name, x.value]));
  const a = await read();
  await new Promise(r => setTimeout(r, seconds * 1000));
  const b = await read(), t = b.Timestamp - a.Timestamp;
  return { busy: 100 * (b.TaskDuration - a.TaskDuration) / t, heap: b.JSHeapUsedSize / 1e6, nodes: [a.Nodes, b.Nodes] };
}
