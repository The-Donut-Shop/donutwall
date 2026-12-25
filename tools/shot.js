// Takes a picture of the page and says what is wrong with it.
//   node tools/shot.js "/?mock=8" out.png [--size 1366x768] [--sharp 2] [--clip x,y,w,h] [--wait ms] [--load seconds] [--base http://hub:8110]
import { audit, launch, load, open } from './browser.js';
import { serve } from './serve.js';

const args = process.argv.slice(2), opt = (name, or) => { const i = args.indexOf('--' + name); return i < 0 ? or : args[i + 1]; };
const [address = '/?mock', file] = args.filter((a, i) => !a.startsWith('--') && !args[i - 1]?.startsWith('--'));
const [width, height] = opt('size', '1366x768').split('x').map(Number);
const server = opt('base') ? null : await serve(), base = opt('base', server && 'http://127.0.0.1:' + server.address().port), browser = await launch();
try {
  const { page, errors } = await open(browser, base + address, { width, height, sharp: +opt('sharp', 1), wait: +opt('wait', 2500) });
  if (file) {
    const c = opt('clip')?.split(',').map(Number);
    await page.screenshot({ path: file, ...c && { clip: { x: c[0], y: c[1], width: c[2], height: c[3] } } });
  }
  const wrong = [...errors, ...await audit(page)];
  console.log(wrong.length ? wrong.join('\n') : 'nothing wrong');
  if (opt('load')) {
    const l = await load(page, +opt('load'));
    console.log(`the page needs ${l.busy.toFixed(1)}% of a core, ${l.heap.toFixed(1)} MB, elements ${l.nodes.join(' -> ')}`);
  }
  process.exitCode = wrong.length ? 1 : 0;
} finally { await browser.close(); server?.close(); }
