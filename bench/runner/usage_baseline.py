#!/usr/bin/env python3
"""Offline 3-round replay baseline report for the llm_usage ledger.

This tool never calls a real model and never connects to a database. It replays
a checked-in, non-security synthetic ledger fixture (or a desensitized recorded
ledger replay in the same schema) for three rounds, computes deterministic
summaries with per-metric drill-down to the original synthetic rows, and records
the offline test status of tools/report-eval/.

Example:
  python3 bench/runner/usage_baseline.py replay \
    --input bench/fixtures/synthetic/usage-replay.json \
    --output bench/reports/g07-baseline
"""

import argparse
import hashlib
import json
import math
import re
import statistics
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path

SCHEMA_VERSION = 1
REPORT_KIND = "synthetic-usage-baseline-report"
INPUT_KIND = "synthetic-usage-ledger-replay"
DEFAULT_ROUNDS = 3
REPO_DIR = Path(__file__).resolve().parents[2]

USAGE_STATUSES = ("reported", "partial", "missing", "legacy_unknown")
BUDGET_ROLES = {"planner", "worker", "judge", "compactor"}
USAGE_ROLES = {
    "planner", "worker", "judge", "compactor", "reviewer",
    "mainagent", "pentest", "auto", "custom",
}
COST_UNIT_MICROS = "micros"
DEFAULT_CURRENCY = "USD"

DISCLAIMER = (
    "合成账本回放：3 轮使用同一批非安全合成输入，未调用真实外部模型，未访问生产库。"
    " 重复回放得到同一汇总只能证明计量/汇总管道稳定，不能宣称是真实模型基线。"
    " 所有汇总值均可通过 drilldown 中的 row_id 下钻到 raw_rows 中的原始合成行。"
)


def _normalize_role(role):
    text = str(role or "").strip().lower()
    if text in ("goals", "goal"):
        return "planner"
    if text in ("review", "completion"):
        return "reviewer"
    if text == "main":
        return "mainagent"
    if text in USAGE_ROLES:
        return text
    if text == "":
        return ""
    return "custom"


def _budget_role(role, worker):
    normalized = _normalize_role(role)
    if not normalized:
        normalized = _normalize_role(worker)
    if not normalized:
        normalized = "custom"
    return normalized in BUDGET_ROLES, normalized


def _normalize_currency(value):
    text = str(value or "").strip().upper()
    return text or DEFAULT_CURRENCY


def _go_float(value):
    number = float(value)
    if number.is_integer():
        return str(int(number))
    return repr(number)


def _derived_price_version(currency, in_p, out_p, cr_p, cw_p):
    raw = "|".join([
        _normalize_currency(currency), _go_float(in_p), _go_float(out_p),
        _go_float(cr_p), _go_float(cw_p),
    ])
    return "derived-" + hashlib.sha256(raw.encode("utf-8")).hexdigest()[:16]


def _price_table(raw):
    if not isinstance(raw, dict):
        return None
    def num(*keys):
        for key in keys:
            if key in raw and raw[key] is not None:
                value = float(raw[key])
                if math.isnan(value) or math.isinf(value) or value < 0:
                    return 0.0
                return value
        return 0.0
    currency = _normalize_currency(raw.get("currency") or raw.get("price_currency"))
    version = str(raw.get("version") or raw.get("price_version") or "").strip()
    in_p, out_p = num("input_per_m", "price_input_per_m"), num("output_per_m", "price_output_per_m")
    cr_p, cw_p = num("cache_read_per_m", "price_cache_read_per_m"), num("cache_write_per_m", "price_cache_write_per_m")
    if not version:
        version = _derived_price_version(currency, in_p, out_p, cr_p, cw_p)
    return {
        "input_per_m": in_p, "output_per_m": out_p,
        "cache_read_per_m": cr_p, "cache_write_per_m": cw_p,
        "currency": currency, "version": version,
    }


def _cost_micros(input_tokens, output_tokens, cache_read, cache_write, prices):
    in_p = prices["input_per_m"]
    out_p = prices["output_per_m"]
    cr_p = prices["cache_read_per_m"]
    cw_p = prices["cache_write_per_m"]
    if in_p == 0 and out_p == 0 and cr_p == 0 and cw_p == 0:
        return None
    fresh = max(input_tokens - cache_read - cache_write, 0)
    cost = fresh * in_p + cache_read * cr_p + cache_write * cw_p + output_tokens * out_p
    # Match Go UsageCostMicros (math.Round: non-negative half away from zero).
    return int(math.floor(cost + 0.5))


def _load_profiles(raw_profiles):
    profiles = {}
    if raw_profiles is None:
        return profiles
    if not isinstance(raw_profiles, list):
        raise ValueError("profiles must be a list")
    for item in raw_profiles:
        if not isinstance(item, dict):
            raise ValueError("each profile must be an object")
        name = str(item.get("name") or "").strip()
        if not name:
            raise ValueError("profile name is required")
        if name in profiles:
            raise ValueError("duplicate profile name: %s" % name)
        profiles[name] = _price_table(item)
    return profiles


def load_input(path):
    path = Path(path)
    raw_bytes = path.read_bytes()
    payload = json.loads(raw_bytes.decode("utf-8"))
    if not isinstance(payload, dict):
        raise ValueError("synthetic replay input must be a JSON object")
    if payload.get("kind") != INPUT_KIND:
        raise ValueError("input kind must be %r (non-security synthetic ledger replay)" % INPUT_KIND)
    rows = payload.get("rows")
    if not isinstance(rows, list) or not rows:
        raise ValueError("input rows must be a non-empty list")
    profiles = _load_profiles(payload.get("profiles"))
    normalized = []
    seen_ids = set()
    for index, raw in enumerate(rows, 1):
        if not isinstance(raw, dict):
            raise ValueError("row %d must be an object" % index)
        synthetic_id = str(raw.get("synthetic_id") or ("row-%d" % index)).strip()
        if not synthetic_id:
            raise ValueError("row %d synthetic_id is empty" % index)
        if synthetic_id in seen_ids:
            raise ValueError("duplicate synthetic_id: %s" % synthetic_id)
        seen_ids.add(synthetic_id)
        status = str(raw.get("status") or "").strip().lower()
        if status not in ("ok", "error"):
            raise ValueError("row %s status must be ok|error, got %r" % (synthetic_id, status))
        usage_status = str(raw.get("usage_status") or "legacy_unknown").strip().lower()
        if usage_status not in USAGE_STATUSES:
            raise ValueError("row %s usage_status must be one of %s" % (synthetic_id, USAGE_STATUSES))
        def nonneg_int(key, default=0):
            value = raw.get(key)
            if value is None or value == "":
                value = default
            try:
                number = int(value)
            except (TypeError, ValueError):
                raise ValueError("row %s %s must be an integer" % (synthetic_id, key))
            if number < 0:
                raise ValueError("row %s %s must be non-negative" % (synthetic_id, key))
            return number
        attempt_no = nonneg_int("attempt_no", 1)
        if attempt_no < 1:
            raise ValueError("row %s attempt_no must be >= 1" % synthetic_id)
        wall_ms = raw.get("wall_ms")
        try:
            wall_ms = float(wall_ms)
        except (TypeError, ValueError):
            raise ValueError("row %s wall_ms must be numeric" % synthetic_id)
        if wall_ms < 0 or math.isnan(wall_ms) or math.isinf(wall_ms):
            raise ValueError("row %s wall_ms must be non-negative finite" % synthetic_id)
        if wall_ms.is_integer():
            wall_ms = int(wall_ms)
        actual = raw.get("actual_cost_micros")
        if actual is None or actual == "":
            actual = None
        else:
            try:
                actual = int(actual)
            except (TypeError, ValueError):
                raise ValueError("row %s actual_cost_micros must be an integer" % synthetic_id)
        snapshot = _price_table(raw.get("price_snapshot")) if raw.get("price_snapshot") is not None else None
        normalized.append({
            "synthetic_id": synthetic_id,
            "task_id": str(raw.get("task_id") or ""),
            "exploration_id": raw.get("exploration_id") or 0,
            "logical_call_id": str(raw.get("logical_call_id") or ""),
            "attempt_no": attempt_no,
            "role": str(raw.get("role") or ""),
            "worker": str(raw.get("worker") or ""),
            "model": str(raw.get("model") or ""),
            "profile_name": str(raw.get("profile_name") or ""),
            "status": status,
            "usage_status": usage_status,
            "input_tokens": nonneg_int("input_tokens"),
            "output_tokens": nonneg_int("output_tokens"),
            "cache_read": nonneg_int("cache_read"),
            "cache_write": nonneg_int("cache_write"),
            "wall_ms": wall_ms,
            "actual_cost_micros": actual,
            "price_snapshot": snapshot,
        })
    return {
        "path": str(path),
        "sha256": hashlib.sha256(raw_bytes).hexdigest(),
        "kind": payload.get("kind"),
        "label": str(payload.get("label") or ""),
        "note": str(payload.get("note") or ""),
        "rounds_expected": payload.get("rounds_expected"),
        "profiles": profiles,
        "rows": normalized,
    }


def derive_row(row, profiles):
    budget_role, normalized_role = _budget_role(row["role"], row["worker"])
    reasons = []
    if not row["task_id"].strip():
        reasons.append("missing_task_id")
    if not row["logical_call_id"].strip():
        reasons.append("missing_logical_call_id")
    if not row["role"].strip() and not row["worker"].strip():
        reasons.append("missing_role_and_worker")

    profile = profiles.get(row["profile_name"]) if row["profile_name"] else None
    snapshot = row["price_snapshot"]
    if snapshot is not None:
        currency, version = snapshot["currency"], snapshot["version"]
    elif profile is not None:
        currency, version = profile["currency"], profile["version"]
    else:
        currency, version = DEFAULT_CURRENCY, ""

    source = "unpriced"
    cost_micros = None
    snapshot_missing = False
    pricing_basis = "none"
    unpriced_reason = ""
    if row["actual_cost_micros"] is not None:
        source = "actual"
        cost_micros = max(int(row["actual_cost_micros"]), 0)
        pricing_basis = "actual"
    elif row["usage_status"] == "missing":
        unpriced_reason = "missing_usage"
    elif snapshot is not None:
        computed = _cost_micros(row["input_tokens"], row["output_tokens"], row["cache_read"], row["cache_write"], snapshot)
        if computed is None:
            unpriced_reason = "snapshot_has_no_price"
        else:
            source = "estimated"
            cost_micros = computed
            pricing_basis = "price_snapshot"
    elif profile is not None:
        computed = _cost_micros(row["input_tokens"], row["output_tokens"], row["cache_read"], row["cache_write"], profile)
        if computed is None:
            unpriced_reason = "profile_has_no_price"
        else:
            source = "estimated"
            cost_micros = computed
            snapshot_missing = True
            pricing_basis = "current_prices_estimated"
    else:
        unpriced_reason = "profile_missing"

    return {
        "normalized_role": normalized_role,
        "budget_role": budget_role,
        "unattributed_reasons": reasons,
        "attributed": not reasons,
        "cost_source": source,
        "cost_micros": cost_micros,
        "currency": currency,
        "price_version": version if source in ("actual", "estimated") else version,
        "price_snapshot_missing": snapshot_missing,
        "pricing_basis": pricing_basis,
        "unpriced_reason": unpriced_reason,
    }


def _new_bucket(currency):
    zero_keys = [
        "calls", "budget_calls",
        "actual_calls", "budget_actual_calls", "estimated_calls", "budget_estimated_calls",
        "unpriced_calls", "budget_unpriced_calls",
        "missing_usage_calls", "budget_missing_usage_calls",
        "actual_cost_micros", "budget_actual_cost_micros",
        "estimated_cost_micros", "budget_estimated_cost_micros",
        "priced_subtotal_micros", "budget_priced_subtotal_micros",
        "unpriced_input_tokens", "unpriced_output_tokens",
        "unpriced_cache_read_tokens", "unpriced_cache_write_tokens",
        "unpriced_total_tokens", "budget_unpriced_input_tokens",
        "budget_unpriced_output_tokens", "budget_unpriced_cache_read_tokens",
        "budget_unpriced_cache_write_tokens", "budget_unpriced_total_tokens",
        "estimated_from_current_prices_calls",
    ]
    values = {key: 0 for key in zero_keys}
    values.update({
        "currency": currency,
        "mixed_currency": False,
        "cost_unit": COST_UNIT_MICROS,
        "price_snapshot_missing": False,
        "cost_incomplete": False,
        "budget_cost_incomplete": False,
        "price_version": "",
    })
    return {
        "currency": currency,
        "values": values,
        "drilldown": {key: [] for key in values},
        "drivers": {
            "unpriced_or_missing": [],
            "budget_unpriced_or_missing": [],
            "snapshot_missing": [],
            "priced_versions": [],
        },
        "versions": set(),
        "priced_rows": [],
        "all_rows": [],
    }


def _add(bucket, key, row_id):
    bucket["drilldown"][key].append(row_id)


def _summarize_currency(currency, rows):
    bucket = _new_bucket(currency)
    values, drill = bucket["values"], bucket["drilldown"]
    for row in rows:
        row_id = row["row_id"]
        derived = row["derived"]
        bucket["all_rows"].append(row_id)
        _add(bucket, "calls", row_id)
        _add(bucket, "currency", row_id)
        _add(bucket, "cost_unit", row_id)
        values["calls"] += 1
        budget = derived["budget_role"]
        if budget:
            values["budget_calls"] += 1
            _add(bucket, "budget_calls", row_id)
        missing = row["usage_status"] == "missing"
        if missing:
            values["missing_usage_calls"] += 1
            _add(bucket, "missing_usage_calls", row_id)
            bucket["drivers"]["unpriced_or_missing"].append(row_id)
            if budget:
                values["budget_missing_usage_calls"] += 1
                _add(bucket, "budget_missing_usage_calls", row_id)
                bucket["drivers"]["budget_unpriced_or_missing"].append(row_id)
        source = derived["cost_source"]
        if derived["price_snapshot_missing"]:
            values["price_snapshot_missing"] = True
            bucket["drivers"]["snapshot_missing"].append(row_id)
        if source == "actual":
            cost = derived["cost_micros"] or 0
            values["actual_calls"] += 1
            values["actual_cost_micros"] += cost
            values["priced_subtotal_micros"] += cost
            _add(bucket, "actual_calls", row_id)
            _add(bucket, "actual_cost_micros", row_id)
            _add(bucket, "priced_subtotal_micros", row_id)
            if derived["price_version"]:
                bucket["versions"].add(derived["price_version"])
                bucket["priced_rows"].append(row_id)
            if budget:
                values["budget_actual_calls"] += 1
                values["budget_actual_cost_micros"] += cost
                values["budget_priced_subtotal_micros"] += cost
                _add(bucket, "budget_actual_calls", row_id)
                _add(bucket, "budget_actual_cost_micros", row_id)
                _add(bucket, "budget_priced_subtotal_micros", row_id)
        elif source == "estimated":
            cost = derived["cost_micros"] or 0
            values["estimated_calls"] += 1
            values["estimated_cost_micros"] += cost
            values["priced_subtotal_micros"] += cost
            _add(bucket, "estimated_calls", row_id)
            _add(bucket, "estimated_cost_micros", row_id)
            _add(bucket, "priced_subtotal_micros", row_id)
            if derived["price_snapshot_missing"]:
                values["estimated_from_current_prices_calls"] += 1
                _add(bucket, "estimated_from_current_prices_calls", row_id)
            if derived["price_version"]:
                bucket["versions"].add(derived["price_version"])
                bucket["priced_rows"].append(row_id)
            if budget:
                values["budget_estimated_calls"] += 1
                values["budget_estimated_cost_micros"] += cost
                values["budget_priced_subtotal_micros"] += cost
                _add(bucket, "budget_estimated_calls", row_id)
                _add(bucket, "budget_estimated_cost_micros", row_id)
                _add(bucket, "budget_priced_subtotal_micros", row_id)
        else:
            values["unpriced_calls"] += 1
            _add(bucket, "unpriced_calls", row_id)
            bucket["drivers"]["unpriced_or_missing"].append(row_id)
            for token_key, field in (
                ("unpriced_input_tokens", "input_tokens"),
                ("unpriced_output_tokens", "output_tokens"),
                ("unpriced_cache_read_tokens", "cache_read"),
                ("unpriced_cache_write_tokens", "cache_write"),
            ):
                value = row[field]
                if value:
                    values[token_key] += value
                    _add(bucket, token_key, row_id)
            total = row["input_tokens"] + row["output_tokens"]
            if total:
                values["unpriced_total_tokens"] += total
                _add(bucket, "unpriced_total_tokens", row_id)
            if budget:
                values["budget_unpriced_calls"] += 1
                _add(bucket, "budget_unpriced_calls", row_id)
                bucket["drivers"]["budget_unpriced_or_missing"].append(row_id)
                for token_key, field in (
                    ("budget_unpriced_input_tokens", "input_tokens"),
                    ("budget_unpriced_output_tokens", "output_tokens"),
                    ("budget_unpriced_cache_read_tokens", "cache_read"),
                    ("budget_unpriced_cache_write_tokens", "cache_write"),
                ):
                    value = row[field]
                    if value:
                        values[token_key] += value
                        _add(bucket, token_key, row_id)
                if total:
                    values["budget_unpriced_total_tokens"] += total
                    _add(bucket, "budget_unpriced_total_tokens", row_id)
    versions = sorted(bucket["versions"])
    if len(versions) == 1:
        values["price_version"] = versions[0]
    elif len(versions) > 1:
        values["price_version"] = "mixed"
    for row_id in bucket["priced_rows"]:
        _add(bucket, "price_version", row_id)
    values["cost_incomplete"] = values["unpriced_calls"] > 0 or values["missing_usage_calls"] > 0
    values["budget_cost_incomplete"] = (
        values["budget_unpriced_calls"] > 0 or values["budget_missing_usage_calls"] > 0
    )
    for key, driver in (
        ("cost_incomplete", "unpriced_or_missing"),
        ("budget_cost_incomplete", "budget_unpriced_or_missing"),
        ("price_snapshot_missing", "snapshot_missing"),
    ):
        seen = []
        for row_id in bucket["drivers"][driver]:
            if row_id not in seen:
                seen.append(row_id)
        drill[key] = seen if values[key] else []
    return {
        "currency": currency,
        "values": values,
        "drilldown": drill,
        "price_versions": versions,
    }


def _nearest_rank_p95(values):
    ordered = sorted(values)
    rank = int(math.ceil(0.95 * len(ordered)))
    rank = max(rank, 1)
    return ordered[rank - 1]


def summarize(rows):
    """Compute all summary values plus drill-down rows for each value."""
    values, drill = {}, {}

    def collect(key, predicate, value, extra_ids=None):
        ids = [row["row_id"] for row in rows if predicate(row)]
        if extra_ids:
            ids.extend(extra_ids)
        values[key] = value
        drill[key] = ids

    all_ids = [row["row_id"] for row in rows]
    values["calls"] = len(rows)
    drill["calls"] = all_ids

    for key, predicate in (
        ("completed", lambda r: r["status"] == "ok"),
        ("failed", lambda r: r["status"] == "error"),
        ("retries", lambda r: r["attempt_no"] > 1),
        ("unattributed_calls", lambda r: bool(r["derived"]["unattributed_reasons"])),
        ("reported_calls", lambda r: r["usage_status"] == "reported"),
        ("partial_calls", lambda r: r["usage_status"] == "partial"),
        ("missing_usage_calls", lambda r: r["usage_status"] == "missing"),
        ("legacy_unknown_calls", lambda r: r["usage_status"] == "legacy_unknown"),
    ):
        ids = [row["row_id"] for row in rows if predicate(row)]
        values[key] = len(ids)
        drill[key] = ids

    logical_seen = {}
    for row in rows:
        logical = row["logical_call_id"].strip()
        if logical and logical not in logical_seen:
            logical_seen[logical] = row["row_id"]
    values["logical_calls"] = len(logical_seen)
    drill["logical_calls"] = list(logical_seen.values())

    for key, field in (
        ("input_tokens", "input_tokens"),
        ("output_tokens", "output_tokens"),
        ("cache_read_tokens", "cache_read"),
        ("cache_write_tokens", "cache_write"),
    ):
        ids = [row["row_id"] for row in rows if row[field]]
        values[key] = sum(row[field] for row in rows)
        drill[key] = ids

    wall_rows = [row for row in rows if row.get("wall_ms") is not None]
    wall_values = [row["wall_ms"] for row in wall_rows]
    values["wall_ms_median"] = statistics.median(wall_values) if wall_values else None
    values["wall_ms_p95"] = _nearest_rank_p95(wall_values) if wall_values else None
    drill["wall_ms_median"] = [row["row_id"] for row in wall_rows]
    drill["wall_ms_p95"] = [row["row_id"] for row in wall_rows]

    total_calls = len(rows)
    missing_ids = drill["missing_usage_calls"]
    values["missing_usage_rate"] = (len(missing_ids) / total_calls) if total_calls else 0.0
    drill["missing_usage_rate"] = list(missing_ids)

    by_currency_rows = {}
    order = []
    for row in rows:
        currency = row["derived"]["currency"]
        if currency not in by_currency_rows:
            by_currency_rows[currency] = []
            order.append(currency)
        by_currency_rows[currency].append(row)
    order.sort()
    buckets = []
    for currency in order:
        buckets.append(_summarize_currency(currency, by_currency_rows[currency]))
    if len(buckets) == 1:
        bucket = buckets[0]
        for key, value in bucket["values"].items():
            values[key] = value
            drill[key] = list(bucket["drilldown"].get(key, []))
        price_versions = bucket["price_versions"]
    else:
        additive_keys = [
            "calls", "budget_calls",
            "actual_calls", "budget_actual_calls", "estimated_calls", "budget_estimated_calls",
            "unpriced_calls", "budget_unpriced_calls",
            "missing_usage_calls", "budget_missing_usage_calls",
            "unpriced_input_tokens", "unpriced_output_tokens",
            "unpriced_cache_read_tokens", "unpriced_cache_write_tokens",
            "unpriced_total_tokens", "budget_unpriced_input_tokens",
            "budget_unpriced_output_tokens", "budget_unpriced_cache_read_tokens",
            "budget_unpriced_cache_write_tokens", "budget_unpriced_total_tokens",
            "estimated_from_current_prices_calls",
        ]
        index = {row_id: i for i, row_id in enumerate(all_ids)}
        for key in additive_keys:
            values[key] = sum(bucket["values"].get(key, 0) for bucket in buckets)
            merged = []
            for bucket in buckets:
                merged.extend(bucket["drilldown"].get(key, []))
            drill[key] = sorted(set(merged), key=lambda row_id: index.get(row_id, 0))
        monetary_keys = [
            "actual_cost_micros", "budget_actual_cost_micros",
            "estimated_cost_micros", "budget_estimated_cost_micros",
            "priced_subtotal_micros", "budget_priced_subtotal_micros",
        ]
        for key in monetary_keys:
            values[key] = 0
            drill[key] = []
        values["currency"] = "MIXED"
        values["mixed_currency"] = True
        values["cost_unit"] = COST_UNIT_MICROS
        values["price_version"] = "mixed"
        values["price_snapshot_missing"] = any(b["values"]["price_snapshot_missing"] for b in buckets)
        values["cost_incomplete"] = True
        values["budget_cost_incomplete"] = True
        drill["currency"] = all_ids
        drill["mixed_currency"] = all_ids
        drill["cost_unit"] = all_ids
        drill["price_version"] = sorted(
            {row_id for b in buckets for row_id in b["drilldown"].get("price_version", [])},
            key=lambda row_id: index.get(row_id, 0),
        )
        for key, driver in (
            ("price_snapshot_missing", "snapshot_missing"),
            ("cost_incomplete", "unpriced_or_missing"),
            ("budget_cost_incomplete", "budget_unpriced_or_missing"),
        ):
            drill[key] = []
            if values[key]:
                # Recomputed below from all rows for mixed-currency coverage.
                pass
        drill["price_snapshot_missing"] = [
            row["row_id"] for row in rows if row["derived"]["price_snapshot_missing"]
        ]
        drill["cost_incomplete"] = [
            row["row_id"] for row in rows
            if row["derived"]["cost_source"] == "unpriced" or row["usage_status"] == "missing"
        ]
        drill["budget_cost_incomplete"] = [
            row["row_id"] for row in rows
            if row["derived"]["budget_role"] and (
                row["derived"]["cost_source"] == "unpriced" or row["usage_status"] == "missing")
        ]
        price_versions = sorted({v for b in buckets for v in b["price_versions"]})
    return {
        "values": values,
        "drilldown": drill,
        "by_currency": buckets,
        "price_versions": price_versions,
    }


def parse_unittest_summary(output, returncode):
    tests_run = 0
    skipped = failures = errors = 0
    match = re.search(r"Ran (\d+) tests? in", output)
    if match:
        tests_run = int(match.group(1))
    skipped_match = re.search(r"skipped=(\d+)", output)
    if skipped_match:
        skipped = int(skipped_match.group(1))
    failed_match = re.search(r"failures=(\d+)", output)
    if failed_match:
        failures = int(failed_match.group(1))
    error_match = re.search(r"errors=(\d+)", output)
    if error_match:
        errors = int(error_match.group(1))
    ok = returncode == 0 and tests_run > 0 and re.search(r"(?m)^OK(?: \(.*\))?$", output) is not None
    return {
        "status": "passed" if ok else "failed",
        "exit_code": returncode,
        "tests_run": tests_run,
        "skipped": skipped,
        "failures": failures,
        "errors": errors,
    }


def run_report_eval_tests(repo_dir, timeout=120):
    repo_dir = Path(repo_dir)
    report_eval_dir = repo_dir / "tools" / "report-eval"
    if not report_eval_dir.is_dir():
        return {
            "status": "not_run",
            "reason": "tools/report-eval directory missing",
            "exit_code": None,
            "tests_run": 0,
            "skipped": 0,
            "failures": 0,
            "errors": 0,
            "command": [],
        }
    command = [
        sys.executable, "-m", "unittest", "discover",
        "-s", "tools/report-eval", "-p", "test_*.py",
    ]
    started = time.monotonic()
    try:
        proc = subprocess.run(
            command, cwd=str(repo_dir), capture_output=True, text=True, timeout=timeout,
        )
        output = (proc.stdout or "") + (proc.stderr or "")
        parsed = parse_unittest_summary(output, proc.returncode)
        parsed["output_tail"] = output[-4000:]
    except subprocess.TimeoutExpired:
        parsed = {
            "status": "failed",
            "exit_code": None,
            "tests_run": 0,
            "skipped": 0,
            "failures": 0,
            "errors": 1,
            "reason": "timeout after %.1fs" % timeout,
        }
    parsed.update({
        "command": " ".join(command),
        "duration_seconds": round(time.monotonic() - started, 3),
        "offline": True,
    })
    return parsed


def build_report(input_path, rounds=DEFAULT_ROUNDS, report_eval=None):
    if rounds < 1:
        raise ValueError("rounds must be >= 1")
    loaded = load_input(input_path)
    profiles = loaded["profiles"]
    raw_rows = []
    for round_no in range(1, rounds + 1):
        for index, base_row in enumerate(loaded["rows"], 1):
            row = dict(base_row)
            row["row_id"] = "r%d-%s" % (round_no, row["synthetic_id"])
            row["round"] = round_no
            row["source_row_index"] = index
            row["derived"] = derive_row(row, profiles)
            raw_rows.append(row)
    per_round = []
    for round_no in range(1, rounds + 1):
        round_rows = [row for row in raw_rows if row["round"] == round_no]
        summary = summarize(round_rows)
        per_round.append({
            "round": round_no,
            "values": summary["values"],
            "drilldown": summary["drilldown"],
            "by_currency": summary["by_currency"],
            "price_versions": summary["price_versions"],
        })
    aggregate = summarize(raw_rows)
    first_values = per_round[0]["values"] if per_round else {}
    identical = all(item["values"] == first_values for item in per_round)
    return {
        "schema_version": SCHEMA_VERSION,
        "kind": REPORT_KIND,
        "generated_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "disclaimer": DISCLAIMER,
        "input": {
            "path": loaded["path"],
            "sha256": loaded["sha256"],
            "kind": loaded["kind"],
            "label": loaded["label"],
            "note": loaded["note"],
            "synthetic_row_count": len(loaded["rows"]),
            "profile_count": len(profiles),
            "rounds": rounds,
            "wall_clock_source": "synthetic_row.wall_ms (recorded synthetic per-call wall time)",
        },
        "report_eval": report_eval or {
            "status": "not_run",
            "reason": "not executed",
            "exit_code": None,
            "tests_run": 0,
        },
        "summary": {
            "consistency": {
                "per_round_values_identical": identical,
                "note": "仅说明同一合成输入重复回放的管道稳定，不代表真实模型表现",
            },
            "per_round": per_round,
            "aggregate": {
                "values": aggregate["values"],
                "drilldown": aggregate["drilldown"],
                "by_currency": aggregate["by_currency"],
                "price_versions": aggregate["price_versions"],
            },
        },
        "raw_rows": raw_rows,
    }


METRIC_ORDER = [
    "calls", "completed", "failed", "retries", "logical_calls",
    "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens",
    "wall_ms_median", "wall_ms_p95",
    "unattributed_calls", "missing_usage_calls", "missing_usage_rate",
    "reported_calls", "partial_calls", "legacy_unknown_calls",
    "currency", "cost_unit", "price_version", "price_snapshot_missing",
    "estimated_cost_micros", "actual_cost_micros", "priced_subtotal_micros",
    "actual_calls", "estimated_calls",
    "unpriced_calls", "unpriced_input_tokens", "unpriced_output_tokens",
    "unpriced_cache_read_tokens", "unpriced_cache_write_tokens",
    "unpriced_total_tokens", "cost_incomplete",
    "budget_calls", "budget_estimated_cost_micros", "budget_actual_cost_micros",
    "budget_priced_subtotal_micros", "budget_unpriced_calls",
    "budget_unpriced_input_tokens", "budget_unpriced_output_tokens",
    "budget_unpriced_total_tokens", "budget_cost_incomplete",
]


def _fmt(value):
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, float):
        return ("%.6g" % value)
    if value is None:
        return ""
    return str(value)


def render_markdown(report):
    summary = report["summary"]
    rounds = report["summary"]["per_round"]
    lines = [
        "# G0.7 合成账本三轮回放基线报告",
        "",
        "> " + report["disclaimer"],
        "",
        "## 输入与范围",
        "",
        "- 输入文件：`%s`" % report["input"]["path"],
        "- 输入 SHA-256：`%s`" % report["input"]["sha256"],
        "- 输入类型：`%s`（%s）" % (report["input"]["kind"], report["input"]["label"]),
        "- 合成原始行数：%d；回放轮数：%d；原始回放行总数：%d" % (
            report["input"]["synthetic_row_count"], report["input"]["rounds"], len(report["raw_rows"])),
        "- 墙钟口径：`%s`" % report["input"]["wall_clock_source"],
        "- 三轮汇总值一致：`%s`（仅证明管道稳定）" % (
            "true" if summary["consistency"]["per_round_values_identical"] else "false"),
        "",
        "## tools/report-eval 离线测试状态",
        "",
    ]
    reval = report["report_eval"]
    lines.append("- 状态：`%s`；退出码：`%s`；tests_run=%s；skipped=%s；failures=%s；errors=%s" % (
        reval.get("status"), reval.get("exit_code"), reval.get("tests_run", 0),
        reval.get("skipped", 0), reval.get("failures", 0), reval.get("errors", 0),
    ))
    if reval.get("command"):
        lines.append("- 命令：`%s`" % reval["command"])
    if reval.get("reason"):
        lines.append("- 说明：%s" % reval["reason"])
    lines.append("- 离线运行，无外部模型调用，无生产库访问。")
    lines.extend(["", "## 汇总（每轮与三轮聚合）", ""])
    columns = ["metric"] + ["round_%d" % item["round"] for item in rounds] + ["aggregate"]
    lines.append("| " + " | ".join(columns) + " |")
    lines.append("| " + " | ".join(["---"] * len(columns)) + " |")
    agg_values = summary["aggregate"]["values"]
    for key in METRIC_ORDER:
        if key not in agg_values:
            continue
        cells = [key]
        for item in rounds:
            cells.append(_fmt(item["values"].get(key)))
        cells.append(_fmt(agg_values.get(key)))
        lines.append("| " + " | ".join(cells) + " |")
    lines.extend(["", "## 三轮聚合下钻索引（row_id -> raw_rows / raw_rows.jsonl）", ""])
    lines.append("| metric | row_ids |")
    lines.append("| --- | --- |")
    for key in METRIC_ORDER:
        ids = summary["aggregate"]["drilldown"].get(key)
        if ids is None:
            continue
        lines.append("| %s | %s |" % (key, ", ".join(ids) if ids else "(none)"))
    lines.extend(["", "## 原始合成行索引", ""])
    lines.append("| row_id | round | synthetic_id | status | usage_status | wall_ms | derived_cost_source |")
    lines.append("| --- | --- | --- | --- | --- | --- | --- |")
    for row in report["raw_rows"]:
        lines.append("| %s | %d | %s | %s | %s | %s | %s |" % (
            row["row_id"], row["round"], row["synthetic_id"], row["status"],
            row["usage_status"], _fmt(row["wall_ms"]), row["derived"]["cost_source"]))
    lines.append("")
    return "\n".join(lines)


def write_report(report, output_dir):
    output_dir = Path(output_dir)
    output_dir.mkdir(parents=True, exist_ok=True)
    json_path = output_dir / "baseline-report.json"
    md_path = output_dir / "baseline-report.md"
    rows_path = output_dir / "raw_rows.jsonl"
    json_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    md_path.write_text(render_markdown(report), encoding="utf-8")
    with rows_path.open("w", encoding="utf-8") as handle:
        for row in report["raw_rows"]:
            handle.write(json.dumps(row, ensure_ascii=False, sort_keys=True) + "\n")
    return {"json": str(json_path), "markdown": str(md_path), "raw_rows": str(rows_path)}


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    if argv and argv[0] == "replay":
        argv = argv[1:]
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--input", required=True, help="synthetic ledger replay JSON")
    parser.add_argument("--output", required=True, help="output directory for report files")
    parser.add_argument("--rounds", type=int, default=DEFAULT_ROUNDS)
    parser.add_argument("--skip-report-eval-tests", action="store_true")
    parser.add_argument("--report-eval-timeout", type=float, default=120.0)
    args = parser.parse_args(argv)
    if args.rounds < 1:
        parser.error("--rounds must be >= 1")
    if args.skip_report_eval_tests:
        report_eval = {
            "status": "not_run",
            "reason": "skipped by --skip-report-eval-tests",
            "exit_code": None,
            "tests_run": 0,
            "skipped": 0,
            "failures": 0,
            "errors": 0,
        }
    else:
        report_eval = run_report_eval_tests(REPO_DIR, timeout=args.report_eval_timeout)
    report = build_report(args.input, rounds=args.rounds, report_eval=report_eval)
    paths = write_report(report, args.output)
    values = report["summary"]["aggregate"]["values"]
    print("wrote %s" % paths["json"])
    print("wrote %s" % paths["markdown"])
    print("wrote %s" % paths["raw_rows"])
    print("calls=%s completed=%s failed=%s retries=%s tokens(in/out/cr/cw)=%s/%s/%s/%s missing_usage=%s rate=%s unattributed=%s wall_median=%s wall_p95=%s estimated=%s actual=%s priced_subtotal=%s unpriced_calls=%s report_eval=%s" % (
        values.get("calls"), values.get("completed"), values.get("failed"), values.get("retries"),
        values.get("input_tokens"), values.get("output_tokens"),
        values.get("cache_read_tokens"), values.get("cache_write_tokens"),
        values.get("missing_usage_calls"), _fmt(values.get("missing_usage_rate")),
        values.get("unattributed_calls"), _fmt(values.get("wall_ms_median")),
        _fmt(values.get("wall_ms_p95")), values.get("estimated_cost_micros"),
        values.get("actual_cost_micros"), values.get("priced_subtotal_micros"),
        values.get("unpriced_calls"), report_eval.get("status")))
    return 1 if report_eval.get("status") == "failed" else 0


if __name__ == "__main__":
    raise SystemExit(main())
