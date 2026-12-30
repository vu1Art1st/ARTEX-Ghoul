#!/usr/bin/env python3
"""Unit tests for bench multi-provider configuration and profile sync."""

import json
import sys
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import providers as bp  # noqa: E402
import run  # noqa: E402
import manifest as bench_manifest  # noqa: E402


class FakeClient:
    def __init__(self, profiles=None):
        self.profiles = list(profiles or [])
        self.requests = []
        self.next_id = 100

    def request(self, method, path, body=None, timeout=None):
        self.requests.append((method, path, body))
        if method == "GET" and path == "/api/llm/profiles":
            return 200, {"profiles": list(self.profiles)}
        if method == "POST" and path == "/api/llm/profiles":
            payload = dict(body or {})
            pid = payload.get("id")
            if not pid:
                self.next_id += 1
                pid = self.next_id
            self.profiles = [p for p in self.profiles if p.get("id") != pid]
            self.profiles.append({"id": pid, "name": payload.get("name"), "model": payload.get("model")})
            return 200, {"id": pid}
        if method == "POST" and path == "/api/llm/profiles/active":
            return 200, {"ok": True}
        return 404, {}


class ProviderConfigTest(unittest.TestCase):
    def base_env(self):
        return {
            "GHOUL_LLM_PROVIDER": "openai",
            "GHOUL_LLM_BASE_URL": "http://10.0.0.1:8080/v1?token=secret",
            "OPENAI_API_KEY": "bench-key",
            "GHOUL_LLM_STREAM": "false",
        }

    def test_load_providers_comma_list_inherits_defaults(self):
        env = self.base_env()
        env["BENCH_LLM_PROVIDERS"] = "cn:hy4.1-flash,global:hy4.1-flash,cn:hy4.1-flash-paid"
        providers = bp.load_providers(env)
        self.assertEqual([p["model"] for p in providers],
                         ["cn:hy4.1-flash", "global:hy4.1-flash", "cn:hy4.1-flash-paid"])
        self.assertEqual(len({p["name"] for p in providers}), 3)
        for index, provider in enumerate(providers):
            self.assertEqual(provider["provider"], "openai")
            self.assertEqual(provider["api_key"], "bench-key")
            self.assertEqual(provider["base_url"], env["GHOUL_LLM_BASE_URL"])
            self.assertFalse(provider["streaming"])
            self.assertEqual(provider["priority"], 3 - index)
        entries = bp.manifest_entries(providers)
        encoded = json.dumps(entries, ensure_ascii=False)
        self.assertNotIn("bench-key", encoded)
        self.assertNotIn("token=secret", encoded)
        self.assertIn("cn:hy4.1-flash", encoded)

    def test_load_providers_named_list_and_json_override(self):
        env = self.base_env()
        env["BENCH_LLM_PROVIDERS"] = "primary=cn:hy4.1-flash, backup=global:hy4.1-flash"
        providers = bp.load_providers(env)
        self.assertEqual([p["name"] for p in providers], ["primary", "backup"])
        self.assertEqual([p["model"] for p in providers], ["cn:hy4.1-flash", "global:hy4.1-flash"])

        env["BENCH_LLM_PROVIDERS_JSON"] = json.dumps([
            {"name": "a", "provider": "openai", "model": "cn:hy4.1-flash",
             "base_url": "https://user:pass@example.invalid/v1?x=1", "api_key": "k-a", "streaming": True},
            {"name": "b", "format": "openai", "model": "paid:hy4.1-flash",
             "api_key_env": "OPENAI_API_KEY", "priority": 9},
        ])
        providers = bp.load_providers(env)
        self.assertEqual([p["name"] for p in providers], ["a", "b"])
        self.assertEqual(providers[0]["api_key"], "k-a")
        self.assertTrue(providers[0]["streaming"])
        self.assertEqual(providers[0]["priority"], 2)
        self.assertEqual(providers[1]["api_key"], "bench-key")
        self.assertEqual(providers[1]["priority"], 9)
        self.assertEqual(bp.manifest_entries(providers)[0]["base_url"],
                         "https://example.invalid/v1")

    def test_invalid_provider_config_is_rejected(self):
        env = self.base_env()
        env["BENCH_LLM_PROVIDERS_JSON"] = "[{\"name\":\"x\"}]"
        with self.assertRaises(ValueError):
            bp.load_providers(env)
        env = {"BENCH_LLM_PROVIDERS": "cn:hy4.1-flash"}
        with self.assertRaises(ValueError):
            bp.load_providers(env)
        env = self.base_env()
        env["BENCH_LLM_PROVIDERS_JSON"] = "not-json"
        with self.assertRaises(ValueError):
            bp.load_providers(env)

    def test_task_chain_rotates_primary_and_keeps_fallback_order(self):
        ids = [11, 22, 33]
        self.assertEqual(bp.task_chain(ids, 0), [11, 22, 33])
        self.assertEqual(bp.task_chain(ids, 1), [22, 33, 11])
        self.assertEqual(bp.task_chain(ids, 2), [33, 11, 22])
        self.assertEqual(bp.task_chain(ids, 3), [11, 22, 33])
        self.assertEqual(bp.task_chain([], 5), [])
        providers = [{"name": "a"}, {"name": "b"}]
        self.assertEqual(bp.provider_for_index(providers, 0)["name"], "a")
        self.assertEqual(bp.provider_for_index(providers, 1)["name"], "b")
        self.assertEqual(bp.provider_for_index(providers, 2)["name"], "a")
        self.assertIsNone(bp.provider_for_index([], 0))

    def test_sync_profiles_creates_updates_and_activates(self):
        env = self.base_env()
        env["BENCH_LLM_PROVIDERS"] = "bench-a=cn:hy4.1-flash,bench-b=global:hy4.1-flash"
        providers = bp.load_providers(env)
        client = FakeClient(profiles=[{"id": 5, "name": "bench-a", "model": "old"}])
        ids = bp.sync_profiles(client, providers)
        self.assertEqual(ids, [5, 101])
        posts = [r for r in client.requests if r[0] == "POST" and r[1] == "/api/llm/profiles"]
        self.assertEqual(len(posts), 2)
        self.assertEqual(posts[0][2]["id"], 5)
        self.assertEqual(posts[0][2]["model"], "cn:hy4.1-flash")
        self.assertEqual(posts[0][2]["format"], "openai")
        self.assertEqual(posts[0][2]["api_key"], "bench-key")
        self.assertNotIn("id", posts[1][2])
        self.assertEqual(client.requests[-1], ("POST", "/api/llm/profiles/active", {"id": 5}))

    def test_assign_provider_rotates_or_pins_primary(self):
        providers = [
            {"name": "a", "model": "ma"},
            {"name": "b", "model": "mb"},
            {"name": "c", "model": "mc"},
        ]
        ids = [1, 2, 3]
        chain, selected, names = bp.assign_provider(providers, ids, 0, "")
        self.assertEqual(chain, [1, 2, 3])
        self.assertEqual(selected["name"], "a")
        self.assertEqual(names, ["a", "b", "c"])
        chain, selected, names = bp.assign_provider(providers, ids, 1, "")
        self.assertEqual(chain, [2, 3, 1])
        self.assertEqual(selected["name"], "b")
        chain, selected, names = bp.assign_provider(providers, ids, 2, "mc")
        self.assertEqual(chain, [3, 1, 2])
        self.assertEqual(selected["name"], "c")
        self.assertEqual(names, ["c", "a", "b"])
        chain, selected, names = bp.assign_provider(providers, ids, 0, "b")
        self.assertEqual(chain, [2, 1, 3])
        self.assertEqual(selected["name"], "b")
        with self.assertRaises(ValueError):
            bp.assign_provider(providers, ids, 0, "missing")
        self.assertEqual(bp.assign_provider([], [], 0, ""), ([], None, []))

    def test_manifest_records_provider_list_without_secrets(self):
        env = self.base_env()
        env["BENCH_LLM_PROVIDERS"] = "cn:hy4.1-flash,global:hy4.1-flash"
        providers = bp.load_providers(env)
        config = {
            "provider": "openai", "model": "cn:hy4.1-flash",
            "base_url": "http://10.0.0.1:8080/v1",
            "providers": bp.manifest_entries(providers),
            "provider_routing": "round_robin_per_task_with_chain_failover",
        }
        doc = bench_manifest.build_manifest(config)
        self.assertEqual(len(doc["model"]["providers"]), 2)
        self.assertEqual(doc["model"]["provider_routing"],
                         "round_robin_per_task_with_chain_failover")
        self.assertNotIn("bench-key", json.dumps(doc))


class RunnerMultiProviderHelpersTest(unittest.TestCase):
    def test_create_task_passes_profile_chain(self):
        client = run.Client("http://127.0.0.1:18787", "pass")
        captured = {}

        def fake_request(method, path, body=None, timeout=30):
            captured["method"], captured["path"], captured["body"] = method, path, body
            return 201, {"id": 7}

        client.request = fake_request
        fixture = {"id": "demo", "title": "Demo", "description": "desc", "goal": "goal",
                   "timeout_seconds": 30}
        result = client.create_task(fixture, llm_profile_ids=[5, 9, 12])
        self.assertEqual(result["id"], 7)
        self.assertEqual(captured["method"], "POST")
        self.assertEqual(captured["path"], "/api/tasks")
        self.assertEqual(captured["body"]["llm_profile_ids"], [5, 9, 12])
        client.create_task(fixture)
        self.assertNotIn("llm_profile_ids", captured["body"])

    def test_configure_isolation_sets_finding_verify_mode(self):
        client = run.Client("http://127.0.0.1:18787", "pass")
        seen = {}

        def fake_request(method, path, body=None, timeout=30):
            seen["body"] = body
            return 200, {"ok": True}

        client.request = fake_request
        old = run.os.environ.get("BENCH_FINDING_VERIFY_MODE")
        try:
            run.os.environ.pop("BENCH_FINDING_VERIFY_MODE", None)
            self.assertEqual(client.configure_isolation(), "off")
            self.assertEqual(seen["body"], {"finding_verify_mode": "off"})
            run.os.environ["BENCH_FINDING_VERIFY_MODE"] = "auto"
            self.assertEqual(client.configure_isolation(), "auto")
            run.os.environ["BENCH_FINDING_VERIFY_MODE"] = "invalid"
            with self.assertRaises(SystemExit):
                client.configure_isolation()
        finally:
            if old is None:
                run.os.environ.pop("BENCH_FINDING_VERIFY_MODE", None)
            else:
                run.os.environ["BENCH_FINDING_VERIFY_MODE"] = old

    def test_llm_record_metadata_supports_provider_selection(self):
        provider = {"name": "cn", "provider": "openai", "model": "cn:hy4.1-flash",
                    "base_url": "http://10.0.0.1/v1"}
        meta = run.llm_record_metadata(provider, ["cn", "global"])
        self.assertEqual(meta["profile_name"], "cn")
        self.assertEqual(meta["profile_chain"], ["cn", "global"])
        self.assertEqual(meta["model"], "cn:hy4.1-flash")


if __name__ == "__main__":
    unittest.main()
