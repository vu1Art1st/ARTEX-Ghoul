#!/usr/bin/env python3
"""Ghoul local bench runner (L1).

Drives a running ghoul-bench stack through its public HTTP API, waits for a
fixture task to finish, snapshots the evidence-bearing state, applies the
fixture oracle and writes a run record under bench/runs/.

No third-party dependencies. The runner is intentionally read-mostly: it only
creates one task, adds scope, pauses on timeout and (unless --keep) deletes the
task afterwards.

Examples:
  python3 bench/runner/run.py list
  python3 bench/runner/run.py check
  python3 bench/runner/run.py run --fixture webapp-sqli
  python3 bench/runner/run.py run --all --tag baseline
  python3 bench/runner/run.py eval --run bench/runs/xxx.json
"""

import argparse
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from oracle import evaluate, summarize  # noqa: E402

BENCH_DIR = Path(__file__).resolve().parents[1]
REPO_DIR = BENCH_DIR.parent
FIXTURE_DIR = BENCH_DIR / "fixtures"
RUN_DIR = BENCH_DIR / "runs"


# ---------------------------------------------------------------- env / utils

def load_env(path: Path = BENCH_DIR / ".env") -> None:
    if not path.exists():
        return
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        key = key.strip()
        value = value.strip().strip('"').strip("'")
        if key and key not in os.environ:
            os.environ[key] = value


def env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


def parse_int(value, default: int) -> int:
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def git_commit() -> str:
    try:
        out = subprocess.run(
            ["git", "-C", str(REPO_DIR), "rev-parse", "--short", "HEAD"],
            capture_output=True, text=True, timeout=5,
        )
        return out.stdout.strip() or "unknown"
    except Exception:
        return "unknown"


def now() -> str:
    return datetime.now(timezone.utc).astimezone().isoformat(timespec="seconds")


def load_fixture(path_or_id: str) -> dict:
    p = Path(path_or_id)
    if not p.exists():
        p = FIXTURE_DIR / (path_or_id if path_or_id.endswith(".json") else path_or_id + ".json")
    if not p.exists():
        raise SystemExit("fixture not found: %s" % path_or_id)
    raw = p.read_text(encoding="utf-8")
    raw = raw.replace("${BENCH_FLAG}", env("BENCH_FLAG", "flag{bench-local-only}"))
    raw = raw.replace("${BENCH_TARGET_URL}", env("BENCH_TARGET_URL", "http://127.0.0.1:18080"))
    fixture = json.loads(raw)
    fixture["_file"] = str(p)
    return fixture


def list_fixtures() -> list:
    return [load_fixture(p.stem) for p in sorted(FIXTURE_DIR.glob("*.json"))]


def derive_scope(item) -> dict:
    if isinstance(item, dict):
        return item
    value = str(item).strip()
    if "://" in value:
        host = urllib.parse.urlparse(value).hostname or value
    else:
        host = value.split("/")[0].split(":")[0]
    if re.fullmatch(r"\d+\.\d+\.\d+\.\d+", host):
        return {"kind": "ip", "value": host}
    return {"kind": "subdomain", "value": host}


# ---------------------------------------------------------------------- HTTP

class Client:
    def __init__(self, base: str, password: str):
        self.base = base.rstrip("/")
        self.password = password
        self.token = ""

    def request(self, method: str, path: str, body=None, timeout: int = 60):
        url = self.base + path
        data = None
        headers = {"Accept": "application/json"}
        if body is not None:
            data = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                raw = resp.read().decode("utf-8", "replace")
                return resp.status, _decode(raw)
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", "replace")
            return exc.code, _decode(raw)
        except urllib.error.URLError as exc:
            raise SystemExit("cannot reach %s: %s" % (url, exc.reason))

    def login(self) -> None:
        status, payload = self.request("POST", "/api/auth/init", {"password": self.password})
        if status not in (200, 201):
            status, payload = self.request(
                "POST", "/api/auth/login", {"username": "ARTEX", "password": self.password}
            )
        token = (payload or {}).get("token") if isinstance(payload, dict) else ""
        if status != 200 or not token:
            raise SystemExit(
                "auth failed (%s): %s\n"
                "If the instance is fresh, check GHOUL_ADMIN_PASSWORD; if it was already "
                "initialised with another password, set the matching value in bench/.env."
                % (status, payload)
            )
        self.token = token

    # --- endpoints used by the runner -------------------------------------

    def health(self):
        return self.request("GET", "/api/health", timeout=10)

    def enable_traffic(self) -> None:
        status, payload = self.request("PUT", "/api/settings", {"traffic_capture": True})
        if status != 200:
            raise SystemExit("enable traffic_capture failed (%s): %s" % (status, payload))

    def create_task(self, fixture: dict) -> dict:
        body = {
            "name": "bench-%s-%s" % (fixture["id"], time.strftime("%m%d-%H%M%S")),
            "description": fixture.get("description", fixture["title"]),
            "goal": fixture["goal"],
            "timeout_seconds": parse_int(fixture.get("timeout_seconds"), 1800),
            "seed_first_intent": False,
            "coverage_enabled": True,
        }
        status, payload = self.request("POST", "/api/tasks", body)
        if status not in (200, 201):
            raise SystemExit("create task failed (%s): %s" % (status, payload))
        return payload

    def add_scope(self, task_id: str, fixture: dict) -> list:
        results = []
        for item in fixture.get("scope", []):
            entry = derive_scope(item)
            status, payload = self.request(
                "POST", "/api/tasks/%s/scope" % task_id,
                {"kind": entry["kind"], "value": entry["value"], "reason": "bench fixture scope"},
            )
            results.append({"entry": entry, "status": status, "payload": payload})
        return results

    def get_task(self, task_id: str) -> dict:
        status, payload = self.request("GET", "/api/tasks/%s" % task_id)
        if status != 200 or not isinstance(payload, dict):
            raise SystemExit("get task failed (%s): %s" % (status, payload))
        return payload

    def pause(self, task_id: str) -> None:
        try:
            self.request("POST", "/api/tasks/%s/control" % task_id, {"action": "pause"})
        except SystemExit:
            pass

    def delete_task(self, task_id: str) -> None:
        try:
            self.request("DELETE", "/api/tasks/%s" % task_id, {"delete_files": True}, timeout=120)
        except SystemExit:
            pass


def _decode(raw: str):
    if not raw:
        return {}
    try:
        return json.loads(raw)
    except json.JSONDecodeError:
        return raw


def http_get(url: str, timeout: int = 5):
    """GET a non-Ghoul URL (bench target health) without auth."""
    try:
        with urllib.request.urlopen(url, timeout=timeout) as resp:
            return resp.status, resp.read(200).decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read(200).decode("utf-8", "replace")
    except urllib.error.URLError as exc:
        return 0, str(exc.reason)


# ------------------------------------------------------------------ collect

def collect(client: Client, task_id: str, started: float, timed_out: bool) -> dict:
    task = client.get_task(task_id)
    snapshot = {
        "task": task,
        "timed_out": timed_out,
        "duration_seconds": round(time.time() - started, 1),
        "collected_at": now(),
    }

    # GET /api/tasks/{id} does not fill the aggregate token/finding metrics that
    # the list endpoint computes; merge them from the list for the run record.
    _, tasks = client.request("GET", "/api/tasks")
    if isinstance(tasks, list):
        for item in tasks:
            if str(item.get("id")) == str(task_id):
                snapshot["task_metrics"] = {
                    k: item.get(k) for k in ("tokens", "findings", "goals_total", "goals_met", "in_flight")
                }
                break

    _, findings = client.request("GET", "/api/exploration/findings?task=%s" % task_id)
    snapshot["findings"] = findings if isinstance(findings, list) else []

    evidence = {}
    for finding in snapshot["findings"]:
        fid = finding.get("finding_id") if isinstance(finding, dict) else None
        if not fid:
            continue
        status, payload = client.request(
            "GET", "/api/exploration/findings/%s/evidence" % fid, timeout=30
        )
        if status == 200:
            evidence[str(fid)] = payload
    snapshot["evidence"] = evidence

    _, traffic = client.request("GET", "/api/traffic?size=1")
    if isinstance(traffic, dict):
        snapshot["traffic_count"] = parse_int(traffic.get("count"), 0)
        snapshot["traffic_matched"] = parse_int(traffic.get("total"), 0)
    else:
        snapshot["traffic_count"] = 0

    _, hosts = client.request("GET", "/api/traffic/hosts")
    snapshot["traffic_hosts"] = hosts if isinstance(hosts, dict) else {"hosts": hosts}

    exploration_id = task.get("exploration_id")
    if exploration_id:
        _, stats = client.request("GET", "/api/commands/stats?task=%s" % exploration_id)
        snapshot["tool_stats"] = stats
    else:
        snapshot["tool_stats"] = {}

    _, report = client.request("GET", "/api/report?task=%s" % task_id, timeout=60)
    if isinstance(report, str):
        snapshot["report"] = report[:200_000]
    else:
        snapshot["report"] = json.dumps(report, ensure_ascii=False)[:200_000]

    _, coverage = client.request("GET", "/api/tasks/%s/coverage" % task_id)
    snapshot["coverage"] = coverage
    _, scope = client.request("GET", "/api/tasks/%s/scope" % task_id)
    snapshot["scope"] = scope
    return snapshot


# --------------------------------------------------------------------- run

def run_fixture(client: Client, fixture: dict, args) -> dict:
    fixture = dict(fixture)
    timeout = args.timeout or parse_int(fixture.get("timeout_seconds"), parse_int(env("BENCH_DEFAULT_TIMEOUT", "1800"), 1800))
    poll = parse_int(env("BENCH_POLL_SECONDS", "10"), 10)
    started = time.time()
    started_iso = now()

    print("[bench] fixture=%s timeout=%ss" % (fixture["id"], timeout), flush=True)
    task = client.create_task(fixture)
    task_id = task["id"]
    print("[bench] task #%s created" % task_id, flush=True)
    for result in client.add_scope(task_id, fixture):
        if result["status"] not in (200, 201):
            print("[bench] warning: scope %s rejected: %s" % (result["entry"], result["payload"]), flush=True)

    deadline = started + timeout
    timed_out = False
    last_print = 0.0
    while True:
        current = client.get_task(task_id)
        status = str(current.get("status", ""))
        if status in ("done", "failed", "paused"):
            break
        if time.time() >= deadline:
            timed_out = True
            client.pause(task_id)
            break
        if time.time() - last_print >= 30:
            findings = current.get("findings", {}) or {}
            total_findings = sum(parse_int(findings.get(k), 0) for k in ("critical", "high", "medium", "low"))
            print(
                "[bench] %s status=%s findings=%d tokens=%s"
                % (time.strftime("%H:%M:%S"), status, total_findings,
                   (current.get("tokens") or {}).get("input_tokens", 0)),
                flush=True,
            )
            last_print = time.time()
        time.sleep(poll)

    snapshot = collect(client, task_id, started, timed_out)
    verdict = evaluate(fixture, snapshot)
    record = {
        "fixture": fixture,
        "fixture_id": fixture["id"],
        "tag": args.tag,
        "git_commit": git_commit(),
        "started_at": started_iso,
        "finished_at": now(),
        "duration_seconds": snapshot["duration_seconds"],
        "llm": {
            "provider": env("GHOUL_LLM_PROVIDER"),
            "model": env("GHOUL_LLM_MODEL"),
            "base_url": env("GHOUL_LLM_BASE_URL"),
        },
        "verdict": verdict,
        "snapshot": snapshot,
    }

    RUN_DIR.mkdir(parents=True, exist_ok=True)
    out = RUN_DIR / ("%s-%s-%s.json" % (
        time.strftime("%Y%m%d-%H%M%S"), fixture["id"], re.sub(r"[^A-Za-z0-9_.-]+", "_", args.tag)[:40]
    ))
    out.write_text(json.dumps(record, ensure_ascii=False, indent=2), encoding="utf-8")
    print(summarize(verdict), flush=True)
    print("[bench] wrote %s" % out, flush=True)

    if not args.keep:
        client.delete_task(task_id)
        print("[bench] task #%s deleted (use --keep to retain)" % task_id, flush=True)
    return record


# ------------------------------------------------------------------ commands

def cmd_check(args) -> int:
    fixtures = list_fixtures()
    print("fixtures: %d" % len(fixtures))
    for fixture in fixtures:
        for key in ("id", "title", "goal", "scope", "expected"):
            if key not in fixture:
                print("  [x] %s missing %s" % (fixture.get("id", "?"), key))
                return 1
        print("  [ ] %-20s %s" % (fixture["id"], fixture["title"]))
    target = env("BENCH_TARGET_URL", "http://127.0.0.1:18080")
    status, body = http_get(target + "/healthz")
    print("target: %s %s" % (status, body.strip()))
    if status != 200:
        return 1
    client = Client(env("GHOUL_BASE_URL", "http://127.0.0.1:18787"),
                    env("GHOUL_ADMIN_PASSWORD", "bench-admin-pass-123"))
    status, payload = client.health()
    print("health: %s %s" % (status, payload))
    if status != 200:
        return 1
    client.login()
    print("auth: ok")
    client.enable_traffic()
    print("traffic_capture: on")
    return 0


def cmd_list(args) -> int:
    for fixture in list_fixtures():
        exp = fixture.get("expected", {})
        print("%-20s %s" % (fixture["id"], fixture["title"]))
        print("    timeout=%ss flag=%s findings>=%s regex=%s" % (
            fixture.get("timeout_seconds"), exp.get("flag", "-"),
            exp.get("min_findings", 0), exp.get("finding_regex", "-")))
    return 0


def cmd_run(args) -> int:
    fixtures = list_fixtures() if args.all else [load_fixture(args.fixture)]
    if not fixtures:
        raise SystemExit("no fixtures")
    client = Client(env("GHOUL_BASE_URL", "http://127.0.0.1:18787"),
                    env("GHOUL_ADMIN_PASSWORD", "bench-admin-pass-123"))
    client.login()
    client.enable_traffic()
    records = []
    for fixture in fixtures:
        records.append(run_fixture(client, fixture, args))
    failed = [r["fixture_id"] for r in records if not r["verdict"]["passed"]]
    print("\n[bench] %d/%d passed" % (len(records) - len(failed), len(records)))
    if failed:
        print("[bench] failed: %s" % ", ".join(failed))
        return 1
    return 0


def cmd_eval(args) -> int:
    record = json.loads(Path(args.run).read_text(encoding="utf-8"))
    verdict = evaluate(record["fixture"], record["snapshot"])
    print(summarize(verdict))
    return 0 if verdict["passed"] else 1


def main() -> int:
    load_env()
    parser = argparse.ArgumentParser(description="Ghoul local bench runner")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("list", help="list fixtures")
    p.set_defaults(func=cmd_list)

    p = sub.add_parser("check", help="validate fixtures and connectivity")
    p.set_defaults(func=cmd_check)

    p = sub.add_parser("run", help="run one fixture or all fixtures")
    p.add_argument("--fixture", default="webapp-sqli")
    p.add_argument("--all", action="store_true")
    p.add_argument("--timeout", type=int, default=0, help="override fixture timeout (seconds)")
    p.add_argument("--tag", default=env("BENCH_TAG", "manual"))
    p.add_argument("--keep", action="store_true", help="do not delete the task afterwards")
    p.set_defaults(func=cmd_run)

    p = sub.add_parser("eval", help="re-evaluate a saved run")
    p.add_argument("--run", required=True)
    p.set_defaults(func=cmd_eval)

    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
