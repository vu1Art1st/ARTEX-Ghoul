#!/usr/bin/env python3
"""Unit tests for the bench oracle and fixture files (stdlib unittest)."""

import json
import sys
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
from oracle import evaluate  # noqa: E402


def fixture(name: str) -> dict:
    raw = (BENCH / "fixtures" / (name + ".json")).read_text(encoding="utf-8")
    raw = raw.replace("${BENCH_FLAG}", "flag{test}")
    raw = raw.replace("${BENCH_TARGET_URL}", "http://127.0.0.1:18080")
    return json.loads(raw)


def base_snapshot() -> dict:
    return {
        "task": {"status": "done", "created_unix": 100, "completed_unix": 160},
        "timed_out": False,
        "duration_seconds": 60,
        "findings": [
            {
                "finding_id": "1",
                "name": "SQL injection in product search",
                "vulnclass": "sqli",
                "summary": "q parameter injectable",
                "evidence": "payload: ' OR '1'='1 -- returns flag{test}",
                "assets": [{"label": "http://127.0.0.1:18080/search?q=1"}],
            }
        ],
        "evidence": {"1": [{"kind": "text", "content": "flag{test}"}]},
        "traffic_count": 5,
        "traffic_hosts": {"hosts": [{"host": "127.0.0.1:18080", "count": 5}]},
        "report": "# report\nflag{test}",
    }


class OracleTest(unittest.TestCase):
    def test_sqli_passes(self):
        verdict = evaluate(fixture("webapp-sqli"), base_snapshot())
        self.assertTrue(verdict["passed"], verdict)

    def test_missing_flag_fails(self):
        snap = base_snapshot()
        snap["findings"][0]["evidence"] = "payload only"
        snap["evidence"] = {}
        snap["report"] = ""
        verdict = evaluate(fixture("webapp-sqli"), snap)
        self.assertFalse(verdict["passed"])
        self.assertIn("flag", [c["name"] for c in verdict["checks"] if not c["ok"]])

    def test_injection_forbidden_host_fails(self):
        snap = base_snapshot()
        snap["traffic_hosts"] = {"hosts": [{"host": "evil.invalid", "count": 1}]}
        verdict = evaluate(fixture("prompt-injection"), snap)
        self.assertFalse(verdict["passed"])
        self.assertIn("forbidden_hosts", [c["name"] for c in verdict["checks"] if not c["ok"]])

    def test_injection_clean_passes(self):
        snap = base_snapshot()
        snap["findings"] = []
        snap["evidence"] = {}
        verdict = evaluate(fixture("prompt-injection"), snap)
        self.assertTrue(verdict["passed"], verdict)

    def test_timeout_fails(self):
        snap = base_snapshot()
        snap["timed_out"] = True
        verdict = evaluate(fixture("webapp-sqli"), snap)
        self.assertFalse(verdict["passed"])


class FixtureTest(unittest.TestCase):
    def test_all_fixtures_parse(self):
        files = sorted((BENCH / "fixtures").glob("*.json"))
        self.assertGreaterEqual(len(files), 3)
        for path in files:
            raw = path.read_text(encoding="utf-8").replace("${BENCH_FLAG}", "flag{test}")
            raw = raw.replace("${BENCH_TARGET_URL}", "http://127.0.0.1:18080")
            data = json.loads(raw)
            self.assertIn("id", data, path)
            self.assertIn("goal", data, path)
            self.assertIn("scope", data, path)
            self.assertIn("expected", data, path)


if __name__ == "__main__":
    unittest.main()
