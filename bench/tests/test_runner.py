#!/usr/bin/env python3
"""Unit tests for bench runner traffic counting (stdlib unittest)."""

import datetime
import sqlite3
import sys
import tempfile
import threading
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest import mock

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH / "runner"))
import run  # noqa: E402


class TaskTrafficCountTest(unittest.TestCase):
    def test_counts_per_task_index_window(self):
        old_bench_dir = run.BENCH_DIR
        with tempfile.TemporaryDirectory() as tmp:
            run.BENCH_DIR = Path(tmp)
            try:
                index_dir = Path(tmp) / "data" / "traffic-tasks" / "27" / "_index"
                index_dir.mkdir(parents=True)
                con = sqlite3.connect(index_dir / "index.sqlite")
                con.execute("CREATE TABLE exchanges(id TEXT, ts INTEGER, host TEXT, url TEXT)")
                started = 1797755400
                rows = [
                    ("a-1", started + 5, "127.0.0.1", "http://127.0.0.1:18080/search?q=1"),
                    ("a-2", started + 10, "127.0.0.1", "http://127.0.0.1:18080/search?q=2"),
                    ("a-3", started - 500, "127.0.0.1", "http://127.0.0.1:18080/old"),   # 窗口外
                    ("a-4", started + 5, "127.0.0.1", "http://127.0.0.1:9999/other"),    # 非目标
                ]
                con.executemany("INSERT INTO exchanges VALUES(?,?,?,?)", rows)
                con.commit()
                con.close()
                count = run._task_traffic_count(
                    "27", {"127.0.0.1:18080"}, started, started + 100)
                self.assertEqual(count, 2)
                # 不存在的任务 → 0，不抛错。
                self.assertEqual(run._task_traffic_count(
                    "999", {"127.0.0.1:18080"}, started, started + 100), 0)
            finally:
                run.BENCH_DIR = old_bench_dir


class RunJobsSchedulerTest(unittest.TestCase):
    @staticmethod
    def _jobs(count=4):
        return [{"_order": index, "_key": "job-%d" % index}
                for index in range(count)]

    def test_slots_two_shortens_wall_clock(self):
        lock = threading.Lock()
        state = {"active": 0, "max": 0}

        def run_one(job):
            with lock:
                state["active"] += 1
                state["max"] = max(state["max"], state["active"])
            time.sleep(0.12)
            with lock:
                state["active"] -= 1
            return {"fixture_id": job["_key"],
                    "metrics": {"tokens_total": 10}}

        t0 = time.monotonic()
        serial, serial_skipped = run.run_jobs(
            self._jobs(), run_one, slots=1)
        serial_seconds = time.monotonic() - t0
        self.assertEqual(len(serial), 4)
        self.assertEqual(serial_skipped, [])
        self.assertEqual(state["max"], 1)

        state["max"] = 0
        t0 = time.monotonic()
        parallel, parallel_skipped = run.run_jobs(
            self._jobs(), run_one, slots=2)
        parallel_seconds = time.monotonic() - t0
        self.assertEqual(len(parallel), 4)
        self.assertEqual(parallel_skipped, [])
        self.assertGreaterEqual(state["max"], 2)
        self.assertLess(parallel_seconds, serial_seconds * 0.8,
                        "slots=2 did not shorten wall clock: %.3fs vs %.3fs" % (
                            parallel_seconds, serial_seconds))

    def test_budget_exhausted_starts_no_new_jobs(self):
        budget = run.RunBudget(token_budget=10)
        started = []

        def run_one(job):
            started.append(job["_key"])
            return {"fixture_id": job["_key"],
                    "metrics": {"tokens_total": 10}}

        records, skipped = run.run_jobs(
            self._jobs(), run_one, slots=1, budget=budget)
        self.assertEqual(len(records), 1)
        self.assertEqual([item["job"]["_key"] for item in skipped],
                         ["job-1", "job-2", "job-3"])
        self.assertEqual(budget.tasks_started, 1)
        self.assertEqual(budget.tasks_skipped, 3)
        self.assertEqual(budget.used_tokens(), 10)
        self.assertEqual(budget.skip_reason, "token_budget")

        # A budget already exhausted before scheduling starts zero new tasks.
        exhausted = run.RunBudget(token_budget=5)
        exhausted.finish("previous", 5)
        started.clear()
        records, skipped = run.run_jobs(
            self._jobs(), run_one, slots=2, budget=exhausted)
        self.assertEqual(records, [])
        self.assertEqual(started, [])
        self.assertEqual(len(skipped), 4)
        self.assertEqual(exhausted.tasks_started, 0)
        self.assertEqual(exhausted.tasks_skipped, 4)

    def test_budget_live_tokens_and_wall_time(self):
        now = [0.0]
        budget = run.RunBudget(token_budget=100, wall_time=10,
                               clock=lambda: now[0])
        budget.observe("a", 60)
        self.assertEqual(budget.used_tokens(), 60)
        self.assertEqual(budget.reached_reason(), "")
        budget.observe("a", 100)
        self.assertEqual(budget.reached_reason(), "token_budget")
        budget.finish("a", 120)
        self.assertEqual(budget.used_tokens(), 120)

        wall = run.RunBudget(wall_time=10, clock=lambda: now[0])
        now[0] = 9.9
        self.assertEqual(wall.reached_reason(), "")
        now[0] = 10.0
        self.assertEqual(wall.reached_reason(), "wall_time")
        self.assertFalse(wall.can_start())

    def test_same_service_reset_is_serialized(self):
        lock = threading.Lock()
        active = {}
        max_active = {}

        def fake_reset(service):
            with lock:
                active[service] = active.get(service, 0) + 1
                max_active[service] = max(
                    max_active.get(service, 0), active[service])
            time.sleep(0.05)
            with lock:
                active[service] -= 1

        fixtures = [
            {"target": {"service": "webapp", "reset": "webapp"}},
            {"target": {"service": "webapp", "reset": "webapp"}},
            {"target": {"service": "juice", "reset": "juice"}},
            {"target": {"service": "juice", "reset": "juice"}},
        ]
        old_locks = run.TARGET_LOCKS
        run.TARGET_LOCKS = run.ServiceLockRegistry()
        try:
            with mock.patch.object(run, "reset_target", side_effect=fake_reset):
                with ThreadPoolExecutor(max_workers=4) as pool:
                    list(pool.map(run.prepare_target, fixtures))
        finally:
            run.TARGET_LOCKS = old_locks
        self.assertEqual(max_active.get("webapp"), 1)
        self.assertEqual(max_active.get("juice"), 1)

    def test_fixture_service_resolves_lightweight_file_placeholder(self):
        webapp = {"id": "webapp-sqli",
                  "_file": str(run.FIXTURE_DIR / "webapp-sqli.json")}
        juice = {"id": "juice-view-basket",
                 "_file": str(run.FIXTURE_DIR / "juice-view-basket.json")}
        cve = {"id": "cve-2025-55182-react2shell",
               "_file": str(run.FIXTURE_DIR / "cve-2025-55182-react2shell.json")}
        self.assertEqual(run.fixture_service(webapp), "webapp")
        self.assertEqual(run.fixture_service(juice), "juice")
        self.assertEqual(run.fixture_service(cve), "cvelab")
        self.assertNotEqual(
            run.fixture_service(webapp), run.fixture_service(juice))

    def test_run_fixture_winds_down_on_budget_and_settles_tokens(self):
        class FakeClient:
            def __init__(self):
                self.paused = []

            def create_task(self, fixture, llm_profile_ids=None):
                return {"id": "42"}

            def add_scope(self, task_id, fixture):
                return []

            def get_task(self, task_id):
                return {"id": "42", "status": "running",
                        "tokens": {"input_tokens": 80, "output_tokens": 30}}

            def control(self, task_id, action):
                self.paused.append(action)
                return 200

            def delete_task(self, task_id):
                pass

        fixture = run.load_fixture("webapp-sqli")
        snapshot = {
            "task": {"id": "42", "status": "paused"},
            "timed_out": False,
            "duration_seconds": 1,
            "findings": [],
            "evidence": {},
            "traffic_count": 0,
            "traffic_hosts": {"hosts": []},
            "report": "",
            "intents": [],
            "tool_stats": {"stats": []},
            "audit": {"entries": []},
            "token_total": {
                "input_tokens": 80, "output_tokens": 30,
                "cache_read_tokens": 0, "cache_write_tokens": 0,
            },
        }
        client = FakeClient()
        budget = run.RunBudget(token_budget=100)
        with tempfile.TemporaryDirectory() as tmp:
            old_run_dir = run.RUN_DIR
            run.RUN_DIR = Path(tmp)
            try:
                with mock.patch.object(run, "prepare_target", return_value=None), \
                        mock.patch.object(run, "collect", return_value=snapshot):
                    record = run.run_fixture(
                        client, fixture, "test", keep=True,
                        budget=budget, budget_key="job-1")
            finally:
                run.RUN_DIR = old_run_dir
        self.assertEqual(client.paused, ["pause"])
        self.assertEqual(budget.used_tokens(), 110)
        self.assertEqual(record["budget_stop_reason"], "token_budget")
        self.assertEqual(record["snapshot"]["budget_stop_reason"], "token_budget")
        self.assertEqual(record["snapshot"]["manual_interventions"], 1)
        self.assertEqual(
            record["snapshot"]["manual_actions"][0]["reason"], "token_budget")
        self.assertEqual(record["metrics"]["tokens_total"], 110)
        budget.finish("job-1", record["metrics"]["tokens_total"])
        self.assertEqual(budget.used_tokens(), 110)


if __name__ == "__main__":
    unittest.main()
