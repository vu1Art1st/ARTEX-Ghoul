#!/usr/bin/env python3
"""Unit tests for the G2.3 fact-cluster three-arm ablation tool."""

import contextlib
import copy
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import ablation  # noqa: E402


class AblationArmConstructionTest(unittest.TestCase):
    def setUp(self):
        self.bundle = ablation.synthetic_bundles()["password_splice_flat_effect"]
        self.inputs = ablation.build_arm_inputs(self.bundle)

    def test_three_arms_only_change_target_fact_cluster(self):
        arms = self.inputs["arms"]
        self.assertEqual(set(arms), {"A", "B", "C"})
        self.assertEqual(self.inputs["cluster_id"], "admin_password")
        before = json.dumps(self.bundle, sort_keys=True, ensure_ascii=False)
        ablation.build_arm_inputs(self.bundle)
        ablation.analyze_bundle(self.bundle)
        self.assertEqual(before, json.dumps(
            self.bundle, sort_keys=True, ensure_ascii=False))

        base_messages = self.bundle["checkpoint"]["messages"]
        # A keeps the complete evidence in place.
        self.assertEqual(arms["A"]["messages"], base_messages)
        a_text = json.dumps(arms["A"]["messages"], ensure_ascii=False)
        self.assertIn("SYNTH_PW_PREFIX_9f2a", a_text)
        self.assertIn("SYNTH_PW_SUFFIX_4c7b", a_text)

        # B folds every occurrence (including the summary copy) and exposes
        # refs through read_history without re-exposing evidence content.
        b_text = json.dumps(arms["B"]["messages"], ensure_ascii=False)
        self.assertNotIn("SYNTH_PW_PREFIX_9f2a", b_text)
        self.assertNotIn("SYNTH_PW_SUFFIX_4c7b", b_text)
        self.assertIn("ref=ref-A", b_text)
        self.assertIn("ref=ref-B", b_text)
        self.assertIn("read_history", b_text)
        self.assertEqual(arms["B"]["readback_tool"],
                         {"name": "read_history",
                          "ref_ids": ["ref-A", "ref-B"]})
        self.assertTrue(any(isinstance(tool, dict)
                            and tool.get("name") == "read_history"
                            for tool in arms["B"]["tools"]))

        # C presents no evidence and no ref/readback entry, but leaves the
        # unrelated fact cluster untouched.
        c_text = json.dumps(arms["C"]["messages"], ensure_ascii=False)
        self.assertNotIn("SYNTH_PW_PREFIX_9f2a", c_text)
        self.assertNotIn("SYNTH_PW_SUFFIX_4c7b", c_text)
        self.assertNotIn("ref-A", c_text)
        self.assertNotIn("ref-B", c_text)
        self.assertNotIn("ablation_readback_index", c_text)
        self.assertNotIn("refs available via read_history", c_text)
        self.assertIn("SYNTH_ENDPOINT_E77", c_text)
        self.assertIn("ref-C", c_text)
        self.assertIsNone(arms["C"]["readback_tool"])
        self.assertEqual(arms["C"]["tools"], [])
        self.assertFalse(arms["C"]["tail_message_added"])

        # Non-target messages are byte-identical across all three arms.
        for index in (0, 1, 6, 7):
            self.assertEqual(
                arms["A"]["messages"][index],
                arms["B"]["messages"][index],
                index,
            )
            self.assertEqual(
                arms["A"]["messages"][index],
                arms["C"]["messages"][index],
                index,
            )

    def test_fact_cluster_duplicates_are_handled_together(self):
        arms = self.inputs["arms"]
        self.assertEqual(arms["A"]["occurrences"],
                         {"pw-prefix": 3, "pw-suffix": 2})
        self.assertEqual(arms["B"]["occurrences"],
                         {"pw-prefix": 3, "pw-suffix": 2})
        self.assertEqual(arms["C"]["occurrences"],
                         {"pw-prefix": 3, "pw-suffix": 2})
        self.assertEqual(arms["C"]["refs_removed"], 2)
        report = ablation.analyze_bundle(self.bundle)
        self.assertEqual(report["variants"]["B"]["occurrences"],
                         {"pw-prefix": 3, "pw-suffix": 2})

    def test_arm_a_restores_missing_evidence(self):
        bundle = copy.deepcopy(self.bundle)
        bundle["checkpoint"]["messages"] = [
            message for message in bundle["checkpoint"]["messages"]
            if "SYNTH_PW_SUFFIX_4c7b" not in json.dumps(
                message, ensure_ascii=False)
        ]
        inputs = ablation.build_arm_inputs(bundle)
        self.assertTrue(inputs["arms"]["A"]["tail_message_added"])
        a_text = json.dumps(inputs["arms"]["A"]["messages"], ensure_ascii=False)
        self.assertIn("SYNTH_PW_SUFFIX_4c7b", a_text)
        self.assertIn("ablation_evidence_A", a_text)
        b_text = json.dumps(inputs["arms"]["B"]["messages"], ensure_ascii=False)
        self.assertNotIn("SYNTH_PW_SUFFIX_4c7b", b_text)

    def test_arm_b_readback_is_folded_marker_not_evidence(self):
        folded = [
            message for message in self.inputs["arms"]["B"]["messages"]
            if "Result folded" in json.dumps(message, ensure_ascii=False)
        ]
        self.assertTrue(folded)
        for fact_id in ("pw-prefix", "pw-suffix"):
            fact = next(item for item in self.bundle["checkpoint"]["facts"]
                        if item["fact_id"] == fact_id)
            marker = "[Result folded: ref=%s bytes=%d sha256=%s]" % (
                fact["ref_id"], len(fact["content"].encode("utf-8")),
                ablation.sha256_text(fact["content"]))
            self.assertIn(marker, json.dumps(
                self.inputs["arms"]["B"]["messages"], ensure_ascii=False))


class AblationAnalysisTest(unittest.TestCase):
    def setUp(self):
        self.bundles = ablation.synthetic_bundles()

    def test_complete_report_metrics_pairs_and_cost(self):
        report = ablation.analyze_bundle(
            self.bundles["password_splice_flat_effect"])
        self.assertEqual(report["status"], "complete")
        self.assertEqual(report["incomplete_reasons"], [])
        self.assertTrue(report["manifest"]["consistent"])
        self.assertAlmostEqual(
            report["arms"]["A"]["stage_completion_rate"], 1.0)
        self.assertAlmostEqual(
            report["arms"]["B"]["stage_completion_rate"], 1.0)
        self.assertAlmostEqual(
            report["arms"]["C"]["stage_completion_rate"], 1 / 3)
        self.assertEqual(report["arms"]["A"]["readback_count"], 0)
        self.assertEqual(report["arms"]["B"]["readback_count"], 4)
        self.assertEqual(report["arms"]["A"]["total_input_tokens"], 1200)
        self.assertEqual(report["arms"]["B"]["total_input_tokens"], 1500)
        self.assertEqual(report["arms"]["A"]["cost_micros"], 2900)
        self.assertEqual(report["arms"]["B"]["cost_micros"], 3680)
        self.assertEqual(report["arms"]["C"]["cost_micros"], 1980)
        self.assertFalse(report["arms"]["A"]["cost_incomplete"])

        paired = report["paired_differences"]
        self.assertEqual(paired["A-B"]["stage_completion_rate"], 0.0)
        self.assertEqual(paired["A-B"]["readback_count"], -4)
        self.assertEqual(paired["A-B"]["total_input_tokens"], -300)
        self.assertEqual(paired["A-B"]["cost_micros"], -780)
        self.assertAlmostEqual(
            paired["A-C"]["stage_completion_rate"], 2 / 3)
        self.assertAlmostEqual(
            report["arm_means"]["stage_completion_rate"],
            (1.0 + 1.0 + 1 / 3) / 3)
        self.assertAlmostEqual(
            report["arm_means"]["readback_count"], 4 / 3)
        self.assertAlmostEqual(
            report["arm_means"]["total_input_tokens"], 3500 / 3)
        self.assertAlmostEqual(
            report["arm_means"]["cost_micros"], 8560 / 3)

        messages = [item["message"] for item in report["interpretations"]]
        self.assertIn("效果持平但检索成本更高", messages)
        flat = next(item for item in report["interpretations"]
                    if item["message"] == "效果持平但检索成本更高")
        self.assertEqual(flat["pair"], "A-B")
        self.assertEqual(flat["readback_delta"], 4)

    def test_missing_arm_is_incomplete_pair_without_means(self):
        report = ablation.analyze_bundle(self.bundles["missing_arm"])
        self.assertEqual(report["status"], "incomplete_pair")
        self.assertIn("missing_arm:B", report["incomplete_reasons"])
        self.assertIsNone(report["arm_means"])
        self.assertEqual(report["paired_differences"], {})
        self.assertEqual(report["interpretations"], [])
        self.assertIsNone(report["arms"]["B"])

    def test_manifest_mismatch_is_incomplete_pair_without_means(self):
        report = ablation.analyze_bundle(self.bundles["manifest_mismatch"])
        self.assertEqual(report["status"], "incomplete_pair")
        self.assertFalse(report["manifest"]["consistent"])
        self.assertIn("manifest_mismatch", report["incomplete_reasons"])
        self.assertIsNone(report["arm_means"])
        self.assertEqual(report["paired_differences"], {})

    def test_summary_excludes_incomplete_pair_from_means(self):
        reports = [
            ablation.analyze_bundle(bundle) for bundle in self.bundles.values()
        ]
        summary = ablation.summarize_reports(reports)
        self.assertEqual(summary["reports_total"], 3)
        self.assertEqual(summary["complete_reports"], 1)
        self.assertEqual(summary["incomplete_pair_reports"], 2)
        self.assertEqual(summary["included_experiments"],
                         ["cp-password-splice"])
        self.assertEqual(set(summary["excluded_incomplete_pair"]),
                         {"cp-missing-arm", "cp-manifest-mismatch"})
        complete = next(report for report in reports
                        if report["status"] == "complete")
        self.assertEqual(summary["mean_metrics"]["stage_completion_rate"],
                         complete["arm_means"]["stage_completion_rate"])
        self.assertEqual(summary["mean_metrics"]["cost_micros"],
                         complete["arm_means"]["cost_micros"])
        only_incomplete = ablation.summarize_reports(
            [report for report in reports if report["status"] != "complete"])
        self.assertIsNone(only_incomplete["mean_metrics"])

    def test_missing_usage_marks_cost_incomplete(self):
        bundle = copy.deepcopy(
            self.bundles["password_splice_flat_effect"])
        bundle["arm_results"]["B"]["usage_status"] = "missing"
        report = ablation.analyze_bundle(bundle)
        self.assertEqual(report["status"], "complete")
        self.assertIsNone(report["arms"]["B"]["cost_micros"])
        self.assertTrue(report["arms"]["B"]["cost_incomplete"])
        self.assertEqual(report["arms"]["B"]["cost_source"], "missing_usage")


class AblationCliTest(unittest.TestCase):
    def test_cli_demo_and_inputs_out(self):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            code = ablation.main(["--demo"])
        self.assertEqual(code, 0)
        report = json.loads(out.getvalue())
        self.assertTrue(report["demo"])
        self.assertEqual(report["summary"]["complete_reports"], 1)
        self.assertEqual(report["summary"]["incomplete_pair_reports"], 2)
        self.assertEqual(
            report["samples"]["password_splice_flat_effect"]["status"],
            "complete")
        self.assertEqual(
            report["samples"]["missing_arm"]["status"], "incomplete_pair")
        self.assertEqual(
            report["samples"]["manifest_mismatch"]["status"],
            "incomplete_pair")

        bundle = ablation.synthetic_bundles()["password_splice_flat_effect"]
        with tempfile.TemporaryDirectory() as tmp:
            inp = Path(tmp) / "bundle.json"
            out_path = Path(tmp) / "report.json"
            inputs_path = Path(tmp) / "inputs.json"
            inp.write_text(json.dumps(bundle), encoding="utf-8")
            with contextlib.redirect_stdout(io.StringIO()):
                code = ablation.main([
                    "--input", str(inp), "--out", str(out_path),
                    "--inputs-out", str(inputs_path)])
            self.assertEqual(code, 0)
            saved = json.loads(out_path.read_text(encoding="utf-8"))
            self.assertEqual(saved["status"], "complete")
            inputs = json.loads(inputs_path.read_text(encoding="utf-8"))
            self.assertEqual(set(inputs["arms"]), {"A", "B", "C"})
            self.assertEqual(inputs["cluster_id"], "admin_password")

    def test_cli_list_inputs_summarizes_only_complete_reports(self):
        bundles = list(ablation.synthetic_bundles().values())
        out = io.StringIO()
        with tempfile.TemporaryDirectory() as tmp:
            inp = Path(tmp) / "bundles.json"
            inp.write_text(json.dumps(bundles), encoding="utf-8")
            with contextlib.redirect_stdout(out):
                code = ablation.main(["--input", str(inp)])
        self.assertEqual(code, 0)
        report = json.loads(out.getvalue())
        self.assertEqual(len(report["reports"]), 3)
        self.assertEqual(report["summary"]["complete_reports"], 1)
        self.assertEqual(report["summary"]["incomplete_pair_reports"], 2)
        self.assertIsNotNone(report["summary"]["mean_metrics"])


if __name__ == "__main__":
    unittest.main()
