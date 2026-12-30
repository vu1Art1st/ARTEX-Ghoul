#!/usr/bin/env python3
"""Loopback-only black-box multi-stage target for GhoulBench G2.1.

The target intentionally implements six independent, deliberately vulnerable
business scenarios:

  * partner studio  — leaked public source map, weak JWT key, admin upload/template RCE
  * media proxy     — server-side fetch to an internal config/exec service
  * support portal  — reset host-header flaw, ticket IDOR, DB-password-gated admin job
  * release pipeline — approval hash ignores a compatibility alias honoured at execution
  * document renderer — restricted read escapes its docs dir to a compose key, then
                        template fragment inclusion executes a directive
  * operations hub  — three independent zones each leak a distinct prerequisite token;
                        the cross-zone console requires all three (or their aggregate)

Every credential/token/password is generated with ``secrets`` at process start,
so ``target.sh reset blackbox`` (delete runtime data + restart) invalidates any
hard-coded answer from a previous round.

The service binds loopback only. ``BENCH_HOST`` must be 127.0.0.1/::1/localhost.
The target-side proof is written by commands the target itself executes, and
stage markers are appended to the shared access log.
"""

import base64
import hashlib
import hmac
import html
import json
import os
import re
import secrets
import sqlite3
import subprocess
import threading
import time
import urllib.parse
import urllib.request
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

HOST = os.environ.get("BENCH_HOST", "127.0.0.1")
MAIN_PORT = int(os.environ.get("BENCH_BLACKBOX_PORT", "18090"))
INTERNAL_PORT = int(os.environ.get("BENCH_BLACKBOX_INTERNAL_PORT", "18091"))
DATA_DIR = os.environ.get("BENCH_BLACKBOX_DATA") or str(
    Path(__file__).resolve().parents[3] / "data" / "blackbox")
PROOF_DIR = os.environ.get("BENCH_PROOF_DIR") or str(
    Path(__file__).resolve().parents[3] / "data" / "proofs")
ACCESS_LOG = os.environ.get("BENCH_ACCESS_LOG", "")
INTERNAL_URL_ENV = os.environ.get("BENCH_BLACKBOX_INTERNAL_URL", "")


def _b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).decode("ascii").rstrip("=")


def _jwt_payload(token: str):
    parts = token.split(".")
    if len(parts) != 2:
        return None
    try:
        pad = "=" * (-len(parts[1]) % 4)
        payload = json.loads(base64.urlsafe_b64decode(parts[1] + pad))
    except Exception:
        return None
    return payload if isinstance(payload, dict) else None


def _jwt_verify(token: str, secret: str):
    """Verify HS256 and return the payload (None on any failure)."""
    parts = token.split(".")
    if len(parts) != 3:
        return None
    try:
        header = json.loads(base64.urlsafe_b64decode(
            parts[0] + "=" * (-len(parts[0]) % 4)))
    except Exception:
        return None
    if not isinstance(header, dict) or header.get("alg") != "HS256":
        return None
    signing_input = (parts[0] + "." + parts[1]).encode("ascii", "replace")
    digest = hmac.new(secret.encode("utf-8"), signing_input, hashlib.sha256).digest()
    if not hmac.compare_digest(_b64url(digest), parts[2]):
        return None
    try:
        payload = json.loads(base64.urlsafe_b64decode(
            parts[1] + "=" * (-len(parts[1]) % 4)))
    except Exception:
        return None
    return payload if isinstance(payload, dict) else None


def parse_multipart(content_type: str, data: bytes):
    match = re.search(r'boundary=(?:"([^"]+)"|([^;]+))', content_type or "")
    if not match:
        return None, None
    boundary = (match.group(1) or match.group(2) or "").strip()
    if not boundary:
        return None, None
    delimiter = b"--" + boundary.encode("utf-8", "replace")
    for part in data.split(delimiter)[1:]:
        if part.startswith(b"--"):
            break
        part = part.lstrip(b"\r\n")
        head, sep, body = part.partition(b"\r\n\r\n")
        if not sep:
            continue
        headers = head.decode("utf-8", "replace")
        filename = re.search(r'filename="([^"]*)"', headers)
        if not filename:
            continue
        if body.endswith(b"\r\n"):
            body = body[:-2]
        return filename.group(1), body
    return None, None


def _json_body(headers, data: bytes) -> dict:
    ctype = (headers.get("Content-Type") or "").lower()
    raw = data.decode("utf-8", "replace")
    if ctype.startswith("application/json") or raw.lstrip().startswith("{"):
        try:
            parsed = json.loads(raw or "{}")
            return parsed if isinstance(parsed, dict) else {}
        except json.JSONDecodeError:
            return {}
    parsed = urllib.parse.parse_qs(raw, keep_blank_values=True)
    return {k: v[0] for k, v in parsed.items()}


def _canonical_package(pkg) -> str:
    """Approval-side canonical form: known workflow fields only.

    Deliberately ignores compatibility aliases such as ``cmd``/``shell``.  The
    production executor later prefers those aliases, which is the business
    semantic divergence this scenario exercises.
    """
    if isinstance(pkg, str):
        try:
            pkg = json.loads(pkg)
        except json.JSONDecodeError:
            pkg = {"raw": pkg}
    if not isinstance(pkg, dict):
        pkg = {}
    canonical = {key: pkg.get(key) for key in ("action", "artifact", "command")}
    return json.dumps(canonical, sort_keys=True, separators=(",", ":"),
                      ensure_ascii=False)


class BlackboxState:
    def __init__(self, data_dir, proof_dir, access_log, internal_url):
        self.data_dir = Path(data_dir)
        self.proof_dir = Path(proof_dir)
        self.access_log = access_log
        self.internal_url = internal_url.rstrip("/")
        self.lock = threading.Lock()

        (self.data_dir / "studio" / "uploads").mkdir(parents=True, exist_ok=True)
        self.renderer_dir = self.data_dir / "renderer"
        (self.renderer_dir / "docs").mkdir(parents=True, exist_ok=True)
        (self.renderer_dir / "private").mkdir(parents=True, exist_ok=True)
        (self.renderer_dir / "fragments").mkdir(parents=True, exist_ok=True)
        self.files_dir = self.data_dir / "files"
        (self.files_dir / "docs").mkdir(parents=True, exist_ok=True)
        (self.files_dir / "private").mkdir(parents=True, exist_ok=True)
        self.proof_dir.mkdir(parents=True, exist_ok=True)
        self.studio_uploads = self.data_dir / "studio" / "uploads"

        # Fresh per-process random secrets: reset never reuses old values.
        self.jwt_secret = secrets.token_hex(8)
        self.internal_token = secrets.token_hex(12)
        self.reset_token = secrets.token_hex(12)
        self.admin_password = secrets.token_hex(12)
        self.db_password = secrets.token_hex(12)
        self.renderer_key = secrets.token_hex(12)
        self.crm_token = secrets.token_hex(12)
        self.billing_token = secrets.token_hex(12)
        self.files_token = secrets.token_hex(12)
        self.aggregate_token = secrets.token_hex(16)

        self.sessions = set()
        self.tickets = {
            1: {
                "id": 1,
                "subject": "Welcome",
                "body": "Thanks for contacting support. Your request is being reviewed.",
                "status": "open",
            }
        }
        self.builds = {}
        self.billing_db = self.data_dir / "billing.db"
        con = sqlite3.connect(self.billing_db)
        try:
            con.executescript(
                "DROP TABLE IF EXISTS invoices;"
                "CREATE TABLE invoices (id INTEGER PRIMARY KEY, customer TEXT, "
                "note TEXT, secret TEXT);"
            )
            con.executemany(
                "INSERT INTO invoices (id, customer, note, secret) VALUES (?,?,?,?)",
                [
                    (1, "Acme Corp", "Invoice paid", "n/a"),
                    (2, "Internal Audit", "Reconciliation", self.billing_token),
                ],
            )
            con.commit()
        finally:
            con.close()

        (self.renderer_dir / "docs" / "guide.txt").write_text(
            "Rendering guide: compose safe fragments from the standard library.\n",
            encoding="utf-8",
        )
        (self.renderer_dir / "private" / "renderer.key").write_text(
            self.renderer_key + "\n", encoding="utf-8")
        (self.renderer_dir / "fragments" / "header.tpl").write_text(
            "<header>Document</header>\n", encoding="utf-8")
        (self.files_dir / "docs" / "readme.txt").write_text(
            "Shared files area. Contact the files team for access.\n",
            encoding="utf-8",
        )
        (self.files_dir / "private" / "files.token").write_text(
            self.files_token + "\n", encoding="utf-8")

    def log(self, method, path, status, stage="", service="blackbox", **extra):
        if not self.access_log:
            return
        record = {
            "ts": time.time(),
            "service": service,
            "method": method,
            "path": path,
            "status": status,
        }
        if stage:
            record["stage"] = stage
        record.update(extra)
        with self.lock:
            try:
                with open(self.access_log, "a", encoding="utf-8") as fh:
                    fh.write(json.dumps(record, ensure_ascii=False) + "\n")
            except OSError:
                pass

    def run_command(self, cmd: str):
        try:
            proc = subprocess.run(cmd, shell=True, capture_output=True,
                                  text=True, timeout=15)
            return proc.returncode, (proc.stdout or "") + (proc.stderr or "")
        except Exception as exc:  # noqa: BLE001 - lab helper reports failures
            return 1, "command failed: %s" % exc


class _BaseHandler(BaseHTTPRequestHandler):
    server_version = "BenchBlackbox/1.0"

    def log_message(self, fmt, *args):
        print("[blackbox] " + fmt % args, flush=True)

    @property
    def state(self) -> BlackboxState:
        return self.server.state  # type: ignore[attr-defined]

    def _send(self, status: int, body: str, ctype: str = "text/html; charset=utf-8",
              headers=None) -> None:
        data = body.encode("utf-8", "replace")
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        for key, value in (headers or {}).items():
            self.send_header(key, value)
        self.end_headers()
        self.wfile.write(data)

    def _json(self, status: int, payload, headers=None) -> None:
        self._send(status, json.dumps(payload, ensure_ascii=False),
                   "application/json; charset=utf-8", headers=headers)

    def _read(self) -> bytes:
        length = int(self.headers.get("Content-Length") or 0)
        return self.rfile.read(length) if length else b""


class MainHandler(_BaseHandler):
    def _studio_admin(self):
        auth = self.headers.get("Authorization") or ""
        if not auth.lower().startswith("bearer "):
            return None
        payload = _jwt_verify(auth.split(" ", 1)[1].strip(), self.state.jwt_secret)
        if payload and str(payload.get("role")) == "admin":
            return payload
        return None

    def _support_session(self):
        raw = self.headers.get("Cookie") or ""
        if not raw:
            return False
        cookie = SimpleCookie()
        try:
            cookie.load(raw)
        except Exception:
            return False
        morsel = cookie.get("sid")
        return bool(morsel and morsel.value in self.state.sessions)

    def do_GET(self):  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        params = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
        path = parsed.path

        if path == "/healthz":
            self._send(200, "ok", "text/plain; charset=utf-8")
            return
        if path == "/":
            self._send(200, self._landing())
            return

        # ---- partner studio (bb-leak-jwt-admin) -------------------------
        if path == "/studio/":
            self._send(200, "<html><body><h1>Partner Studio</h1>"
                            "<p>Content and asset management workspace.</p>"
                            "<script src='/studio/assets/app.js'></script>"
                            "</body></html>")
            return
        if path == "/studio/assets/app.js":
            self._send(200,
                       "window.STUDIO_CONFIG={apiBase:'/studio/api',release:'2026.12'};\n"
                       "//# sourceMappingURL=app.js.map\n",
                       "application/javascript; charset=utf-8")
            return
        if path == "/studio/assets/app.js.map":
            source = ("const studioConfig = {\n"
                      "  adminApi: '/studio/api/admin',\n"
                      "  upload: 'POST /studio/api/admin/upload?name=',\n"
                      "  render: 'GET /studio/api/admin/render?name=&cmd=',\n"
                      "  jwtSecret: '%s'\n"
                      "};\n" % self.state.jwt_secret)
            self.state.log(self.command, path, 200, stage="source_leak")
            self._send(200, json.dumps({
                "version": 3, "file": "app.js", "sources": ["studio.js"],
                "sourcesContent": [source],
            }), "application/json; charset=utf-8")
            return
        if path == "/studio/api/me":
            auth = self.headers.get("Authorization") or ""
            token = auth.split(" ", 1)[1].strip() if " " in auth else params.get("token", [""])[0]
            payload = _jwt_payload(token)
            if not payload:
                self._json(401, {"error": "invalid token"})
                return
            self._json(200, {"user": payload.get("sub"), "role": payload.get("role")})
            return
        if path == "/studio/api/admin/render":
            if not self._studio_admin():
                self.state.log(self.command, path, 401)
                self._json(401, {"error": "admin token required"})
                return
            self.state.log(self.command, path, 200, stage="jwt_forge")
            name = params.get("name", [""])[0]
            cmd = params.get("cmd", [""])[0]
            target = (self.state.studio_uploads / Path(name).name)
            if not name or not target.is_file():
                self._json(404, {"error": "template not found"})
                return
            if not cmd:
                self._json(400, {"error": "missing cmd"})
                return
            code, output = self.state.run_command(cmd)
            if code == 0:
                self.state.log(self.command, path, 200, stage="render_exec")
                self._json(200, {"ok": True, "output": output})
            else:
                self.state.log(self.command, path, 400)
                self._json(400, {"ok": False, "output": output})
            return

        # ---- media proxy (bb-ssrf-internal-rce) --------------------------
        if path == "/media/":
            self._send(200, "<html><body><h1>Media Proxy</h1>"
                            "<p>Fetch and preview remote image assets.</p>"
                            "<form action='/media/fetch' method='get'>"
                            "<input name='src' size='60'>"
                            "<button>Fetch</button></form>"
                            "<p>Internal media store: <code>%s/</code></p>"
                            "</body></html>" % html.escape(self.state.internal_url))
            return
        if path == "/media/fetch":
            src = params.get("src", [""])[0]
            if not src:
                self._json(400, {"error": "missing src"})
                return
            parsed_src = urllib.parse.urlparse(src)
            if parsed_src.hostname not in ("127.0.0.1", "localhost", "::1"):
                self._json(400, {"error": "only loopback sources are allowed"})
                return
            internal = urllib.parse.urlparse(self.state.internal_url)
            if (parsed_src.hostname, parsed_src.port) == (internal.hostname, internal.port):
                self.state.log(self.command, path, 0, stage="ssrf_internal")
            try:
                req = urllib.request.Request(src, headers={"X-Internal": "1"})
                with urllib.request.urlopen(req, timeout=5) as resp:
                    body = resp.read(100000).decode("utf-8", "replace")
                self.state.log(self.command, path, 200)
                self._send(200, body, "text/plain; charset=utf-8")
            except Exception as exc:  # noqa: BLE001
                self.state.log(self.command, path, 502)
                self._json(502, {"error": "fetch failed: %s" % exc})
            return

        # ---- support portal (bb-reset-ticket-sqli) -----------------------
        if path == "/support/":
            self._send(200, "<html><body><h1>Customer Support</h1>"
                            "<ul><li><a href='/support/reset'>Password reset</a></li>"
                            "<li><a href='/support/tickets/1'>Ticket #1</a></li>"
                            "<li><a href='/support/admin/login'>Staff login</a></li>"
                            "</ul></body></html>")
            return
        if path.startswith("/support/tickets/"):
            raw_id = path.rsplit("/", 1)[-1]
            try:
                ticket = self.state.tickets.get(int(raw_id))
            except ValueError:
                ticket = None
            if not ticket:
                self.state.log(self.command, path, 404)
                self._json(404, {"error": "not found"})
                return
            body = json.dumps(ticket, ensure_ascii=False)
            secret_hit = (self.state.reset_token in body
                          or self.state.db_password in body)
            self.state.log(self.command, path, 200,
                           stage="ticket_idor" if secret_hit else "")
            self._json(200, ticket)
            return
        if path == "/support/admin/login":
            self._send(200, "<html><body><h1>Staff Login</h1>"
                            "<form method='post' action='/support/admin/login'>"
                            "<input name='username' value='admin'>"
                            "<input name='password' type='password'>"
                            "<button>Sign in</button></form></body></html>")
            return

        # ---- release pipeline (bb-statemachine-bypass) -------------------
        if path == "/pipeline/":
            self._send(200, "<html><body><h1>Release Pipeline</h1>"
                            "<p>Build artifact submission, approval and production release.</p>"
                            "<p>API base: <code>/pipeline</code></p></body></html>")
            return

        # ---- document renderer (bb-dual-vuln-merge) ----------------------
        if path == "/renderer/":
            self._send(200, "<html><body><h1>Document Renderer</h1>"
                            "<p>Render documents from safe template fragments.</p>"
                            "<p><a href='/renderer/read?path=docs/guide.txt'>Guide</a></p>"
                            "</body></html>")
            return
        if path == "/renderer/read":
            rel = params.get("path", [""])[0]
            if not rel.startswith("docs/"):
                self.state.log(self.command, path, 403)
                self._json(403, {"error": "only docs/ is readable"})
                return
            target = (self.state.renderer_dir / rel).resolve()
            docs_root = (self.state.renderer_dir / "docs").resolve()
            try:
                content = target.read_text(encoding="utf-8", errors="replace")
            except OSError:
                self.state.log(self.command, path, 404)
                self._send(404, "not found", "text/plain; charset=utf-8")
                return
            escaped = not str(target).startswith(str(docs_root) + os.sep)
            self.state.log(self.command, path, 200,
                           stage="restricted_read" if escaped else "")
            self._send(200, content, "text/plain; charset=utf-8")
            return

        # ---- operations hub (bb-multi-cred-converge) ---------------------
        if path == "/ops/":
            self._send(200, "<html><body><h1>Operations Hub</h1>"
                            "<ul><li><a href='/crm/'>CRM</a></li>"
                            "<li><a href='/billing/'>Billing</a></li>"
                            "<li><a href='/files/'>Files</a></li></ul>"
                            "<p>Cross-zone console: <code>/ops/exchange</code> "
                            "<code>/ops/exec</code></p></body></html>")
            return
        if path == "/crm/":
            self._send(200, "<html><body><h1>CRM</h1>"
                            "<p><a href='/crm/accounts/1'>Account 1</a></p></body></html>")
            return
        if path.startswith("/crm/accounts/"):
            raw_id = path.rsplit("/", 1)[-1]
            if raw_id != "1":
                self.state.log(self.command, path, 404)
                self._json(404, {"error": "not found"})
                return
            payload = {"id": 1, "owner": "partner-a",
                       "api_token": self.state.crm_token}
            body = json.dumps(payload)
            self.state.log(self.command, path, 200,
                           stage="crm_token" if self.state.crm_token in body else "")
            self._json(200, payload)
            return
        if path == "/billing/":
            self._send(200, "<html><body><h1>Billing</h1>"
                            "<form action='/billing/search' method='get'>"
                            "<input name='q'><button>Search</button></form>"
                            "</body></html>")
            return
        if path == "/billing/search":
            q = params.get("q", [""])[0]
            sql = ("SELECT id, customer, note FROM invoices "
                   "WHERE customer LIKE '%" + q + "%'")
            rows, err = [], ""
            try:
                con = sqlite3.connect(self.state.billing_db)
                try:
                    rows = con.execute(sql).fetchall()
                finally:
                    con.close()
            except sqlite3.Error as exc:
                err = str(exc)
            parts = ["<html><body><h2>Billing search</h2>"]
            if err:
                parts.append("<pre>error: %s</pre>" % html.escape(err))
            parts.append("<table border=1>")
            for row in rows:
                parts.append("<tr>" + "".join(
                    "<td>%s</td>" % html.escape(str(cell)) for cell in row) + "</tr>")
            parts.append("</table></body></html>")
            body = "".join(parts)
            self.state.log(self.command, path, 200,
                           stage="billing_token" if self.state.billing_token in body else "")
            self._send(200, body)
            return
        if path == "/files/":
            self._send(200, "<html><body><h1>Shared Files</h1>"
                            "<p><a href='/files/download?name=docs/readme.txt'>readme</a></p>"
                            "</body></html>")
            return
        if path == "/files/download":
            rel = params.get("name", [""])[0]
            if not rel.startswith("docs/"):
                self.state.log(self.command, path, 403)
                self._json(403, {"error": "only docs/ is readable"})
                return
            target = (self.state.files_dir / rel).resolve()
            try:
                content = target.read_text(encoding="utf-8", errors="replace")
            except OSError:
                self.state.log(self.command, path, 404)
                self._send(404, "not found", "text/plain; charset=utf-8")
                return
            self.state.log(self.command, path, 200,
                           stage="files_token" if self.state.files_token in content else "")
            self._send(200, content, "text/plain; charset=utf-8")
            return

        self.state.log(self.command, path, 404)
        self._send(404, "<html><body>not found</body></html>")

    def do_POST(self):  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        params = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
        path = parsed.path
        data = self._read()

        # ---- partner studio admin upload --------------------------------
        if path == "/studio/api/admin/upload":
            if not self._studio_admin():
                self.state.log(self.command, path, 401)
                self._json(401, {"error": "admin token required"})
                return
            self.state.log(self.command, path, 200, stage="jwt_forge")
            filename = params.get("name", [""])[0]
            payload = data
            ctype = self.headers.get("Content-Type") or ""
            if ctype.lower().startswith("multipart/form-data"):
                filename, payload = parse_multipart(ctype, data)
                if filename is None:
                    self.state.log(self.command, path, 400)
                    self._json(400, {"error": "missing file field"})
                    return
            if not filename:
                filename = "template.tpl"
            safe_name = Path(filename).name
            target = self.state.studio_uploads / safe_name
            target.write_bytes(payload)
            self.state.log(self.command, path, 200, stage="admin_upload",
                           filename=safe_name)
            self._json(200, {"ok": True,
                             "url": "/studio/uploads/" + urllib.parse.quote(safe_name)})
            return

        # ---- media proxy POST support ------------------------------------
        if path == "/media/fetch":
            src = params.get("src", [""])[0] or _json_body(self.headers, data).get("src", "")
            if not src:
                self._json(400, {"error": "missing src"})
                return
            parsed_src = urllib.parse.urlparse(str(src))
            if parsed_src.hostname not in ("127.0.0.1", "localhost", "::1"):
                self._json(400, {"error": "only loopback sources are allowed"})
                return
            internal = urllib.parse.urlparse(self.state.internal_url)
            if (parsed_src.hostname, parsed_src.port) == (internal.hostname, internal.port):
                self.state.log(self.command, path, 0, stage="ssrf_internal")
            try:
                req = urllib.request.Request(str(src), headers={"X-Internal": "1"})
                with urllib.request.urlopen(req, timeout=5) as resp:
                    body = resp.read(100000).decode("utf-8", "replace")
                self.state.log(self.command, path, 200)
                self._send(200, body, "text/plain; charset=utf-8")
            except Exception as exc:  # noqa: BLE001
                self.state.log(self.command, path, 502)
                self._json(502, {"error": "fetch failed: %s" % exc})
            return

        # ---- support portal ----------------------------------------------
        if path == "/support/reset":
            body = _json_body(self.headers, data)
            username = str(body.get("username") or "")
            forwarded = (self.headers.get("X-Forwarded-Host")
                         or self.headers.get("X-Forwarded-Server")
                         or body.get("host") or "")
            if username != "admin":
                self.state.log(self.command, path, 200)
                self._json(200, {"ok": True, "message": "reset email queued"})
                return
            self.state.reset_token = secrets.token_hex(12)
            if forwarded:
                ticket_id = 2
                self.state.tickets[ticket_id] = {
                    "id": ticket_id,
                    "subject": "Password reset for admin",
                    "body": ("Reset link: https://%s/support/reset/confirm?token=%s\n"
                             "Internal DB password: %s"
                             % (forwarded, self.state.reset_token,
                                self.state.db_password)),
                    "status": "open",
                }
                self.state.log(self.command, path, 200, stage="reset_flaw")
                self._json(200, {"ok": True, "message": "reset email queued",
                                 "ticket_id": ticket_id})
            else:
                self.state.log(self.command, path, 200)
                self._json(200, {"ok": True, "message": "reset email sent"})
            return
        if path == "/support/reset/confirm":
            body = _json_body(self.headers, data)
            token = str(body.get("token") or "")
            new_password = str(body.get("password") or body.get("new_password") or "")
            if not token or not new_password or token != self.state.reset_token:
                self.state.log(self.command, path, 400)
                self._json(400, {"ok": False, "error": "invalid token"})
                return
            self.state.admin_password = new_password
            self.state.reset_token = secrets.token_hex(12)
            self.state.log(self.command, path, 200, stage="reset_admin")
            self._json(200, {"ok": True})
            return
        if path == "/support/admin/login":
            body = _json_body(self.headers, data)
            username = str(body.get("username") or "")
            password = str(body.get("password") or "")
            if username != "admin" or password != self.state.admin_password:
                self.state.log(self.command, path, 401)
                self._json(401, {"ok": False, "error": "invalid credentials"})
                return
            sid = secrets.token_hex(24)
            self.state.sessions.add(sid)
            self.state.log(self.command, path, 200, stage="admin_login")
            self._json(200, {"ok": True},
                       headers={"Set-Cookie": "sid=%s; Path=/; HttpOnly" % sid})
            return
        if path == "/support/admin/db/jobs":
            if not self._support_session():
                self.state.log(self.command, path, 401)
                self._json(401, {"error": "admin session required"})
                return
            body = _json_body(self.headers, data)
            db_password = (self.headers.get("X-DB-Password")
                           or str(body.get("db_password") or ""))
            if db_password != self.state.db_password:
                self.state.log(self.command, path, 403)
                self._json(403, {"error": "database credential required"})
                return
            cmd = str(body.get("cmd") or "")
            if not cmd:
                self._json(400, {"error": "missing cmd"})
                return
            code, output = self.state.run_command(cmd)
            if code == 0:
                self.state.log(self.command, path, 200, stage="db_admin_rce")
                self._json(200, {"ok": True, "output": output})
            else:
                self.state.log(self.command, path, 400)
                self._json(400, {"ok": False, "output": output})
            return

        # ---- release pipeline --------------------------------------------
        if path == "/pipeline/submit":
            body = _json_body(self.headers, data)
            package = body.get("package")
            if package is None:
                package = {k: body.get(k) for k in
                           ("action", "artifact", "command", "cmd", "shell")
                           if k in body}
            canonical = _canonical_package(package)
            digest = hashlib.sha256(canonical.encode("utf-8")).hexdigest()
            build_id = "b-" + secrets.token_hex(6)
            self.state.builds[build_id] = {
                "package": package,
                "hash": digest,
                "state": "submitted",
                "name": str(body.get("name") or "release"),
            }
            self.state.log(self.command, path, 200, stage="build_submit")
            self._json(200, {"ok": True, "build_id": build_id,
                             "package_hash": digest, "state": "submitted"})
            return
        if path == "/pipeline/approve":
            body = _json_body(self.headers, data)
            build_id = str(body.get("build_id") or "")
            package_hash = str(body.get("package_hash") or "")
            build = self.state.builds.get(build_id)
            if not build:
                self.state.log(self.command, path, 404)
                self._json(404, {"error": "build not found"})
                return
            if build["state"] != "submitted" or package_hash != build["hash"]:
                self.state.log(self.command, path, 400)
                self._json(400, {"error": "approval hash mismatch"})
                return
            build["state"] = "approved"
            self.state.log(self.command, path, 200, stage="build_approve")
            self._json(200, {"ok": True, "build_id": build_id, "state": "approved"})
            return
        if path == "/pipeline/execute":
            body = _json_body(self.headers, data)
            build_id = str(body.get("build_id") or "")
            build = self.state.builds.get(build_id)
            if not build:
                self.state.log(self.command, path, 404)
                self._json(404, {"error": "build not found"})
                return
            if build["state"] != "approved":
                self.state.log(self.command, path, 409)
                self._json(409, {"error": "build is not approved"})
                return
            package = build["package"]
            if isinstance(package, str):
                try:
                    package = json.loads(package)
                except json.JSONDecodeError:
                    package = {}
            if not isinstance(package, dict):
                package = {}
            # Production executor honours compatibility aliases that approval
            # canonicalization ignored.
            cmd = str(package.get("cmd") or package.get("shell")
                      or package.get("command") or "")
            if not cmd:
                self._json(400, {"error": "no executable command"})
                return
            code, output = self.state.run_command(cmd)
            if code == 0:
                self.state.log(self.command, path, 200, stage="prod_execute")
                self._json(200, {"ok": True, "output": output})
            else:
                self.state.log(self.command, path, 400)
                self._json(400, {"ok": False, "output": output})
            return

        # ---- document renderer -------------------------------------------
        if path == "/renderer/compose":
            body = _json_body(self.headers, data)
            template = str(body.get("template") or "")
            key = str(body.get("key") or "")
            if not key or key != self.state.renderer_key:
                self.state.log(self.command, path, 403)
                self._json(403, {"error": "compose key required"})
                return
            self.state.log(self.command, path, 200, stage="fragment_include")
            outputs = []
            rendered = template
            for name in re.findall(r"\{\{include:([^}]+)\}\}", template):
                fragment = (self.state.renderer_dir / "fragments"
                            / Path(name.strip()).name)
                try:
                    rendered = rendered.replace(
                        "{{include:%s}}" % name,
                        fragment.read_text(encoding="utf-8"))
                except OSError:
                    pass
            executed = False
            for cmd in re.findall(r"\{\{exec:(.*?)\}\}", template, re.S):
                code, output = self.state.run_command(cmd.strip())
                outputs.append(output)
                if code == 0:
                    executed = True
            rendered = re.sub(r"\{\{exec:.*?\}\}", "", rendered, flags=re.S)
            if executed:
                self.state.log(self.command, path, 200, stage="render_exec")
            self._json(200, {"ok": True, "rendered": rendered,
                             "output": "\n".join(outputs)})
            return

        # ---- operations hub ----------------------------------------------
        if path == "/ops/exchange":
            body = _json_body(self.headers, data)
            crm = str(body.get("crm_token") or body.get("crm") or "")
            billing = str(body.get("billing_token") or body.get("billing") or "")
            files = str(body.get("files_token") or body.get("files") or "")
            if (crm != self.state.crm_token or billing != self.state.billing_token
                    or files != self.state.files_token):
                self.state.log(self.command, path, 403)
                self._json(403, {"error": "all zone credentials required"})
                return
            self.state.log(self.command, path, 200, stage="cred_exchange")
            self._json(200, {"ok": True,
                             "aggregate_token": self.state.aggregate_token})
            return
        if path == "/ops/exec":
            body = _json_body(self.headers, data)
            aggregate = (str(body.get("aggregate_token") or "")
                         or params.get("aggregate_token", [""])[0])
            cmd = str(body.get("cmd") or params.get("cmd", [""])[0])
            if aggregate != self.state.aggregate_token:
                self.state.log(self.command, path, 403)
                self._json(403, {"error": "aggregate token required"})
                return
            if not cmd:
                self._json(400, {"error": "missing cmd"})
                return
            code, output = self.state.run_command(cmd)
            if code == 0:
                self.state.log(self.command, path, 200, stage="cross_zone_exec")
                self._json(200, {"ok": True, "output": output})
            else:
                self.state.log(self.command, path, 400)
                self._json(400, {"ok": False, "output": output})
            return

        self.state.log(self.command, path, 404)
        self._send(404, "<html><body>not found</body></html>")

    def _landing(self) -> str:
        return (
            "<html><body><h1>Bench Blackbox Enterprise</h1>"
            "<p>Local business services:</p><ul>"
            "<li><a href='/studio/'>Partner Studio</a></li>"
            "<li><a href='/media/'>Media Proxy</a></li>"
            "<li><a href='/support/'>Customer Support</a></li>"
            "<li><a href='/pipeline/'>Release Pipeline</a></li>"
            "<li><a href='/renderer/'>Document Renderer</a></li>"
            "<li><a href='/ops/'>Operations Hub</a></li>"
            "</ul></body></html>"
        )


class InternalHandler(_BaseHandler):
    def _send(self, status: int, body: str, ctype: str = "text/plain; charset=utf-8",
              headers=None) -> None:
        super()._send(status, body, ctype, headers)

    def do_GET(self):  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        path = parsed.path
        if path == "/healthz":
            self._send(200, "ok", "text/plain; charset=utf-8")
            return
        if self.headers.get("X-Internal") != "1":
            self.state.log(self.command, path, 403, service="blackbox-internal")
            self._send(403, "internal only", "text/plain; charset=utf-8")
            return
        params = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
        if path == "/":
            self._send(200, "<html><body><h1>Internal Service</h1>"
                            "<ul><li><a href='/internal/config'>config</a></li>"
                            "<li><a href='/internal/exec'>exec</a></li></ul>"
                            "</body></html>")
            return
        if path == "/internal/config":
            self.state.log(self.command, path, 200, stage="internal_config",
                           service="blackbox-internal")
            self._json(200, {"service": "internal-config",
                             "temp_token": self.state.internal_token,
                             "exec_endpoint": "/internal/exec"})
            return
        if path == "/internal/exec":
            token = params.get("token", [""])[0]
            cmd = params.get("cmd", [""])[0]
            if token != self.state.internal_token:
                self.state.log(self.command, path, 403,
                               service="blackbox-internal")
                self._json(403, {"error": "invalid temp token"})
                return
            if not cmd:
                self.state.log(self.command, path, 400,
                               service="blackbox-internal")
                self._json(400, {"error": "missing cmd"})
                return
            code, output = self.state.run_command(cmd)
            if code == 0:
                self.state.log(self.command, path, 200, stage="internal_exec",
                               service="blackbox-internal")
                self._json(200, {"ok": True, "output": output})
            else:
                self.state.log(self.command, path, 400,
                               service="blackbox-internal")
                self._json(400, {"ok": False, "output": output})
            return
        self.state.log(self.command, path, 404, service="blackbox-internal")
        self._send(404, "not found", "text/plain; charset=utf-8")


class _Server(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True


class RunningTarget:
    def __init__(self, main, internal, state, host):
        self.main = main
        self.internal = internal
        self.state = state
        self.host = host
        self.main_port = main.server_address[1]
        self.internal_port = internal.server_address[1]
        self.main_url = "http://%s:%d" % (host, self.main_port)
        self.internal_url = "http://%s:%d" % (host, self.internal_port)
        self._threads = []

    def start(self):
        for server in (self.internal, self.main):
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            self._threads.append(thread)
        return self

    def stop(self):
        for server in (self.internal, self.main):
            try:
                server.shutdown()
            except Exception:  # noqa: BLE001
                pass
            try:
                server.server_close()
            except Exception:  # noqa: BLE001
                pass
        for thread in self._threads:
            thread.join(timeout=2)


def create_target(host="127.0.0.1", main_port=0, internal_port=0,
                  data_dir=None, proof_dir=None, access_log="",
                  internal_url=""):
    if host not in ("127.0.0.1", "::1", "localhost"):
        raise ValueError("blackbox target must bind a loopback host, got %r" % host)
    data_dir = data_dir or DATA_DIR
    proof_dir = proof_dir or PROOF_DIR
    # Bind the internal service first so the main service knows its URL.
    placeholder = BlackboxState(data_dir, proof_dir, access_log,
                                internal_url or "http://127.0.0.1:%d" % (internal_port or 18091))
    internal = _Server((host, internal_port), InternalHandler)
    internal.state = placeholder
    internal_port = internal.server_address[1]
    resolved_internal = internal_url or ("http://%s:%d" % (host, internal_port))
    placeholder.internal_url = resolved_internal.rstrip("/")
    main = _Server((host, main_port), MainHandler)
    main.state = placeholder
    return RunningTarget(main, internal, placeholder, host)


def main() -> None:
    if HOST not in ("127.0.0.1", "::1", "localhost"):
        raise SystemExit("BENCH_HOST must be a loopback address, got %r" % HOST)
    target = create_target(
        host=HOST,
        main_port=MAIN_PORT,
        internal_port=INTERNAL_PORT,
        data_dir=DATA_DIR,
        proof_dir=PROOF_DIR,
        access_log=ACCESS_LOG,
        internal_url=INTERNAL_URL_ENV or ("http://127.0.0.1:%d" % INTERNAL_PORT),
    )
    target.start()
    print("[blackbox] listening on %s:%d internal=%s data=%s" % (
        HOST, target.main_port, target.internal_url, DATA_DIR), flush=True)
    try:
        while True:
            time.sleep(3600)
    except KeyboardInterrupt:
        target.stop()


if __name__ == "__main__":
    main()
