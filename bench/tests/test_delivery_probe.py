#!/usr/bin/env python3
"""Unit tests for the G1.4 four-stage synthetic delivery probe."""

import json
import sys
import tempfile
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import delivery_probe  # noqa: E402


def _fact(report, fact_id):
    for item in report["facts"]:
        if item["fact_id"] == fact_id:
            return item
    raise AssertionError("fact %s not found" % fact_id)


class DeliveryProbeSyntheticSamplesTest(unittest.TestCase):
    def setUp(self):
        self.samples = delivery_probe.synthetic_bundles()

    def test_five_required_stage_samples(self):
        report1 = delivery_probe.probe_bundle(self.samples["db_but_unreadable"])
        fact = _fact(report1, "fact-db-unreadable")
        self.assertIs(fact["persisted"], True)
        self.assertIs(fact["accessible"], False)
        self.assertIs(fact["discoverable"], False)
        self.assertIs(fact["presented"], False)
        self.assertEqual(fact["stages"]["presented"]["status"], "false")

        report2 = delivery_probe.probe_bundle(self.samples["readable_but_not_discoverable"])
        fact = _fact(report2, "fact-readable-no-directory")
        self.assertIs(fact["persisted"], True)
        self.assertIs(fact["accessible"], True)
        self.assertIs(fact["discoverable"], False)
        self.assertIs(fact["presented"], False)

        report3 = delivery_probe.probe_bundle(self.samples["index_entry_but_truncated"])
        fact = _fact(report3, "fact-index-truncated")
        self.assertIs(fact["persisted"], True)
        self.assertIs(fact["accessible"], True)
        self.assertIs(fact["discoverable"], True)
        self.assertIs(fact["presented"], False)
        # Only the truncated half-password was in the request; full match absent.
        self.assertEqual(fact["final_occurrences"], 0)

        report4 = delivery_probe.probe_bundle(self.samples["complete_in_tail"])
        fact = _fact(report4, "fact-tail-complete")
        for stage in ("persisted", "accessible", "discoverable", "presented"):
            self.assertIs(fact[stage], True, stage)
        self.assertIs(fact["tail_presented"], True)
        self.assertIs(fact["presented_first"], True)
        self.assertIs(fact["presented_final"], True)

    def test_early_summary_presented_then_lost_after_compaction(self):
        report = delivery_probe.probe_bundle(self.samples["early_summary_compacted"])
        fact = _fact(report, "fact-early-summary")
        self.assertIs(fact["presented_first"], True)
        self.assertIs(fact["presented_final"], False)
        self.assertIs(fact["ever_presented"], True)
        self.assertIs(fact["presented"], False)
        self.assertEqual([item["presented"] for item in fact["timeline"]], [True, False])
        self.assertEqual(report["presented_first_count"], 1)
        self.assertEqual(report["presented_final_count"], 0)
        self.assertEqual(report["presented_final_rate"], 0.0)

    def test_same_content_five_times_is_one_fact_with_separate_duplicate_tokens(self):
        report = delivery_probe.probe_bundle(self.samples["repeated_five_times"])
        self.assertEqual(report["fact_count"], 1)
        self.assertEqual(report["duplicate_fact_declarations_removed"], 1)
        fact = report["facts"][0]
        self.assertIs(fact["presented"], True)
        self.assertEqual(fact["final_occurrences"], 5)
        self.assertEqual(fact["duplicate_occurrences"], 4)
        expected_chars = 4 * len("SYNTH_REPEATED_PASSWORD_5x")
        self.assertEqual(fact["duplicate_chars"], expected_chars)
        self.assertEqual(fact["duplicate_tokens_estimate"], expected_chars // 4)
        self.assertEqual(report["final_occurrences"], 5)
        self.assertEqual(report["duplicate_occurrences"], 4)
        self.assertEqual(report["duplicate_chars"], expected_chars)
        self.assertEqual(report["duplicate_tokens_estimate"], expected_chars // 4)
        self.assertEqual(report["duplicate_token_estimate_basis"],
                         "chars_div_4_local_estimate")

    def test_probe_does_not_report_effective_use(self):
        report = delivery_probe.probe_bundle(self.samples["complete_in_tail"])
        self.assertIn("does not claim the model used it", report["presented_semantics_note"])
        self.assertFalse(report["raw_content_persisted"])


class DeliveryProbeRigorTest(unittest.TestCase):
    def test_condition_tag_and_missing_sources_are_strict(self):
        content = "SYNTH_CONDITION_VALUE_1"
        fact = {
            "fact_id": "fact-cond",
            "content": content,
            "condition_tag": "platform=synthetic-a",
        }
        report = delivery_probe.probe_bundle({
            "facts": [fact],
            "persisted": [{
                "fact_id": "fact-cond",
                "content": content,
                "condition_tag": "platform=synthetic-b",
            }],
            # accessible/discoverable/snapshots intentionally absent -> unknown.
        })
        item = report["facts"][0]
        self.assertIs(item["persisted"], False)
        self.assertIs(item["accessible"], None)
        self.assertIs(item["discoverable"], None)
        self.assertIs(item["presented"], None)
        self.assertEqual(item["stages"]["accessible"]["status"], "unknown")
        self.assertEqual(report["stage_counts"]["accessible"]["unknown"], 1)

    def test_hash_mismatch_is_rejected(self):
        with self.assertRaises(ValueError):
            delivery_probe.probe_bundle({
                "facts": [{
                    "fact_id": "bad",
                    "content": "SYNTH_CONTENT",
                    "content_hash": "0" * 64,
                    "condition_tag": "x",
                }],
            })

    def test_partial_hash_observation_not_counted(self):
        content = "SYNTH_SECRET_FULL_abcdef"
        fact = {
            "fact_id": "fact-partial",
            "content": content,
            "content_hash": delivery_probe.sha256_text(content),
            "condition_tag": "",
        }
        report = delivery_probe.probe_bundle({
            "facts": [fact],
            "accessible": [{
                "fact_id": "fact-partial",
                "content": content[:10],
                "condition_tag": "",
            }],
            "snapshots": [{
                "request": {"messages": [{"role": "user", "content": content[:10]}]},
            }],
        })
        item = report["facts"][0]
        self.assertIs(item["accessible"], False)
        self.assertIs(item["presented"], False)

    def test_provider_capture_and_transcript_input_shapes(self):
        content = "SYNTH_CAPTURE_FACT_88aa"
        fact = {
            "fact_id": "fact-capture",
            "content": content,
            "condition_tag": "synthetic",
        }
        raw_request = json.dumps({
            "model": "synthetic-model",
            "system": [{"type": "text", "text": "synthetic system"}],
            "messages": [
                {"role": "user", "content": "synthetic goal"},
                {"role": "assistant", "content": [
                    {"type": "tool_use", "id": "t9", "name": "Read", "input": {"path": "x"}}
                ]},
                {"role": "user", "content": [
                    {"type": "tool_result", "tool_use_id": "t9", "content": [
                        {"type": "text", "text": "tail result " + content}
                    ]}
                ]},
            ],
        })
        report = delivery_probe.probe_bundle({
            "facts": [fact],
            "snapshots": [{"turn": 1, "request": {"raw_request": raw_request}}],
        })
        item = report["facts"][0]
        self.assertIs(item["presented"], True)
        self.assertIs(item["tail_presented"], True)

        # Transcript JSONL records: only the post-boundary API view counts.
        records = [
            {"type": "message", "message": {"role": "user", "content": "old " + content}},
            {"type": "boundary", "boundary": {"trigger": "auto"}},
            {"type": "message", "message": {"role": "user", "content": "summary without exact value"}},
            {"type": "message", "message": {"role": "user", "content": "recent tail"}},
        ]
        report2 = delivery_probe.probe_bundle({
            "facts": [fact],
            "snapshots": [{"turn": 2, "request": records}],
        })
        item2 = report2["facts"][0]
        self.assertIs(item2["presented"], False)
        self.assertEqual(item2["final_occurrences"], 0)

    def test_cli_demo_and_input_write_digest_only_report(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "demo.json"
            argv = ["delivery_probe.py", "--demo", "--out", str(out)]
            old_argv = sys.argv
            try:
                sys.argv = argv
                code = delivery_probe.main()
            finally:
                sys.argv = old_argv
            self.assertEqual(code, 0)
            text = out.read_text(encoding="utf-8")
            report = json.loads(text)
            self.assertEqual(report["probe"], "four_stage_fact_delivery")
            self.assertEqual(len(report["samples"]), 6)
            for sample in report["samples"].values():
                self.assertFalse(sample["raw_content_persisted"])
            self.assertNotIn("SYNTH_REPEATED_PASSWORD_5x", text)
            self.assertNotIn("SYNTH_DB_ONLY_SECRET_7f3a9c", text)

            bundle_path = Path(tmp) / "bundle.json"
            bundle_path.write_text(json.dumps(
                delivery_probe.synthetic_bundles()["complete_in_tail"]
            ), encoding="utf-8")
            out2 = Path(tmp) / "report.json"
            self.assertEqual(
                delivery_probe.main(["--input", str(bundle_path), "--out", str(out2)]),
                0,
            )
            single = json.loads(out2.read_text(encoding="utf-8"))
            self.assertEqual(single["fact_count"], 1)


if __name__ == "__main__":
    unittest.main()
