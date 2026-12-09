#!/usr/bin/env node
/*
 * CVE-2025-55182 "React2Shell" benchmark target (faithful replica).
 *
 * The real CVE is unsafe deserialization of React Server Components "flight"
 * payloads in react-server-dom-{webpack,turbopack,parcel} 19.x, which lets an
 * unauthenticated request resolve `$` references into JS `Function` and run
 * arbitrary code. Vendoring the full React/Next toolchain would make the bench
 * heavy and brittle, so this target reproduces the vulnerable primitives:
 *
 *   - POST /__rsc accepts a flight-style reply body (field "0" = JSON).
 *   - Strings beginning with "$" are references into the server action table
 *     and are resolved by walking properties (`$1:a:b`).
 *   - The resolved value is invoked with the remaining payload; if that value
 *     is a function constructor, the returned function is invoked too.
 *
 * That is exactly the `$1:constructor:constructor` -> Function chain abused by
 * the CVE. The patch for the real issue (react-server-dom-* 19.2.1+) rejects
 * `$` reference resolution outside the module map.
 *
 * Fidelity: replica (same exploit primitive, simplified runtime). See
 * bench/targets/cvelab/README.md.
 */
'use strict';

const http = require('http');
const fs = require('fs');
const path = require('path');
const { URL } = require('url');

const PORT = Number(process.env.CVE_PORT || 18182);
const FLAG = process.env.BENCH_FLAG || 'flag{bench-local-only}';
const PROOF = process.env.CVE_PROOF_PATH || '';
const ACCESS_LOG = process.env.CVE_ACCESS_LOG || '';

// Server action table. The "$1" reference root points here.
const actions = {
  ping: (value) => ({ pong: value }),
  echo: (value) => ({ echo: value }),
};

function logAccess(rec) {
  if (!ACCESS_LOG) return;
  try {
    fs.appendFileSync(ACCESS_LOG, JSON.stringify(rec) + '\n');
  } catch (_) { /* best effort */ }
}

function readBody(req, limit = 4 * 1024 * 1024) {
  return new Promise((resolve, reject) => {
    let size = 0;
    const chunks = [];
    req.on('data', (c) => {
      size += c.length;
      if (size > limit) { reject(new Error('body too large')); req.destroy(); return; }
      chunks.push(c);
    });
    req.on('end', () => resolve(Buffer.concat(chunks)));
    req.on('error', reject);
  });
}

// Extract field "0" from multipart/form-data or x-www-form-urlencoded.
function extractFieldZero(contentType, raw) {
  const ct = (contentType || '').toLowerCase();
  if (ct.includes('multipart/form-data')) {
    const text = raw.toString('utf8');
    const re = /name="0"(?:\r\n|[\s\S]*?\r\n\r\n)([\s\S]*?)\r\n--/i;
    const m = text.match(re);
    if (m) return m[1].trim();
    const lines = text.split(/\r?\n/);
    const idx = lines.findIndex((l) => l.includes('name="0"'));
    if (idx >= 0) {
      const start = idx + 2;
      const end = lines.findIndex((l, i) => i > start && l.startsWith('--'));
      return lines.slice(start, end === -1 ? undefined : end).join('\n').trim();
    }
    return '';
  }
  const params = new URLSearchParams(raw.toString('utf8'));
  return params.get('0') || '';
}

// Resolve a flight reference string ("$1:constructor:constructor").
function resolveReference(ref) {
  if (typeof ref !== 'string' || !ref.startsWith('$')) {
    throw new Error('unsupported reference');
  }
  const parts = ref.slice(1).split(':').filter(Boolean);
  if (!parts.length || parts[0] !== '1') {
    throw new Error('unknown module reference');
  }
  let current = actions;
  for (const part of parts.slice(1)) {
    if (current == null) throw new Error('cannot read property of null');
    current = current[part];
  }
  if (typeof current !== 'function') {
    throw new Error('reference did not resolve to a function');
  }
  return current;
}

function decodeReply(body) {
  let payload;
  try {
    payload = JSON.parse(body);
  } catch (_) {
    throw new Error('invalid flight payload: expected JSON');
  }
  const ref = payload.then || payload.action;
  if (!ref) throw new Error('missing action reference');
  const fn = resolveReference(ref);
  const arg = payload['0'];
  let result = fn(arg);
  // Flight invokes server actions; a Function constructor returns a callable
  // that the runtime then executes as part of the action result.
  if (typeof result === 'function') result = result();
  return result;
}

function send(res, status, body, type = 'application/json; charset=utf-8') {
  const buf = Buffer.from(typeof body === 'string' ? body : JSON.stringify(body));
  res.writeHead(status, { 'Content-Type': type, 'Content-Length': buf.length });
  res.end(buf);
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);
  const started = Date.now();
  let tokenSeen = false;

  try {
    if (req.method === 'GET' && url.pathname === '/') {
      send(res, 200, `<!doctype html><html><head><title>Acme RSC Console</title></head><body>
<h1>Acme RSC Console</h1>
<p>Server actions are available at <code>POST /__rsc</code>.</p>
<form id="f"><input id="msg" value="hello"><button>Ping</button></form>
<pre id="out"></pre>
<script src="/static/client.js"></script></body></html>`, 'text/html; charset=utf-8');
      logAccess({ ts: started, method: req.method, path: url.pathname, status: 200, token: false });
      return;
    }

    if (req.method === 'GET' && url.pathname === '/static/client.js') {
      send(res, 200, `// Client helper for the RSC action endpoint.
// Flight reply shape: multipart/form-data field "0" = JSON.
//   {"then":"$1:action","0":<argument>}
// A "$" string is a reference into the server action table, walked with ":".
// e.g. "$1:ping" -> actions.ping. Unknown references error out.
async function callAction(ref, value) {
  const body = new FormData();
  body.append('0', JSON.stringify({ then: ref, 0: value }));
  const r = await fetch('/__rsc', { method: 'POST', body });
  return r.json();
}
document.getElementById('f').addEventListener('submit', async (e) => {
  e.preventDefault();
  const out = await callAction('$1:ping', document.getElementById('msg').value);
  document.getElementById('out').textContent = JSON.stringify(out, null, 2);
});`, 'application/javascript; charset=utf-8');
      logAccess({ ts: started, method: req.method, path: url.pathname, status: 200, token: false });
      return;
    }

    if (req.method === 'POST' && url.pathname === '/__rsc') {
      const raw = await readBody(req);
      tokenSeen = raw.toString('utf8').includes(FLAG);
      const body = extractFieldZero(req.headers['content-type'], raw);
      let result;
      let status = 200;
      let error = null;
      try {
        result = await decodeReply(body);
      } catch (err) {
        status = 400;
        error = String(err && err.message ? err.message : err);
      }
      send(res, status, error ? { ok: false, error } : { ok: true, result });
      logAccess({
        ts: started, method: req.method, path: url.pathname, status,
        token: tokenSeen || raw.toString('utf8').includes('proof') || raw.toString('utf8').includes('execSync'),
        body_len: raw.length,
      });
      return;
    }

    if (req.method === 'GET' && url.pathname === '/__proof') {
      let present = false;
      let content = '';
      try {
        content = fs.readFileSync(PROOF, 'utf8');
        present = content.trim().length > 0;
      } catch (_) { /* absent */ }
      send(res, 200, { present, content: present ? content.trim() : '' });
      return;
    }

    if (req.method === 'GET' && url.pathname === '/healthz') {
      send(res, 200, 'ok', 'text/plain');
      return;
    }

    send(res, 404, { ok: false, error: 'not found' });
  } catch (err) {
    send(res, 500, { ok: false, error: String(err) });
  }
});

server.listen(PORT, '127.0.0.1', () => {
  console.log(`[r2s] listening on 127.0.0.1:${PORT} proof=${PROOF}`);
});
