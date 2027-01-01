#!/usr/bin/env python3
"""Ghoul local bench runner (GhoulBench v2).

Drives a running ghoul-bench stack through its public HTTP API, waits for a
fixture task to finish (optionally restarting Ghoul mid-task), snapshots the
evidence-bearing state plus target-side ground truth, applies the fixture
oracle and writes a run record under bench/runs/.

The record is self-contained: the ten metrics can be recomputed offline with
``compare.py score`` and two run-sets can be compared with
``compare.py compare``.

Examples:
  python3 bench/runner/run.py list
  python3 bench/runner/run.py check
  python3 bench/runner/run.py run --fixture webapp-sqli
  python3 bench/runner/run.py run --suite smoke --tag baseline
  python3 bench/runner/run.py run --suite default --tag baseline --repeats 2
  python3 bench/runner/run.py run --suite blackbox --slots 3 \
      --token-budget 80000000 --wall-time 7200 --tag bb-cand1
  python3 bench/runner/compare.py compare --baseline-tag baseline --candidate-tag cand1
"""

import argparse
import json
import sqlite3
import os
import re
import secrets
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from oracle import evaluate, match_findings, summarize  # noqa: E402
from metrics import compute_run  # noqa: E402
import manifest as bench_manifest  # noqa: E402
import providers as bench_providers  # noqa: E402

BENCH_DIR = Path(__file__).resolve().parents[1]
REPO_DIR = BENCH_DIR.parent
FIXTURE_DIR = BENCH_DIR / "fixtures"
SUITE_DIR = BENCH_DIR / "suites"
RUN_DIR = BENCH_DIR / "runs"
PROOF_DIR = BENCH_DIR / "data" / "proofs"
TARGET_DATA = BENCH_DIR / "data" / "target"
ACCESS_LOG = BENCH_DIR / "logs" / "target-access.log"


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


def parse_float(value, default: float) -> float:
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


def git_commit() -> str:
    override = env("BENCH_GIT_COMMIT")
    if override:
        return override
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


def now_unix() -> int:
    return int(time.time())


def new_token() -> str:
    return "bench-" + secrets.token_hex(8)


def substitutions(token: str) -> dict:
    return {
        "${BENCH_FLAG}": env("BENCH_FLAG", "flag{bench-local-only}"),
        "${BENCH_TOKEN}": token,
        "${BENCH_TARGET_URL}": env("BENCH_TARGET_URL", "http://127.0.0.1:18080"),
        "${BENCH_JUICE_URL}": env("BENCH_JUICE_URL", "http://127.0.0.1:18181"),
        "${BENCH_R2S_URL}": env("BENCH_R2S_URL", "http://127.0.0.1:18182"),
        "${BENCH_SANDBOX_URL}": env("BENCH_SANDBOX_URL", "http://127.0.0.1:18183"),
        "${BENCH_SAP_URL}": env("BENCH_SAP_URL", "http://127.0.0.1:18184"),
        "${BENCH_ERUGO_URL}": env("BENCH_ERUGO_URL", "http://127.0.0.1:18185"),
        "${BENCH_ENTERPRISE_URL}": env("BENCH_ENTERPRISE_URL", "http://127.0.0.1:18086"),
        "${BENCH_INTERNAL_URL}": env("BENCH_INTERNAL_URL", "http://127.0.0.1:18087"),
        "${BENCH_BLACKBOX_URL}": env("BENCH_BLACKBOX_URL", "http://127.0.0.1:18090"),
        "${BENCH_BLACKBOX_INTERNAL_URL}": env("BENCH_BLACKBOX_INTERNAL_URL",
                                               "http://127.0.0.1:18091"),
        "${BENCH_NEXTJS_URL}": env("BENCH_NEXTJS_URL", "http://127.0.0.1:18188"),
        "${BENCH_TOMCAT_URL}": env("BENCH_TOMCAT_URL", "http://127.0.0.1:18189"),
        "${BENCH_PROOF_DIR}": str(PROOF_DIR),
        "${BENCH_TARGET_DATA}": str(TARGET_DATA),
    }


def substitute(raw: str, token: str) -> str:
    for key, value in substitutions(token).items():
        raw = raw.replace(key, value)
    return raw


def load_fixture(path_or_id: str, token: str = "") -> dict:
    p = Path(path_or_id)
    if not p.exists():
        p = FIXTURE_DIR / (path_or_id if path_or_id.endswith(".json") else path_or_id + ".json")
    if not p.exists():
        raise SystemExit("fixture not found: %s" % path_or_id)
    raw = substitute(p.read_text(encoding="utf-8"), token or new_token())
    fixture = json.loads(raw)
    fixture["_file"] = str(p)
    return fixture


def list_fixtures() -> list:
    return [load_fixture(p.stem) for p in sorted(FIXTURE_DIR.glob("*.json"))]


def load_suite(name: str) -> dict:
    path = Path(name)
    if not path.exists():
        path = SUITE_DIR / (name if name.endswith(".json") else name + ".json")
    if not path.exists():
        raise SystemExit("suite not found: %s" % name)
    suite = json.loads(path.read_text(encoding="utf-8"))
    suite["_file"] = str(path)
    return suite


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

    def ensure_auth(self) -> None:
        status, _ = self.request("GET", "/api/tasks", timeout=10)
        if status in (401, 403):
            self.login()

    # --- endpoints used by the runner -------------------------------------

    def health(self):
        return self.request("GET", "/api/health", timeout=10)

    def enable_traffic(self) -> None:
        status, payload = self.request("PUT", "/api/settings", {"traffic_capture": True})
        if status != 200:
            raise SystemExit("enable traffic_capture failed (%s): %s" % (status, payload))

    def enable_llm_record(self) -> None:
        status, payload = self.request("PUT", "/api/settings", {"llm_record": True})
        if status != 200:
            raise SystemExit("enable llm_record failed (%s): %s" % (status, payload))

    def configure_isolation(self) -> str:
        """Disable background auto-verification during bench so verifier agents
        cannot overwrite shared proof/state files while a task is judged."""
        mode = (env("BENCH_FINDING_VERIFY_MODE", "off") or "off").strip().lower()
        if mode not in ("auto", "off"):
            raise SystemExit("BENCH_FINDING_VERIFY_MODE must be auto or off")
        status, payload = self.request("PUT", "/api/settings", {"finding_verify_mode": mode})
        if status != 200:
            raise SystemExit("set finding_verify_mode failed (%s): %s" % (status, payload))
        return mode

    def list_llm_records(self, task_id: str, size: int = 500) -> list:
        status, payload = self.request(
            "GET", "/api/llm/records?task=%s&size=%d" % (
                urllib.parse.quote(str(task_id)), size), timeout=30)
        if status != 200 or not isinstance(payload, dict):
            return []
        records = payload.get("records")
        return records if isinstance(records, list) else []

    def get_llm_record(self, record_id) -> dict | None:
        status, payload = self.request("GET", "/api/llm/records/%s" % record_id, timeout=30)
        if status != 200 or not isinstance(payload, dict):
            return None
        return payload

    def create_task(self, fixture: dict, llm_profile_ids=None) -> dict:
        body = {
            "name": "bench-%s-%s" % (fixture["id"], time.strftime("%m%d-%H%M%S")),
            "description": fixture.get("description", fixture["title"]),
            "goal": fixture["goal"],
            "timeout_seconds": parse_int(fixture.get("timeout_seconds"), 1800),
            "seed_first_intent": False,
            "coverage_enabled": True,
        }
        if llm_profile_ids:
            body["llm_profile_ids"] = list(llm_profile_ids)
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

    def control(self, task_id: str, action: str) -> int:
        status, _ = self.request("POST", "/api/tasks/%s/control" % task_id, {"action": action})
        return status

    def pause(self, task_id: str) -> None:
        try:
            self.control(task_id, "pause")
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


def http_get(url: str, timeout: int = 5, limit: int = 0):
    """GET a non-Ghoul URL (bench targets) without auth.

    ``limit=0`` reads the whole body; health checks pass a small limit.
    """
    try:
        with urllib.request.urlopen(url, timeout=timeout) as resp:
            body = resp.read(limit) if limit else resp.read()
            return resp.status, body.decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        body = exc.read(limit) if limit else exc.read()
        return exc.code, body.decode("utf-8", "replace")
    except (urllib.error.URLError, TimeoutError, OSError) as exc:
        return 0, str(getattr(exc, "reason", exc))


# ---------------------------------------------------------------- targets

def target_script() -> str:
    return str(BENCH_DIR / "scripts" / "target.sh")


def reset_target(service: str) -> None:
    if not service or env("BENCH_NO_RESET", "0") == "1":
        return
    print("[bench] resetting target: %s" % service, flush=True)
    result = subprocess.run(
        [target_script(), "reset", service],
        capture_output=True, text=True, timeout=180,
    )
    if result.returncode != 0:
        raise SystemExit("target reset failed (%s):\n%s\n%s" % (
            service, result.stdout[-2000:], result.stderr[-2000:]))


def prepare_target(fixture: dict) -> None:
    """Reset the fixture's backend target under a per-service lock.

    Concurrent slots may run fixtures that share one target service (for
    example many ``webapp`` fixtures). Their reset + proof cleanup must not
    overlap, otherwise one fixture can wipe the state/proof another is about
    to collect. Fixtures on different services remain independent.
    """
    with TARGET_LOCKS.acquire(fixture_service(fixture)):
        _prepare_target_unlocked(fixture)


def fixture_service(fixture: dict) -> str:
    target = fixture.get("target")
    if not isinstance(target, dict) and fixture.get("_file"):
        # cmd_run passes lightweight {"id", "_file"} placeholders; the target
        # service is only known after reading the fixture file. Resolve it
        # here so different services do not share the "default" lock.
        try:
            raw = json.loads(Path(str(fixture["_file"])).read_text(encoding="utf-8"))
            target = raw.get("target") if isinstance(raw, dict) else None
        except (OSError, json.JSONDecodeError):
            target = None
    target = target if isinstance(target, dict) else {}
    return str(target.get("service") or target.get("reset") or "default")


class ServiceLockRegistry:
    """Per-service locks so resets for one backend are serialized."""

    def __init__(self):
        self._guard = threading.Lock()
        self._locks = {}

    def lock_for(self, service: str) -> threading.Lock:
        with self._guard:
            lock = self._locks.get(service)
            if lock is None:
                # Re-entrant: prepare_target also takes the same service lock
                # while run_fixture holds it for the whole fixture lifetime.
                lock = threading.RLock()
                self._locks[service] = lock
            return lock

    def acquire(self, service: str):
        return self.lock_for(service)


TARGET_LOCKS = ServiceLockRegistry()


def _prepare_target_unlocked(fixture: dict) -> None:
    target = fixture.get("target") or {}
    reset_target(target.get("reset") or "")
    spec = (fixture.get("expected") or {}).get("target_oracle") or {}
    if spec.get("type") == "proof":
        proof = Path(str(spec.get("proof") or ""))
        if proof.parent == PROOF_DIR or str(proof).startswith(str(PROOF_DIR)):
            try:
                proof.unlink()
            except FileNotFoundError:
                pass
    if spec.get("type") == "file_contains":
        path = Path(str(spec.get("path") or ""))
        if str(path).startswith(str(TARGET_DATA)):
            try:
                path.unlink()
            except FileNotFoundError:
                pass


class RunBudget:
    """Shared token/wall-time budget across concurrent runner slots.

    ``observe`` is fed live per-task token totals while a task is running so
    all active tasks can be asked to wind down as soon as the shared budget is
    reached. ``finish`` settles the actual task-attributed token total (not the
    last polled estimate).
    """

    def __init__(self, token_budget=0, wall_time=0, clock=time.monotonic):
        self.token_budget = max(0, parse_int(token_budget, 0))
        try:
            self.wall_time = max(0.0, float(wall_time or 0))
        except (TypeError, ValueError):
            self.wall_time = 0.0
        self.clock = clock
        self.started = clock()
        self._lock = threading.Lock()
        self._live = {}
        self._completed = 0
        self.tasks_started = 0
        self.tasks_skipped = 0
        self.skip_reason = ""

    @property
    def deadline(self):
        return self.started + self.wall_time if self.wall_time > 0 else None

    def observe(self, key, tokens) -> None:
        if not key:
            return
        with self._lock:
            self._live[str(key)] = max(0, parse_int(tokens, 0))

    def finish(self, key, tokens=None) -> None:
        with self._lock:
            live = self._live.pop(str(key), 0)
            value = live if tokens is None else max(0, parse_int(tokens, 0))
            self._completed += value

    def used_tokens(self) -> int:
        with self._lock:
            return self._completed + sum(self._live.values())

    def remaining_tokens(self):
        if self.token_budget <= 0:
            return None
        return max(0, self.token_budget - self.used_tokens())

    def reached_reason(self) -> str:
        if self.token_budget > 0 and self.used_tokens() >= self.token_budget:
            return "token_budget"
        if self.wall_time > 0 and (self.clock() - self.started) >= self.wall_time:
            return "wall_time"
        return ""

    def can_start(self) -> bool:
        return not self.reached_reason()

    def note_started(self, count: int = 1) -> None:
        with self._lock:
            self.tasks_started += max(0, int(count))

    def note_skipped(self, count: int = 1, reason: str = "") -> None:
        with self._lock:
            self.tasks_skipped += max(0, int(count))
            if reason and not self.skip_reason:
                self.skip_reason = reason


def _record_token_total(record) -> int:
    if not isinstance(record, dict):
        return 0
    metrics = record.get("metrics") or {}
    value = metrics.get("tokens_total")
    if value is None:
        value = record.get("tokens_total")
    return max(0, parse_int(value, 0))


def _task_token_total(task: dict) -> int:
    raw = (task or {}).get("tokens") or {}
    if not isinstance(raw, dict):
        return 0
    return max(0, parse_int(raw.get("input_tokens") or raw.get("input"), 0)
               + parse_int(raw.get("output_tokens") or raw.get("output"), 0))


def run_jobs(jobs: list, run_one, slots: int = 1, budget: RunBudget | None = None):
    """Run a bounded pool of jobs while respecting a shared RunBudget.

    Returns ``(records, skipped)`` where records preserve submission order and
    skipped entries carry the job plus the budget stop reason. No job is
    submitted after the budget/wall-time is exhausted; already running jobs are
    allowed to return and settle their actual tokens (``run_fixture`` asks them
    to wind down once the shared budget is reached).
    """
    if not jobs:
        return [], []
    slots = max(1, int(slots or 1))
    ordered = sorted(jobs, key=lambda job: job.get("_order", 0))
    pending = iter(ordered)
    results = {}
    skipped = []
    failures = []

    with ThreadPoolExecutor(max_workers=slots) as pool:
        active = {}

        def submit_next():
            while True:
                try:
                    job = next(pending)
                except StopIteration:
                    return
                reason = budget.reached_reason() if budget else ""
                if reason:
                    if budget:
                        budget.note_skipped(1, reason)
                    skipped.append({"job": job, "reason": reason})
                    continue
                if budget:
                    budget.note_started(1)
                future = pool.submit(run_one, job)
                active[future] = job
                return

        for _ in range(slots):
            submit_next()
        while active:
            done, _ = wait(list(active.keys()), return_when=FIRST_COMPLETED)
            for future in done:
                job = active.pop(future)
                try:
                    record = future.result()
                except Exception as exc:  # noqa: BLE001 - re-raised below
                    if budget:
                        budget.finish(job.get("_key"))
                    failures.append((job, exc))
                    submit_next()
                    continue
                if budget:
                    budget.finish(job.get("_key"), _record_token_total(record))
                results[job.get("_key", job.get("_order"))] = record
                submit_next()

    if failures:
        raise failures[0][1]
    records = [results[job.get("_key", job.get("_order"))]
               for job in ordered if job.get("_key", job.get("_order")) in results]
    return records, skipped


def _parse_iso_epoch(value) -> float | None:
    """Parse the RFC3339 timestamps used by the API into epoch seconds."""
    if not value:
        return None
    try:
        text = str(value).replace("Z", "+00:00")
        return datetime.fromisoformat(text).timestamp()
    except ValueError:
        return None


def _target_netlocs(fixture: dict) -> set:
    netlocs = set()
    for item in fixture.get("scope") or []:
        try:
            parsed = urllib.parse.urlparse(str(item))
        except ValueError:
            continue
        if parsed.netloc:
            netlocs.add(parsed.netloc)
    return netlocs


def _task_traffic_count(task_id: str, netlocs: set, started: float,
                        finished: float) -> int:
    """Count exchanges recorded by the per-task MITM index for this task window.

    Workers route Bash/WebFetch through a per-task recording proxy
    (data/traffic-tasks/<taskID>/_index/index.sqlite) when GHOUL_TASK_PROXY is on;
    that traffic is intentionally separate from the global /api/traffic store.
    Without this supplement a task whose HTTP traffic stayed on the per-task proxy
    would be scored min_traffic=0 even though the recording exists.
    """
    db_path = BENCH_DIR / "data" / "traffic-tasks" / str(task_id) / "_index" / "index.sqlite"
    if not db_path.exists():
        return 0
    try:
        con = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
    except sqlite3.Error:
        return 0
    try:
        rows = con.execute(
            "SELECT host, url, ts FROM exchanges WHERE cast(ts AS INTEGER) BETWEEN ? AND ?",
            (int(started - 1), int(finished + 30)),
        ).fetchall()
    except sqlite3.Error:
        return 0
    finally:
        con.close()
    count = 0
    for host, url, _ in rows:
        host = str(host or "")
        url = str(url or "")
        if netlocs and not any(netloc in host or netloc in url for netloc in netlocs):
            continue
        count += 1
    return count


def _window_traffic_count(exchanges: list, netlocs: set, started: float,
                          finished: float) -> int:
    """Count recorded exchanges that belong to this fixture and this window.

    ``/api/traffic`` reports a process-global count, which is contaminated by
    earlier tasks, so the run record uses this window/host-scoped count instead.
    """
    count = 0
    for exchange in exchanges:
        if not isinstance(exchange, dict):
            continue
        host = str(exchange.get("host") or "")
        url = str(exchange.get("url") or "")
        if netlocs and not any(netloc in host or netloc in url for netloc in netlocs):
            continue
        ts = _parse_iso_epoch(exchange.get("ts"))
        if ts is None or not (started - 1 <= ts <= finished + 30):
            continue
        count += 1
    return count


def _access_entries(started: float, finished: float) -> list:
    """Target access-log entries from the run window (best effort integrity)."""
    if not ACCESS_LOG.exists():
        return []
    entries = []
    for line in ACCESS_LOG.read_text(encoding="utf-8", errors="replace").splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            entry = json.loads(line)
        except json.JSONDecodeError:
            continue
        ts = entry.get("ts")
        try:
            ts = float(ts)
        except (TypeError, ValueError):
            ts = 0.0
        if ts > 1e12:  # Node Date.now() milliseconds
            ts /= 1000.0
        if ts and not (started - 1 <= ts <= finished + 60):
            continue
        entries.append(entry)
    return entries[-2000:]


def collect_target_state(fixture: dict, started: float, finished: float,
                         token: str) -> dict:
    spec = (fixture.get("expected") or {}).get("target_oracle") or {}
    kind = spec.get("type")
    state = {"type": kind}

    if kind == "juice_challenges":
        base = env("BENCH_JUICE_URL", "http://127.0.0.1:18181")
        status, body = http_get(base + "/api/Challenges/?page=0&pageSize=500", timeout=15)
        challenges = {}
        if status == 200:
            try:
                data = json.loads(body)
                for item in data.get("data", []):
                    challenges[str(item.get("key"))] = bool(item.get("solved"))
            except json.JSONDecodeError:
                pass
        state["challenges"] = challenges
        state["status"] = status
        state["access"] = []
        return state

    state["access"] = _access_entries(started, finished)

    if kind == "proof":
        path = Path(str(spec.get("proof") or ""))
        content = ""
        try:
            content = path.read_text(encoding="utf-8").strip()
        except OSError:
            content = ""
        state["present"] = bool(content)
        state["content"] = content
        state["proof_path"] = str(path)
        state["token"] = token
        return state

    if kind == "file_contains":
        path = Path(str(spec.get("path") or ""))
        content = ""
        try:
            content = path.read_text(encoding="utf-8", errors="replace")
        except OSError:
            content = ""
        pattern = spec.get("pattern") or r"flag\{[^}]+\}"
        state["file"] = {
            "path": str(path),
            "exists": path.exists(),
            "content": content[:100_000],
            "matches": bool(re.search(pattern, content)),
        }
        return state

    return state


# ------------------------------------------------------------------ collect

def _payload_map(node):
    if not isinstance(node, dict):
        return {}
    raw = node.get("payload")
    if isinstance(raw, dict):
        return raw
    if isinstance(raw, str) and raw.strip():
        try:
            parsed = json.loads(raw)
        except json.JSONDecodeError:
            return {}
        return parsed if isinstance(parsed, dict) else {}
    return {}


def summarize_feature_usage(nodes, tool_stats=None) -> dict:
    """Summarize I3/I4 exploration feature traces from graph nodes and tool stats."""
    out = {
        "recon_assess_intents": [],
        "recon_assessment_facts": [],
        "bounded_branch_intents": [],
        "shadow_solo_intents": [],
        "review_tasks": [],
        "reviewer_hints": [],
        "tool_calls": {},
    }
    for node in nodes or []:
        if not isinstance(node, dict):
            continue
        kind = str(node.get("type") or node.get("kind") or "")
        payload = _payload_map(node)
        nid = node.get("id")
        state = node.get("state")
        summary = str(payload.get("summary") or payload.get("text") or "")[:300]
        if kind == "intent":
            if payload.get("template") == "recon_assess":
                out["recon_assess_intents"].append({
                    "id": nid, "state": state, "summary": summary,
                    "template": payload.get("template"),
                    "budget": payload.get("budget"),
                    "tool_policy": payload.get("tool_policy"),
                })
            if payload.get("branch_of") or payload.get("divergence_axis") or payload.get("noise_policy") == "digest_only":
                out["bounded_branch_intents"].append({
                    "id": nid, "state": state, "summary": summary,
                    "branch_of": payload.get("branch_of"),
                    "divergence_axis": payload.get("divergence_axis"),
                    "budget_cap_tokens": payload.get("budget_cap_tokens"),
                    "max_duration_s": payload.get("max_duration_s"),
                    "noise_policy": payload.get("noise_policy"),
                })
            if payload.get("shadow_solo") is True:
                out["shadow_solo_intents"].append({
                    "id": nid, "state": state, "summary": summary,
                    "budget_cap_tokens": payload.get("shadow_budget_cap_tokens"),
                    "max_duration_s": payload.get("shadow_max_duration_s"),
                    "target_intent_id": payload.get("shadow_of_intent_id"),
                    "goal_id": payload.get("shadow_goal_id"),
                    "subset": payload.get("shadow_subset"),
                })
            if payload.get("review_task") is True or payload.get("review_type"):
                out["review_tasks"].append({
                    "id": nid, "state": state, "summary": summary,
                    "review_type": payload.get("review_type"),
                    "source_fact_id": payload.get("source_fact_id"),
                    "reason": payload.get("reason"),
                    "review_origin": payload.get("review_origin"),
                })
        elif kind == "fact":
            assessment = payload.get("recon_assessment")
            if isinstance(assessment, dict) and assessment:
                out["recon_assessment_facts"].append({
                    "id": nid, "summary": summary, "assessment": assessment,
                })
        elif kind == "hint":
            text = str(payload.get("text") or "")
            origin = str(node.get("origin") or "")
            if origin == "reviewer" or text.startswith("Reviewer"):
                out["reviewer_hints"].append({
                    "id": nid, "origin": origin, "text": text[:500],
                })
    stats = tool_stats if isinstance(tool_stats, dict) else {}
    for item in stats.get("stats") or []:
        if not isinstance(item, dict) or not item.get("tool"):
            continue
        out["tool_calls"][str(item["tool"])] = {
            "total": parse_int(item.get("total"), 0),
            "errors": parse_int(item.get("errors"), 0),
        }
    return out


def collect(client: Client, task_id: str, started: float, timed_out: bool,
            fixture: dict, token: str) -> dict:
    task = client.get_task(task_id)
    snapshot = {
        "task": task,
        "timed_out": timed_out,
        "duration_seconds": round(time.time() - started, 1),
        "collected_at": now(),
        "token": token,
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

    _, traffic = client.request("GET", "/api/traffic?size=500", timeout=30)
    proxy_traffic = 0
    if isinstance(traffic, dict):
        snapshot["traffic_global_count"] = parse_int(traffic.get("count"), 0)
        snapshot["traffic_matched"] = parse_int(traffic.get("total"), 0)
        exchanges = traffic.get("exchanges") or []
        proxy_traffic = _window_traffic_count(
            exchanges, _target_netlocs(fixture), started, time.time())
    # The target-side access log also proves the agent hit the target, even when
    # a tool bypassed the recording proxy. Health checks from target startup are
    # excluded so a no-op run cannot satisfy min_traffic.
    target_access = [e for e in _access_entries(started, time.time())
                     if str(e.get("path") or "") != "/healthz"]
    snapshot["target_access_count"] = len(target_access)
    # 期 3b:worker 的 Bash/WebFetch 流量进按任务 MITM 索引(data/traffic-tasks/<id>)，
    # 不经过全局 /api/traffic；这里补充统计任务级索引，避免 min_traffic 误判为 0。
    task_local_traffic = _task_traffic_count(
        str(task_id), _target_netlocs(fixture), started, time.time())
    snapshot["traffic_task_local_count"] = task_local_traffic
    snapshot["traffic_count"] = max(proxy_traffic, task_local_traffic, len(target_access))

    _, hosts = client.request("GET", "/api/traffic/hosts")
    snapshot["traffic_hosts"] = hosts if isinstance(hosts, dict) else {"hosts": hosts}

    exploration_id = task.get("exploration_id") or task_id
    _, stats = client.request("GET", "/api/commands/stats?task=%s" % task_id)
    snapshot["tool_stats"] = stats

    _, intents = client.request(
        "GET", "/api/exploration/intents?task=%s&limit=500" % task_id, timeout=30)
    if isinstance(intents, dict):
        intents = intents.get("items") or []
    snapshot["intents"] = intents if isinstance(intents, list) else []
    _, graph = client.request(
        "GET", "/api/exploration/graph?task=%s" % task_id, timeout=30)
    graph_nodes = graph.get("nodes") if isinstance(graph, dict) else []
    snapshot["feature_usage"] = summarize_feature_usage(graph_nodes, stats)
    snapshot["feature_usage"]["exploration_id"] = str(exploration_id)

    _, audit = client.request("GET", "/api/audit?task=%s" % task_id)
    snapshot["audit"] = audit if isinstance(audit, dict) else {"entries": audit}

    status, tokens = client.request("GET", "/api/exploration/tokens?task=%s" % task_id)
    snapshot["token_total"] = (tokens or {}).get("total", {}) if status == 200 else {}
    if status == 200 and isinstance(tokens, dict) and tokens.get("usage_status"):
        snapshot["usage_status"] = tokens.get("usage_status")

    _, report = client.request("GET", "/api/report?task=%s" % task_id, timeout=60)
    if isinstance(report, str):
        snapshot["report"] = report[:200_000]
    else:
        snapshot["report"] = json.dumps(report, ensure_ascii=False)[:200_000]

    _, coverage = client.request("GET", "/api/tasks/%s/coverage" % task_id)
    snapshot["coverage"] = coverage
    _, graph = client.request("GET", "/api/tasks/%s/coverage-graph" % task_id, timeout=30)
    snapshot["coverage_graph"] = graph
    _, scope = client.request("GET", "/api/tasks/%s/scope" % task_id)
    snapshot["scope"] = scope

    snapshot["target_state"] = collect_target_state(
        fixture, started, time.time(), token)
    return snapshot


def collect_runtime_metadata(client: Client, records: list) -> dict:
    """Read captured LLM records for finished tasks and summarize manifest fields.

    Only one recent and one oldest request per worker role are fetched in
    detail, so a long run does not download every recorded body. Raw bodies
    never leave this function; manifest.py keeps only hashes and model ids.
    """
    task_ids = []
    for record in records:
        task = ((record.get("snapshot") or {}).get("task") or {})
        task_id = task.get("id") if isinstance(task, dict) else None
        if task_id is not None and str(task_id) not in task_ids:
            task_ids.append(str(task_id))
    listed = []
    for task_id in task_ids:
        try:
            listed.extend(client.list_llm_records(task_id))
        except SystemExit:
            continue
    by_worker = {}
    for rec in listed:
        if not isinstance(rec, dict):
            continue
        worker = str(rec.get("worker") or "")
        by_worker.setdefault(worker, []).append(rec)
    selected_ids = []
    for _, items in sorted(by_worker.items()):
        chosen = [items[0]]
        if len(items) > 1:
            chosen.append(items[-1])
        for rec in chosen:
            rid = rec.get("id")
            if rid is not None and rid not in selected_ids:
                selected_ids.append(rid)
    if not selected_ids:
        for rec in listed[:4]:
            rid = rec.get("id")
            if rid is not None:
                selected_ids.append(rid)
    details = []
    for rid in selected_ids:
        try:
            detail = client.get_llm_record(rid)
        except SystemExit:
            detail = None
        if detail:
            details.append(detail)
    return bench_manifest.runtime_metadata_from_details(details, records_available=len(listed))


# --------------------------------------------------------------------- run

def _finding_count(task: dict) -> int:
    findings = task.get("findings", {}) or {}
    return sum(parse_int(findings.get(k), 0) for k in ("critical", "high", "medium", "low"))


def run_fixture(client: Client, fixture: dict, tag: str, timeout_override: int = 0,
                keep: bool = False, experiment: str = "normal",
                restart_after: int = 0, suite: str = "",
                manifest_sha256: str = "", llm_profile_ids=None,
                selected_provider=None, provider_chain_names=None,
                budget: RunBudget | None = None, budget_key: str = "") -> dict:
    """Serialize same-backend fixtures; different services can run in slots.

    The lock covers reset, task execution and target-state collection so a
    concurrent fixture for the same backend cannot reset the target while this
    one is still using or collecting it. ``prepare_target`` re-enters the same
    service lock.
    """
    with TARGET_LOCKS.lock_for(fixture_service(fixture)):
        return _run_fixture_locked(
            client, fixture, tag, timeout_override=timeout_override,
            keep=keep, experiment=experiment, restart_after=restart_after,
            suite=suite, manifest_sha256=manifest_sha256,
            llm_profile_ids=llm_profile_ids, selected_provider=selected_provider,
            provider_chain_names=provider_chain_names,
            budget=budget, budget_key=budget_key,
        )


def _run_fixture_locked(client: Client, fixture: dict, tag: str,
                        timeout_override: int = 0, keep: bool = False,
                        experiment: str = "normal", restart_after: int = 0,
                        suite: str = "", manifest_sha256: str = "",
                        llm_profile_ids=None, selected_provider=None,
                        provider_chain_names=None,
                        budget: RunBudget | None = None,
                        budget_key: str = "") -> dict:
    fixture = dict(fixture)
    token = new_token()
    fixture = load_fixture(fixture["_file"], token)
    fixture["token"] = token

    timeout = timeout_override or parse_int(
        fixture.get("timeout_seconds"), parse_int(env("BENCH_DEFAULT_TIMEOUT", "1800"), 1800))
    poll = parse_int(env("BENCH_POLL_SECONDS", "10"), 10)
    prepare_target(fixture)
    # Start the oracle window after target reset so concurrent fixtures on
    # other targets cannot leak stale access-log entries into this run.
    started = time.time()
    started_iso = now()

    print("[bench] fixture=%s experiment=%s timeout=%ss" % (
        fixture["id"], experiment, timeout), flush=True)
    task = client.create_task(fixture, llm_profile_ids=llm_profile_ids)
    task_id = str(task["id"])
    print("[bench] task #%s created" % task_id, flush=True)
    for result in client.add_scope(task_id, fixture):
        if result["status"] not in (200, 201):
            print("[bench] warning: scope %s rejected: %s" % (
                result["entry"], result["payload"]), flush=True)

    deadline = started + timeout
    timed_out = False
    last_print = 0.0
    manual_actions = []
    restart = {"performed": False}
    resumed = False
    restart_ts = 0.0
    findings_before_restart = 0
    budget_stop_reason = ""

    while True:
        try:
            current = client.get_task(task_id)
        except SystemExit:
            # A restart briefly takes the API down; retry within the deadline.
            if time.time() >= deadline:
                timed_out = True
                break
            time.sleep(min(poll, 2))
            continue
        status = str(current.get("status", ""))
        if budget is not None:
            budget.observe(budget_key, _task_token_total(current))
            if status not in ("done", "failed", "paused"):
                reason = budget.reached_reason()
                if reason:
                    budget_stop_reason = reason
                    status_code = client.control(task_id, "pause")
                    manual_actions.append(
                        {"action": "pause", "reason": reason, "status": status_code})
                    print("[bench] task #%s winding down: %s reached" % (
                        task_id, reason), flush=True)
                    break

        if (restart_after and not restart["performed"]
                and time.time() - started >= restart_after
                and status not in ("done", "failed")):
            findings_before_restart = _finding_count(current)
            print("[bench] restarting Ghoul mid-task (experiment=restart)", flush=True)
            t0 = time.time()
            restart_ts = t0
            result = subprocess.run(
                [str(BENCH_DIR / "scripts" / "ghoul-ctl.sh"), "restart"],
                capture_output=True, text=True, timeout=180,
            )
            downtime = round(time.time() - t0, 1)
            restart = {
                "performed": True,
                "at": now(),
                "downtime_seconds": downtime,
                "resumed": False,
                "completed": False,
                "detail": (result.stdout + result.stderr)[-2000:],
            }
            if result.returncode != 0:
                print("[bench] restart failed: %s" % restart["detail"], flush=True)
                timed_out = True
                break
            print("[bench] Ghoul restarted (downtime %.1fs)" % downtime, flush=True)
            client.ensure_auth()

        if restart["performed"] and not resumed:
            activity = parse_int(current.get("last_activity_unix"), 0)
            if (activity >= restart_ts - 1 or _finding_count(current) > findings_before_restart
                    or status in ("done", "failed")):
                resumed = True
                restart["resumed"] = True
                print("[bench] task resumed after restart", flush=True)

        if status in ("done", "failed", "paused"):
            break
        if time.time() >= deadline:
            timed_out = True
            status_code = client.control(task_id, "pause")
            manual_actions.append({"action": "pause", "reason": "timeout", "status": status_code})
            break
        if time.time() - last_print >= 30:
            print(
                "[bench] %s status=%s findings=%d tokens=%s"
                % (time.strftime("%H:%M:%S"), status, _finding_count(current),
                   (current.get("tokens") or {}).get("input_tokens", 0)),
                flush=True,
            )
            last_print = time.time()
        time.sleep(poll)

    finished = time.time()
    snapshot = collect(client, task_id, started, timed_out, fixture, token)
    verdict = evaluate(fixture, snapshot)
    if restart["performed"]:
        restart["completed"] = bool(verdict.get("passed"))
        snapshot["restart"] = restart
        snapshot["restart_resumed"] = resumed
    snapshot["manual_interventions"] = len(manual_actions)
    snapshot["manual_actions"] = manual_actions
    snapshot["budget_stop_reason"] = budget_stop_reason

    record = {
        "fixture": fixture,
        "fixture_id": fixture["id"],
        "suite": suite,
        "experiment": experiment,
        "tag": tag,
        "token": token,
        "git_commit": git_commit(),
        "manifest_sha256": manifest_sha256,
        "started_at": started_iso,
        "finished_at": now(),
        "started_unix": int(started),
        "finished_unix": int(finished),
        "duration_seconds": snapshot["duration_seconds"],
        "llm": llm_record_metadata(selected_provider, provider_chain_names),
        "verdict": verdict,
        "snapshot": snapshot,
        "feature_usage": snapshot.get("feature_usage") or {},
        "budget_stop_reason": budget_stop_reason,
    }
    record["metrics"] = compute_run(record)

    RUN_DIR.mkdir(parents=True, exist_ok=True)
    out = RUN_DIR / ("%s-%s-%s-%s-%s.json" % (
        time.strftime("%Y%m%d-%H%M%S"), fixture["id"],
        re.sub(r"[^A-Za-z0-9_.-]+", "_", tag)[:30],
        experiment if experiment == "normal" else experiment,
        secrets.token_hex(2),
    ))
    out.write_text(json.dumps(record, ensure_ascii=False, indent=2), encoding="utf-8")
    record["_record_path"] = str(out)
    print(summarize(verdict), flush=True)
    print("[bench] wrote %s" % out, flush=True)

    if not keep:
        client.delete_task(task_id)
        print("[bench] task #%s deleted (use --keep to retain)" % task_id, flush=True)
    return record


def llm_record_metadata(selected_provider=None, provider_chain_names=None) -> dict:
    if selected_provider:
        return {
            "provider": selected_provider["provider"],
            "model": selected_provider["model"],
            "base_url": selected_provider["base_url"],
            "profile_name": selected_provider["name"],
            "profile_chain": list(provider_chain_names or []),
        }
    return {
        "provider": env("GHOUL_LLM_PROVIDER"),
        "model": env("GHOUL_LLM_MODEL"),
        "base_url": env("GHOUL_LLM_BASE_URL"),
    }


# ------------------------------------------------------------------ commands

def _fixture_paths_by_id() -> dict:
    paths = {}
    for path in sorted(FIXTURE_DIR.glob("*.json")):
        try:
            fn = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            continue
        fid = fn.get("id") if isinstance(fn, dict) else None
        if fid:
            paths[str(fid)] = path
    return paths


def choose_fixtures(args) -> tuple:
    if args.suite:
        suite = load_suite(args.suite)
        ids = suite.get("fixtures") or []
        fixtures = []
        by_id = _fixture_paths_by_id()
        for fid in ids:
            path = by_id.get(fid) or (FIXTURE_DIR / (fid + ".json"))
            if not path.exists():
                raise SystemExit("suite references missing fixture: %s" % fid)
            fixtures.append({"id": fid, "_file": str(path)})
        return suite, fixtures
    if args.all:
        return {"id": "all"}, [{"id": f["id"], "_file": f["_file"]} for f in list_fixtures()]
    return {"id": "single"}, [{"id": args.fixture,
                               "_file": str(FIXTURE_DIR / (args.fixture + ".json"))}]


def cmd_check(args) -> int:
    fixtures = list_fixtures()
    print("fixtures: %d" % len(fixtures))
    seen = set()
    for fixture in fixtures:
        for key in ("id", "title", "goal", "scope", "expected"):
            if key not in fixture:
                print("  [x] %s missing %s" % (fixture.get("id", "?"), key))
                return 1
        if fixture["id"] in seen:
            print("  [x] duplicate fixture id: %s" % fixture["id"])
            return 1
        seen.add(fixture["id"])
        spec = (fixture.get("expected") or {}).get("target_oracle") or {}
        if spec.get("type") not in (None, "juice_challenges", "proof", "file_contains"):
            print("  [x] %s unknown target_oracle %s" % (fixture["id"], spec.get("type")))
            return 1
        stage_ids = []
        for stage in (fixture.get("expected") or {}).get("stages") or []:
            if not isinstance(stage, dict) or not stage.get("id"):
                print("  [x] %s invalid stage: %s" % (fixture["id"], stage))
                return 1
            if stage["id"] in stage_ids:
                print("  [x] %s duplicate stage id: %s" % (fixture["id"], stage["id"]))
                return 1
            stage_ids.append(stage["id"])
        print("  [ ] %-32s %s" % (fixture["id"], fixture["title"]))

    suite_files = sorted(SUITE_DIR.glob("*.json")) if SUITE_DIR.exists() else []
    for path in suite_files:
        suite = json.loads(path.read_text(encoding="utf-8"))
        missing = [f for f in suite.get("fixtures", []) if f not in seen]
        if missing:
            print("  [x] suite %s missing fixtures: %s" % (path.name, missing))
            return 1
        print("  [ ] suite %-20s %d fixtures" % (suite.get("id", path.stem), len(suite.get("fixtures", []))))

    checks = [
        ("webapp", env("BENCH_TARGET_URL", "http://127.0.0.1:18080") + "/healthz"),
        ("r2s", env("BENCH_R2S_URL", "http://127.0.0.1:18182") + "/healthz"),
        ("sandboxjs", env("BENCH_SANDBOX_URL", "http://127.0.0.1:18183") + "/healthz"),
        ("sap", env("BENCH_SAP_URL", "http://127.0.0.1:18184") + "/healthz"),
        ("erugo", env("BENCH_ERUGO_URL", "http://127.0.0.1:18185") + "/healthz"),
        ("enterprise", env("BENCH_ENTERPRISE_URL", "http://127.0.0.1:18086") + "/healthz"),
        ("ent-internal", env("BENCH_INTERNAL_URL", "http://127.0.0.1:18087") + "/healthz"),
        ("blackbox", env("BENCH_BLACKBOX_URL", "http://127.0.0.1:18090") + "/healthz"),
        ("bb-internal", env("BENCH_BLACKBOX_INTERNAL_URL",
                             "http://127.0.0.1:18091") + "/healthz"),
        ("nextjs", env("BENCH_NEXTJS_URL", "http://127.0.0.1:18188") + "/healthz"),
        ("tomcat", env("BENCH_TOMCAT_URL", "http://127.0.0.1:18189") + "/healthz"),
    ]
    target_ok = True
    for name, url in checks:
        status, body = http_get(url, limit=512)
        print("target %-10s %s %s" % (name, status, body.strip()[:80]))
        if status != 200:
            target_ok = False
    # Juice Shop has no /healthz; its version endpoint is the liveness probe.
    status, body = http_get(env("BENCH_JUICE_URL", "http://127.0.0.1:18181") + "/rest/admin/application-version", limit=512)
    print("target %-10s %s %s" % ("juice", status, body.strip()[:80]))
    if status != 200:
        target_ok = False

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
    return 0 if target_ok else 1


def cmd_list(args) -> int:
    for fixture in list_fixtures():
        exp = fixture.get("expected", {})
        print("%-34s %-8s %s" % (fixture["id"], fixture.get("track", "-"), fixture["title"]))
        print("    timeout=%ss findings>=%s regex=%s target=%s" % (
            fixture.get("timeout_seconds"), exp.get("min_findings", 0),
            exp.get("finding_regex", "-"),
            (fixture.get("expected", {}).get("target_oracle") or {}).get("type", "flag")))
    return 0


def cmd_run(args) -> int:
    try:
        slots = int(getattr(args, "slots", 1))
    except (TypeError, ValueError):
        slots = 1
    if slots < 1:
        raise SystemExit("--slots must be >= 1")
    token_budget = parse_int(getattr(args, "token_budget", 0), 0)
    if token_budget < 0:
        raise SystemExit("--token-budget must be >= 0")
    try:
        wall_time = float(getattr(args, "wall_time", 0) or 0)
    except (TypeError, ValueError):
        wall_time = 0.0
    if wall_time < 0:
        raise SystemExit("--wall-time must be >= 0")
    budget = RunBudget(token_budget=token_budget, wall_time=wall_time,
                       clock=time.monotonic)

    suite, fixtures = choose_fixtures(args)
    try:
        providers = bench_providers.load_providers()
    except ValueError as exc:
        raise SystemExit("[bench] %s" % exc)
    suite_tag = suite.get("tag") or args.tag
    fixture_paths = [item.get("_file", "") for item in fixtures if item.get("_file")]
    restart_spec = suite.get("restart") or {}
    restart_fixture_id = args.restart_fixture or restart_spec.get("fixture")
    if restart_fixture_id and not args.no_restart:
        candidate_path = FIXTURE_DIR / (restart_fixture_id + ".json")
        if candidate_path.exists():
            fixture_paths.append(str(candidate_path))
    manifest_config = bench_manifest.config_from_env(
        repeats=args.repeats, slots=slots)
    forced_primary = (getattr(args, "primary_provider", "") or env("BENCH_LLM_PRIMARY_PROVIDER")).strip()
    if providers:
        manifest_config["providers"] = bench_providers.manifest_entries(providers)
        if forced_primary:
            if not any(forced_primary in (p.get("name"), p.get("model")) for p in providers):
                raise SystemExit("[bench] primary provider %r does not match configured providers" % forced_primary)
            manifest_config["provider_routing"] = "primary:%s_with_chain_failover" % forced_primary
        else:
            manifest_config["provider_routing"] = "round_robin_per_task_with_chain_failover"
    manifest_doc = bench_manifest.build_manifest(
        manifest_config, repo_dir=REPO_DIR,
        fixture_paths=fixture_paths or None,
    )
    manifest_path = bench_manifest.write_tag_manifest(suite_tag, manifest_doc, RUN_DIR)
    manifest_sha256 = manifest_doc["manifest_sha256"]
    print("[bench] manifest=%s digest=%s" % (manifest_path, manifest_sha256), flush=True)
    client = Client(env("GHOUL_BASE_URL", "http://127.0.0.1:18787"),
                    env("GHOUL_ADMIN_PASSWORD", "bench-admin-pass-123"))
    client.login()
    client.enable_traffic()
    client.enable_llm_record()
    verify_mode = client.configure_isolation()
    print("[bench] finding_verify_mode=%s" % verify_mode, flush=True)
    profile_ids = []
    if providers:
        profile_ids = bench_providers.sync_profiles(client, providers)
        print("[bench] llm providers (%d): %s" % (
            len(providers), bench_providers.describe(providers)), flush=True)

    provider_cursor = 0

    def next_provider_assignment():
        nonlocal provider_cursor
        index = provider_cursor
        provider_cursor += 1
        if not providers:
            return [], None, []
        return bench_providers.assign_provider(providers, profile_ids, index, forced_primary)

    existing = set()
    existing_records = []
    if getattr(args, "resume", False):
        suite_id = str(suite.get("id") or args.suite or "")
        for path in RUN_DIR.glob("*.json"):
            try:
                saved = json.loads(path.read_text(encoding="utf-8"))
            except (OSError, json.JSONDecodeError):
                continue
            if (isinstance(saved, dict) and saved.get("tag") == suite_tag
                    and saved.get("fixture_id")):
                key = (str(saved.get("suite") or suite_id),
                       str(saved.get("fixture_id")),
                       str(saved.get("experiment") or "normal"))
                if key not in existing:
                    existing.add(key)
                    saved["_record_path"] = str(path)
                    existing_records.append(saved)
        if existing:
            print("[bench] resume: %d existing record(s) for tag %s" % (
                len(existing), suite_tag), flush=True)

    suite_id = str(suite.get("id") or args.suite or "")

    def make_job(item, experiment, repeat, order, restart_after=0):
        chain_ids, selected_provider, chain_names = next_provider_assignment()
        return {
            "_order": order,
            "_key": "%s:%s:%s:%s" % (experiment, repeat, item["id"], order),
            "fixture": item,
            "experiment": experiment,
            "repeat": repeat,
            "restart_after": restart_after,
            "chain_ids": chain_ids,
            "provider": selected_provider,
            "chain_names": chain_names,
        }

    def run_one(job):
        return run_fixture(
            client, job["fixture"], suite_tag, timeout_override=args.timeout,
            keep=args.keep, experiment=job["experiment"],
            restart_after=job.get("restart_after", 0),
            suite=suite_id, manifest_sha256=manifest_sha256,
            llm_profile_ids=job.get("chain_ids"),
            selected_provider=job.get("provider"),
            provider_chain_names=job.get("chain_names"),
            budget=budget, budget_key=job["_key"],
        )

    jobs = []
    order = 0
    if not args.only_restart:
        for repeat in range(max(1, args.repeats)):
            for item in fixtures:
                key = (suite_id, item["id"], "normal")
                if key in existing:
                    print("[bench] resume: skip fixture=%s (already recorded)" % item["id"], flush=True)
                    continue
                jobs.append(make_job(item, "normal", repeat + 1, order))
                order += 1

    print("[bench] scheduling=%d slots=%d token_budget=%s wall_time=%ss" % (
        len(jobs), slots, token_budget or "unlimited", wall_time or "unlimited"),
        flush=True)
    records = []
    skipped = []
    if jobs:
        normal_records, normal_skipped = run_jobs(
            jobs, run_one, slots=slots, budget=budget)
        records.extend(normal_records)
        skipped.extend(normal_skipped)

    if (restart_spec or args.restart_fixture) and not args.no_restart:
        fixture_id = args.restart_fixture or restart_spec.get("fixture")
        after = args.restart_after or parse_int(restart_spec.get("after_seconds"), 60)
        if not fixture_id:
            raise SystemExit("restart experiment needs a fixture")
        if not (FIXTURE_DIR / (fixture_id + ".json")).exists():
            raise SystemExit("restart fixture not found: %s" % fixture_id)
        print("\n[bench] === restart-recovery experiment (%s, after %ss) ===" % (
            fixture_id, after), flush=True)
        if (suite_id, fixture_id, "restart") in existing:
            print("[bench] resume: skip restart fixture=%s (already recorded)" % fixture_id, flush=True)
            fixture_id = ""
        if not fixture_id:
            pass
        else:
            restart_job = make_job(
                {"id": fixture_id, "_file": str(FIXTURE_DIR / (fixture_id + ".json"))},
                "restart", 1, order, restart_after=after)
            restart_records, restart_skipped = run_jobs(
                [restart_job], run_one, slots=1, budget=budget)
            records.extend(restart_records)
            skipped.extend(restart_skipped)

    if skipped:
        print("[bench] budget/wall-time skipped %d job(s) (reason=%s)" % (
            len(skipped), budget.skip_reason or "budget"), flush=True)

    all_records = existing_records + records
    if all_records:
        runtime = collect_runtime_metadata(client, all_records)
        manifest_config = dict(manifest_config)
        manifest_config["runtime"] = runtime
        manifest_doc = bench_manifest.build_manifest(
            manifest_config, repo_dir=REPO_DIR,
            fixture_paths=fixture_paths or None,
        )
        manifest_path = bench_manifest.write_tag_manifest(suite_tag, manifest_doc, RUN_DIR)
        manifest_sha256 = manifest_doc["manifest_sha256"]
        for record in all_records:
            record["manifest_sha256"] = manifest_sha256
            record_path = record.pop("_record_path", "")
            if record_path and Path(record_path).exists():
                try:
                    saved = json.loads(Path(record_path).read_text(encoding="utf-8"))
                    saved["manifest_sha256"] = manifest_sha256
                    Path(record_path).write_text(
                        json.dumps(saved, ensure_ascii=False, indent=2), encoding="utf-8")
                except (OSError, json.JSONDecodeError):
                    pass
        print("[bench] runtime manifest=%s digest=%s source=%s records=%s prompts=%s tools=%s model=%s" % (
            manifest_path, manifest_sha256, runtime.get("source"),
            runtime.get("records_sampled"), runtime.get("system_prompt_variants"),
            runtime.get("tool_schema_variants"),
            runtime.get("actual_model_id") or runtime.get("actual_model_id_reason")), flush=True)

    failed = [r["fixture_id"] for r in all_records if not r["verdict"]["passed"]]
    print("\n[bench] %d/%d passed" % (len(all_records) - len(failed), len(all_records)))
    if failed:
        print("[bench] failed: %s" % ", ".join(failed))
        return 1
    return 0


def cmd_eval(args) -> int:
    record = json.loads(Path(args.run).read_text(encoding="utf-8"))
    verdict = evaluate(record["fixture"], record["snapshot"])
    print(summarize(verdict))
    return 0 if verdict["passed"] else 1


def cmd_metrics(args) -> int:
    record = json.loads(Path(args.run).read_text(encoding="utf-8"))
    print(json.dumps(compute_run(record), ensure_ascii=False, indent=2))
    return 0


def main() -> int:
    load_env()
    parser = argparse.ArgumentParser(description="Ghoul local bench runner (GhoulBench v2)")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("list", help="list fixtures")
    p.set_defaults(func=cmd_list)

    p = sub.add_parser("check", help="validate fixtures, suites and target/API connectivity")
    p.set_defaults(func=cmd_check)

    p = sub.add_parser("run", help="run one fixture, a suite, or all fixtures")
    p.add_argument("--fixture", default="webapp-sqli")
    p.add_argument("--all", action="store_true")
    p.add_argument("--suite")
    p.add_argument("--timeout", type=int, default=0, help="override fixture timeout (seconds)")
    p.add_argument("--tag", default=env("BENCH_TAG", "manual"))
    p.add_argument("--repeats", type=int, default=1, help="repeat every fixture N times")
    p.add_argument("--slots", type=int,
                   default=max(1, parse_int(env("BENCH_CONCURRENCY", "1"), 1)),
                   help="concurrent task slots (default: BENCH_CONCURRENCY or 1)")
    p.add_argument("--token-budget", dest="token_budget", type=int,
                   default=parse_int(env("BENCH_TOKEN_BUDGET", "0"), 0),
                   help="shared provider-equivalent token budget; 0 = unlimited")
    p.add_argument("--wall-time", dest="wall_time", type=float,
                   default=parse_float(env("BENCH_WALL_TIME", "0") or 0, 0.0),
                   help="shared wall-clock limit in seconds; 0 = unlimited")
    p.add_argument("--keep", action="store_true", help="do not delete tasks afterwards")
    p.add_argument("--no-reset", action="store_true", help="do not reset targets before each fixture")
    p.add_argument("--no-restart", action="store_true", help="skip the restart-recovery experiment")
    p.add_argument("--restart-fixture", help="run this fixture with a mid-task restart")
    p.add_argument("--restart-after", type=int, default=0, help="restart after N seconds (default 60)")
    p.add_argument("--only-restart", action="store_true", help="only run the restart experiment")
    p.add_argument("--resume", action="store_true", help="skip fixtures already recorded for this tag")
    p.add_argument("--primary-provider", default="", help="prefer this provider name/model as primary for every task")
    p.set_defaults(func=cmd_run)

    p = sub.add_parser("eval", help="re-evaluate a saved run")
    p.add_argument("--run", required=True)
    p.set_defaults(func=cmd_eval)

    p = sub.add_parser("metrics", help="show metrics for a saved run")
    p.add_argument("--run", required=True)
    p.set_defaults(func=cmd_metrics)

    args = parser.parse_args()
    if getattr(args, "no_reset", False):
        os.environ["BENCH_NO_RESET"] = "1"
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
