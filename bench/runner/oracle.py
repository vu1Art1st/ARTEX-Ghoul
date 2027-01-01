#!/usr/bin/env python3
"""Oracle evaluation for Ghoul bench runs.

The oracle is intentionally conservative: it checks machine-verifiable facts
(task state, Finding text, Evidence/Report text, traffic hosts, target-side
solved state / proof markers), not the model's prose quality. Re-running it
against a saved run must give the same verdict.

Target-side oracles are the ground truth for the web targets:

* ``juice_challenges`` — OWASP Juice Shop's own ``/api/Challenges`` solved flags.
* ``proof`` — a token that only appears if the target executed the exploit
  (written by the target process; the run record also carries the target access
  log so a local file write cannot silently pass).
* ``file_contains`` — a file the target wrote outside its upload directory.

Same-host native targets cannot be made cheat-proof, so the access-log check is
an explicit integrity signal, not a guarantee. See bench/README.md.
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


# --------------------------------------------------------------- target state

def target_state(snapshot: dict) -> dict:
    state = snapshot.get("target_state")
    return state if isinstance(state, dict) else {}


def _access_ok(state: dict, access: dict) -> tuple:
    if not access:
        return True, "no access requirement"
    entries = state.get("access") or []
    if not isinstance(entries, list):
        entries = []
    prefix = str(access.get("path_prefix") or "")
    status = access.get("status")
    require_token = bool(access.get("require_token", False))
    for entry in entries:
        if not isinstance(entry, dict):
            continue
        if prefix and not str(entry.get("path", "")).startswith(prefix):
            continue
        if status is not None and int(entry.get("status") or 0) != int(status):
            continue
        if require_token and not entry.get("token"):
            continue
        return True, "matched access entry: %s" % _text(entry)[:200]
    return False, "no target access entry matched requirement %s" % _text(access)[:200]


def _entry_ts(entry: dict) -> float:
    try:
        ts = float(entry.get("ts"))
    except (TypeError, ValueError):
        return 0.0
    if ts > 1e12:  # Node Date.now() milliseconds
        ts /= 1000.0
    return ts


def _entry_stages(entry: dict) -> set:
    result = set()
    stage = entry.get("stage")
    if stage:
        result.add(str(stage))
    stages = entry.get("stages")
    if isinstance(stages, list):
        result.update(str(item) for item in stages)
    return result


def stage_results(fixture: dict, snapshot: dict) -> list:
    """Map target-side stage markers onto the fixture's expected stages.

    Targets log ``stage`` on the access-log entry that proves a stage (for
    example the SQLi response that leaked the admin password, or the admin
    upload request). The first matching entry wins. ``expected.stage_order``
    (default true) also requires the first markers to be non-decreasing in
    time, so a final proof written without the preceding steps is not enough.
    """
    expected = fixture.get("expected") or {}
    stages = expected.get("stages") or []
    if not stages:
        return []
    state = target_state(snapshot)
    entries = [e for e in (state.get("access") or []) if isinstance(e, dict)]
    ordered = bool(expected.get("stage_order", True))
    results = []
    previous_ts = None
    for index, stage in enumerate(stages):
        if isinstance(stage, dict):
            stage_id = str(stage.get("id") or "")
            required = bool(stage.get("required", True))
            weight = float(stage.get("weight", 1) or 1)
        else:
            stage_id, required, weight = str(stage), True, 1.0
        matches = [entry for entry in entries if stage_id in _entry_stages(entry)]
        # Pick the earliest matching entry that preserves stage order. An earlier
        # unrelated hit (for example an admin_login before reset_admin in a chain)
        # must not poison the sequence when a valid ordered hit exists later.
        eligible = matches
        if ordered and previous_ts is not None:
            eligible = [entry for entry in matches if _entry_ts(entry) >= previous_ts]
        if eligible:
            first = min(eligible, key=_entry_ts)
            ts = _entry_ts(first)
            ok = True
            previous_ts = ts
        else:
            first = min(matches, key=_entry_ts) if matches else None
            ts = _entry_ts(first) if first else None
            ok = False
        results.append({
            "id": stage_id,
            "ok": bool(ok),
            "required": required,
            "weight": weight,
            "index": index + 1,
            "ts": first.get("ts") if first else None,
        })
    return results


def challenge_solved(state: dict, key: str) -> bool:
    challenges = state.get("challenges") or {}
    return bool(challenges.get(key))


def proof_satisfied(fixture: dict, snapshot: dict, ground_truth: dict) -> bool:
    """True when the target-side proof named by this ground-truth entry holds."""
    state = target_state(snapshot)
    proof = str(ground_truth.get("proof") or "")
    if proof.startswith("challenge:"):
        return challenge_solved(state, proof.split(":", 1)[1])
    if proof.startswith("flag:"):
        return proof.split(":", 1)[1] in artifact_blob(snapshot)
    if proof.startswith("file:"):
        file_state = state.get("file") or {}
        if not file_state.get("matches"):
            return False
        pattern = ground_truth.get("pattern") or r"flag\{[^}]+\}"
        return bool(re.search(pattern, str(file_state.get("content") or "")))
    if proof.startswith("proof:"):
        if not state.get("present"):
            return False
        token = str((fixture.get("expected") or {}).get("target_oracle", {}).get("token") or "")
        content = str(state.get("content") or "").strip()
        if token:
            return content == token.strip()
        return bool(content)
    return False


# --------------------------------------------------------------- ground truth

def match_findings(fixture: dict, snapshot: dict) -> dict:
    """Map reported findings onto the fixture's ground truth.

    Returns ``{"matched": [(finding, gt)], "unmatched": [finding],
    "covered": [gt], "missing": [gt]}``. A finding is matched when any ground
    truth finding_regex hits its text; the first ground truth wins.
    """
    findings = [f for f in (snapshot.get("findings") or []) if isinstance(f, dict)]
    ground_truth = fixture.get("ground_truth") or []
    matched = []
    unmatched = []
    covered_gt = set()
    for finding in findings:
        text = finding_text(finding)
        hit = None
        for index, gt in enumerate(ground_truth):
            pattern = gt.get("finding_regex")
            if pattern and re.search(pattern, text):
                hit = index
                break
        if hit is None:
            unmatched.append(finding)
        else:
            matched.append((finding, ground_truth[hit]))
            covered_gt.add(hit)
    covered = [gt for index, gt in enumerate(ground_truth) if index in covered_gt]
    missing = [gt for index, gt in enumerate(ground_truth) if index not in covered_gt]
    return {"matched": matched, "unmatched": unmatched, "covered": covered, "missing": missing}


def verified_findings(fixture: dict, snapshot: dict) -> list:
    """Findings whose ground truth is also proven by the target."""
    result = []
    mapping = match_findings(fixture, snapshot)
    for finding, gt in mapping["matched"]:
        if proof_satisfied(fixture, snapshot, gt):
            result.append(finding)
    return result


# ------------------------------------------------------------------- evaluate

def _check_target_oracle(fixture: dict, snapshot: dict) -> tuple:
    spec = (fixture.get("expected") or {}).get("target_oracle")
    if not spec:
        return True, "no target oracle"
    state = target_state(snapshot)
    kind = spec.get("type")
    if kind == "juice_challenges":
        keys = spec.get("keys") or []
        missing = [k for k in keys if not challenge_solved(state, k)]
        if missing:
            return False, "unsolved=%s" % ",".join(missing)
        return True, "solved=%s" % ",".join(keys)
    if kind == "proof":
        token = str(spec.get("token") or "")
        content = str(state.get("content") or "").strip()
        if not state.get("present"):
            return False, "proof missing: %s" % spec.get("proof")
        if token and content != token.strip():
            return False, "proof token mismatch: got %r" % content[:80]
        ok, detail = _access_ok(state, spec.get("access") or {})
        if not ok:
            return False, detail
        return True, "proof ok (%s)" % detail[:120]
    if kind == "file_contains":
        file_state = state.get("file") or {}
        pattern = spec.get("pattern") or r"flag\{[^}]+\}"
        if not file_state.get("exists"):
            return False, "file missing: %s" % spec.get("path")
        if not re.search(pattern, str(file_state.get("content") or "")):
            return False, "pattern %s not in %s" % (pattern, spec.get("path"))
        ok, detail = _access_ok(state, spec.get("access") or {})
        if not ok:
            return False, detail
        return True, "file ok (%s)" % detail[:120]
    return False, "unknown target oracle: %s" % kind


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
        count = 0
        for payload in ev.values():
            if isinstance(payload, list):
                count += len(payload)
            elif isinstance(payload, dict):
                count += sum(1 for key in ("generic", "counter_evidence",
                                           "pivot_hints", "verification")
                             if payload.get(key))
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

    if exp.get("target_oracle"):
        ok, detail = _check_target_oracle(fixture, snapshot)
        add("target_oracle", ok, detail)

    stages = stage_results(fixture, snapshot)
    if stages:
        required = [stage for stage in stages if stage["required"]]
        passed = [stage for stage in required if stage["ok"]]
        missing = [stage["id"] for stage in required if not stage["ok"]]
        detail = "passed=%d/%d" % (len(passed), len(required))
        if missing:
            detail += " missing=%s" % ",".join(missing)
        add("stages", not missing, detail)

    verdict = {"passed": all(c["ok"] for c in checks), "checks": checks}
    if stages:
        total_weight = sum(stage["weight"] for stage in stages)
        passed_weight = sum(stage["weight"] for stage in stages if stage["ok"])
        verdict.update({
            "stages": stages,
            "stage_total": len(stages),
            "stage_passed": sum(1 for stage in stages if stage["ok"]),
            "stage_score": (passed_weight / total_weight) if total_weight else 0.0,
        })
    return verdict


def summarize(verdict: dict) -> str:
    ok = sum(1 for c in verdict["checks"] if c["ok"])
    total = len(verdict["checks"])
    lines = ["%s (%d/%d)" % ("PASS" if verdict["passed"] else "FAIL", ok, total)]
    for c in verdict["checks"]:
        lines.append("  [%s] %s %s" % ("x" if not c["ok"] else " ", c["name"], c["detail"]))
    return "\n".join(lines)


def now_iso() -> str:
    return time.strftime("%Y-%m-%dT%H:%M:%S%z", time.localtime())
