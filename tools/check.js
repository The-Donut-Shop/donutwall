// Opens the page with every number of machines and in every state, and fails if anything is wrong with it:
// errors, text that is cut off, too small, on top of other text or outside its panel, files from elsewhere.
//   node tools/check.js            everything
//   node tools/check.js mock=5     only addresses that contain this
import { audit, launch, load, open } from './browser.js';
import { serve } from './serve.js';

const range = n => Array.from({ length: n }, (_, i) => i);
const every = 'cpu,storage|network,internet|containers,memory|graphics,temperature';
const pages = [
  ...range(17).map(n => ({ q: `mock=${n}` })),
  ...[1, 2, 3, 4, 6, 7, 10, 16].flatMap(n => [`mock=${n}&alerts`, `mock=${n}&off=desk,nas,pi,cam`, `mock=${n}&storm=server`, `mock=${n}&fresh&game`, `mock=${n}&lost`, `mock=${n}&plain`, `mock=${n}&long`]).map(q => ({ q })),
  ...[1, 3, 6, 9, 16].flatMap(n => [`mock=${n}&panels=${every}`, `mock=${n}&panels=memory|graphics|temperature`, `mock=${n}&panels=internet`, `mock=${n}&panels=containers|cpu,network`]).map(q => ({ q })),
  { q: 'mock=3', size: [1920, 1080] }, { q: 'mock=8', size: [1280, 1024] }, { q: 'mock=3', size: [2560, 1080] }, { q: 'mock=3', size: [390, 844] },
].filter(p => !process.argv[2] || p.q.includes(process.argv[2]));

const server = await serve(), base = `http://127.0.0.1:${server.address().port}/?`, browser = await launch();
let bad = 0;
const say = (p, wrong) => { if (wrong.length) { bad++; console.log(`\n${p.q}${p.size ? ' at ' + p.size.join(' x ') : ''}\n  ${wrong.join('\n  ')}`); } };
try {
  const queue = [...pages];
  await Promise.all(range(4).map(async () => {
    for (let p; (p = queue.shift());) {
      const [width, height] = p.size ?? [1366, 768], { page, errors } = await open(browser, base + p.q, { width, height, wait: 2300 });
      say(p, [...errors, ...await audit(page)]);
      await page.close();
    }
  }));

  if (!process.argv[2]) {   // it runs day and night, and must not get slower or bigger
    const { page } = await open(browser, base + 'mock=16', { wait: 3000 }), l = await load(page, 10);
    say({ q: `load with 16 machines: ${l.busy.toFixed(1)}% of a core` }, l.busy > 25 ? ['that is too much for a small computer that shows this day and night'] : []);
    await page.close();

    // A panel that does not work must not take the others down.
    const { page: p, errors } = await open(browser, base + 'mock=3&panels=nonsense|cpu', { wait: 2300 });
    const text = await p.evaluate(() => document.querySelector('#panels').innerText);
    say({ q: 'a panel that does not exist' }, [...text.includes('does not work') ? [] : ['nobody is told'], ...text.includes('Last 15 minutes') ? [] : ['the panel beside it is gone too'], ...errors.size ? [] : ['no error in the console']]);
    await p.close();

    // Nor must one that comes late, on a busy computer or because it waits for something, and it has to appear by itself.
    const slow = await browser.newPage(), pause = ms => new Promise(ok => setTimeout(ok, ms));
    await slow.setRequestInterception(true);
    slow.on('request', r => setTimeout(() => r.continue(), r.url().endsWith('/panels/storage.js') ? 9000 : 0));
    await slow.goto(base + 'mock=3', { waitUntil: 'load' });
    const shown = () => slow.evaluate(() => document.querySelector('#panels').innerText);
    await pause(7000);
    const early = await shown();
    await pause(4000);
    const late = await shown();
    say({ q: 'a panel that comes late' }, [...early.includes('Last 15 minutes') ? [] : ['the others wait for it'], ...early.includes('still loading') ? [] : ['nobody is told'], ...late.includes('Space used') ? [] : ['it never appears']]);
    await slow.close();
  }
} finally { await browser.close(); server.close(); }
console.log(bad ? `\n${bad} of ${pages.length} pages have a problem` : `${pages.length} pages, nothing wrong`);
process.exitCode = bad ? 1 : 0;
