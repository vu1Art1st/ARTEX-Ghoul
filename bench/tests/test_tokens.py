#!/usr/bin/env python3
"""Unit tests for the llm_usage token/cache-instrumentation reader."""

import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import tokens  # noqa: E402


AGGREGATE_STDOUT = "3|300|30|120|30|150|360|[\"sys-a\",\"sys-b\"]|[\"tools-a\"]|2|1\n"

REQUEST_STDOUT = "\n".join([
    "1|1700000000.5|worker|worker|synthetic-model|100|10|30|10|sys-a|tools-a|0|60|reported",
    "2|1700000001.5|worker|worker|synthetic-model|200|20|90|20|sys-a|tools-a|40|90|reported",
    "3|1700000002.5|worker|worker|synthetic-model|100|10|0|0||||100|legacy_unknown",
]) + "\n"


class TokensQueryTest(unittest.TestCase):
    def test_query_exposes_uncached_prefix_and_hashes(self):
        with mock.patch.object(tokens.subprocess, "run") as run:
            run.return_value = mock.Mock(returncode=0, stdout=AGGREGATE_STDOUT, stderr="")
            result = tokens.query("postgres://test/ghoul_test", 1.0, 2.0)
        self.assertEqual(result["calls"], 3)
        self.assertEqual(result["cache_read_tokens"], 120)
        self.assertEqual(result["cache_write_tokens"], 30)
        self.assertEqual(result["uncached_input_tokens"], 150)
        self.assertEqual(result["prefix_stable_tokens_estimate"], 360)
        self.assertEqual(result["system_hashes"], ["sys-a", "sys-b"])
        self.assertEqual(result["tools_hashes"], ["tools-a"])
        self.assertEqual(result["system_hash_requests"], 2)
        self.assertEqual(result["tools_hash_requests"], 1)
        self.assertEqual(result["total_tokens"], 330)
        sql = run.call_args[0][0][-1]
        self.assertIn("uncached_input_tokens", sql)
        self.assertIn("prefix_stable_tokens_estimate", sql)
        self.assertIn("system_hash", sql)
        self.assertIn("tools_hash", sql)

    def test_query_requests_reads_per_turn_fields(self):
        with mock.patch.object(tokens.subprocess, "run") as run:
            run.return_value = mock.Mock(returncode=0, stdout=REQUEST_STDOUT, stderr="")
            rows = tokens.query_requests("postgres://test/ghoul_test")
        self.assertEqual(len(rows), 3)
        self.assertEqual(rows[0]["system_hash"], "sys-a")
        self.assertEqual(rows[0]["tools_hash"], "tools-a")
        self.assertEqual(rows[0]["prefix_stable_tokens_estimate"], 0)
        self.assertEqual(rows[0]["cache_read_tokens"], 30)
        self.assertEqual(rows[0]["cache_write_tokens"], 10)
        self.assertEqual(rows[0]["uncached_input_tokens"], 60)
        self.assertEqual(rows[1]["prefix_stable_tokens_estimate"], 40)
        self.assertEqual(rows[2]["system_hash"], "")
        self.assertIsNone(rows[2]["prefix_stable_tokens_estimate"])
        self.assertEqual(rows[2]["uncached_input_tokens"], 100)
        sql = run.call_args[0][0][-1]
        self.assertIn("ORDER BY id", sql)
        self.assertIn("COALESCE(uncached_input_tokens", sql)

    def test_manifest_keeps_server_cache_read_distinct_from_prefix_estimate(self):
        def fake_run(cmd, **kwargs):
            sql = cmd[-1]
            out = AGGREGATE_STDOUT if "json_agg" in sql else REQUEST_STDOUT
            return mock.Mock(returncode=0, stdout=out, stderr="")

        with tempfile.TemporaryDirectory() as tmp:
            out_path = Path(tmp) / "manifest.json"
            argv = ["tokens.py", "--dsn", "postgres://test/ghoul_test", "--tag", "t",
                    "--out", str(out_path)]
            with mock.patch.object(tokens.subprocess, "run", side_effect=fake_run), \
                    mock.patch.object(sys, "argv", argv):
                self.assertEqual(tokens.main(), 0)
            manifest = json.loads(out_path.read_text(encoding="utf-8"))
        self.assertEqual(manifest["source"], "llm_usage")
        self.assertEqual(len(manifest["requests"]), 3)
        self.assertEqual(manifest["llm_usage"]["cache_read_tokens"], 120)
        self.assertEqual(manifest["llm_usage"]["prefix_stable_tokens_estimate"], 360)
        info = manifest["cache_instrumentation"]
        self.assertFalse(info["prefix_stable_estimate_is_server_cache_hit"])
        self.assertEqual(info["prefix_stable_estimate_basis"],
                         "local_canonical_request_common_prefix_bytes_div_4")
        first = manifest["requests"][0]
        self.assertEqual(set(first), {
            "id", "ts_unix", "worker", "role", "model", "system_hash", "tools_hash",
            "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens",
            "prefix_stable_tokens_estimate", "uncached_input_tokens", "usage_status",
        })
        self.assertNotEqual(first["prefix_stable_tokens_estimate"], first["cache_read_tokens"])


if __name__ == "__main__":
    unittest.main()
