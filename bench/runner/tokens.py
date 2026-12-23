#!/usr/bin/env python3
"""Read provider-equivalent LLM token usage from the Ghoul/ARTEX database.

The per-task exploration token endpoint only exposes agent-result rows.  Model
gateway consumption also includes orchestration/reviewer calls that have no
task_id in ``llm_usage``.  A campaign manifest records the global
``llm_usage`` delta for its time window, and uses ``input_tokens + output_tokens``
(``cache_read`` is already a subset of prompt tokens, not an additional total).
"""

import argparse
import json
import subprocess
import sys
from datetime import datetime, timezone


def query(dsn: str, start: float | None = None, end: float | None = None) -> dict:
    where = ""
    if start is not None and end is not None:
        where = " WHERE ts >= to_timestamp(%.3f) AND ts <= to_timestamp(%.3f)" % (start, end)
    sql = (
        "SELECT count(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), "
        "COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0) FROM llm_usage" + where
    )
    proc = subprocess.run(
        ["psql", dsn, "-At", "-F", "|", "-c", sql],
        capture_output=True, text=True, timeout=30,
    )
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr.strip() or proc.stdout.strip() or "psql failed")
    fields = (proc.stdout.strip().splitlines() or ["0|0|0|0|0"])[-1].split("|")
    if len(fields) != 5:
        raise RuntimeError("unexpected psql output: %r" % proc.stdout[:200])
    calls, inp, outp, cache_read, cache_write = (int(x) for x in fields)
    return {
        "calls": calls,
        "input_tokens": inp,
        "output_tokens": outp,
        "cache_read_tokens": cache_read,
        "cache_write_tokens": cache_write,
        # Provider-equivalent: prompt tokens already include cached tokens.
        "total_tokens": inp + outp,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dsn", required=True)
    parser.add_argument("--start", type=float)
    parser.add_argument("--end", type=float)
    parser.add_argument("--tag", default="")
    parser.add_argument("--out", default="")
    args = parser.parse_args()
    usage = query(args.dsn, args.start, args.end)
    manifest = {
        "tag": args.tag,
        "started_at": datetime.fromtimestamp(args.start, timezone.utc).isoformat()
        if args.start is not None else None,
        "finished_at": datetime.fromtimestamp(args.end, timezone.utc).isoformat()
        if args.end is not None else None,
        "llm_usage": usage,
        "source": "llm_usage",
        "metric_total": "input_tokens+output_tokens (cache_read is a subset of prompt tokens)",
    }
    text = json.dumps(manifest, ensure_ascii=False, indent=2) + "\n"
    if args.out:
        with open(args.out, "w", encoding="utf-8") as fh:
            fh.write(text)
    else:
        sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
