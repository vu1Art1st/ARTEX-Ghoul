#!/usr/bin/env python3
"""Unit tests for bench runner traffic counting (stdlib unittest)."""

import datetime
import sqlite3
import sys
import tempfile
import unittest
from pathlib import Path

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


if __name__ == "__main__":
    unittest.main()
