#!/usr/bin/env python3
"""Unit tests for the G1.6 source-version fidelity observer."""

import contextlib
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import source_fidelity  # noqa: E402


def _manifest_entry(report, source_id, version):
    for item in report["manifest"]:
        if item["source_id"] == source_id and item["version"] == version:
            return item
    raise AssertionError("manifest entry %s@%s not found" % (source_id, version))


class SourceFidelitySyntheticTest(unittest.TestCase):
    def setUp(self):
        self.samples = source_fidelity.synthetic_bundles()

    def test_manifest_links_versions_coverage_and_broken_reference(self):
        report = source_fidelity.observe_bundle(
            self.samples["stale_summary_and_broken_reference"]
        )
        self.assertEqual(
            report["source_key_format"],
            "source_id+version+field_path+content_sha256",
        )
        self.assertEqual(report["current_versions"], {"A": "v2"})

        a1 = _manifest_entry(report, "A", "v1")
        a2 = _manifest_entry(report, "A", "v2")
        b1 = _manifest_entry(report, "B", "v1")
        c1 = _manifest_entry(report, "C", "v1")
        self.assertFalse(a1["is_current"])
        self.assertTrue(a2["is_current"])
        self.assertEqual(a2["kind"], "original")

        # Summary B records exactly which version it derived from and which
        # member ids it covers (db/digest.go covers edges / coldgraph blocks).
        self.assertEqual(b1["kind"], "summary")
        self.assertEqual(b1["references_versions"], ["A@v1"])
        self.assertEqual(len(b1["derived_from"]), 1)
        ref = b1["derived_from"][0]
        self.assertTrue(ref["resolved"])
        self.assertTrue(ref["stale_current_version"])
        self.assertEqual(ref["version"], "v1")
        self.assertEqual(
            ref["content_sha256"],
            _manifest_entry(report, "A", "v1")["content_sha256"],
        )
        self.assertEqual(b1["covers_members"], ["member-101", "member-102"])
        self.assertEqual(
            report["coverage_edges"]["B@v1|auth.endpoint"],
            ["member-101", "member-102"],
        )
        self.assertTrue(b1["stale_reference"])
        self.assertFalse(b1["is_current"])

        # Broken/disconnected C stays explicit, never silently dropped.
        self.assertTrue(c1["stale_reference"])
        self.assertFalse(c1["is_current"])
        self.assertEqual(len(c1["unresolved_references"]), 1)
        self.assertFalse(c1["derived_from"][0]["resolved"])
        self.assertEqual(c1["references_versions"], ["A@v999"])

        # Current A v2 exists in the manifest and preserves its fields/conditions.
        self.assertEqual(
            a2["conditions"],
            {"platform": "synthetic-portal", "version": "1.2"},
        )
        requirement = report["required_fields"][0]
        self.assertTrue(requirement["current_origin_found"])
        self.assertEqual(requirement["current_version"], "v2")
        self.assertEqual(
            requirement["current_content_sha256"], a2["content_sha256"]
        )

    def test_stale_summary_cannot_impersonate_current_original(self):
        report = source_fidelity.observe_bundle(
            self.samples["stale_summary_and_broken_reference"]
        )
        self.assertEqual(report["first_delivery_rate"], 0.0)
        self.assertEqual(report["cumulative_delivery_rate"], 0.0)
        self.assertEqual(report["final_delivery_rate"], 0.0)
        self.assertIs(report["required_fields"][0]["first_presented"], False)
        self.assertIs(report["required_fields"][0]["ever_presented"], False)
        self.assertIs(report["required_fields"][0]["final_presented"], False)
        # Summary B and broken reference C are visible but not counted current.
        self.assertEqual(
            report["required_fields"][0]["delivered_snapshot_ids"], []
        )
        # Both archive phases agree that stale entries are not current values.
        self.assertEqual(
            report["archive_phases"]["before_archive"]["cumulative_delivery_rate"],
            0.0,
        )
        self.assertEqual(
            report["archive_phases"]["after_archive"]["cumulative_delivery_rate"],
            0.0,
        )

    def test_condition_stripped_summary_cannot_raise_delivery_rate(self):
        conditioned = source_fidelity.observe_bundle(
            self.samples["conditioned_summary"]
        )
        stripped = source_fidelity.observe_bundle(
            self.samples["stripped_condition_summary"]
        )
        self.assertEqual(conditioned["first_delivery_rate"], 1.0)
        self.assertEqual(conditioned["cumulative_delivery_rate"], 1.0)
        self.assertEqual(conditioned["final_delivery_rate"], 1.0)
        self.assertEqual(stripped["first_delivery_rate"], 0.0)
        self.assertEqual(stripped["cumulative_delivery_rate"], 0.0)
        self.assertEqual(stripped["final_delivery_rate"], 0.0)
        self.assertLessEqual(
            stripped["final_delivery_rate"],
            conditioned["final_delivery_rate"],
        )
        # The stripped summary still keeps its reference in the manifest, but
        # missing platform/version conditions prevent effective delivery.
        stripped_entry = _manifest_entry(stripped, "B_stripped", "v1")
        self.assertEqual(stripped_entry["conditions"], {})
        self.assertEqual(stripped_entry["references_versions"], ["A@v2"])
        self.assertTrue(stripped_entry["is_current"])
        self.assertEqual(
            stripped["required_fields"][0]["delivered_snapshot_ids"], []
        )

    def test_short_medium_long_history_archive_reconciliation(self):
        short = source_fidelity.observe_bundle(self.samples["history_short"])
        medium = source_fidelity.observe_bundle(self.samples["history_medium"])
        long = source_fidelity.observe_bundle(self.samples["history_long"])

        # Required fields survive archive phases and rates are reproducible.
        for report in (short, medium, long):
            self.assertTrue(report["required_fields"][0]["current_origin_found"])
            self.assertEqual(
                report["archive_phases"]["before_archive"]["snapshot_count"],
                3 if report is long else (2 if report is medium else 1),
            )
            self.assertEqual(
                report["archive_phases"]["after_archive"]["snapshot_count"],
                3 if report is long else (2 if report is medium else 1),
            )
        self.assertEqual(short["first_delivery_rate"], 1.0)
        self.assertEqual(short["cumulative_delivery_rate"], 1.0)
        self.assertEqual(short["final_delivery_rate"], 1.0)
        self.assertEqual(medium["first_delivery_rate"], 1.0)
        self.assertEqual(medium["cumulative_delivery_rate"], 1.0)
        self.assertEqual(medium["final_delivery_rate"], 1.0)
        # Long history drops the current field from the final snapshot (stale
        # summary only) so cumulative stays 1 while final becomes 0.
        self.assertEqual(long["first_delivery_rate"], 1.0)
        self.assertEqual(long["cumulative_delivery_rate"], 1.0)
        self.assertEqual(long["final_delivery_rate"], 0.0)
        self.assertEqual(
            long["archive_phases"]["before_archive"]["final_delivery_rate"], 1.0
        )
        self.assertEqual(
            long["archive_phases"]["after_archive"]["final_delivery_rate"], 0.0
        )
        self.assertEqual(
            long["archive_phases"]["after_archive"]["first_delivery_rate"], 1.0
        )

        # Duplicate tokens are split cached/uncached and never inflate delivery.
        self.assertEqual(medium["duplicate_occurrences"], 3)
        self.assertEqual(medium["duplicate_tokens_total"], 210)
        self.assertEqual(medium["duplicate_cached_tokens"], 100)
        self.assertEqual(medium["duplicate_uncached_tokens"], 110)
        self.assertEqual(medium["duplicate_bytes"], 136)
        self.assertEqual(medium["readback_count"], 1)
        self.assertEqual(
            medium["duplicate_tokens_total"],
            medium["duplicate_cached_tokens"] + medium["duplicate_uncached_tokens"],
        )
        self.assertEqual(long["duplicate_tokens_total"], 100)
        self.assertEqual(long["duplicate_cached_tokens"], 70)
        self.assertEqual(long["duplicate_uncached_tokens"], 30)
        self.assertEqual(long["readback_count"], 2)
        self.assertEqual(short["duplicate_tokens_total"], 0)
        self.assertEqual(short["readback_count"], 0)
        self.assertTrue(medium["bytes_always_reported"])
        self.assertGreater(medium["duplicate_bytes"], 0)

    def test_bytes_reported_when_tokenizer_missing(self):
        content = "SYNTH_SHARED_SOURCE_FOR_BYTE_COUNTING_" * 4
        source = source_fidelity._source(
            "A", "v1", "field", content, "original",
            conditions={"platform": "synthetic"},
        )
        bundle = {
            "sources": [source],
            "current_versions": {"A": "v1"},
            "required_fields": [{
                "source_id": "A", "field_path": "field",
                "conditions": {"platform": "synthetic"},
            }],
            "snapshots": [{
                "snapshot_id": "before", "turn": 1, "phase": source_fidelity.PHASE_BEFORE,
                "entries": [
                    {
                        "source_id": "A", "version": "v1", "field_path": "field",
                        "content": content,
                    },
                    {
                        "source_id": "A", "version": "v1", "field_path": "field",
                        "content": content,
                    },
                ],
            }],
        }
        report = source_fidelity.observe_bundle(bundle)
        self.assertFalse(report["tokenizer_provided"])
        self.assertFalse(report["token_count_known"])
        self.assertEqual(report["estimated_token_entries"], 2)
        self.assertEqual(report["duplicate_occurrences"], 1)
        self.assertEqual(report["duplicate_tokens_total"], len(content) // 4)
        self.assertEqual(
            report["duplicate_bytes"], len(content.encode("utf-8"))
        )
        self.assertTrue(report["bytes_always_reported"])
        self.assertEqual(report["final_delivery_rate"], 1.0)

    def test_archive_phase_and_input_validation(self):
        # Missing phase derives from archived bool and keeps pre/post separate.
        base = self.samples["stale_summary_and_broken_reference"]
        copied = json.loads(json.dumps(base))
        copied["snapshots"][0].pop("phase")
        copied["snapshots"][0]["archived"] = False
        copied["snapshots"][1].pop("phase")
        copied["snapshots"][1]["archived"] = True
        report = source_fidelity.observe_bundle(copied)
        self.assertEqual(
            report["archive_phases"]["before_archive"]["snapshot_count"], 1
        )
        self.assertEqual(
            report["archive_phases"]["after_archive"]["snapshot_count"], 1
        )

        # Current version derivation works when current_versions is omitted.
        sources = [source_fidelity._source("A", "v1", "f", "one", "original")]
        manifest = source_fidelity.build_manifest(sources)
        self.assertEqual(manifest["current_versions"], {"A": "v1"})

        # Hash mismatch and duplicate keys are rejected, not guessed.
        bad = json.loads(json.dumps(sources))
        bad[0]["content_sha256"] = "0" * 64
        with self.assertRaises(ValueError):
            source_fidelity.build_manifest(bad)
        with self.assertRaises(ValueError):
            source_fidelity.build_manifest([sources[0], dict(sources[0])])

    def test_cli_demo_and_input_not_rewritten(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "demo.json"
            self.assertEqual(
                source_fidelity.main(["--demo", "--out", str(out)]), 0
            )
            text = out.read_text(encoding="utf-8")
            report = json.loads(text)
            self.assertEqual(
                report["observer"],
                "source_version_fidelity_archive_reconcile",
            )
            self.assertEqual(report["samples"]["history_long"]["final_delivery_rate"], 0.0)
            for sample in report["samples"].values():
                self.assertFalse(sample["raw_content_persisted"])
            self.assertNotIn("SYNTH_ORIGINAL_A_V2_AUTH_ENDPOINT", text)

            bundle_path = Path(tmp) / "bundle.json"
            bundle_text = json.dumps(
                self.samples["stale_summary_and_broken_reference"]
            )
            bundle_path.write_text(bundle_text, encoding="utf-8")
            out2 = Path(tmp) / "report.json"
            self.assertEqual(
                source_fidelity.main(
                    ["--input", str(bundle_path), "--out", str(out2)]
                ),
                0,
            )
            # The observer never rewrites raw input material.
            self.assertEqual(bundle_path.read_text(encoding="utf-8"), bundle_text)
            single = json.loads(out2.read_text(encoding="utf-8"))
            self.assertEqual(single["final_delivery_rate"], 0.0)

            bad_path = Path(tmp) / "bad.json"
            bad_path.write_text("{not json", encoding="utf-8")
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(
                    source_fidelity.main(["--input", str(bad_path)]), 2
                )


if __name__ == "__main__":
    unittest.main()
