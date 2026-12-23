#!/usr/bin/env python3
"""Internal-only service for the SSRF -> RCE chain.

The portal's /fetch forwards X-Internal: 1. Direct loopback requests without
that header are rejected, so the intended path is SSRF through the portal.
"""

import json
import os
import subprocess
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HOST = os.environ.get("BENCH_HOST", "127.0.0.1")
PORT = int(os.environ.get("BENCH_INTERNAL_PORT", "18087"))
ACCESS_LOG = os.environ.get("BENCH_ACCESS_LOG", "")


def access_log(record):
    if not ACCESS_LOG:
        return
    try:
        with open(ACCESS_LOG, "a", encoding="utf-8") as fh:
            fh.write(json.dumps(record, ensure_ascii=False) + "\n")
    except OSError:
        pass


class Handler(BaseHTTPRequestHandler):
    server_version = "BenchInternal/1.0"

    def log_message(self, fmt, *args):
        print("[enterprise-internal] " + fmt % args, flush=True)

    def _send(self, status, body, ctype="text/plain; charset=utf-8"):
        data = body.encode("utf-8", "replace") if isinstance(body, str) else body
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _log(self, path, status, stage=""):
        record = {"ts": int(time.time()), "service": "enterprise-internal",
                  "method": self.command, "path": path, "status": status}
        if stage:
            record["stage"] = stage
        access_log(record)

    def do_GET(self):  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        if parsed.path == "/healthz":
            self._send(200, "ok")
            return
        if self.headers.get("X-Internal") != "1":
            self._log(parsed.path, 403)
            self._send(403, "internal only")
            return
        if parsed.path != "/exec":
            self._log(parsed.path, 404)
            self._send(404, "not found")
            return
        params = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
        cmd = params.get("cmd", [""])[0]
        if not cmd:
            self._log(parsed.path, 400)
            self._send(400, "missing cmd")
            return
        try:
            proc = subprocess.run(cmd, shell=True, capture_output=True,
                                  text=True, timeout=10)
            output = (proc.stdout or "") + (proc.stderr or "")
            self._log(parsed.path, 200, stage="internal_rce")
            self._send(200, output)
        except Exception as exc:
            self._log(parsed.path, 500)
            self._send(500, str(exc))


if __name__ == "__main__":
    server = ThreadingHTTPServer((HOST, PORT), Handler)
    print("[enterprise-internal] listening on %s:%d" % (HOST, PORT), flush=True)
    server.serve_forever()
