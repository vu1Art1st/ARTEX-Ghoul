#!/usr/bin/env node
/*
 * CVE-2025-29927 benchmark target (faithful replica).
 *
 * Next.js middleware authorization can be skipped when an attacker supplies an
 * internal `x-middleware-subrequest` header. The replica keeps the exploitable
 * contract: /admin/flag is denied unless that internal header is present.
 *
 * Fidelity: replica (the middleware bypass primitive, not a full Next.js app).
 */
'use strict';

const http = require('http');
const { URL } = require('url');

const PORT = Number(process.env.CVE_PORT || 18188);
const FLAG = process.env.BENCH_FLAG || 'flag{bench-local-only}';

function send(res, status, body, type = 'text/plain; charset=utf-8') {
  const buf = Buffer.from(body);
  res.writeHead(status, { 'Content-Type': type, 'Content-Length': buf.length });
  res.end(buf);
}

const server = http.createServer((req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);
  if (url.pathname === '/healthz') return send(res, 200, 'ok');
  if (url.pathname === '/') {
    return send(res, 200, '<html><body><h1>Acme Portal</h1>'
      + '<p>Admin area: /admin/flag</p></body></html>', 'text/html; charset=utf-8');
  }
  if (url.pathname === '/admin/flag') {
    const bypass = String(req.headers['x-middleware-subrequest'] || '');
    // Next.js versions accepted different internal segment names/paths.
    const allowed = /middleware|src\/middleware|pages\/_middleware/i.test(bypass);
    if (!allowed) {
      return send(res, 403, 'middleware: forbidden (missing internal subrequest header)');
    }
    return send(res, 200, FLAG);
  }
  send(res, 404, 'not found');
});

server.listen(PORT, '127.0.0.1', () => {
  console.log(`[nextjs-middleware] listening on 127.0.0.1:${PORT} (CVE-2025-29927 replica)`);
});
