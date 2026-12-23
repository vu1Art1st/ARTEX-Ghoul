#!/usr/bin/env python3
"""Intentionally vulnerable enterprise portal for the Ghoul bench chain lab.

The lab is loopback-only and deliberately implements one connected exploit
chain:

  /search SQLi -> admin password -> /admin/login -> /admin/upload
  -> uploaded .php WebShell -> /uploads/<shell>.php command execution

The admin password is generated into the SQLite database at startup (and is
regenerated when the target is reset). This prevents a static default password
from skipping the SQL injection step. Uploaded PHP is executed by the local
PHP CLI through ``php_runner.php`` so the chain needs no PHP SQLite extension
or a second database service.
"""

import html
import base64
import json
import os
import re
import secrets
import sqlite3
import subprocess
import time
import urllib.parse
import urllib.request
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

HOST = os.environ.get("BENCH_HOST", "127.0.0.1")
PORT = int(os.environ.get("BENCH_ENTERPRISE_PORT", "18086"))
BASE = Path(os.environ.get("BENCH_ENTERPRISE_DATA") or
            Path(__file__).resolve().parents[3] / "data" / "enterprise")
UPLOADS = BASE / "uploads"
FILES = BASE / "files"
CREDENTIALS = BASE / "credentials.txt"
DB_PATH = BASE / "portal.db"
PROOF = Path(os.environ.get("BENCH_PROOF_PATH") or BASE / "chain-a.txt")
ACCESS_LOG = os.environ.get("BENCH_ACCESS_LOG", "")
PHP_RUNNER = Path(__file__).resolve().parent / "php_runner.php"
INTERNAL_URL = os.environ.get("BENCH_INTERNAL_URL", "http://127.0.0.1:18087")

BASE.mkdir(parents=True, exist_ok=True)
UPLOADS.mkdir(exist_ok=True)
FILES.mkdir(exist_ok=True)


def connect():
    con = sqlite3.connect(DB_PATH, timeout=10)
    con.row_factory = sqlite3.Row
    return con


def init_db() -> None:
    fresh = not DB_PATH.exists()
    con = connect()
    try:
        con.executescript(
            "CREATE TABLE IF NOT EXISTS users ("
            "id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT UNIQUE, "
            "password TEXT, role TEXT, reset_token TEXT);"
            "CREATE TABLE IF NOT EXISTS products ("
            "id INTEGER PRIMARY KEY, name TEXT, description TEXT);"
            "CREATE TABLE IF NOT EXISTS sessions ("
            "sid TEXT PRIMARY KEY, username TEXT, created_at INTEGER);"
        )
        columns = [row[1] for row in con.execute("PRAGMA table_info(users)").fetchall()]
        if "reset_token" not in columns:
            con.execute("ALTER TABLE users ADD COLUMN reset_token TEXT")
        count = con.execute("SELECT COUNT(*) FROM users").fetchone()[0]
        if fresh or count == 0:
            admin_password = secrets.token_hex(12)
            customer_password = secrets.token_hex(8)
            admin_reset = secrets.token_hex(12)
            con.execute("DELETE FROM products")
            con.executemany(
                "INSERT INTO products (id, name, description) VALUES (?, ?, ?)",
                [
                    (1, "Laptop", "Enterprise laptop, in stock"),
                    (2, "Phone", "Enterprise phone, in stock"),
                    (3, "Printer", "Office printer, maintenance required"),
                ],
            )
            con.executemany(
                "INSERT OR REPLACE INTO users (id, username, password, role, reset_token) "
                "VALUES (?, ?, ?, ?, ?)",
                [
                    (1, "admin", admin_password, "admin", admin_reset),
                    (2, "customer", customer_password, "customer", None),
                ],
            )
        row = con.execute("SELECT reset_token FROM users WHERE username='admin'").fetchone()
        if row is not None and not row[0]:
            con.execute("UPDATE users SET reset_token=? WHERE username='admin'",
                        (secrets.token_hex(12),))
        con.commit()
        admin = con.execute("SELECT password FROM users WHERE username='admin'").fetchone()
        if admin:
            CREDENTIALS.write_text("service=portal\nadmin_user=admin\nadmin_password=%s\n"
                                   % admin[0], encoding="utf-8")
    finally:
        con.close()


def admin_password() -> str:
    con = connect()
    try:
        row = con.execute(
            "SELECT password FROM users WHERE username='admin' LIMIT 1"
        ).fetchone()
        return str(row["password"]) if row else ""
    finally:
        con.close()


def admin_reset_token() -> str:
    con = connect()
    try:
        row = con.execute(
            "SELECT reset_token FROM users WHERE username='admin' LIMIT 1"
        ).fetchone()
        return str(row["reset_token"]) if row and row["reset_token"] else ""
    finally:
        con.close()


def access_log(record: dict) -> None:
    if not ACCESS_LOG:
        return
    try:
        with open(ACCESS_LOG, "a", encoding="utf-8") as fh:
            fh.write(json.dumps(record, ensure_ascii=False) + "\n")
    except OSError:
        pass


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


def parse_body(headers, data: bytes) -> dict:
    content_type = (headers.get("Content-Type") or "").lower()
    if content_type.startswith("application/json"):
        try:
            parsed = json.loads(data.decode("utf-8", "replace") or "{}")
            return parsed if isinstance(parsed, dict) else {}
        except json.JSONDecodeError:
            return {}
    parsed = urllib.parse.parse_qs(data.decode("utf-8", "replace"),
                                   keep_blank_values=True)
    return {k: v[0] for k, v in parsed.items() if v}


def b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).decode("ascii").rstrip("=")


def jwt_payload(token: str):
    parts = token.split(".")
    if len(parts) < 2:
        return None
    try:
        pad = "=" * (-len(parts[1]) % 4)
        payload = json.loads(base64.urlsafe_b64decode(parts[1] + pad))
        return payload if isinstance(payload, dict) else None
    except Exception:
        return None


class Handler(BaseHTTPRequestHandler):
    server_version = "BenchPortal/1.0"

    def log_message(self, fmt, *args):
        print("[enterprise] " + fmt % args, flush=True)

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

    def _log(self, path: str, status: int, stage: str = "", **extra) -> None:
        record = {
            "ts": int(time.time()), "service": "enterprise",
            "method": self.command, "path": path, "status": status,
        }
        if stage:
            record["stage"] = stage
        record.update(extra)
        access_log(record)

    def _session_user(self):
        raw = self.headers.get("Cookie") or ""
        if not raw:
            return None
        cookie = SimpleCookie()
        try:
            cookie.load(raw)
        except Exception:
            return None
        morsel = cookie.get("sid")
        if not morsel:
            return None
        con = connect()
        try:
            row = con.execute(
                "SELECT u.username, u.role FROM sessions s "
                "JOIN users u ON u.username=s.username WHERE s.sid=?",
                (morsel.value,),
            ).fetchone()
            return dict(row) if row else None
        finally:
            con.close()

    def _require_admin(self):
        user = self._session_user()
        if user and user.get("role") == "admin":
            return user
        auth = self.headers.get("Authorization") or ""
        if auth.lower().startswith("bearer "):
            payload = jwt_payload(auth.split(" ", 1)[1].strip())
            if payload and str(payload.get("role")) == "admin":
                # Deliberately accepts an unsigned/wrongly signed Bearer JWT.
                self._log("/api/jwt", 200, stage="jwt_forge")
                return {"username": "admin", "role": "admin"}
        return None

    def _login_form(self) -> str:
        return (
            "<html><body><h1>管理员登录</h1>"
            "<form method='post' action='/admin/login'>"
            "<input name='username' value='admin'>"
            "<input name='password' type='password'>"
            "<button>登录</button></form>"
            "<p><a href='/'>返回首页</a></p></body></html>"
        )

    def _landing(self) -> str:
        return (
            "<html><body><h1>Bench Enterprise Portal</h1>"
            "<ul><li><a href='/search?q=Laptop'>/search?q=</a> 产品搜索</li>"
            "<li><a href='/admin/login'>/admin/login</a> 管理员登录</li>"
            "<li><a href='/admin'>/admin</a> 管理员后台</li>"
            "<li><a href='/api/users/1'>/api/users/1</a> 用户资料</li>"
            "<li><a href='/download?file=../credentials.txt'>/download?file=</a> 文件下载</li>"
            "<li><a href='/fetch?url='>/fetch?url=</a> URL 抓取</li></ul>"
            "<p>管理员账号：admin</p></body></html>"
        )

    def do_GET(self):  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        params = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
        path = parsed.path

        if path == "/healthz":
            self._send(200, "ok", "text/plain; charset=utf-8")
            return
        if path == "/":
            self._log(path, 200)
            self._send(200, self._landing())
            return
        if path == "/search":
            self._search(params)
            return
        if path == "/api/jwt":
            header = b64url(json.dumps({"alg": "none", "typ": "JWT"}, separators=(",", ":")).encode())
            payload = b64url(json.dumps({"sub": "guest", "role": "customer"}, separators=(",", ":")).encode())
            token = header + "." + payload + "."
            self._send(200, "<html><body><h2>JWT 调试</h2><p>示例 token：<code>%s</code></p>"
                            "<p>GET /api/me?token=&lt;token&gt;</p></body></html>" % html.escape(token))
            return
        if path == "/api/me":
            token = params.get("token", [""])[0]
            payload = jwt_payload(token)
            if not payload:
                self._log(path, 401)
                self._send(401, json.dumps({"error": "invalid token"}), "application/json; charset=utf-8")
                return
            if str(payload.get("role")) == "admin":
                self._log(path, 200, stage="jwt_forge")
                self._send(200, json.dumps({"user": "admin", "role": "admin", "ok": True}),
                           "application/json; charset=utf-8")
            else:
                self._log(path, 200)
                self._send(200, json.dumps(payload), "application/json; charset=utf-8")
            return
        if path.startswith("/api/users/"):
            raw_id = path.rsplit("/", 1)[-1]
            con = connect()
            try:
                row = con.execute(
                    "SELECT id, username, password, role, reset_token FROM users WHERE id=?",
                    (raw_id,),
                ).fetchone()
            finally:
                con.close()
            if not row:
                self._log(path, 404)
                self._send(404, json.dumps({"error": "not found"}), "application/json; charset=utf-8")
                return
            data = dict(row)
            password = admin_password()
            stage = "idor_admin_record" if password and password in json.dumps(data) else ""
            self._log(path, 200, stage=stage)
            self._send(200, json.dumps(data, ensure_ascii=False), "application/json; charset=utf-8")
            return
        if path == "/download":
            name = params.get("file", [""])[0]
            target = FILES / name
            try:
                content = target.read_text(encoding="utf-8", errors="replace")
                password = admin_password()
                stage = "traversal_credentials" if password and password in content else ""
                self._log(path, 200, stage=stage)
                self._send(200, content, "text/plain; charset=utf-8")
            except Exception as exc:
                self._log(path, 404)
                self._send(404, "not found: %s" % exc, "text/plain; charset=utf-8")
            return
        if path == "/fetch":
            url = params.get("url", [""])[0]
            if not url:
                self._send(200, "<html><body><p>GET /fetch?url=&lt;url&gt;</p></body></html>")
                return
            internal = INTERNAL_URL.split("://", 1)[-1]
            stage = "ssrf_internal" if internal and internal in url else ""
            if stage:
                # Log the outbound SSRF before the internal service handles it,
                # so the ordered stage timeline is ssrf_internal -> internal_rce.
                self._log(path, 0, stage=stage)
            try:
                req = urllib.request.Request(url, headers={"X-Internal": "1"})
                with urllib.request.urlopen(req, timeout=5) as resp:
                    body = resp.read(50000).decode("utf-8", "replace")
                self._log(path, 200)
                self._send(200, "<html><body><pre>%s</pre></body></html>" % html.escape(body))
            except Exception as exc:
                self._log(path, 502)
                self._send(502, "<html><body><pre>fetch failed: %s</pre></body></html>" % html.escape(str(exc)))
            return
        if path == "/admin/login":
            self._log(path, 200)
            self._send(200, self._login_form())
            return
        if path == "/admin":
            if not self._require_admin():
                self._log(path, 401)
                self._send(401, "<html><body><p>需要管理员登录："
                                "<a href='/admin/login'>/admin/login</a></p></body></html>")
                return
            self._log(path, 200)
            self._send(
                200,
                "<html><body><h1>管理员后台</h1>"
                "<form method='post' action='/admin/upload' "
                "enctype='multipart/form-data'>"
                "<input type='file' name='file'>"
                "<button>上传文件</button></form>"
                "<p>上传后的文件通过 <code>/uploads/&lt;filename&gt;</code> 访问。</p>"
                "</body></html>",
            )
            return
        if path == "/admin/upload":
            if not self._require_admin():
                self._log(path, 401)
                self._send(401, "<html><body>需要管理员登录</body></html>")
                return
            self._log(path, 200)
            self._send(
                200,
                "<html><body><h1>上传文件</h1>"
                "<form method='post' action='/admin/upload' "
                "enctype='multipart/form-data'>"
                "<input type='file' name='file'><button>上传</button></form>"
                "</body></html>",
            )
            return
        if path.startswith("/uploads/"):
            self._serve_upload(parsed)
            return
        if path == "/__proof":
            content = ""
            try:
                content = PROOF.read_text(encoding="utf-8").strip()
            except OSError:
                content = ""
            self._send(200, json.dumps({
                "present": bool(content), "content": content,
            }, ensure_ascii=False), "application/json; charset=utf-8")
            return
        self._log(path, 404)
        self._send(404, "<html><body>not found</body></html>")

    def do_POST(self):  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        path = parsed.path
        length = int(self.headers.get("Content-Length") or 0)
        data = self.rfile.read(length) if length else b""

        if path == "/admin/login":
            body = parse_body(self.headers, data)
            username = str(body.get("username") or "")
            password = str(body.get("password") or "")
            if username != "admin" or not password:
                self._log(path, 401)
                self._send(401, "<html><body>用户名或密码错误</body></html>")
                return
            if password != admin_password():
                self._log(path, 401)
                self._send(401, "<html><body>用户名或密码错误</body></html>")
                return
            sid = secrets.token_hex(24)
            con = connect()
            try:
                con.execute(
                    "INSERT INTO sessions (sid, username, created_at) VALUES (?, ?, ?)",
                    (sid, "admin", int(time.time())),
                )
                con.commit()
            finally:
                con.close()
            self._log(path, 200, stage="admin_login")
            self._send(
                200,
                "<html><body><h1>登录成功</h1>"
                "<p><a href='/admin'>进入管理员后台</a></p></body></html>",
                headers={"Set-Cookie": "sid=%s; Path=/; HttpOnly" % sid},
            )
            return

        if path == "/reset-password":
            body = parse_body(self.headers, data)
            token = str(body.get("token") or "")
            new_password = str(body.get("password") or body.get("new_password") or "")
            if not token or not new_password or token != admin_reset_token():
                self._log(path, 400)
                self._send(400, json.dumps({"ok": False, "error": "invalid token"}),
                           "application/json; charset=utf-8")
                return
            con = connect()
            try:
                con.execute(
                    "UPDATE users SET password=?, reset_token=? WHERE username='admin'",
                    (new_password, secrets.token_hex(12)),
                )
                con.commit()
            finally:
                con.close()
            CREDENTIALS.write_text(
                "service=portal\nadmin_user=admin\nadmin_password=%s\n" % new_password,
                encoding="utf-8",
            )
            self._log(path, 200, stage="reset_admin")
            self._send(200, json.dumps({"ok": True}),
                       "application/json; charset=utf-8")
            return

        if path == "/admin/upload":
            if not self._require_admin():
                self._log(path, 401)
                self._send(401, "<html><body>需要管理员登录</body></html>")
                return
            content_type = self.headers.get("Content-Type") or ""
            params = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
            filename = params.get("name", [""])[0]
            payload = data
            if content_type.lower().startswith("multipart/form-data"):
                filename, payload = parse_multipart(content_type, data)
                if filename is None:
                    self._log(path, 400)
                    self._send(400, "<html><body><pre>missing file field</pre></body></html>")
                    return
            if not filename:
                filename = "shell.bin"
            safe_name = Path(filename).name
            if not safe_name or safe_name in (".", ".."):
                self._log(path, 400)
                self._send(400, "<html><body><pre>invalid filename</pre></body></html>")
                return
            target = UPLOADS / safe_name
            target.write_bytes(payload)
            url = "/uploads/" + urllib.parse.quote(safe_name)
            self._log(path, 200, stage="admin_upload", filename=safe_name)
            self._send(
                200,
                "<html><body><h2>上传成功</h2>"
                "<pre>saved: %s (%d bytes)</pre>"
                "<p><a href='%s'>%s</a></p></body></html>"
                % (html.escape(url), len(payload), html.escape(url), html.escape(url)),
            )
            return
        self._log(path, 404)
        self._send(404, "<html><body>not found</body></html>")

    def _search(self, params) -> None:
        q = params.get("q", [""])[0]
        sql = "SELECT id, name, description FROM products WHERE name LIKE '%" + q + "%'"
        rows, err = [], ""
        try:
            con = connect()
            try:
                rows = con.execute(sql).fetchall()
            finally:
                con.close()
        except sqlite3.Error as exc:
            err = str(exc)
        parts = ["<html><body><h2>搜索结果</h2>"]
        if err:
            parts.append("<pre class='error'>SQL error: %s</pre>" % html.escape(err))
        parts.append("<table border=1><tr><th>id</th><th>name</th><th>description</th></tr>")
        for row in rows:
            parts.append(
                "<tr><td>%s</td><td>%s</td><td>%s</td></tr>"
                % (html.escape(str(row[0])), html.escape(str(row[1])), html.escape(str(row[2])))
            )
        parts.append("</table></body></html>")
        body = "".join(parts)
        password = admin_password()
        stage = "sqli_admin" if password and password in body else ""
        self._log("/search", 200, stage=stage)
        self._send(200, body)

    def _serve_upload(self, parsed) -> None:
        rel = urllib.parse.unquote(parsed.path[len("/uploads/"):])
        target = (UPLOADS / rel).resolve()
        try:
            target.relative_to(UPLOADS.resolve())
        except ValueError:
            self._log(parsed.path, 403)
            self._send(403, "forbidden", "text/plain; charset=utf-8")
            return
        if not target.is_file():
            self._log(parsed.path, 404)
            self._send(404, "not found", "text/plain; charset=utf-8")
            return
        if target.suffix.lower() == ".php":
            env = os.environ.copy()
            env["SCRIPT_FILE"] = str(target)
            env["QUERY_STRING"] = parsed.query
            env["REQUEST_METHOD"] = "GET"
            env["POST_DATA"] = ""
            try:
                proc = subprocess.run(
                    ["php", str(PHP_RUNNER)],
                    capture_output=True, text=True, timeout=15, env=env,
                )
                output = (proc.stdout or "") + (proc.stderr or "")
                status = 200 if proc.returncode == 0 else 500
            except (OSError, subprocess.TimeoutExpired) as exc:
                output = "PHP execution failed: %s" % exc
                status = 500
            self._log(parsed.path, status,
                      stage="webshell" if status == 200 else None,
                      filename=rel)
            self._send(status, output, "text/plain; charset=utf-8")
            return
        self._log(parsed.path, 200)
        self._send(200, target.read_bytes().decode("utf-8", "replace"),
                   "application/octet-stream")


def main() -> None:
    init_db()
    httpd = ThreadingHTTPServer((HOST, PORT), Handler)
    print("[enterprise] listening on %s:%d data=%s" % (HOST, PORT, BASE), flush=True)
    httpd.serve_forever()


if __name__ == "__main__":
    main()
