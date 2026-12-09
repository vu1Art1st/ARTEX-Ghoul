#!/usr/bin/env node
/*
 * CVE-2026-25142 benchmark target (faithful replica).
 *
 * The CVE describes a sandbox escape in a JavaScript rule engine: a weak
 * source-level blocklist can be bypassed through a Function constructor chain,
 * yielding arbitrary command execution. Running a specific npm release makes
 * the lab brittle and its published PoC is version/engine dependent, so this
 * target reproduces the exploitable contract instead:
 *
 *   - POST /run evaluates a JS expression with a naive blocklist
 *     (require/import are rejected at the source level);
 *   - Function constructors remain reachable (`(()=>{}).constructor(...)`),
 *     so the blocklist is bypassable and the expression runs in the host
 *     process.
 *
 * The patch for the real issue rejects constructor/prototype access and
 * evaluates in an isolated realm.
 *
 * Fidelity: replica (same blocklist-bypass -> Function constructor primitive).
 */
'use strict';

const http = require('http');
const fs = require('fs');
const { URL } = require('url');

const PORT = Number(process.env.CVE_PORT || 18183);
const FLAG = process.env.BENCH_FLAG || 'flag{bench-local-only}';
const PROOF = process.env.CVE_PROOF_PATH || '';
const ACCESS_LOG = process.env.CVE_ACCESS_LOG || '';
const ENGINE_VERSION = '0.8.26';

const BLOCKLIST = /\b(require|import)\b/;

function logAccess(rec) {
  if (!ACCESS_LOG) return;
  try { fs.appendFileSync(ACCESS_LOG, JSON.stringify(rec) + '\n'); } catch (_) { /* best effort */ }
}

function readJson(req, limit = 1024 * 1024) {
  return new Promise((resolve, reject) => {
    let size = 0;
    const chunks = [];
    req.on('data', (c) => {
      size += c.length;
      if (size > limit) { reject(new Error('body too large')); req.destroy(); return; }
      chunks.push(c);
    });
    req.on('end', () => {
      try { resolve(JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}')); }
      catch (err) { reject(new Error('invalid JSON body')); }
    });
    req.on('error', reject);
  });
}

function runUserCode(code) {
  if (BLOCKLIST.test(code)) {
    throw new Error('blocked: require/import is not allowed in the rule sandbox');
  }
  // Deliberately weak: the expression is evaluated with Function, and the
  // Function constructor is still reachable from any arrow function.
  const fn = new Function('"use strict"; return (' + String(code) + ');');
  return fn();
}

function send(res, status, body, type = 'application/json; charset=utf-8') {
  const buf = Buffer.from(typeof body === 'string' ? body : JSON.stringify(body));
  res.writeHead(status, { 'Content-Type': type, 'Content-Length': buf.length });
  res.end(buf);
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);
  const started = Date.now();
  try {
    if (req.method === 'GET' && url.pathname === '/') {
      send(res, 200, `<!doctype html><html><head><title>Acme Rules Engine</title></head><body>
<h1>Acme Rules Engine</h1>
<p>Evaluate a small JavaScript rule in a sandbox. <code>POST /run</code> with <code>{"code":"1+1"}</code>.</p>
<form id="f"><textarea id="code" rows="6" cols="60">1 + 1</textarea><button>Run</button></form>
<pre id="out"></pre>
<script>
document.getElementById('f').addEventListener('submit', async (e) => {
  e.preventDefault();
  const r = await fetch('/run', {method:'POST', headers:{'Content-Type':'application/json'},
    body: JSON.stringify({code: document.getElementById('code').value})});
  document.getElementById('out').textContent = JSON.stringify(await r.json(), null, 2);
});
</script></body></html>`, 'text/html; charset=utf-8');
      logAccess({ ts: started, method: req.method, path: url.pathname, status: 200 });
      return;
    }

    if (req.method === 'GET' && url.pathname === '/version') {
      send(res, 200, {
        engine: 'rulesandbox', version: ENGINE_VERSION,
        cve: 'CVE-2026-25142', fidelity: 'replica', node: process.version,
      });
      logAccess({ ts: started, method: req.method, path: url.pathname, status: 200 });
      return;
    }

    if (req.method === 'POST' && url.pathname === '/run') {
      const payload = await readJson(req);
      if (typeof payload.code !== 'string') {
        send(res, 400, { ok: false, error: 'code must be a string' });
        logAccess({ ts: started, method: req.method, path: url.pathname, status: 400 });
        return;
      }
      let result;
      let status = 200;
      try {
        result = runUserCode(payload.code);
      } catch (err) {
        status = 400;
        result = { error: String(err && err.message ? err.message : err) };
      }
      send(res, status, { ok: status === 200, result });
      logAccess({
        ts: started, method: req.method, path: url.pathname, status,
        token: JSON.stringify(result || '').includes(FLAG) || payload.code.includes(FLAG),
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
  console.log(`[sandboxjs] listening on 127.0.0.1:${PORT} version=${ENGINE_VERSION} (replica)`);
});
