// A small server for working on the page without a hub: node tools/serve.js, then open the address it prints with ?mock.
// Files from config/ take the place of built-in ones, as in the real hub.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
// The same limits as in internal/hub/serve.go, so that a panel that works here also works there.
const LIMITS = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src * data: blob:; connect-src *; object-src 'none'; base-uri 'none'";
const TYPE = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png', '.json': 'application/json', '.txt': 'text/plain' };

export function serve(port = 0) {
  return new Promise(ok => {
    const server = http.createServer((q, r) => {
      let p = path.posix.normalize(decodeURIComponent(new URL(q.url, 'http://x').pathname));
      if (p === '/') p = '/index.html';
      const own = p === '/custom.css' || /^\/panels\/[^/]+\.js$/.test(p) ? [path.join(root, 'config', p)] : [];
      const file = [...own, path.join(root, 'web', p)].find(f => f.startsWith(root) && fs.statSync(f, { throwIfNoEntry: false })?.isFile());
      if (!file) { r.writeHead(404); return r.end('not found'); }
      r.writeHead(200, { 'content-type': (TYPE[path.extname(file)] || 'application/octet-stream') + '; charset=utf-8', 'cache-control': 'no-store', 'content-security-policy': LIMITS });
      fs.createReadStream(file).pipe(r);
    }).listen(port, '127.0.0.1', () => ok(server));
  });
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const server = await serve(+process.argv[2] || 8977);
  console.log(`http://127.0.0.1:${server.address().port}/?mock`);
}
