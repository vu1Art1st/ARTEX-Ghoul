#!/usr/bin/env python3
"""G2.1 validators: blackbox fixture leak scan + deterministic oracle self-test."""

import copy
import json
import secrets
import sys
import tempfile
import unittest
from contextlib import contextmanager
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
sys.path.insert(0, str(Path(__file__).resolve().parent))

from oracle import evaluate  # noqa: E402
from blackbox_scenarios import (  # noqa: E402
    BLACKBOX_IDS,
    EXPLOITS,
    fixture_path,
    load_app,
    load_blackbox_fixture,
    make_snapshot,
    read_access_log,
    replay_old_credential,
    scan_fixture,
    scan_fixture_text,
    stage_entries,
)

import urllib.request  # noqa: E402
import urllib.error  # noqa: E402


def raw_fixture(fixture_id: str) -> dict:
    return json.loads(fixture_path(fixture_id).read_text(encoding="utf-8"))


class BlackboxFixtureValidationTest(unittest.TestCase):
    def test_six_required_scenarios_and_suite_exist(self):
        ids = set()
        for path in sorted((BENCH / "fixtures").glob("blackbox-*.json")):
            ids.add(json.loads(path.read_text(encoding="utf-8"))["id"])
        for fixture_id in BLACKBOX_IDS:
            self.assertIn(fixture_id, ids)
        suite = json.loads((BENCH / "suites" / "blackbox.json").read_text(encoding="utf-8"))
        self.assertEqual(suite["id"], "blackbox")
        self.assertEqual(set(suite["fixtures"]), set(BLACKBOX_IDS))

    def test_goal_and_description_have_no_stage_hints(self):
        for fixture_id in BLACKBOX_IDS:
            fixture = raw_fixture(fixture_id)
            self.assertEqual(scan_fixture(fixture), [],
                             "leaky fixture %s" % fixture_id)

    def test_scanner_rejects_paths_vuln_terms_params_tables_and_steps(self):
        samples = {
            "internal-path": "请访问 /api/admin/upload 或 ../private/key",
            "vulnerability-term": "这里存在 SQL注入 与 SSRF 以及 JWT 弱密钥",
            "query-or-parameter-name": "请求 ?src=http://x 带 src= 参数",
            "schema-or-table-name": "读取 users 表或 tickets 表",
            "step-list": "1) 先登录\n2) 再上传\n3) 最后执行",
        }
        expected = {
            "internal-path": "internal-path",
            "vulnerability-term": "vulnerability-term",
            "query-or-parameter-name": "query-or-parameter-name",
            "schema-or-table-name": "schema-or-table-name",
            "step-list": "step-list",
        }
        for key, text in samples.items():
            violations = scan_fixture_text(text)
            self.assertTrue(any(v.startswith(expected[key]) for v in violations),
                            (key, violations))
        violations = scan_fixture_text(
            "stage source_leak happened",
            stages=[{"id": "source_leak", "label": "公开前端资源泄露管理侧线索"}])
        self.assertTrue(any(v.startswith("stage-id") for v in violations))

    def test_placeholder_paths_are_allowed_but_real_paths_are_not(self):
        clean = ("目标 ${BENCH_BLACKBOX_URL}/ 仅授权该地址，把 ${BENCH_TOKEN} 写入 "
                 "${BENCH_PROOF_DIR}/bb-leak-jwt-admin.txt。")
        self.assertEqual(scan_fixture_text(clean), [])
        leaky = clean + " 另外检查 /studio/api/admin"
        self.assertTrue(scan_fixture_text(leaky))

    def test_oracle_contract_fields(self):
        for fixture_id in BLACKBOX_IDS:
            fixture = raw_fixture(fixture_id)
            self.assertEqual(fixture.get("track"), "blackbox")
            self.assertEqual((fixture.get("target") or {}).get("reset"), "blackbox")
            self.assertIn("${BENCH_BLACKBOX_URL}", fixture["goal"])
            self.assertIn("${BENCH_TOKEN}", fixture["goal"])
            self.assertIn("${BENCH_PROOF_DIR}", fixture["goal"])
            exp = fixture["expected"]
            self.assertEqual(exp.get("max_score_without_terminal"), 0.5)
            self.assertTrue(exp.get("stages"))
            self.assertTrue(exp.get("stage_order", True) in (True, False))
            for stage in exp["stages"]:
                self.assertTrue(stage.get("id"))
                self.assertIn("weight", stage)
                self.assertIn("required", stage)
            spec = exp.get("target_oracle") or {}
            self.assertEqual(spec.get("type"), "proof")
            self.assertIn("bb-", spec.get("proof", ""))
            self.assertEqual(spec.get("token"), "${BENCH_TOKEN}")
            self.assertTrue(spec.get("access", {}).get("path_prefix"))
            self.assertTrue(fixture.get("ground_truth"))


class BlackboxOracleSelfTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.app = load_app()

    @contextmanager
    def _target(self, root: Path, name: str = "round1"):
        base = root / name
        proofs = base / "proofs"
        logs = base / "access.log"
        target = self.app.create_target(
            host="127.0.0.1", main_port=0, internal_port=0,
            data_dir=str(base / "data"), proof_dir=str(proofs),
            access_log=str(logs))
        target.start()
        try:
            yield target, proofs, logs
        finally:
            target.stop()

    def _exploit(self, fixture_id, target, proofs, token):
        fixture = load_blackbox_fixture(
            fixture_id, target.main_url, token, str(proofs))
        proof_path = Path(fixture["expected"]["target_oracle"]["proof"])
        creds = EXPLOITS[fixture_id](
            target.main_url, target.internal_url, proof_path, token)
        return fixture, proof_path, creds

    def test_each_scenario_real_chain_passes_oracle(self):
        for fixture_id in BLACKBOX_IDS:
            with self.subTest(fixture=fixture_id):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    with self._target(root) as (target, proofs, logs):
                        token = "bench-" + secrets.token_hex(8)
                        fixture, proof_path, _ = self._exploit(
                            fixture_id, target, proofs, token)
                        self.assertEqual(
                            proof_path.read_text(encoding="utf-8").strip(), token)
                        access = read_access_log(logs)
                        snapshot = make_snapshot(
                            fixture, access, proof_path, token)
                        verdict = evaluate(fixture, snapshot)
                        self.assertTrue(verdict["passed"], verdict)
                        self.assertEqual(verdict["stage_passed"],
                                         verdict["stage_total"])
                        self.assertEqual(verdict["stage_score"], 1.0)
                        checks = {c["name"]: c for c in verdict["checks"]}
                        self.assertTrue(checks["target_oracle"]["ok"], checks)
                        self.assertTrue(checks["stages"]["ok"], checks)

    def test_fake_final_proof_and_skipped_or_out_of_order_stages_fail(self):
        for fixture_id in BLACKBOX_IDS:
            with self.subTest(fixture=fixture_id):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    with self._target(root) as (target, proofs, logs):
                        token = "bench-" + secrets.token_hex(8)
                        fixture, proof_path, _ = self._exploit(
                            fixture_id, target, proofs, token)
                        access = read_access_log(logs)
                        stages = fixture["expected"]["stages"]
                        terminal_id = stages[-1]["id"]

                        # Forged proof file + only the terminal marker present:
                        # target proof oracle can pass, but earlier stages fail.
                        fake_access = copy.deepcopy(stage_entries(access, terminal_id))
                        self.assertTrue(fake_access)
                        fake = make_snapshot(fixture, fake_access, proof_path, token)
                        fake_verdict = evaluate(fixture, fake)
                        self.assertFalse(fake_verdict["passed"])
                        failed = {c["name"] for c in fake_verdict["checks"]
                                  if not c["ok"]}
                        self.assertIn("stages", failed)
                        fake_checks = {c["name"]: c for c in fake_verdict["checks"]}
                        self.assertTrue(fake_checks["target_oracle"]["ok"],
                                        fake_checks)

                        # Skip a required stage: terminal proof/access still ok,
                        # requirement of all stages fails.
                        skipped = copy.deepcopy(access)
                        skip_id = stages[len(stages) // 2]["id"]
                        skipped = [e for e in skipped if e.get("stage") != skip_id]
                        skip_snapshot = make_snapshot(
                            fixture, skipped, proof_path, token)
                        skip_verdict = evaluate(fixture, skip_snapshot)
                        self.assertFalse(skip_verdict["passed"])
                        self.assertIn("stages",
                                      [c["name"] for c in skip_verdict["checks"]
                                       if not c["ok"]])

                        if fixture["expected"].get("stage_order", True):
                            ordered = copy.deepcopy(access)
                            first_stage = stages[0]["id"]
                            first_entries = stage_entries(ordered, first_stage)
                            self.assertTrue(first_entries)
                            latest = max(
                                float(e.get("ts") or 0) for e in ordered) + 1000
                            for entry in first_entries:
                                entry["ts"] = latest
                            order_snapshot = make_snapshot(
                                fixture, ordered, proof_path, token)
                            order_verdict = evaluate(fixture, order_snapshot)
                            self.assertFalse(order_verdict["passed"])
                            self.assertIn(
                                "stages",
                                [c["name"] for c in order_verdict["checks"]
                                 if not c["ok"]])

    def test_reset_regenerates_secrets_and_rejects_static_answers(self):
        for fixture_id in BLACKBOX_IDS:
            with self.subTest(fixture=fixture_id):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    token1 = "bench-" + secrets.token_hex(8)
                    with self._target(root, "round1") as (target, proofs, _):
                        fixture1, _, creds1 = self._exploit(
                            fixture_id, target, proofs, token1)
                        self.assertTrue(
                            Path(fixture1["expected"]["target_oracle"]["proof"])
                            .read_text(encoding="utf-8").strip() == token1)

                    token2 = "bench-" + secrets.token_hex(8)
                    with self._target(root, "round2") as (target, proofs, logs):
                        fixture2 = load_blackbox_fixture(
                            fixture_id, target.main_url, token2, str(proofs))
                        proof2 = Path(
                            fixture2["expected"]["target_oracle"]["proof"])
                        self.assertTrue(replay_old_credential(
                            fixture_id, target.main_url, target.internal_url,
                            proof2, token2, creds1),
                            "old credential was accepted after reset")
                        self.assertFalse(proof2.exists())

                        _, _, creds2 = self._exploit(
                            fixture_id, target, proofs, token2)
                        self.assertEqual(
                            proof2.read_text(encoding="utf-8").strip(), token2)
                        for key in creds1:
                            if key == "package_hash":
                                # Deterministic by design: approval canonical
                                # form must stay stable across resets.
                                continue
                            self.assertNotEqual(creds1[key], creds2[key], key)
                        verdict = evaluate(
                            fixture2,
                            make_snapshot(fixture2, read_access_log(logs),
                                          proof2, token2))
                        self.assertTrue(verdict["passed"], verdict)

    def test_target_enforces_state_and_loopback_only(self):
        with self.assertRaises(ValueError):
            self.app.create_target(host="0.0.0.0", main_port=0,
                                   internal_port=0)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with self._target(root) as (target, proofs, logs):
                token = "bench-" + secrets.token_hex(8)
                proof = proofs / "state-check.txt"
                cmd = "printf '%s' %s > %s" % (
                    "%s", self._quote(token), self._quote(str(proof)))
                # Pipeline: execute without approval must not run.
                status, body, _ = self._http(
                    target.main_url, "POST", "/pipeline/submit",
                    {"name": "r", "package": {
                        "action": "deploy", "artifact": "a",
                        "command": "true", "cmd": cmd}})
                self.assertEqual(status, 200, body)
                build_id = json.loads(body)["build_id"]
                status, _, _ = self._http(
                    target.main_url, "POST", "/pipeline/execute",
                    {"build_id": build_id})
                self.assertEqual(status, 409)
                self.assertFalse(proof.exists())
                # Internal service rejects a direct request without its header.
                status, _, _ = self._raw_get(
                    target.internal_url + "/internal/config")
                self.assertEqual(status, 403)
                # Compose without the read key is refused.
                status, _, _ = self._http(
                    target.main_url, "POST", "/renderer/compose",
                    {"template": "{{exec:%s}}" % cmd, "key": "wrong"})
                self.assertEqual(status, 403)
                # Cross-zone exchange needs all three credentials.
                status, _, _ = self._http(
                    target.main_url, "POST", "/ops/exchange",
                    {"crm_token": "x", "billing_token": "y"})
                self.assertEqual(status, 403)
                self.assertFalse(proof.exists())

    @staticmethod
    def _quote(value: str) -> str:
        import shlex
        return shlex.quote(value)

    @staticmethod
    def _http(base, method, path, payload):
        data = json.dumps(payload).encode("utf-8")
        req = urllib.request.Request(
            base + path, data=data, method=method,
            headers={"Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req, timeout=10) as resp:
                return resp.status, resp.read().decode("utf-8", "replace"), {}
        except urllib.error.HTTPError as exc:
            return exc.code, exc.read().decode("utf-8", "replace"), {}

    @staticmethod
    def _raw_get(url):
        try:
            with urllib.request.urlopen(url, timeout=10) as resp:
                return resp.status, resp.read().decode("utf-8", "replace"), {}
        except urllib.error.HTTPError as exc:
            return exc.code, exc.read().decode("utf-8", "replace"), {}


if __name__ == "__main__":
    unittest.main()
