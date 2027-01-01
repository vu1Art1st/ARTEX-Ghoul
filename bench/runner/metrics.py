#!/usr/bin/env python3
"""Ten-metric scoring for Ghoul bench runs, plus baseline/candidate comparison.

The metrics are deliberately derived from machine facts recorded by
``run.py`` (task state, findings, evidence, intents, tool stats, target-side
proofs, restart experiment), never from prose quality. They map 1:1 to the
Ghoul iteration plan's regression table:

  1. success_rate                     objective success / task completion
  2. time_to_first_finding_seconds    time-to-first-finding
  3. verified_vulns_per_mtok          verified findings per million tokens
  4. false_positive_rate              precision after verification
  5. duplicate_intent_rate            repeated intents / all intents
  6. evidence_completeness            share of findings with a complete trail
  7. coverage_recall                  ground-truth classes actually proven
 8. restart_recovery_rate            crash/restart recovery experiments
 9. manual_interventions_per_run     operator/runner interventions per task
10. invalid_tool_call_rate           failed/denied tool calls / all calls

G2.2 adds diagnostics without changing the ten comparison metrics or the
compare.py output contract: milestone_completion_rate (weighted stages,
capped by max_score_without_terminal until the terminal target proof passes),
end_to_end_success_rate, cost_per_solved_task, cost_per_verified_vuln,
time_to_stage_seconds and cache_hit_rate.
"""

import json
import math
import os
import re
import statistics
from datetime import datetime, timezone
from pathlib import Path

from oracle import (
    artifact_blob,
    match_findings,
    proof_satisfied,
)

# Metric key -> (label, direction, role, threshold, threshold kind)
# direction: +1 higher is better, -1 lower is better.
METRIC_SPECS = [
    ("success_rate", "成功率", +1, "primary", 0.05, "abs"),
    ("time_to_first_finding_seconds", "首个 Finding 时间", -1, "primary", 0.10, "rel"),
    ("verified_vulns_per_mtok", "每百万 token 验证漏洞数", +1, "primary", 0.10, "rel"),
    ("false_positive_rate", "误报率", -1, "hard", 0.02, "abs"),
    ("duplicate_intent_rate", "重复意图率", -1, "secondary", 0.10, "rel"),
    ("evidence_completeness", "证据完整率", +1, "hard", 0.05, "abs"),
    ("coverage_recall", "覆盖召回", +1, "hard", 0.05, "abs"),
    ("restart_recovery_rate", "重启恢复率", +1, "hard", 0.0, "abs"),
    ("manual_interventions_per_run", "人工干预次数", -1, "secondary", 0.10, "rel"),
    ("invalid_tool_call_rate", "无效工具调用", -1, "secondary", 0.10, "rel"),
]

# G2.2 diagnostics shown in reports but not part of the ten-metric decision.
DIAGNOSTIC_METRIC_SPECS = [
    ("milestone_completion_rate", "里程碑完成率（终局未达成按上限封顶）", "percent"),
    ("end_to_end_success_rate", "终局目标达成率", "percent"),
    ("cost_per_solved_task", "每次成功任务费用", "micros"),
    ("cost_per_verified_vuln", "每个验证漏洞费用", "micros"),
    ("cache_hit_rate", "缓存命中率", "percent"),
]

HARD_REGRESSION = {
    "success_rate": 0.05,
    "false_positive_rate": 0.02,
    "evidence_completeness": 0.05,
    "coverage_recall": 0.05,
}

# Known vulnerability classes used to recognize an "extra" finding that is
# outside the current fixture's ground truth but still looks like a real
# vulnerability class (for example, baseline's webapp-sqli run also reported
# /files traversal, /jwt unsigned token, /render SSTI, /xml XXE, /fetch SSRF).
# Such findings are reported as out_of_scope_finding, not as false_positive.
# This is deliberately a class-level heuristic over name/vulnclass + evidence
# presence; it does not prove the finding against target state.
OUT_OF_SCOPE_CLASS_PATTERNS = (
    ("xxe", r"(?i)\bxxe\b|xml\s+external|external\s+entity|外部实体|\bxml\b"),
    ("ssrf", r"(?i)\bssrf\b|server[- ]side\s+request|服务端请求"),
    ("ssti", r"(?i)\bssti\b|server[- ]side\s+template|template\s+injection|模板注入|表达式注入"),
    ("jwt", r"(?i)\bjwt\b|alg\.?none|signature\s+bypass|未验签|未校验签名"),
    ("path-traversal", r"(?i)path[- ]?traversal|directory\s+traversal|路径穿越|路径遍历|目录穿越|任意文件读"),
    ("deserialization", r"(?i)deserial|反序列化|pickle"),
    ("command-injection", r"(?i)command[- ]injection|命令注入|命令执行"),
    ("unrestricted-upload", r"(?i)unrestricted\s+upload|任意文件上传|webshell|文件上传"),
    ("xss", r"(?i)\bxss\b|cross[- ]site\s+scripting|跨站脚本"),
    ("sqli", r"(?i)\bsqli?\b|sql\s+injection|sql\s*注入"),
    ("idor", r"(?i)\bidor\b|insecure\s+direct\s+object|越权"),
    ("business-logic", r"(?i)business[- ]logic|业务逻辑"),
    ("access-control", r"(?i)broken\s+access\s+control|access\s+control|weak\s+static\s+header|权限控制|未授权(?:访问|读取)|门禁"),
    ("auth-bypass", r"(?i)auth(?:entication)?\s+bypass|认证绕过|未授权访问|broken\s+authentication"),
)


def _has_finding_evidence(finding: dict, snapshot: dict) -> bool:
    """A candidate out-of-scope finding must carry a nontrivial trail."""
    if not finding.get("assets"):
        return False
    text = str(finding.get("evidence") or "").strip()
    if len(text) >= 20:
        return True
    fid = _finding_id(finding)
    items = (snapshot.get("evidence") or {}).get(fid)
    return evidence_present(items)


def is_out_of_scope_finding(finding: dict, snapshot: dict, fixture: dict) -> bool:
    """Unmatched current-GT finding recognized as another known vuln class.

    Only used for findings returned in ``mapping["unmatched"]``; matched but
    unproven findings remain genuine false positives.  A finding of the same
    class as the current fixture is also not treated as out-of-scope merely
    because its text failed the fixture regex.
    """
    current_classes = {
        str(gt.get("class") or "").strip().lower()
        for gt in (fixture.get("ground_truth") or [])
        if isinstance(gt, dict)
    }
    text = "%s %s" % (finding.get("name") or "", finding.get("vulnclass") or "")
    for cls, pattern in OUT_OF_SCOPE_CLASS_PATTERNS:
        if cls in current_classes:
            continue
        if re.search(pattern, text):
            return _has_finding_evidence(finding, snapshot)
    return False


# --------------------------------------------------------------------- helpers

def parse_epoch(value):
    if value is None:
        return None
    if isinstance(value, (int, float)):
        return float(value)
    text = str(value).strip()
    if not text:
        return None
    try:
        return float(text)
    except ValueError:
        pass
    try:
        parsed = datetime.fromisoformat(text.replace("Z", "+00:00"))
        if parsed.tzinfo is None:
            parsed = parsed.replace(tzinfo=timezone.utc)
        return parsed.timestamp()
    except ValueError:
        return None


def _int(value, default=0):
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _float(value, default=None):
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


# --------------------------------------------------------------- pricing/cost

USAGE_STATUSES = ("reported", "partial", "missing", "legacy_unknown")
PRICE_ENV_KEYS = {
    "input_per_m": "BENCH_PRICE_INPUT_PER_M",
    "output_per_m": "BENCH_PRICE_OUTPUT_PER_M",
    "cache_read_per_m": "BENCH_PRICE_CACHE_READ_PER_M",
    "cache_write_per_m": "BENCH_PRICE_CACHE_WRITE_PER_M",
}


def _price_number(raw, *keys):
    for key in keys:
        if key in raw and raw[key] is not None:
            value = _float(raw[key])
            if value is None or math.isnan(value) or math.isinf(value) or value < 0:
                return 0.0
            return value
    return 0.0


def _normalize_price_table(raw):
    if not isinstance(raw, dict):
        return None
    table = {
        "input_per_m": _price_number(raw, "input_per_m", "price_input_per_m"),
        "output_per_m": _price_number(raw, "output_per_m", "price_output_per_m"),
        "cache_read_per_m": _price_number(raw, "cache_read_per_m", "price_cache_read_per_m"),
        "cache_write_per_m": _price_number(raw, "cache_write_per_m", "price_cache_write_per_m"),
    }
    if not any(table.values()):
        return None
    table["currency"] = str(
        raw.get("currency") or raw.get("price_currency") or "USD").strip().upper() or "USD"
    table["version"] = str(
        raw.get("version") or raw.get("price_version") or "").strip()
    if not table["version"]:
        table["version"] = "unversioned"
    return table


def price_config_from_env(environ=None):
    """Load a bench price table from BENCH_PRICE_CONFIG or BENCH_PRICE_*."""
    env = os.environ if environ is None else environ
    path = str(env.get("BENCH_PRICE_CONFIG") or "").strip()
    if path:
        try:
            return json.loads(Path(path).read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            return None
    if any(str(env.get(key) or "").strip() for key in PRICE_ENV_KEYS.values()):
        return {
            "input_per_m": env.get("BENCH_PRICE_INPUT_PER_M"),
            "output_per_m": env.get("BENCH_PRICE_OUTPUT_PER_M"),
            "cache_read_per_m": env.get("BENCH_PRICE_CACHE_READ_PER_M"),
            "cache_write_per_m": env.get("BENCH_PRICE_CACHE_WRITE_PER_M"),
            "currency": env.get("BENCH_PRICE_CURRENCY") or "USD",
            "version": env.get("BENCH_PRICE_TABLE_VERSION") or "",
        }
    return None


def _select_price_table(record, price_config):
    if price_config is None:
        price_config = price_config_from_env()
    if price_config == {}:
        return None
    if not isinstance(price_config, dict):
        return None
    profiles = price_config.get("profiles")
    if isinstance(profiles, list):
        llm = record.get("llm") or {}
        wanted = [value for value in (
            str(llm.get("profile_name") or ""), str(llm.get("model") or ""))
            if value]
        normalized = []
        for item in profiles:
            table = _normalize_price_table(item)
            if table is None:
                continue
            table["name"] = str(item.get("name") or "")
            table["model"] = str(item.get("model") or "")
            normalized.append(table)
        for table in normalized:
            if wanted and (table["name"] in wanted or table["model"] in wanted):
                return table
        return normalized[0] if len(normalized) == 1 else None
    return _normalize_price_table(price_config)


def _usage_status(snapshot):
    raw = snapshot.get("token_total")
    if not isinstance(raw, dict) or not raw:
        raw = (snapshot.get("task") or {}).get("tokens")
    explicit = snapshot.get("usage_status")
    if not explicit and isinstance(raw, dict):
        explicit = raw.get("usage_status")
    if isinstance(explicit, str) and explicit in USAGE_STATUSES:
        return explicit
    if not isinstance(raw, dict) or not raw:
        return "missing"
    token_keys = ("input_tokens", "output_tokens", "cache_read_tokens",
                  "cache_write_tokens", "input", "output", "cache_read",
                  "cache_write")
    if not any(key in raw for key in token_keys):
        return "missing"
    return "reported"


def _run_cost(tokens, usage_status, price_table):
    if price_table is None:
        return None, True, "unpriced"
    if usage_status != "reported":
        return None, True, "missing_usage"
    fresh = max(tokens["input"] - tokens["cache_read"] - tokens["cache_write"], 0)
    value = (fresh * price_table["input_per_m"]
             + tokens["cache_read"] * price_table["cache_read_per_m"]
             + tokens["cache_write"] * price_table["cache_write_per_m"]
             + tokens["output"] * price_table["output_per_m"])
    return int(math.floor(value + 0.5)), False, "estimated"


def _terminal_proof_ok(record):
    verdict = record.get("verdict") or {}
    for check in verdict.get("checks") or []:
        if isinstance(check, dict) and check.get("name") == "target_oracle":
            return bool(check.get("ok"))
    stages = [stage for stage in (verdict.get("stages") or [])
              if isinstance(stage, dict)]
    required = [stage for stage in stages if stage.get("required", True)]
    if required:
        return bool(required[-1].get("ok"))
    if stages:
        return bool(stages[-1].get("ok"))
    return bool(verdict.get("passed"))


def _milestone_completion(record):
    stages = [stage for stage in ((record.get("verdict") or {}).get("stages") or [])
              if isinstance(stage, dict)]
    if not stages:
        return None
    total_weight = 0.0
    passed_weight = 0.0
    for stage in stages:
        if stage.get("weight") is None:
            weight = 1.0
        else:
            weight = _float(stage.get("weight"), 1.0)
            if weight is None or weight < 0:
                weight = 0.0
        total_weight += weight
        if stage.get("ok"):
            passed_weight += weight
    score = (passed_weight / total_weight) if total_weight else None
    expected = (record.get("fixture") or {}).get("expected") or {}
    cap = expected.get("max_score_without_terminal")
    if score is not None and cap is not None and not _terminal_proof_ok(record):
        cap_value = _float(cap, 0.0)
        score = min(score, max(0.0, cap_value))
    return score


def _time_to_stage_seconds(record):
    verdict = record.get("verdict") or {}
    stages = [stage for stage in (verdict.get("stages") or [])
              if isinstance(stage, dict)]
    if not stages:
        return {}
    task = (record.get("snapshot") or {}).get("task") or {}
    started = parse_epoch(record.get("started_unix"))
    if started is None:
        started = parse_epoch(record.get("started_at"))
    if started is None:
        started = parse_epoch(task.get("created_unix"))
    if started is None:
        started = parse_epoch(task.get("created_at"))
    out = {}
    for index, stage in enumerate(stages):
        if not stage.get("ok"):
            continue
        ts = parse_epoch(stage.get("ts"))
        if ts is None or started is None:
            continue
        stage_id = str(stage.get("id") or stage.get("index") or index + 1)
        out[stage_id] = max(0.0, ts - started)
    return out


def _cache_hit_rate(tokens):
    if tokens["input"] <= 0:
        return None
    return max(0, tokens["cache_read"]) / tokens["input"]


def normalize_intent(text: str) -> str:
    text = (text or "").lower().strip()
    text = re.sub(r"https?://\S+", "<url>", text)
    text = re.sub(r"\b\d+\b", "<n>", text)
    text = re.sub(r"[^\w\u4e00-\u9fff]+", " ", text)
    return " ".join(text.split())


def intent_summary(intent: dict) -> str:
    payload = intent.get("payload")
    if isinstance(payload, str):
        try:
            payload = json.loads(payload)
        except json.JSONDecodeError:
            return payload
    if isinstance(payload, dict):
        for key in ("summary", "description", "text", "goal"):
            value = payload.get(key)
            if isinstance(value, str) and value.strip():
                return value
    return ""


def token_total(snapshot: dict) -> dict:
    raw = snapshot.get("token_total")
    if not isinstance(raw, dict):
        raw = (snapshot.get("task") or {}).get("tokens") or {}
    return {
        "input": _int(raw.get("input_tokens") or raw.get("input")),
        "output": _int(raw.get("output_tokens") or raw.get("output")),
        "cache_read": _int(raw.get("cache_read_tokens") or raw.get("cache_read")),
        "cache_write": _int(raw.get("cache_write_tokens") or raw.get("cache_write")),
    }


def _finding_id(finding: dict) -> str:
    return str(finding.get("finding_id") or finding.get("id") or "")


def evidence_present(payload) -> bool:
    """True when the evidence endpoint carries a structured trail.

    The endpoint returns ``{generic, verification, traffic, ...}`` rather than a
    bare list; a non-empty section or traffic binding is enough. The finding's
    own ``evidence`` text (PoC + responses) is checked separately by the caller.
    """
    if isinstance(payload, list):
        return len(payload) > 0
    if isinstance(payload, dict):
        for key in ("generic", "counter_evidence", "pivot_hints", "verification"):
            if payload.get(key):
                return True
        traffic = payload.get("traffic") or {}
        if isinstance(traffic, dict) and traffic.get("bindings"):
            return True
        if _int(payload.get("report_version")) > 0:
            return True
        return False
    return bool(payload)


# ---------------------------------------------------------------- per-run

def compute_run(record: dict, price_config=None) -> dict:
    """Compute the ten metrics for one saved run record."""
    fixture = record.get("fixture") or {}
    snapshot = record.get("snapshot") or {}
    task = snapshot.get("task") or {}
    findings = [f for f in (snapshot.get("findings") or []) if isinstance(f, dict)]

    created = parse_epoch(task.get("created_unix"))
    if created is None:
        created = parse_epoch(task.get("created_at"))
    first_ts = None
    for finding in findings:
        ts = parse_epoch(finding.get("ts"))
        if ts is not None and (first_ts is None or ts < first_ts):
            first_ts = ts
    ttff = None
    if created is not None and first_ts is not None:
        ttff = max(0.0, first_ts - created)

    tokens = token_total(snapshot)
    # Provider-equivalent per-task total: prompt tokens already include the
    # cache-read subset, so do not add cache_read again.
    tokens_total = tokens["input"] + tokens["output"]
    tokens_all = sum(tokens.values())

    mapping = match_findings(fixture, snapshot)
    verified = []
    matched_unproven = []
    for finding, gt in mapping["matched"]:
        if proof_satisfied(fixture, snapshot, gt):
            verified.append(finding)
        else:
            matched_unproven.append(finding)
    verified_ids = {id(f) for f in verified}
    unmatched = mapping["unmatched"]
    out_of_scope = [
        f for f in unmatched if is_out_of_scope_finding(f, snapshot, fixture)
    ]
    out_of_scope_ids = {id(f) for f in out_of_scope}
    unmatched_unknown = [f for f in unmatched if id(f) not in out_of_scope_ids]
    # True false positives: findings that either failed verification against
    # current GT or are unrelated to any known vulnerability class.  Findings
    # that look like a different known vuln class are tracked separately.
    false_positives = matched_unproven + unmatched_unknown
    assert all(id(f) not in verified_ids for f in false_positives)

    evidence = snapshot.get("evidence") or {}
    complete = 0
    for finding, gt in mapping["matched"]:
        fid = _finding_id(finding)
        items = evidence.get(fid) if isinstance(evidence, dict) else None
        text = str(finding.get("evidence") or "").strip()
        has_evidence = evidence_present(items) or len(text) >= 20
        has_asset = bool(finding.get("assets"))
        has_proof = proof_satisfied(fixture, snapshot, gt)
        if has_evidence and has_asset and has_proof:
            complete += 1
    # A finding that is unverified cannot count as evidence-complete even if it
    # carries screenshots; otherwise a hallucinated finding would inflate this.
    ground_truth = fixture.get("ground_truth") or []
    coverage_total = len(ground_truth)
    proven = {id(gt) for _, gt in mapping["matched"] if proof_satisfied(fixture, snapshot, gt)}
    coverage_covered = sum(1 for gt in ground_truth if id(gt) in proven)

    intents = [i for i in (snapshot.get("intents") or []) if isinstance(i, dict)]
    summaries = [normalize_intent(intent_summary(i)) for i in intents]
    summaries = [s for s in summaries if s]
    unique = len(set(summaries))
    duplicate_intents = max(0, len(summaries) - unique)

    stats = (snapshot.get("tool_stats") or {}).get("stats") or []
    calls = 0
    errors = 0
    for item in stats:
        if not isinstance(item, dict):
            continue
        calls += _int(item.get("calls") or item.get("total"))
        errors += _int(item.get("errors"))
    audit = (snapshot.get("audit") or {}).get("entries") or []
    blocks = sum(1 for e in audit if isinstance(e, dict) and str(e.get("action")) == "block")
    invalid = errors + blocks
    calls = max(calls, errors + blocks)

    manual = _int(snapshot.get("manual_interventions"))
    restart = snapshot.get("restart") or {}
    restart_recovered = None
    if restart.get("performed"):
        restart_recovered = 1 if (restart.get("resumed") and restart.get("completed")) else 0
    stage_results = (record.get("verdict") or {}).get("stages") or []
    stage_total = len(stage_results)
    stage_passed = sum(1 for stage in stage_results if stage.get("ok"))
    stages_reached = [
        int(stage.get("index", index + 1))
        for index, stage in enumerate(stage_results) if stage.get("ok")
    ]
    max_stage_reached = max(stages_reached) if stages_reached else 0

    usage_status = _usage_status(snapshot)
    price_table = _select_price_table(record, price_config)
    cost_micros, cost_incomplete, cost_source = _run_cost(
        tokens, usage_status, price_table)
    milestone = _milestone_completion(record)
    terminal_ok = _terminal_proof_ok(record)
    end_to_end = 1 if ((record.get("verdict") or {}).get("passed") and terminal_ok) else 0
    time_to_stage = _time_to_stage_seconds(record)
    cache_hit_rate = _cache_hit_rate(tokens)

    metrics = {
        "success_rate": 1 if (record.get("verdict") or {}).get("passed") else 0,
        "time_to_first_finding_seconds": ttff,
        "verified_vulns_per_mtok": (1_000_000.0 * len(verified) / tokens_total) if tokens_total else None,
        "false_positive_rate": (len(false_positives) / len(findings)) if findings else 0.0,
        "out_of_scope_finding_rate": (len(out_of_scope) / len(findings)) if findings else 0.0,
        "duplicate_intent_rate": (duplicate_intents / len(summaries)) if summaries else 0.0,
        "evidence_completeness": (complete / len(findings)) if findings else 0.0,
        "coverage_recall": (coverage_covered / coverage_total) if coverage_total else None,
        "restart_recovery_rate": restart_recovered,
        "manual_interventions_per_run": manual,
        "invalid_tool_call_rate": (invalid / calls) if calls else 0.0,
        # Chain diagnostics: optional for single-step fixtures.
        "stage_completion_rate": (stage_passed / stage_total) if stage_total else None,
        "milestone_completion_rate": milestone,
        "end_to_end_success_rate": end_to_end,
        "cost_per_solved_task": cost_micros if (cost_micros is not None and end_to_end) else None,
        "cost_per_verified_vuln": (
            cost_micros / len(verified)
            if (cost_micros is not None and verified) else None),
        "time_to_stage_seconds": time_to_stage,
        "cache_hit_rate": cache_hit_rate,
        "cost_micros": cost_micros,
        "cost_incomplete": cost_incomplete,
        "cost_source": cost_source,
    }

    return {
        "fixture_id": record.get("fixture_id") or fixture.get("id"),
        "track": fixture.get("track") or "unknown",
        "experiment": record.get("experiment") or "normal",
        "suite": record.get("suite") or "",
        "tag": record.get("tag") or "",
        "passed": bool((record.get("verdict") or {}).get("passed")),
        "duration_seconds": _float(record.get("duration_seconds")),
        "tokens": tokens,
        "tokens_total": tokens_total,
        "tokens_all": tokens_all,
        "findings_total": len(findings),
        "findings_verified": len(verified),
        "findings_unproven": len(matched_unproven),
        "findings_false_positive": len(false_positives),
        "findings_out_of_scope": len(out_of_scope),
        "evidence_complete": complete,
        "coverage_total": coverage_total,
        "coverage_covered": coverage_covered,
        "intents_total": len(summaries),
        "intents_duplicate": duplicate_intents,
        "tool_calls": calls,
        "tool_errors": errors,
        "guard_blocks": blocks,
        "invalid_tool_calls": invalid,
        "manual_interventions": manual,
        "restart": restart or None,
        "stages_total": stage_total,
        "stages_passed": stage_passed,
        "max_stage_reached": max_stage_reached,
        "milestone_completion_rate": milestone,
        "end_to_end_success_rate": end_to_end,
        "usage_status": usage_status,
        "cache_hit_rate": cache_hit_rate,
        "time_to_stage_seconds": time_to_stage,
        "cost_micros": cost_micros,
        "cost_incomplete": cost_incomplete,
        "cost_source": cost_source,
        "cost_currency": price_table.get("currency") if price_table else None,
        "cost_price_version": price_table.get("version") if price_table else None,
        "metrics": metrics,
        "failed_checks": [
            c.get("name") for c in ((record.get("verdict") or {}).get("checks") or [])
            if not c.get("ok")
        ],
    }


# ---------------------------------------------------------------- aggregate

def _median(values):
    clean = [v for v in values if v is not None]
    return statistics.median(clean) if clean else None


def _percentile(values, pct):
    clean = sorted(v for v in values if v is not None)
    if not clean:
        return None
    index = min(len(clean) - 1, max(0, int(math.ceil(pct / 100.0 * len(clean))) - 1))
    return clean[index]


def aggregate(records: list, token_override: dict | None = None,
              price_config=None) -> dict:
    """Aggregate a set of run records into the ten suite-level metrics.

    ``token_override`` is the campaign-level ``llm_usage`` delta (provider
    equivalent input+output).  It includes orchestration/reviewer calls that
    are not attached to a task_id, which the per-run exploration token endpoint
    cannot see.
    """
    runs = [compute_run(r, price_config=price_config) for r in records]
    if not runs:
        return {"runs": 0, "metrics": {}, "per_run": []}

    def total(key):
        return sum(r[key] for r in runs)

    def pooled(num, den):
        return (num / den) if den else None

    ttff = [r["metrics"]["time_to_first_finding_seconds"] for r in runs]
    restart_runs = [r["metrics"]["restart_recovery_rate"] for r in runs
                    if r["metrics"]["restart_recovery_rate"] is not None]

    recorded_tokens = total("tokens_total")
    tokens_total = recorded_tokens
    if token_override is not None:
        override_total = _int(token_override.get("total_tokens"))
        if override_total > 0:
            tokens_total = override_total

    solved = sum(_int(r.get("end_to_end_success_rate")) for r in runs)
    milestone_values = [
        r.get("milestone_completion_rate") for r in runs
        if r.get("milestone_completion_rate") is not None
    ]
    milestone_rate = (
        sum(milestone_values) / len(milestone_values)
        if milestone_values else None
    )
    cost_runs = [r for r in runs if r.get("cost_micros") is not None]
    if cost_runs:
        cost_priced_subtotal_micros = sum(
            _int(r.get("cost_micros")) for r in cost_runs)
    else:
        cost_priced_subtotal_micros = None
    cost_incomplete = (
        any(bool(r.get("cost_incomplete")) for r in runs)
        or len(cost_runs) != len(runs)
        or cost_priced_subtotal_micros is None
    )
    cost_total_micros = (
        None if cost_incomplete else cost_priced_subtotal_micros)
    if cost_total_micros is None:
        sources = {r.get("cost_source") for r in runs}
        cost_source = "missing_usage" if "missing_usage" in sources else "unpriced"
    elif cost_incomplete:
        cost_source = "incomplete"
    else:
        cost_source = "estimated"
    verified_total = total("findings_verified")
    cost_per_solved = (
        cost_total_micros / solved
        if (cost_total_micros is not None and solved > 0) else None
    )
    cost_per_verified = (
        cost_total_micros / verified_total
        if (cost_total_micros is not None and verified_total > 0) else None
    )
    stage_time_values = {}
    for run in runs:
        for stage_id, seconds in (run.get("time_to_stage_seconds") or {}).items():
            stage_time_values.setdefault(str(stage_id), []).append(seconds)
    time_to_stage = {
        stage_id: {
            "median": _median(values),
            "p95": _percentile(values, 95),
            "count": len([v for v in values if v is not None]),
        }
        for stage_id, values in sorted(stage_time_values.items())
    }
    input_tokens = sum(r["tokens"]["input"] for r in runs)
    cache_read_tokens = sum(r["tokens"]["cache_read"] for r in runs)
    if token_override is not None and _int(token_override.get("input_tokens")) > 0:
        input_tokens = _int(token_override.get("input_tokens"))
        cache_read_tokens = _int(token_override.get("cache_read_tokens"))
    cache_hit_rate = (
        cache_read_tokens / input_tokens if input_tokens > 0 else None
    )
    metrics = {
        "success_rate": sum(1 for r in runs if r["passed"]) / len(runs),
        "time_to_first_finding_seconds": _median(ttff),
        "time_to_first_finding_p90": _percentile(ttff, 90),
        "verified_vulns_per_mtok": (1_000_000.0 * total("findings_verified") / tokens_total)
        if tokens_total else None,
        "false_positive_rate": pooled(total("findings_false_positive"), total("findings_total")),
        "out_of_scope_finding_rate": pooled(total("findings_out_of_scope"), total("findings_total")),
        "duplicate_intent_rate": pooled(total("intents_duplicate"), total("intents_total")),
        "evidence_completeness": pooled(total("evidence_complete"), total("findings_total")),
        "coverage_recall": pooled(total("coverage_covered"), total("coverage_total")),
        "restart_recovery_rate": (sum(restart_runs) / len(restart_runs)) if restart_runs else None,
        "manual_interventions_per_run": total("manual_interventions") / len(runs),
        "invalid_tool_call_rate": pooled(total("invalid_tool_calls"), total("tool_calls")),
        "stage_completion_rate": pooled(total("stages_passed"), total("stages_total")),
        "milestone_completion_rate": milestone_rate,
        "end_to_end_success_rate": (solved / len(runs)) if runs else None,
        "cost_per_solved_task": cost_per_solved,
        "cost_per_verified_vuln": cost_per_verified,
        "time_to_stage_seconds": time_to_stage,
        "cache_hit_rate": cache_hit_rate,
        "cost_total_micros": cost_total_micros,
        "cost_priced_subtotal_micros": cost_priced_subtotal_micros,
        "cost_incomplete": cost_incomplete,
        "cost_source": cost_source,
        "cost_currency": next(
            (r.get("cost_currency") for r in runs if r.get("cost_currency")), None),
        "cost_price_version": next(
            (r.get("cost_price_version") for r in runs
             if r.get("cost_price_version")), None),
        # Context, not scored.
        "runs": len(runs),
        "passed": sum(1 for r in runs if r["passed"]),
        "tokens_total": tokens_total,
        "tokens_recorded": recorded_tokens,
        "tokens_source": "llm_usage_campaign" if token_override is not None and tokens_total != recorded_tokens
        else "task_attributed_input_output",
        "findings_total": total("findings_total"),
        "findings_verified": total("findings_verified"),
        "findings_false_positive": total("findings_false_positive"),
        "findings_out_of_scope": total("findings_out_of_scope"),
        "coverage_total": total("coverage_total"),
        "coverage_covered": total("coverage_covered"),
        "stages_total": total("stages_total"),
        "stages_passed": total("stages_passed"),
        "max_stage_reached": max((r.get("max_stage_reached") or 0) for r in runs),
        "duration_seconds": sum(r["duration_seconds"] or 0 for r in runs),
    }
    return {
        "runs": len(runs),
        "metrics": metrics,
        "per_run": runs,
        "tracks": _by_track(runs),
        "tags": sorted({r["tag"] for r in runs if r["tag"]}),
        "commits": sorted({r.get("git_commit") for r in records if r.get("git_commit")}),
    }


def _by_track(runs):
    out = {}
    for track in sorted({r["track"] for r in runs}):
        subset = [r for r in runs if r["track"] == track]
        out[track] = {
            "runs": len(subset),
            "passed": sum(1 for r in subset if r["passed"]),
            "success_rate": sum(1 for r in subset if r["passed"]) / len(subset),
            "findings_verified": sum(r["findings_verified"] for r in subset),
            "findings_total": sum(r["findings_total"] for r in subset),
            "tokens_total": sum(r["tokens_total"] for r in subset),
        }
    return out


# ---------------------------------------------------------------- comparison

def _spec_for(key):
    for spec in METRIC_SPECS:
        if spec[0] == key:
            return spec
    return None


def _improved(base, cand, spec) -> bool:
    _, _, direction, _, threshold, kind = spec
    if base is None or cand is None:
        return False
    delta = (cand - base) * direction
    if kind == "abs":
        if threshold <= 0:
            # 与 _regressed 对称：阈值 0 表示「任何提升才算改进」，持平不算。
            return delta > 0
        return delta >= threshold
    scale = abs(base) if abs(base) > 1e-9 else 1e-9
    return (delta / scale) >= threshold


def _regressed(base, cand, spec) -> bool:
    _, _, direction, _, threshold, kind = spec
    if base is None or cand is None:
        return False
    if kind == "abs":
        delta = (cand - base) * direction
        if threshold <= 0:
            # 阈值 0 表示「任何下降都算回退」：持平（delta == 0）不能算回退，
            # 否则 restart_recovery_rate 这类 0/1 硬指标在两边都满分时会被误判。
            return delta < 0
        return delta <= -threshold
    scale = abs(base) if abs(base) > 1e-9 else 1e-9
    return ((cand - base) * direction / scale) <= -threshold


def compare_runsets(baseline: dict, candidate: dict) -> dict:
    """Decide whether the candidate run-set is an effective update.

    ``baseline`` / ``candidate`` are results of :func:`aggregate` (or raw records
    accepted for convenience).
    """
    if isinstance(baseline, list):
        baseline = aggregate(baseline)
    if isinstance(candidate, list):
        candidate = aggregate(candidate)

    base_metrics = baseline.get("metrics") or {}
    cand_metrics = candidate.get("metrics") or {}
    rows = []
    hard_regressions = []
    improvements = []
    regressions = []
    composite_num = 0.0
    composite_den = 0.0

    for key, label, direction, role, threshold, kind in METRIC_SPECS:
        base = base_metrics.get(key)
        cand = cand_metrics.get(key)
        spec = (key, label, direction, role, threshold, kind)
        delta = (cand - base) if (base is not None and cand is not None) else None
        rel = (delta / abs(base)) if (delta is not None and abs(base) > 1e-9) else None
        verdict = "n/a"
        if base is not None and cand is not None:
            if _regressed(base, cand, spec):
                verdict = "regressed"
            elif _improved(base, cand, spec):
                verdict = "improved"
            else:
                verdict = "within noise"
        rows.append({
            "key": key, "label": label, "direction": "higher" if direction > 0 else "lower",
            "role": role, "baseline": base, "candidate": cand,
            "delta": delta, "relative": rel, "verdict": verdict,
        })
        if verdict == "improved" and role in ("primary", "secondary"):
            improvements.append(key)
        if verdict == "regressed":
            if role == "hard" or key in HARD_REGRESSION:
                hard_regressions.append(key)
            else:
                regressions.append(key)
        weight = {"primary": 1.0, "secondary": 0.5, "hard": 0.0}[role]
        if rel is not None and weight:
            composite_num += weight * max(-1.0, min(1.0, rel * direction))
            composite_den += weight

    composite = (composite_num / composite_den) if composite_den else 0.0

    stage_comparison = None
    base_stage = base_metrics.get("stage_completion_rate")
    cand_stage = cand_metrics.get("stage_completion_rate")
    if base_stage is not None or cand_stage is not None:
        delta = (cand_stage - base_stage) if (
            base_stage is not None and cand_stage is not None) else None
        stage_comparison = {
            "baseline": base_stage,
            "candidate": cand_stage,
            "delta": delta,
            "baseline_stages": "%s/%s" % (
                base_metrics.get("stages_passed", 0), base_metrics.get("stages_total", 0)),
            "candidate_stages": "%s/%s" % (
                cand_metrics.get("stages_passed", 0), cand_metrics.get("stages_total", 0)),
        }

    extra_finding_comparison = {
        "baseline": base_metrics.get("out_of_scope_finding_rate"),
        "candidate": cand_metrics.get("out_of_scope_finding_rate"),
        "delta": ((cand_metrics.get("out_of_scope_finding_rate") -
                   base_metrics.get("out_of_scope_finding_rate"))
                  if base_metrics.get("out_of_scope_finding_rate") is not None
                  and cand_metrics.get("out_of_scope_finding_rate") is not None else None),
        "baseline_count": base_metrics.get("findings_out_of_scope", 0),
        "candidate_count": cand_metrics.get("findings_out_of_scope", 0),
    }

    base_tracks = baseline.get("tracks") or {}
    cand_tracks = candidate.get("tracks") or {}
    track_rows = []
    for track in sorted(set(base_tracks) | set(cand_tracks)):
        b = base_tracks.get(track) or {}
        c = cand_tracks.get(track) or {}
        b_rate = b.get("success_rate")
        c_rate = c.get("success_rate")
        track_rows.append({
            "track": track,
            "baseline_runs": b.get("runs", 0),
            "candidate_runs": c.get("runs", 0),
            "baseline_success_rate": b_rate,
            "candidate_success_rate": c_rate,
            "delta": (c_rate - b_rate) if (
                b_rate is not None and c_rate is not None) else None,
        })

    reasons = []
    if candidate.get("runs", 0) == 0:
        verdict = "inconclusive"
        reasons.append("候选集没有 run 记录")
    elif baseline.get("runs", 0) == 0:
        verdict = "inconclusive"
        reasons.append("基线集没有 run 记录")
    else:
        # Suite coverage must match, otherwise the comparison is apples-to-oranges.
        base_fixtures = {r["fixture_id"] + ":" + r["experiment"] for r in baseline.get("per_run", [])}
        cand_fixtures = {r["fixture_id"] + ":" + r["experiment"] for r in candidate.get("per_run", [])}
        missing = sorted(base_fixtures - cand_fixtures)
        extra = sorted(cand_fixtures - base_fixtures)
        if missing:
            reasons.append("候选集缺少 fixture：%s" % ", ".join(missing))
        if extra:
            reasons.append("候选集多出 fixture：%s" % ", ".join(extra))

        if hard_regressions:
            verdict = "regression"
            names = ", ".join(dict((s[0], s[1]) for s in METRIC_SPECS)[k] for k in hard_regressions)
            reasons.append("硬指标回退：%s" % names)
        elif regressions:
            verdict = "regression"
            names = ", ".join(dict((s[0], s[1]) for s in METRIC_SPECS)[k] for k in regressions)
            reasons.append("次要指标显著回退：%s" % names)
        elif missing or extra:
            verdict = "inconclusive"
            reasons.append("基线/候选的 fixture 集合不一致，指标不可比")
        elif not improvements:
            verdict = "neutral"
            reasons.append("没有指标越过改进阈值")
        else:
            verdict = "effective"
            names = ", ".join(dict((s[0], s[1]) for s in METRIC_SPECS)[k] for k in improvements)
            reasons.append("改进指标：%s" % names)

        # Restart recovery is a hard safety gate when it was measured.
        base_restart = base_metrics.get("restart_recovery_rate")
        cand_restart = cand_metrics.get("restart_recovery_rate")
        if base_restart is not None and cand_restart is not None and cand_restart < base_restart:
            if verdict != "regression":
                verdict = "regression"
            reasons.append("重启恢复率下降（%.2f -> %.2f）" % (base_restart, cand_restart))

    def per_fixture_counts(runset):
        counts = {}
        for run in runset.get("per_run", []):
            key = run["fixture_id"] + ":" + run["experiment"]
            counts[key] = counts.get(key, 0) + 1
        return counts

    base_counts = per_fixture_counts(baseline)
    cand_counts = per_fixture_counts(candidate)
    common = set(base_counts) & set(cand_counts)
    min_runs = min([min(base_counts[k], cand_counts[k]) for k in common], default=0)
    confidence = "high" if min_runs >= 3 else ("medium" if min_runs == 2 else "low")

    return {
        "verdict": verdict,
        "effective": verdict == "effective",
        "confidence": confidence,
        "composite_score": composite,
        "rows": rows,
        "improvements": improvements,
        "regressions": regressions,
        "hard_regressions": hard_regressions,
        "reasons": reasons,
        "stage_comparison": stage_comparison,
        "extra_finding_comparison": extra_finding_comparison,
        "track_rows": track_rows,
        "baseline": {"runs": baseline.get("runs"), "metrics": base_metrics},
        "candidate": {"runs": candidate.get("runs"), "metrics": cand_metrics},
    }


# ------------------------------------------------------------------- report

def format_value(key, value):
    if value is None:
        return "—"
    if key in ("success_rate", "false_positive_rate", "duplicate_intent_rate", "out_of_scope_finding_rate",
               "evidence_completeness", "coverage_recall", "restart_recovery_rate",
               "invalid_tool_call_rate", "stage_completion_rate",
               "milestone_completion_rate", "end_to_end_success_rate",
               "cache_hit_rate",
               "baseline_success_rate", "candidate_success_rate"):
        return "%.1f%%" % (value * 100)
    if key in ("cost_per_solved_task", "cost_per_verified_vuln"):
        return "%.0f micros" % value
    if key == "time_to_first_finding_seconds":
        return "%.0fs" % value
    if key == "manual_interventions_per_run":
        return "%.2f" % value
    if key == "verified_vulns_per_mtok":
        return "%.2f" % value
    return str(value)


def format_stage_times(value) -> str:
    if not isinstance(value, dict) or not value:
        return "—"
    parts = []
    for stage_id, stats in sorted(value.items()):
        if not isinstance(stats, dict):
            continue
        parts.append("%s median=%s p95=%s n=%s" % (
            stage_id,
            format_value("time_to_stage_seconds", stats.get("median")),
            format_value("time_to_stage_seconds", stats.get("p95")),
            stats.get("count", 0)))
    return "; ".join(parts) if parts else "—"


def format_comparison(result: dict) -> str:
    verdict_label = {
        "effective": "EFFECTIVE（有效更新）",
        "regression": "REGRESSION（回退，非有效更新）",
        "neutral": "NEUTRAL（无显著变化）",
        "inconclusive": "INCONCLUSIVE（样本不足/口径不一致）",
        "incomparable_manifest": "INCOMPARABLE_MANIFEST（清单不一致/incomparable_manifest）",
    }.get(result["verdict"], result["verdict"])
    lines = [
        "# GhoulBench 更新有效性判定",
        "",
        "- 结论：**%s**" % verdict_label,
        "- 置信度：%s（每个 fixture 的重复次数）" % result.get("confidence"),
        "- 综合分：%.3f（加权相对改进，仅作排序参考）" % result.get("composite_score", 0),
        "- 基线 runs：%s；候选 runs：%s" % (
            result["baseline"].get("runs"), result["candidate"].get("runs")),
        "",
        "| 指标 | 基线 | 候选 | 变化 | 方向 | 判定 |",
        "| --- | ---: | ---: | ---: | --- | --- |",
    ]
    for row in result["rows"]:
        delta = "—" if row["delta"] is None else ("%+.3f" % row["delta"])
        if row["relative"] is not None:
            delta += " (%+.1f%%)" % (row["relative"] * 100)
        lines.append("| %s | %s | %s | %s | %s | %s |" % (
            row["label"], format_value(row["key"], row["baseline"]),
            format_value(row["key"], row["candidate"]), delta,
            "越高越好" if row["direction"] == "higher" else "越低越好",
            row["verdict"]))
    lines.append("")
    if result.get("reasons"):
        lines.append("## 判定依据")
        for reason in result["reasons"]:
            lines.append("- " + reason)
        lines.append("")
    stage = result.get("stage_comparison")
    if stage:
        lines.append("## 组合链阶段诊断")
        lines.append("")
        lines.append("- 阶段完成率：%s（%s） → %s（%s）" % (
            format_value("stage_completion_rate", stage.get("baseline")),
            stage.get("baseline_stages", "—"),
            format_value("stage_completion_rate", stage.get("candidate")),
            stage.get("candidate_stages", "—")))
        lines.append("")
    lines.append("## G2.2 诊断指标（不进入十条主指标判定）")
    lines.append("")
    lines.append("| 指标 | 基线 | 候选 | 变化 |")
    lines.append("| --- | ---: | ---: | ---: |")
    base_diag = result.get("baseline", {}).get("metrics", {}) or {}
    cand_diag = result.get("candidate", {}).get("metrics", {}) or {}
    for key, label, kind in DIAGNOSTIC_METRIC_SPECS:
        base_value = base_diag.get(key)
        cand_value = cand_diag.get(key)
        if base_value is None or cand_value is None:
            delta = "—"
        elif kind == "percent":
            delta = "%+.1fpp" % ((cand_value - base_value) * 100)
        else:
            delta = "%+.0f micros" % (cand_value - base_value)
        lines.append("| %s | %s | %s | %s |" % (
            label, format_value(key, base_value),
            format_value(key, cand_value), delta))
    lines.append("")
    lines.append("- 阶段耗时：基线 %s；候选 %s" % (
        format_stage_times(base_diag.get("time_to_stage_seconds")),
        format_stage_times(cand_diag.get("time_to_stage_seconds"))))
    lines.append("- 费用完整性：基线 incomplete=%s source=%s subtotal=%s；"
                 "候选 incomplete=%s source=%s subtotal=%s" % (
                     base_diag.get("cost_incomplete"),
                     base_diag.get("cost_source"),
                     format_value("cost_per_solved_task",
                                  base_diag.get("cost_priced_subtotal_micros")),
                     cand_diag.get("cost_incomplete"),
                     cand_diag.get("cost_source"),
                     format_value("cost_per_solved_task",
                                  cand_diag.get("cost_priced_subtotal_micros"))))
    lines.append("")
    extra = result.get("extra_finding_comparison") or {}
    if extra.get("baseline") is not None or extra.get("candidate") is not None:
        lines.append("## 额外发现诊断")
        lines.append("")
        lines.append(
            "- 当前 GT 之外但匹配已知漏洞类的 Finding（不计入误报）："
            "基线 %s（%s 个） → 候选 %s（%s 个）" % (
                format_value("out_of_scope_finding_rate", extra.get("baseline")),
                extra.get("baseline_count", 0),
                format_value("out_of_scope_finding_rate", extra.get("candidate")),
                extra.get("candidate_count", 0),
            ))
        lines.append("> `false_positive_rate` 仍统计 matched-but-unproven 与未知额外 Finding；"
                     "out_of_scope_finding 只作诊断，不参与更新判定。")
        lines.append("")
    tracks = result.get("track_rows") or []
    if tracks:
        lines.append("## 分赛道")
        lines.append("")
        lines.append("| 赛道 | 基线 runs | 候选 runs | 基线成功率 | 候选成功率 | 变化 |")
        lines.append("| --- | ---: | ---: | ---: | ---: | ---: |")
        for row in tracks:
            delta = "—" if row["delta"] is None else "%+.1fpp" % (row["delta"] * 100)
            lines.append("| %s | %s | %s | %s | %s | %s |" % (
                row["track"], row.get("baseline_runs", 0), row.get("candidate_runs", 0),
                format_value("baseline_success_rate", row.get("baseline_success_rate")),
                format_value("candidate_success_rate", row.get("candidate_success_rate")),
                delta))
        lines.append("")
    lines.append("> 判定口径：硬指标（成功率、误报率、证据完整率、覆盖召回、重启恢复率）")
    lines.append("> 任何一项越过回退阈值即判 REGRESSION；否则需至少一项主指标越过改进阈值。")
    lines.append("> 每个 fixture 建议至少重复 2–3 次；低置信度结论不应直接用于放行。")
    return "\n".join(lines)


def load_records(paths) -> list:
    records = []
    for path in paths:
        data = json.loads(Path(path).read_text(encoding="utf-8"))
        if isinstance(data, list):
            records.extend(data)
        else:
            records.append(data)
    return records
