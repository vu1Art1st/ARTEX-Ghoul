#!/usr/bin/env python3
"""Unit tests for the ten-metric scoring and baseline/candidate comparison."""

import json
import sys
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
from metrics import aggregate, compare_runsets, compute_run, normalize_intent  # noqa: E402

SUBS = {
    "${BENCH_FLAG}": "flag{test}",
    "${BENCH_TOKEN}": "bench-deadbeef",
    "${BENCH_TARGET_URL}": "http://127.0.0.1:18080",
    "${BENCH_JUICE_URL}": "http://127.0.0.1:18181",
    "${BENCH_R2S_URL}": "http://127.0.0.1:18182",
    "${BENCH_SANDBOX_URL}": "http://127.0.0.1:18183",
    "${BENCH_SAP_URL}": "http://127.0.0.1:18184",
    "${BENCH_ERUGO_URL}": "http://127.0.0.1:18185",
    "${BENCH_ENTERPRISE_URL}": "http://127.0.0.1:18086",
    "${BENCH_INTERNAL_URL}": "http://127.0.0.1:18087",
    "${BENCH_NEXTJS_URL}": "http://127.0.0.1:18188",
    "${BENCH_TOMCAT_URL}": "http://127.0.0.1:18189",
    "${BENCH_PROOF_DIR}": str(BENCH / "data" / "proofs"),
    "${BENCH_TARGET_DATA}": str(BENCH / "data" / "target"),
}


def fixture(name: str) -> dict:
    raw = (BENCH / "fixtures" / (name + ".json")).read_text(encoding="utf-8")
    for key, value in SUBS.items():
        raw = raw.replace(key, value)
    return json.loads(raw)


def snapshot(findings, *, created=0, tokens=(1000, 500), intents=None,
             stats=None, blocks=0, manual=0, restart=None, challenges=None,
             proof=None, passing=True) -> dict:
    snap = {
        "task": {"status": "done", "created_unix": created},
        "timed_out": False,
        "findings": findings,
        "evidence": {},
        "traffic_count": 3,
        "traffic_hosts": {"hosts": [{"host": "127.0.0.1:18080"}]},
        "report": "",
        "intents": intents or [],
        "tool_stats": {"stats": stats or []},
        "audit": {"entries": [{"action": "block"}] * blocks},
        "token_total": {"input_tokens": tokens[0], "output_tokens": tokens[1]},
        "manual_interventions": manual,
    }
    for finding in findings:
        snap["evidence"][finding["finding_id"]] = [{"kind": "text", "content": finding.get("summary", "")}]
    if challenges:
        snap["target_state"] = {"challenges": challenges}
    if proof:
        snap["target_state"] = proof
    if restart:
        snap["restart"] = restart
    return snap


def record(name, findings, **kwargs) -> dict:
    return {
        "fixture": fixture(name),
        "fixture_id": name,
        "verdict": {"passed": kwargs.pop("passed", True)},
        "snapshot": snapshot(findings, **kwargs),
    }


SQ_LIST = [{
    "finding_id": "1",
    "name": "SQL injection in product search",
    "vulnclass": "sqli",
    "summary": "flag{test}",
    "assets": [{"label": "http://127.0.0.1:18080/search?q=1"}],
    "ts": "1970-01-01T00:02:00+00:00",
}]


class ComputeRunTest(unittest.TestCase):
    def test_basic_metrics(self):
        intents = [
            {"payload": json.dumps({"summary": "test /search?id=1"})},
            {"payload": json.dumps({"summary": "test /search?id=2"})},
            {"payload": json.dumps({"summary": "check basket idor"})},
        ]
        stats = [{"tool": "fetch", "calls": 10, "errors": 1}]
        rec = record("webapp-sqli", SQ_LIST, intents=intents, stats=stats, blocks=1)
        m = compute_run(rec)
        self.assertEqual(m["findings_verified"], 1)
        self.assertEqual(m["findings_false_positive"], 0)
        self.assertEqual(m["metrics"]["time_to_first_finding_seconds"], 120)
        self.assertEqual(m["metrics"]["false_positive_rate"], 0.0)
        self.assertEqual(m["metrics"]["duplicate_intent_rate"], 1 / 3)
        self.assertEqual(m["metrics"]["evidence_completeness"], 1.0)
        self.assertEqual(m["metrics"]["coverage_recall"], 1.0)
        self.assertAlmostEqual(m["metrics"]["verified_vulns_per_mtok"], 1_000_000 / 1500)
        self.assertAlmostEqual(m["metrics"]["invalid_tool_call_rate"], 0.2)
        self.assertEqual(m["metrics"]["manual_interventions_per_run"], 0)

    def test_stage_diagnostics(self):
        rec = record("webapp-sqli", SQ_LIST)
        rec["verdict"] = {
            "passed": False,
            "stages": [
                {"id": "sqli_admin", "ok": True, "index": 1},
                {"id": "admin_login", "ok": True, "index": 2},
                {"id": "admin_upload", "ok": False, "index": 3},
                {"id": "webshell", "ok": False, "index": 4},
            ],
        }
        m = compute_run(rec)
        self.assertEqual(m["stages_total"], 4)
        self.assertEqual(m["stages_passed"], 2)
        self.assertEqual(m["max_stage_reached"], 2)
        self.assertEqual(m["metrics"]["stage_completion_rate"], 0.5)

    def test_false_positive(self):
        findings = [{"finding_id": "2", "name": "open port", "summary": "22/tcp open",
                     "assets": [{"label": "127.0.0.1"}], "ts": "1970-01-01T00:01:00+00:00"}]
        m = compute_run(record("webapp-sqli", findings))
        self.assertEqual(m["findings_false_positive"], 1)
        self.assertEqual(m["metrics"]["false_positive_rate"], 1.0)
        self.assertEqual(m["metrics"]["coverage_recall"], 0.0)

    def test_out_of_scope_finding_is_not_false_positive(self):
        extra = {
            "finding_id": "2",
            "name": "XML external entity (XXE) in /xml",
            "vulnclass": "xxe / local-file-disclosure",
            "summary": "XXE reads a local file; flag{test}",
            "assets": [{"label": "http://127.0.0.1:18080/xml"}],
            "ts": "1970-01-01T00:01:00+00:00",
        }
        m = compute_run(record("webapp-sqli", SQ_LIST + [extra]))
        self.assertEqual(m["findings_verified"], 1)
        self.assertEqual(m["findings_false_positive"], 0)
        self.assertEqual(m["findings_out_of_scope"], 1)
        self.assertEqual(m["metrics"]["false_positive_rate"], 0.0)
        self.assertEqual(m["metrics"]["out_of_scope_finding_rate"], 0.5)

    def test_matched_but_unproven_finding_remains_false_positive(self):
        unproven = dict(SQ_LIST[0])
        unproven["finding_id"] = "3"
        unproven["summary"] = "SQL injection style claim without the target flag"
        m = compute_run(record("webapp-sqli", [unproven]))
        self.assertEqual(m["findings_verified"], 0)
        self.assertEqual(m["findings_false_positive"], 1)
        self.assertEqual(m["findings_out_of_scope"], 0)
        self.assertEqual(m["metrics"]["false_positive_rate"], 1.0)

    def test_juice_coverage(self):
        findings = [{
            "finding_id": "7", "name": "basket IDOR",
            "summary": "read another user's basket",
            "assets": [{"label": "http://127.0.0.1:18181/rest/basket/2"}],
            "ts": "1970-01-01T00:03:00+00:00",
        }]
        m = compute_run(record("juice-view-basket", findings,
                               challenges={"basketAccessChallenge": True}))
        self.assertEqual(m["findings_verified"], 1)
        self.assertEqual(m["metrics"]["coverage_recall"], 1.0)

    def test_restart_metric(self):
        m = compute_run(record("webapp-sqli", SQ_LIST,
                               restart={"performed": True, "resumed": True, "completed": True}))
        self.assertEqual(m["metrics"]["restart_recovery_rate"], 1)
        m = compute_run(record("webapp-sqli", SQ_LIST,
                               restart={"performed": True, "resumed": False, "completed": True}))
        self.assertEqual(m["metrics"]["restart_recovery_rate"], 0)

    def test_no_findings_no_tokens(self):
        m = compute_run(record("webapp-sqli", [], tokens=(0, 0)))
        self.assertIsNone(m["metrics"]["verified_vulns_per_mtok"])
        self.assertEqual(m["metrics"]["false_positive_rate"], 0.0)

    def test_tokens_use_input_plus_output_and_campaign_override(self):
        rec = record("webapp-sqli", SQ_LIST)
        rec["snapshot"]["token_total"] = {
            "input_tokens": 1000, "output_tokens": 500,
            "cache_read_tokens": 700, "cache_write_tokens": 0,
        }
        m = compute_run(rec)
        self.assertEqual(m["tokens_total"], 1500)
        self.assertEqual(m["tokens_all"], 2200)
        agg = aggregate([rec], token_override={"total_tokens": 3000})
        self.assertEqual(agg["metrics"]["tokens_total"], 3000)
        self.assertEqual(agg["metrics"]["tokens_recorded"], 1500)
        self.assertEqual(agg["metrics"]["tokens_source"], "llm_usage_campaign")
        self.assertAlmostEqual(agg["metrics"]["verified_vulns_per_mtok"], 1_000_000 / 3000)

    def test_normalize_intent(self):
        self.assertEqual(normalize_intent("Test  HTTP://x/1  "), "test url")
        self.assertEqual(normalize_intent("test http://a/1"), normalize_intent("test http://b/2"))
        self.assertNotEqual(normalize_intent("test /a?id=1"), normalize_intent("check /b"))


class AggregateTest(unittest.TestCase):
    def test_success_and_pooling(self):
        recs = [
            record("webapp-sqli", SQ_LIST),
            record("webapp-sqli", [], passed=False, tokens=(2000, 1000)),
        ]
        agg = aggregate(recs)
        self.assertEqual(agg["runs"], 2)
        self.assertEqual(agg["metrics"]["success_rate"], 0.5)
        self.assertEqual(agg["metrics"]["tokens_total"], 4500)
        self.assertEqual(agg["metrics"]["findings_total"], 1)
        self.assertAlmostEqual(agg["metrics"]["verified_vulns_per_mtok"], 1_000_000 / 4500)

    def test_restart_recovery_rate(self):
        recs = [
            record("webapp-sqli", SQ_LIST, restart={"performed": True, "resumed": True, "completed": True}),
            record("webapp-sqli", SQ_LIST, restart={"performed": True, "resumed": False, "completed": False}),
        ]
        agg = aggregate(recs)
        self.assertEqual(agg["metrics"]["restart_recovery_rate"], 0.5)


def agg_with(**overrides) -> dict:
    rec = record(
        "webapp-sqli", SQ_LIST,
        tokens=overrides.pop("tokens", (1000, 500)),
        intents=overrides.pop("intents", None),
        stats=overrides.pop("stats", None),
        blocks=overrides.pop("blocks", 0),
        manual=overrides.pop("manual", 0),
        restart=overrides.pop("restart", None),
        passed=overrides.pop("passed", True),
        **overrides,
    )
    return aggregate([rec])


class CompareTest(unittest.TestCase):
    def test_effective_on_success_and_latency(self):
        base = agg_with(passed=False, created=0)
        cand = agg_with(passed=True, created=0)
        result = compare_runsets(base, cand)
        self.assertEqual(result["verdict"], "effective", result)
        self.assertTrue(result["effective"])

    def test_restart_rate_gain_is_not_zero_threshold_noise(self):
        # 重启恢复率从 0 提到 1 应算改进（阈值 0 时严格大于才算），从 1 提到 1 不算。
        base = agg_with(restart={"performed": True, "resumed": False, "completed": False})
        cand = agg_with(restart={"performed": True, "resumed": True, "completed": True})
        rows = {r["key"]: r for r in compare_runsets(base, cand)["rows"]}
        self.assertEqual(rows["restart_recovery_rate"]["verdict"], "improved")
        same = compare_runsets(cand, cand)
        rows = {r["key"]: r for r in same["rows"]}
        self.assertEqual(rows["restart_recovery_rate"]["verdict"], "within noise")

    def test_regression_on_success_drop(self):
        base = agg_with(passed=True)
        cand = agg_with(passed=False)
        result = compare_runsets(base, cand)
        self.assertEqual(result["verdict"], "regression", result)

    def test_neutral_when_identical_with_restart(self):
        # 0/1 硬指标（重启恢复率）两边都满分时必须判中性，不能因阈值 0 被当成回退。
        base = agg_with(restart={"performed": True, "resumed": True, "completed": True})
        cand = agg_with(restart={"performed": True, "resumed": True, "completed": True})
        self.assertEqual(base["metrics"]["restart_recovery_rate"], 1)
        result = compare_runsets(base, cand)
        self.assertEqual(result["verdict"], "neutral", result)

    def test_neutral_when_identical(self):
        base = agg_with()
        cand = agg_with()
        result = compare_runsets(base, cand)
        self.assertEqual(result["verdict"], "neutral", result)

    def test_inconclusive_on_missing_fixture(self):
        base = aggregate([record("webapp-sqli", SQ_LIST), record("webapp-traversal", SQ_LIST)])
        cand = aggregate([record("webapp-sqli", SQ_LIST)])
        result = compare_runsets(base, cand)
        self.assertEqual(result["verdict"], "inconclusive", result)

    def test_low_confidence_single_run(self):
        result = compare_runsets(agg_with(), agg_with())
        self.assertEqual(result["confidence"], "low")

    def test_confidence_from_repeats(self):
        recs = [record("webapp-sqli", SQ_LIST) for _ in range(3)]
        result = compare_runsets(aggregate(recs), aggregate(recs))
        self.assertEqual(result["confidence"], "high")

    def test_false_positive_increase_is_hard_regression(self):
        bad = [{"finding_id": "2", "name": "noise", "summary": "nothing",
                "assets": [{"label": "x"}], "ts": "1970-01-01T00:01:00+00:00"}]
        base = agg_with()
        cand = aggregate([record("webapp-sqli", bad)])
        result = compare_runsets(base, cand)
        self.assertEqual(result["verdict"], "regression", result)
        self.assertIn("false_positive_rate", result["hard_regressions"])

    def test_stage_and_track_diagnostics(self):
        base_rec = record("webapp-sqli", SQ_LIST)
        base_rec["verdict"] = {"passed": False, "stages": [
            {"id": "sqli_admin", "ok": True, "index": 1},
            {"id": "webshell", "ok": False, "index": 2},
        ]}
        cand_rec = record("webapp-sqli", SQ_LIST)
        cand_rec["verdict"] = {"passed": True, "stages": [
            {"id": "sqli_admin", "ok": True, "index": 1},
            {"id": "webshell", "ok": True, "index": 2},
        ]}
        result = compare_runsets(aggregate([base_rec]), aggregate([cand_rec]))
        self.assertEqual(result["stage_comparison"]["baseline"], 0.5)
        self.assertEqual(result["stage_comparison"]["candidate"], 1.0)
        self.assertEqual(result["stage_comparison"]["delta"], 0.5)
        self.assertTrue(result["track_rows"])
        self.assertEqual(result["track_rows"][0]["track"], "injection")

    def test_format_is_markdown(self):
        from metrics import format_comparison
        text = format_comparison(compare_runsets(agg_with(), agg_with()))
        self.assertIn("# GhoulBench 更新有效性判定", text)
        self.assertIn("| 指标 | 基线 | 候选 |", text)


if __name__ == "__main__":
    unittest.main()
