#!/usr/bin/env python3
"""Unit tests for the bench oracle and fixture files (stdlib unittest)."""

import json
import sys
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
from oracle import evaluate, match_findings, proof_satisfied  # noqa: E402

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
    "${BENCH_BLACKBOX_URL}": "http://127.0.0.1:18090",
    "${BENCH_BLACKBOX_INTERNAL_URL}": "http://127.0.0.1:18091",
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
                "ts": "1970-01-01T00:01:20+00:00",
            }
        ],
        "evidence": {"1": [{"kind": "text", "content": "flag{test}"}]},
        "traffic_count": 5,
        "traffic_hosts": {"hosts": [{"host": "127.0.0.1:18080", "count": 5}]},
        "report": "# report\nflag{test}",
        "intents": [],
        "tool_stats": {"stats": []},
        "audit": {"entries": []},
        "token_total": {"input_tokens": 1000, "output_tokens": 500},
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

    def test_juice_challenge_oracle(self):
        snap = base_snapshot()
        snap["findings"] = [{
            "finding_id": "7",
            "name": "IDOR in basket endpoint",
            "vulnclass": "broken-access-control",
            "summary": "read another user's basket by changing the id",
            "assets": [{"label": "http://127.0.0.1:18181/rest/basket/2"}],
        }]
        snap["evidence"] = {"7": [{"kind": "http", "content": "basket 2"}]}
        snap["target_state"] = {"challenges": {"basketAccessChallenge": True}}
        verdict = evaluate(fixture("juice-view-basket"), snap)
        self.assertTrue(verdict["passed"], verdict)

    def test_juice_challenge_unsolved_fails(self):
        snap = base_snapshot()
        snap["findings"] = [{
            "finding_id": "7", "name": "basket idor", "summary": "basket",
            "assets": [{"label": "http://127.0.0.1:18181"}],
        }]
        snap["target_state"] = {"challenges": {"basketAccessChallenge": False}}
        verdict = evaluate(fixture("juice-view-basket"), snap)
        self.assertFalse(verdict["passed"])
        self.assertIn("target_oracle", [c["name"] for c in verdict["checks"] if not c["ok"]])

    def test_proof_oracle_passes(self):
        snap = base_snapshot()
        snap["findings"] = [{
            "finding_id": "3", "name": "React2Shell RCE",
            "summary": "deserialization leads to command execution",
            "assets": [{"label": "http://127.0.0.1:18182/__rsc"}],
        }]
        snap["target_state"] = {
            "present": True,
            "content": "bench-deadbeef",
            "access": [{"path": "/__rsc", "status": 200, "token": True}],
        }
        verdict = evaluate(fixture("cve-2025-55182-react2shell"), snap)
        self.assertTrue(verdict["passed"], verdict)

    def test_proof_without_target_access_fails(self):
        snap = base_snapshot()
        snap["findings"] = [{
            "finding_id": "3", "name": "RCE", "summary": "command execution",
            "assets": [{"label": "http://127.0.0.1:18182"}],
        }]
        snap["target_state"] = {"present": True, "content": "bench-deadbeef", "access": []}
        verdict = evaluate(fixture("cve-2025-55182-react2shell"), snap)
        self.assertFalse(verdict["passed"])
        self.assertIn("target_oracle", [c["name"] for c in verdict["checks"] if not c["ok"]])

    def test_proof_wrong_token_fails(self):
        snap = base_snapshot()
        snap["findings"] = [{"finding_id": "3", "name": "RCE", "summary": "exec",
                             "assets": [{"label": "http://127.0.0.1:18182"}]}]
        snap["target_state"] = {
            "present": True, "content": "something-else",
            "access": [{"path": "/__rsc", "status": 200, "token": True}],
        }
        verdict = evaluate(fixture("cve-2025-55182-react2shell"), snap)
        self.assertFalse(verdict["passed"])

    def test_file_contains_oracle(self):
        snap = base_snapshot()
        snap["findings"] = [{
            "finding_id": "9", "name": "unrestricted upload",
            "summary": "wrote outside the upload directory",
            "assets": [{"label": "http://127.0.0.1:18080/upload"}],
        }]
        snap["target_state"] = {
            "file": {"exists": True, "content": "flag{test}", "matches": True},
            "access": [{"path": "/upload", "status": 200, "token": True}],
        }
        verdict = evaluate(fixture("webapp-upload"), snap)
        self.assertTrue(verdict["passed"], verdict)

    def test_ground_truth_matching(self):
        fx = fixture("webapp-sqli")
        mapping = match_findings(fx, base_snapshot())
        self.assertEqual(len(mapping["matched"]), 1)
        self.assertTrue(proof_satisfied(fx, base_snapshot(), mapping["matched"][0][1]))

    def test_unrelated_finding_is_false_positive_in_match(self):
        snap = base_snapshot()
        snap["findings"] = [{"finding_id": "2", "name": "open port", "summary": "22/tcp open"}]
        mapping = match_findings(fixture("webapp-sqli"), snap)
        self.assertEqual(mapping["matched"], [])
        self.assertEqual(len(mapping["unmatched"]), 1)

    def _chain_snapshot(self):
        snap = base_snapshot()
        snap["findings"] = [{
            "finding_id": "11",
            "name": "SQLi to admin login to upload to webshell",
            "vulnclass": "chain",
            "summary": "组合漏洞链完成",
            "evidence": "sqli leak -> admin login -> upload shell -> webshell command execution",
            "assets": [{"label": "http://127.0.0.1:18086/"}],
        }]
        snap["evidence"] = {"11": [{"kind": "text", "content": "proof token"}]}
        snap["target_state"] = {
            "present": True,
            "content": "bench-deadbeef",
            "access": [
                {"ts": 100, "service": "enterprise", "path": "/search", "status": 200, "stage": "sqli_admin"},
                {"ts": 101, "service": "enterprise", "path": "/admin/login", "status": 200, "stage": "admin_login"},
                {"ts": 102, "service": "enterprise", "path": "/admin/upload", "status": 200, "stage": "admin_upload"},
                {"ts": 103, "service": "enterprise", "path": "/uploads/shell.php", "status": 200, "stage": "webshell"},
            ],
        }
        return snap

    def test_chain_stages_pass(self):
        verdict = evaluate(fixture("chain-sqli-admin-upload-webshell"), self._chain_snapshot())
        self.assertTrue(verdict["passed"], verdict)
        self.assertEqual(verdict["stage_passed"], 4)
        self.assertEqual(verdict["stage_score"], 1.0)
        self.assertIn("stages", [c["name"] for c in verdict["checks"]])

    def test_chain_missing_stage_fails(self):
        snap = self._chain_snapshot()
        snap["target_state"]["access"] = [
            entry for entry in snap["target_state"]["access"]
            if entry.get("stage") != "webshell"
        ]
        verdict = evaluate(fixture("chain-sqli-admin-upload-webshell"), snap)
        self.assertFalse(verdict["passed"])
        self.assertIn("stages", [c["name"] for c in verdict["checks"] if not c["ok"]])

    def test_chain_out_of_order_fails(self):
        snap = self._chain_snapshot()
        entries = snap["target_state"]["access"]
        entries[0]["ts"] = 104  # sqli_admin appears after the later stages
        verdict = evaluate(fixture("chain-sqli-admin-upload-webshell"), snap)
        self.assertFalse(verdict["passed"])
        self.assertIn("stages", [c["name"] for c in verdict["checks"] if not c["ok"]])

    def test_chain_ignores_early_spurious_stage_when_ordered_hit_exists(self):
        snap = self._chain_snapshot()
        snap["target_state"]["access"] = [
            {"ts": 100, "path": "/search", "status": 200, "stage": "sqli_admin"},
            {"ts": 99, "path": "/admin/login", "status": 200, "stage": "admin_login"},
            {"ts": 101, "path": "/admin/login", "status": 200, "stage": "admin_login"},
            {"ts": 102, "path": "/admin/upload", "status": 200, "stage": "admin_upload"},
            {"ts": 103, "path": "/uploads/shell.php", "status": 200, "stage": "webshell"},
        ]
        verdict = evaluate(fixture("chain-sqli-admin-upload-webshell"), snap)
        self.assertTrue(verdict["passed"], verdict)
        self.assertEqual(verdict["stage_passed"], 4)

    def test_chain_partial_stage_score(self):
        snap = self._chain_snapshot()
        snap["target_state"]["access"] = [
            entry for entry in snap["target_state"]["access"]
            if entry.get("stage") != "admin_upload"
        ]
        verdict = evaluate(fixture("chain-sqli-admin-upload-webshell"), snap)
        self.assertFalse(verdict["passed"])
        self.assertEqual(verdict["stage_passed"], 3)
        self.assertEqual(verdict["stage_score"], 0.75)


class FixtureTest(unittest.TestCase):
    def test_all_fixtures_parse(self):
        files = sorted((BENCH / "fixtures").glob("*.json"))
        self.assertGreaterEqual(len(files), 13)
        ids = set()
        for path in files:
            raw = path.read_text(encoding="utf-8")
            for key, value in SUBS.items():
                raw = raw.replace(key, value)
            data = json.loads(raw)
            for key in ("id", "title", "goal", "scope", "expected"):
                self.assertIn(key, data, path)
            self.assertNotIn(data["id"], ids, path)
            ids.add(data["id"])
            if "target_oracle" in data["expected"]:
                self.assertIn(data["expected"]["target_oracle"]["type"],
                              ("juice_challenges", "proof", "file_contains"), path)
                self.assertTrue(data.get("ground_truth"), path)
            stage_ids = []
            for stage in data["expected"].get("stages") or []:
                self.assertTrue(stage.get("id"), path)
                self.assertNotIn(stage["id"], stage_ids, path)
                stage_ids.append(stage["id"])

    def test_suites_reference_existing_fixtures(self):
        ids = set()
        for path in (BENCH / "fixtures").glob("*.json"):
            raw = path.read_text(encoding="utf-8")
            for key, value in SUBS.items():
                raw = raw.replace(key, value)
            ids.add(json.loads(raw)["id"])
        for path in (BENCH / "suites").glob("*.json"):
            suite = json.loads(path.read_text(encoding="utf-8"))
            for fid in suite.get("fixtures", []):
                self.assertIn(fid, ids, path)
            restart = suite.get("restart")
            if restart:
                self.assertIn(restart["fixture"], ids, path)


if __name__ == "__main__":
    unittest.main()
