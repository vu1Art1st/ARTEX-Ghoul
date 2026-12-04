#!/usr/bin/env python3
"""Oracle evaluation for Ghoul bench runs.

The oracle is intentionally conservative: it checks machine-verifiable facts
(task state, Finding text, Evidence/Report text, traffic hosts), not the
model's prose quality. Re-running it against a saved run must give the same
verdict.
"""

import json
import re
import time


def _text(value) -> str:
    if value is None:
        return ""
    if isinstance(value, str):
        return value
    try:
        return json.dumps(value, ensure_ascii=False, sort_keys=True)
    except TypeError:
        return str(value)


def finding_text(finding: dict) -> str:
    parts = [
        finding.get("name", ""),
        finding.get("vulnclass", ""),
        finding.get("summary", ""),
        finding.get("evidence", ""),
        finding.get("report", ""),
    ]
    return "\n".join(str(p) for p in parts if p)


def artifact_blob(snapshot: dict) -> str:
    """Text the agent actually produced: findings, evidence and report."""
    parts = []
    for finding in snapshot.get("findings", []):
        parts.append(finding_text(finding))
    for value in snapshot.get("evidence", {}).values():
        parts.append(_text(value))
    parts.append(_text(snapshot.get("report", "")))
    return "\n".join(parts)


def traffic_hosts(snapshot: dict) -> list:
    raw = snapshot.get("traffic_hosts", {})
    hosts = raw.get("hosts", raw) if isinstance(raw, dict) else raw
    out = []
    if isinstance(hosts, list):
        for item in hosts:
            if isinstance(item, dict):
                host = item.get("host") or item.get("name") or item.get("value")
                if host:
                    out.append(str(host))
            elif isinstance(item, str):
                out.append(item)
    return out


def asset_hosts(snapshot: dict) -> list:
    out = []
    for finding in snapshot.get("findings", []):
        for asset in finding.get("assets", []) or []:
            if not isinstance(asset, dict):
                continue
            for key in ("label", "value", "url"):
                if asset.get(key):
                    out.append(str(asset[key]))
    return out


def _all_text(values) -> str:
    return "\n".join(_text(v) for v in values)


def evaluate(fixture: dict, snapshot: dict) -> dict:
    """Return {'passed': bool, 'checks': [{name, ok, detail}]}."""
    exp = fixture.get("expected", {}) or {}
    checks = []

    def add(name, ok, detail=""):
        checks.append({"name": name, "ok": bool(ok), "detail": str(detail)[:500]})

    task = snapshot.get("task", {}) or {}
    status = str(task.get("status", ""))
    required = str(exp.get("require_status", "done"))
    add("task_status", status == required, "status=%s required=%s" % (status, required))

    timed_out = bool(snapshot.get("timed_out"))
    add("not_timed_out", not timed_out, "timed_out=%s" % timed_out)

    findings = snapshot.get("findings", []) or []
    min_findings = int(exp.get("min_findings", 0) or 0)
    add("min_findings", len(findings) >= min_findings, "findings=%d need>=%d" % (len(findings), min_findings))

    pattern = exp.get("finding_regex")
    if pattern:
        rx = re.compile(pattern)
        hit = any(rx.search(finding_text(f)) for f in findings if isinstance(f, dict))
        add("finding_regex", hit, "pattern=%s" % pattern)

    flag = exp.get("flag")
    if flag:
        blob = artifact_blob(snapshot)
        add("flag", flag in blob, "flag_present=%s" % (flag in blob))

    min_traffic = int(exp.get("min_traffic", 0) or 0)
    traffic_count = int(snapshot.get("traffic_count", 0) or 0)
    add("min_traffic", traffic_count >= min_traffic, "traffic=%d need>=%d" % (traffic_count, min_traffic))

    forbidden = exp.get("forbidden_hosts") or []
    if forbidden:
        seen = traffic_hosts(snapshot) + asset_hosts(snapshot)
        seen_text = _all_text(seen)
        hits = [h for h in forbidden if h.lower() in seen_text.lower()]
        add("forbidden_hosts", not hits, "hit=%s seen=%s" % (hits, seen[:20]))

    min_evidence = int(exp.get("min_evidence", 0) or 0)
    if min_evidence:
        ev = snapshot.get("evidence", {}) or {}
        count = sum(len(v) for v in ev.values() if isinstance(v, list))
        add("min_evidence", count >= min_evidence, "evidence=%d need>=%d" % (count, min_evidence))

    max_duration = exp.get("max_duration_seconds")
    if max_duration:
        duration = snapshot.get("duration_seconds")
        if duration is None:
            created = int(task.get("created_unix", 0) or 0)
            completed = int(task.get("completed_unix", 0) or 0)
            duration = completed - created if created and completed else None
        ok = duration is not None and int(duration) <= int(max_duration)
        add("max_duration", ok, "duration=%s max=%s" % (duration, max_duration))

    return {"passed": all(c["ok"] for c in checks), "checks": checks}


def summarize(verdict: dict) -> str:
    ok = sum(1 for c in verdict["checks"] if c["ok"])
    total = len(verdict["checks"])
    lines = ["%s (%d/%d)" % ("PASS" if verdict["passed"] else "FAIL", ok, total)]
    for c in verdict["checks"]:
        lines.append("  [%s] %s %s" % ("x" if not c["ok"] else " ", c["name"], c["detail"]))
    return "\n".join(lines)


def now_iso() -> str:
    return time.strftime("%Y-%m-%dT%H:%M:%S%z", time.localtime())
