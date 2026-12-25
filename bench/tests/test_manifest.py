#!/usr/bin/env python3
"""Unit tests for the frozen bench manifest and comparison gate."""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import manifest  # noqa: E402
from compare import manifest_incompatibility  # noqa: E402


def synthetic_config(**overrides) -> dict:
    cfg = {
        "provider": "openai",
        "model": "synthetic-model-a",
        "base_url": "https://user:canary-password@example.invalid/v1?api_key=canary-key",
        "actual_model_id": "synthetic-response-model-a",
        "params": {"temperature": 0.2, "top_p": 0.9, "max_tokens": 1024},
        "system_prompt": ["system line one", "system line two " ],
        "tool_schemas": [
            {"name": "read", "description": "read a file", "input_schema": {"type": "object"}},
        ],
        "price_table_version": "price-v1",
        "limits": {"time_limit_seconds": 600, "cost_limit": 5.0, "currency": "USD"},
        "retry": {"connect_attempts": 2, "stream_attempts": 1},
        "concurrency": {"repeats": 1, "slots": 1},
    }
    cfg.update(overrides)
    return cfg


class ManifestTest(unittest.TestCase):
    def _fixture_paths(self, tmp: Path, content: str = "synthetic fixture v1") -> list:
        path = tmp / "fixture-a.json"
        path.write_text(json.dumps({"id": "fixture-a", "goal": content}), encoding="utf-8")
        return [path]

    def test_same_config_serializes_to_same_digest(self):
        with tempfile.TemporaryDirectory() as tmp:
            paths = self._fixture_paths(Path(tmp))
            first = manifest.build_manifest(synthetic_config(), fixture_paths=paths,
                                            collected_at="2026-01-01T00:00:00+00:00")
            second = manifest.build_manifest(synthetic_config(), fixture_paths=paths,
                                             collected_at="2026-01-02T00:00:00+00:00")
            self.assertEqual(first["manifest_sha256"], second["manifest_sha256"])
            self.assertEqual(manifest.canonical_json(first["params"]),
                             manifest.canonical_json(second["params"]))

    def test_changing_model_system_tools_or_fixture_changes_digest(self):
        with tempfile.TemporaryDirectory() as tmp:
            paths = self._fixture_paths(Path(tmp))
            base = manifest.build_manifest(synthetic_config(), fixture_paths=paths)
            changed_model = manifest.build_manifest(
                synthetic_config(model="synthetic-model-b"), fixture_paths=paths)
            changed_system = manifest.build_manifest(
                synthetic_config(system_prompt=["different system"]), fixture_paths=paths)
            changed_tools = manifest.build_manifest(
                synthetic_config(tool_schemas=[{
                    "name": "read", "description": "changed schema",
                    "input_schema": {"type": "object", "properties": {}},
                }]), fixture_paths=paths)
            changed_fixture = manifest.build_manifest(
                synthetic_config(), fixture_paths=self._fixture_paths(Path(tmp), "fixture v2"))
            digests = {
                base["manifest_sha256"], changed_model["manifest_sha256"],
                changed_system["manifest_sha256"], changed_tools["manifest_sha256"],
                changed_fixture["manifest_sha256"],
            }
            self.assertEqual(len(digests), 5)

    def test_secrets_cookies_bodies_and_prompt_text_are_not_emitted(self):
        cfg = synthetic_config()
        cfg.update({
            "api_key": "sk-test-canary-000",
            "cookie": "session=canary-cookie-value",
            "request_body": "CANARY_BODY_SECRET",
            "headers": {"Authorization": "Bearer canary-bearer"},
        })
        with tempfile.TemporaryDirectory() as tmp:
            paths = self._fixture_paths(Path(tmp), "CANARY_FIXTURE_BODY")
            doc = manifest.build_manifest(cfg, fixture_paths=paths)
            rendered = json.dumps(doc, ensure_ascii=False, sort_keys=True)
            for canary in ("sk-test-canary-000", "canary-cookie-value",
                           "CANARY_BODY_SECRET", "canary-bearer",
                           "canary-password", "canary-key", "system line one",
                           "read a file", "CANARY_FIXTURE_BODY"):
                self.assertNotIn(canary, rendered)
            self.assertEqual(doc["model"]["base_url"], "https://example.invalid/v1")
            self.assertEqual(doc["system_prompt_sha256"],
                             manifest.hash_system_prompt(synthetic_config()["system_prompt"]))

    def test_missing_actual_model_records_reason(self):
        cfg = synthetic_config(actual_model_id="", actual_model_id_reason="")
        with tempfile.TemporaryDirectory() as tmp:
            doc = manifest.build_manifest(cfg, fixture_paths=self._fixture_paths(Path(tmp)))
            self.assertEqual(doc["model"]["actual_model_id"], "")
            self.assertEqual(doc["model"]["actual_model_id_reason"], "not_observed")

    def test_parse_llm_request_shapes(self):
        anthropic = json.dumps({
            "model": "configured-model",
            "system": [{"type": "text", "text": "planner prompt"}],
            "messages": [{"role": "user", "content": "CANARY_USER_BODY"}],
            "tools": [{"name": "record_fact", "description": "record",
                       "input_schema": {"type": "object"}}],
            "temperature": 0.1,
            "max_tokens": 2048,
        })
        parsed = manifest.parse_llm_request(anthropic)
        self.assertTrue(parsed["parsed"])
        self.assertEqual(parsed["system_prompt"], "planner prompt")
        self.assertEqual(parsed["tool_schemas"][0]["name"], "record_fact")
        self.assertEqual(parsed["params"], {"temperature": 0.1, "top_p": None, "max_tokens": 2048})
        self.assertNotIn("CANARY_USER_BODY", json.dumps(parsed))

        openai_chat = json.dumps({
            "messages": [
                {"role": "system", "content": "worker prompt"},
                {"role": "user", "content": "CANARY_USER_BODY"},
            ],
            "tools": [{"type": "function", "function": {
                "name": "bash", "description": "run",
                "parameters": {"type": "object", "properties": {"command": {"type": "string"}}}} }],
            "max_completion_tokens": 4096,
        })
        parsed = manifest.parse_llm_request(openai_chat)
        self.assertEqual(parsed["system_prompt"], "worker prompt")
        self.assertEqual(parsed["tool_schemas"][0]["input_schema"]["properties"]["command"]["type"], "string")
        self.assertEqual(parsed["params"]["max_tokens"], 4096)

        responses = json.dumps({
            "instructions": "responses prompt",
            "input": [{"role": "user", "content": "CANARY_USER_BODY"}],
            "tools": [{"type": "function", "name": "read", "description": "read",
                       "parameters": {"type": "object"}}],
            "max_output_tokens": 1234,
        })
        parsed = manifest.parse_llm_request(responses)
        self.assertEqual(parsed["system_prompt"], "responses prompt")
        self.assertEqual(parsed["tool_schemas"][0]["name"], "read")
        self.assertEqual(parsed["params"]["max_tokens"], 1234)

    def test_extract_actual_model_id_from_json_and_sse(self):
        self.assertEqual(manifest.extract_actual_model_id('{"model":"actual-json"}'), "actual-json")
        anthropic_sse = "\n".join([
            "event: message_start",
            'data: {"type":"message_start","message":{"model":"actual-anthropic"}}',
            "",
            "event: message_stop",
            'data: {"type":"message_stop"}',
        ])
        self.assertEqual(manifest.extract_actual_model_id(anthropic_sse), "actual-anthropic")
        openai_sse = "\n".join([
            'data: {"model":"actual-openai","choices":[]}',
            "data: [DONE]",
        ])
        self.assertEqual(manifest.extract_actual_model_id(openai_sse), "actual-openai")
        self.assertEqual(manifest.extract_actual_model_id('{"choices":[]}'), "")
        self.assertEqual(manifest.extract_actual_model_id(""), "")

    def test_runtime_metadata_drives_manifest_and_keeps_bodies_out(self):
        req_a = json.dumps({
            "model": "configured",
            "system": [{"type": "text", "text": "runtime planner prompt"}],
            "messages": [{"role": "user", "content": "CANARY_RUNTIME_BODY"}],
            "tools": [{"name": "read", "description": "read", "input_schema": {"type": "object"}}],
            "max_tokens": 1024,
        })
        req_b = json.dumps({
            "model": "configured",
            "system": [{"type": "text", "text": "runtime worker prompt"}],
            "tools": [{"name": "bash", "description": "bash", "input_schema": {"type": "object"}}],
        })
        details = [
            {"worker": "planner", "raw_request": req_a, "raw_response": '{"model":"actual-a"}'},
            {"worker": "worker", "raw_request": req_b, "raw_response": 'data: {"model":"actual-a"}'},
            {"worker": "judge", "raw_request": "", "raw_response": ""},
        ]
        runtime = manifest.runtime_metadata_from_details(details, records_available=12)
        self.assertEqual(runtime["records_available"], 12)
        self.assertEqual(runtime["records_sampled"], 3)
        self.assertEqual(runtime["actual_model_id"], "actual-a")
        self.assertEqual(runtime["system_prompt_variants"], 2)
        self.assertEqual(runtime["tool_schema_variants"], 2)
        self.assertEqual(runtime["params"]["max_tokens"], 1024)
        self.assertIn("raw_request_unavailable", runtime["reasons"])
        with tempfile.TemporaryDirectory() as tmp:
            paths = self._fixture_paths(Path(tmp))
            cfg = synthetic_config(runtime=runtime)
            doc = manifest.build_manifest(cfg, fixture_paths=paths)
            self.assertEqual(doc["model"]["actual_model_id"], "actual-a")
            self.assertEqual(doc["system_prompt_sha256"], runtime["system_prompt_sha256"])
            self.assertEqual(doc["runtime_capture"]["source"], "ghoul_llm_records")
            rendered = json.dumps(doc, ensure_ascii=False, sort_keys=True)
            self.assertNotIn("CANARY_RUNTIME_BODY", rendered)
            self.assertNotIn("runtime planner prompt", rendered)
            changed_req = json.loads(req_a)
            changed_req["tools"][0]["input_schema"] = {"type": "object", "required": ["x"]}
            changed_details = [dict(details[0], raw_request=json.dumps(changed_req)), details[1]]
            changed_runtime = manifest.runtime_metadata_from_details(changed_details)
            changed_doc = manifest.build_manifest(
                synthetic_config(runtime=changed_runtime), fixture_paths=paths)
            self.assertNotEqual(doc["manifest_sha256"], changed_doc["manifest_sha256"])

    def test_runtime_missing_model_records_reason(self):
        runtime = manifest.runtime_metadata_from_details([
            {"worker": "planner", "raw_request": "", "raw_response": '{"choices":[]}'},
        ])
        self.assertEqual(runtime["actual_model_id"], "")
        self.assertTrue(runtime["actual_model_id_reason"])
        doc = manifest.build_manifest(synthetic_config(runtime=runtime))
        self.assertEqual(doc["model"]["actual_model_id"], "")
        self.assertIn("model", doc["model"]["actual_model_id_reason"])

    def test_write_and_reload_tag_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            paths = self._fixture_paths(root)
            doc = manifest.build_manifest(synthetic_config(), fixture_paths=paths)
            path = manifest.write_tag_manifest("base-tag", doc, root / "runs")
            self.assertEqual(path, root / "runs" / "base-tag" / "manifest.json")
            loaded = manifest.load_tag_manifest("base-tag", root / "runs")
            self.assertEqual(loaded["manifest_sha256"], doc["manifest_sha256"])

    def test_manifest_incompatibility(self):
        base = [{"manifest_sha256": "aaa"}]
        cand = [{"manifest_sha256": "bbb"}]
        check = manifest_incompatibility(base, cand)
        self.assertTrue(check["incompatible"])
        self.assertEqual(check["status"], "digest_mismatch")
        self.assertFalse(manifest_incompatibility([], [])["incompatible"])
        self.assertTrue(manifest_incompatibility(base, [])["incompatible"])

    def test_compare_cli_rejects_manifest_mismatch(self):
        def record(tag: str, digest: str) -> dict:
            return {
                "fixture": {"id": "fixture-a", "track": "test", "ground_truth": []},
                "fixture_id": "fixture-a",
                "tag": tag,
                "experiment": "normal",
                "manifest_sha256": digest,
                "duration_seconds": 1,
                "verdict": {"passed": True},
                "snapshot": {
                    "task": {"created_unix": 0},
                    "findings": [],
                    "token_total": {"input_tokens": 10, "output_tokens": 5},
                },
            }
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            base_path = root / "base.json"
            cand_path = root / "cand.json"
            base_path.write_text(json.dumps(record("base", "aaa")), encoding="utf-8")
            cand_path.write_text(json.dumps(record("cand", "bbb")), encoding="utf-8")
            proc = subprocess.run(
                [sys.executable, str(BENCH / "runner" / "compare.py"), "compare",
                 "--baseline", str(base_path), "--candidate", str(cand_path), "--no-write"],
                capture_output=True, text=True, timeout=30,
            )
            self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
            self.assertIn("incomparable_manifest", proc.stdout)


if __name__ == "__main__":
    unittest.main()
