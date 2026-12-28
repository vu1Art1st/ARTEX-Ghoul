#!/usr/bin/env python3
"""Unit tests for the offline G0.7 synthetic usage replay baseline tool."""

import json
import math
import statistics
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
REPO = BENCH.parent
sys.path.insert(0, str(BENCH / "runner"))
import usage_baseline as ub  # noqa: E402

FIXTURE = BENCH / "fixtures" / "synthetic" / "usage-replay.json"
NOT_RUN = {
    "status": "not_run", "reason": "unit test", "exit_code": None,
    "tests_run": 0, "skipped": 0, "failures": 0, "errors": 0,
}


class SyntheticUsageBaselineTest(unittest.TestCase):
    def build(self, path=FIXTURE, rounds=3):
        return ub.build_report(path, rounds=rounds, report_eval=dict(NOT_RUN))

    def test_three_round_baseline_values(self):
        report = self.build()
        self.assertEqual(report["kind"], ub.REPORT_KIND)
        self.assertEqual(report["input"]["synthetic_row_count"], 9)
        self.assertEqual(report["input"]["rounds"], 3)
        self.assertEqual(len(report["raw_rows"]), 27)
        self.assertTrue(report["summary"]["consistency"]["per_round_values_identical"])
        rounds = report["summary"]["per_round"]
        self.assertEqual([item["round"] for item in rounds], [1, 2, 3])
        expected_round = {
            "calls": 9, "completed": 8, "failed": 1, "retries": 1,
            "logical_calls": 7,
            "input_tokens": 3770, "output_tokens": 590,
            "cache_read_tokens": 800, "cache_write_tokens": 120,
            "wall_ms_median": 1200, "wall_ms_p95": 3900,
            "unattributed_calls": 1, "missing_usage_calls": 1,
            "reported_calls": 6, "partial_calls": 1,
            "legacy_unknown_calls": 1,
            "currency": "USD", "cost_unit": "micros",
            "price_version": "synthetic-price-v1",
            "price_snapshot_missing": True,
            "estimated_cost_micros": 6420, "actual_cost_micros": 75,
            "priced_subtotal_micros": 6495,
            "actual_calls": 1, "estimated_calls": 6,
            "unpriced_calls": 2, "unpriced_input_tokens": 300,
            "unpriced_output_tokens": 50, "unpriced_total_tokens": 350,
            "cost_incomplete": True,
            "budget_calls": 6, "budget_estimated_cost_micros": 6340,
            "budget_actual_cost_micros": 0,
            "budget_priced_subtotal_micros": 6340,
            "budget_unpriced_calls": 1,
            "budget_unpriced_input_tokens": 300,
            "budget_unpriced_output_tokens": 50,
            "budget_unpriced_total_tokens": 350,
            "budget_cost_incomplete": True,
        }
        for item in rounds:
            for key, want in expected_round.items():
                self.assertEqual(item["values"][key], want, (item["round"], key))
            self.assertAlmostEqual(item["values"]["missing_usage_rate"], 1 / 9)
        agg = report["summary"]["aggregate"]["values"]
        for key in ("calls", "completed", "failed", "retries", "input_tokens",
                    "output_tokens", "cache_read_tokens", "cache_write_tokens",
                    "unattributed_calls", "missing_usage_calls",
                    "estimated_cost_micros", "actual_cost_micros",
                    "priced_subtotal_micros", "unpriced_calls",
                    "budget_unpriced_calls"):
            self.assertEqual(agg[key], expected_round[key] * 3, key)
        self.assertEqual(agg["wall_ms_median"], 1200)
        self.assertEqual(agg["wall_ms_p95"], 3900)
        self.assertEqual(agg["logical_calls"], 7)
        self.assertAlmostEqual(agg["missing_usage_rate"], 1 / 9)
        self.assertEqual(agg["budget_cost_incomplete"], True)
        self.assertEqual(agg["cost_incomplete"], True)

    def test_every_summary_value_drills_down_to_synthetic_rows(self):
        report = self.build()
        rows_by_id = {row["row_id"]: row for row in report["raw_rows"]}
        self.assertEqual(len(rows_by_id), 27)
        summaries = list(report["summary"]["per_round"]) + [report["summary"]["aggregate"]]
        count_keys = [
            "calls", "completed", "failed", "retries", "logical_calls",
            "unattributed_calls", "missing_usage_calls", "reported_calls",
            "partial_calls", "legacy_unknown_calls", "budget_calls",
            "unpriced_calls", "budget_unpriced_calls", "actual_calls",
            "estimated_calls", "budget_actual_calls", "budget_estimated_calls",
            "missing_usage_calls",
        ]
        for summary in summaries:
            values, drill = summary["values"], summary["drilldown"]
            self.assertEqual(set(values), set(drill))
            for key, ids in drill.items():
                self.assertIsInstance(ids, list, key)
                for row_id in ids:
                    self.assertIn(row_id, rows_by_id, (key, row_id))
            for key in count_keys:
                self.assertEqual(values[key], len(drill[key]), key)
            for key, field in (
                ("input_tokens", "input_tokens"),
                ("output_tokens", "output_tokens"),
                ("cache_read_tokens", "cache_read"),
                ("cache_write_tokens", "cache_write"),
            ):
                self.assertEqual(
                    values[key],
                    sum(rows_by_id[row_id][field] for row_id in drill[key]),
                    key,
                )
            for key, field in (
                ("unpriced_input_tokens", "input_tokens"),
                ("unpriced_output_tokens", "output_tokens"),
                ("unpriced_cache_read_tokens", "cache_read"),
                ("unpriced_cache_write_tokens", "cache_write"),
                ("budget_unpriced_input_tokens", "input_tokens"),
                ("budget_unpriced_output_tokens", "output_tokens"),
            ):
                self.assertEqual(
                    values[key],
                    sum(rows_by_id[row_id][field] for row_id in drill[key]),
                    key,
                )
            self.assertEqual(
                values["unpriced_total_tokens"],
                sum(rows_by_id[row_id]["input_tokens"] + rows_by_id[row_id]["output_tokens"]
                    for row_id in drill["unpriced_total_tokens"]),
            )
            self.assertEqual(
                values["actual_cost_micros"],
                sum(rows_by_id[row_id]["derived"]["cost_micros"] or 0
                    for row_id in drill["actual_cost_micros"]),
            )
            self.assertEqual(
                values["estimated_cost_micros"],
                sum(rows_by_id[row_id]["derived"]["cost_micros"] or 0
                    for row_id in drill["estimated_cost_micros"]),
            )
            self.assertEqual(
                values["priced_subtotal_micros"],
                sum(rows_by_id[row_id]["derived"]["cost_micros"] or 0
                    for row_id in drill["priced_subtotal_micros"]),
            )
            self.assertEqual(
                values["budget_estimated_cost_micros"],
                sum(rows_by_id[row_id]["derived"]["cost_micros"] or 0
                    for row_id in drill["budget_estimated_cost_micros"]),
            )
            wall_ids = drill["wall_ms_median"]
            self.assertEqual(wall_ids, drill["wall_ms_p95"])
            wall_values = [rows_by_id[row_id]["wall_ms"] for row_id in wall_ids]
            self.assertEqual(values["wall_ms_median"], statistics.median(wall_values))
            ordered = sorted(wall_values)
            self.assertEqual(
                values["wall_ms_p95"],
                ordered[max(int(math.ceil(0.95 * len(ordered))), 1) - 1],
            )
            self.assertEqual(
                values["missing_usage_rate"],
                values["missing_usage_calls"] / values["calls"],
            )
            self.assertEqual(drill["missing_usage_rate"], drill["missing_usage_calls"])
            self.assertEqual(values["cost_incomplete"],
                             bool(values["unpriced_calls"] or values["missing_usage_calls"]))
            self.assertEqual(values["budget_cost_incomplete"],
                             bool(values["budget_unpriced_calls"] or values["budget_missing_usage_calls"]))
            if values["price_snapshot_missing"]:
                self.assertTrue(drill["price_snapshot_missing"])
                for row_id in drill["price_snapshot_missing"]:
                    self.assertTrue(rows_by_id[row_id]["derived"]["price_snapshot_missing"])
            else:
                self.assertEqual(drill["price_snapshot_missing"], [])

    def test_rounds_are_deterministic_and_carry_report_eval_status(self):
        first = self.build()
        second = self.build()
        self.assertEqual(first["summary"], second["summary"])
        self.assertEqual(first["raw_rows"], second["raw_rows"])
        self.assertEqual(first["report_eval"]["status"], "not_run")
        self.assertEqual(first["raw_rows"][0]["round"], 1)
        self.assertEqual(first["raw_rows"][9]["round"], 2)
        self.assertEqual(first["raw_rows"][9]["synthetic_id"], "syn-001")
        self.assertEqual(first["raw_rows"][0]["derived"]["cost_source"], "estimated")
        sources = {row["synthetic_id"]: row["derived"]["cost_source"] for row in first["raw_rows"][:9]}
        self.assertEqual(sources["syn-004"], "actual")
        self.assertEqual(sources["syn-005"], "unpriced")
        self.assertEqual(sources["syn-006"], "unpriced")
        reasons = {row["synthetic_id"]: row["derived"]["unattributed_reasons"]
                   for row in first["raw_rows"][:9]}
        self.assertEqual(sorted(reasons["syn-008"]),
                         ["missing_logical_call_id", "missing_role_and_worker", "missing_task_id"])
        self.assertEqual(reasons["syn-007"], [])

    def test_mixed_currency_does_not_sum_money_and_prices_subtotal(self):
        payload = {
            "schema_version": 1,
            "kind": ub.INPUT_KIND,
            "label": "synthetic edge case",
            "profiles": [
                {"name": "usd", "price_input_per_m": 2, "price_output_per_m": 4,
                 "price_cache_read_per_m": 1, "price_cache_write_per_m": 3,
                 "price_currency": "USD", "price_version": "usd-v1"},
            ],
            "rows": [
                {"synthetic_id": "u1", "task_id": "t1", "logical_call_id": "l1",
                 "role": "worker", "worker": "worker", "profile_name": "usd",
                 "status": "ok", "usage_status": "reported", "input_tokens": 100,
                 "output_tokens": 10, "cache_read": 30, "cache_write": 10, "wall_ms": 10},
                {"synthetic_id": "e1", "task_id": "t2", "logical_call_id": "l2",
                 "role": "pentest", "worker": "pentest", "status": "ok",
                 "usage_status": "reported", "input_tokens": 10, "output_tokens": 0,
                 "cache_read": 0, "cache_write": 0, "wall_ms": 20,
                 "price_snapshot": {"input_per_m": 1, "output_per_m": 2,
                                    "cache_read_per_m": 0.5, "cache_write_per_m": 1,
                                    "currency": "EUR", "version": "eur-v1"}},
                {"synthetic_id": "m1", "task_id": "t1", "logical_call_id": "l3",
                 "role": "worker", "worker": "worker", "profile_name": "usd",
                 "status": "ok", "usage_status": "missing", "input_tokens": 0,
                 "output_tokens": 0, "cache_read": 0, "cache_write": 0, "wall_ms": 30},
                {"synthetic_id": "a1", "task_id": "t3", "logical_call_id": "l4",
                 "role": "custom", "worker": "custom", "status": "ok",
                 "usage_status": "reported", "input_tokens": 5, "output_tokens": 1,
                 "cache_read": 0, "cache_write": 0, "wall_ms": 40,
                 "actual_cost_micros": 50},
            ],
        }
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "edge.json"
            path.write_text(json.dumps(payload), encoding="utf-8")
            report = self.build(path=path, rounds=1)
        summary = report["summary"]["aggregate"]
        values = summary["values"]
        self.assertTrue(values["mixed_currency"])
        self.assertEqual(values["currency"], "MIXED")
        self.assertEqual(values["estimated_cost_micros"], 0)
        self.assertEqual(values["actual_cost_micros"], 0)
        self.assertEqual(values["priced_subtotal_micros"], 0)
        self.assertTrue(values["cost_incomplete"])
        self.assertTrue(values["budget_cost_incomplete"])
        self.assertEqual(values["calls"], 4)
        self.assertEqual(values["unpriced_calls"], 1)
        self.assertEqual(values["budget_unpriced_calls"], 1)
        self.assertEqual(values["missing_usage_calls"], 1)
        buckets = {b["currency"]: b["values"] for b in summary["by_currency"]}
        self.assertEqual(sorted(buckets), ["EUR", "USD"])
        self.assertEqual(buckets["EUR"]["estimated_cost_micros"], 10)
        self.assertEqual(buckets["EUR"]["budget_calls"], 0)
        self.assertEqual(buckets["EUR"]["calls"], 1)
        self.assertEqual(buckets["USD"]["estimated_cost_micros"], 220)
        self.assertEqual(buckets["USD"]["actual_cost_micros"], 50)
        self.assertEqual(buckets["USD"]["priced_subtotal_micros"], 270)
        self.assertEqual(buckets["USD"]["budget_estimated_cost_micros"], 220)
        self.assertEqual(buckets["USD"]["budget_unpriced_calls"], 1)
        self.assertEqual(buckets["USD"]["missing_usage_calls"], 1)
        self.assertEqual(values["price_version"], "mixed")
        self.assertEqual(buckets["USD"]["price_version"], "usd-v1")
        self.assertEqual(buckets["USD"]["price_snapshot_missing"], True)

    def test_input_validation_rejects_bad_synthetic_replay(self):
        base = json.loads(FIXTURE.read_text(encoding="utf-8"))
        cases = []
        wrong_kind = json.loads(json.dumps(base))
        wrong_kind["kind"] = "production-ledger-dump"
        cases.append(wrong_kind)
        bad_status = json.loads(json.dumps(base))
        bad_status["rows"][0]["status"] = "maybe"
        cases.append(bad_status)
        duplicate = json.loads(json.dumps(base))
        duplicate["rows"][1]["synthetic_id"] = duplicate["rows"][0]["synthetic_id"]
        cases.append(duplicate)
        with tempfile.TemporaryDirectory() as tmp:
            for index, case in enumerate(cases):
                path = Path(tmp) / ("bad-%d.json" % index)
                path.write_text(json.dumps(case), encoding="utf-8")
                with self.assertRaises(ValueError):
                    ub.build_report(path, rounds=3, report_eval=dict(NOT_RUN))

    def test_unittest_summary_parser(self):
        passed = ub.parse_unittest_summary("Ran 18 tests in 0.123s\n\nOK\n", 0)
        self.assertEqual(passed["status"], "passed")
        self.assertEqual(passed["tests_run"], 18)
        self.assertEqual(passed["exit_code"], 0)
        skipped = ub.parse_unittest_summary("Ran 2 tests in 0.1s\n\nOK (skipped=1)\n", 0)
        self.assertEqual(skipped["status"], "passed")
        self.assertEqual(skipped["skipped"], 1)
        failed = ub.parse_unittest_summary(
            "Ran 4 tests in 0.1s\n\nFAILED (failures=1, errors=2, skipped=1)\n", 1)
        self.assertEqual(failed["status"], "failed")
        self.assertEqual(failed["failures"], 1)
        self.assertEqual(failed["errors"], 2)
        self.assertEqual(failed["skipped"], 1)

    def test_report_eval_offline_suite_status_is_attached(self):
        status = ub.run_report_eval_tests(REPO)
        self.assertEqual(status["status"], "passed", status)
        self.assertEqual(status["exit_code"], 0)
        self.assertGreaterEqual(status["tests_run"], 18)
        self.assertEqual(status["failures"], 0)
        self.assertEqual(status["errors"], 0)
        self.assertTrue(status["offline"])
        self.assertIn("tools/report-eval", status["command"])

    def test_cli_writes_json_markdown_and_raw_rows(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "report"
            proc = subprocess.run(
                [sys.executable, str(BENCH / "runner" / "usage_baseline.py"), "replay",
                 "--input", str(FIXTURE), "--output", str(out), "--rounds", "3",
                 "--skip-report-eval-tests"],
                capture_output=True, text=True, cwd=str(REPO),
            )
            self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
            report = json.loads((out / "baseline-report.json").read_text(encoding="utf-8"))
            self.assertEqual(report["report_eval"]["status"], "not_run")
            self.assertEqual(report["summary"]["aggregate"]["values"]["calls"], 27)
            raw_lines = (out / "raw_rows.jsonl").read_text(encoding="utf-8").strip().splitlines()
            self.assertEqual(len(raw_lines), 27)
            markdown = (out / "baseline-report.md").read_text(encoding="utf-8")
            self.assertIn("G0.7", markdown)
            self.assertIn("tools/report-eval", markdown)
            self.assertIn("missing_usage_rate", markdown)
            self.assertIn("wall_ms_p95", markdown)
            self.assertIn("r1-syn-001", markdown)
            self.assertIn("不能宣称是真实模型基线", markdown)


if __name__ == "__main__":
    unittest.main()
