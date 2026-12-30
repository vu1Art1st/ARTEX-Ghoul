#!/usr/bin/env python3
"""Read provider-equivalent LLM token usage from the Ghoul/ARTEX database.

The per-task exploration token endpoint only exposes agent-result rows.  Model
gateway consumption also includes orchestration/reviewer calls that have no
task_id in ``llm_usage``.  A campaign manifest records the global
``llm_usage`` delta for its time window, and uses ``input_tokens + output_tokens``
(``cache_read`` is already a subset of prompt tokens, not an additional total).

G1.3 adds per-request cache instrumentation columns to the manifest:
  * ``system_hash`` / ``tools_hash``: SHA-256 of the canonical system/tools.
  * ``prefix_stable_tokens_estimate``: local estimate from the common canonical
    request prefix vs the previous request in the same session (bytes/4). It is
    NOT the server-side prompt-cache hit count.
  * ``cache_read_tokens`` / ``cache_write_tokens``: provider-reported usage.
  * ``uncached_input_tokens``: max(input_tokens - cache_read - cache_write, 0).
"""

import argparse
import json
import subprocess
import sys
from datetime import datetime, timezone


PREFIX_STABLE_ESTIMATE_BASIS = "local_canonical_request_common_prefix_bytes_div_4"
PREFIX_STABLE_IS_SERVER_CACHE_HIT = False


def _run_psql(dsn: str, sql: str) -> str:
    proc = subprocess.run(
        ["psql", dsn, "-At", "-F", "|", "-c", sql],
        capture_output=True, text=True, timeout=30,
    )
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr.strip() or proc.stdout.strip() or "psql failed")
    return proc.stdout


def _where(start: float | None, end: float | None) -> str:
    if start is not None and end is not None:
        return " WHERE ts >= to_timestamp(%.3f) AND ts <= to_timestamp(%.3f)" % (start, end)
    return ""


def _parse_hash_list(raw: str) -> list:
    text = (raw or "").strip()
    if not text:
        return []
    try:
        value = json.loads(text)
    except json.JSONDecodeError:
        return []
    if not isinstance(value, list):
        return []
    return sorted(str(item) for item in value if item)


def query(dsn: str, start: float | None = None, end: float | None = None) -> dict:
    sql = (
        "SELECT count(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), "
        "COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0), "
        "COALESCE(SUM(CASE WHEN uncached_input_tokens IS NOT NULL THEN uncached_input_tokens "
        "ELSE GREATEST(input_tokens - cache_read - cache_write, 0) END),0), "
        "COALESCE(SUM(prefix_stable_tokens_estimate),0), "
        "COALESCE(json_agg(DISTINCT system_hash) FILTER (WHERE system_hash IS NOT NULL AND system_hash <> ''), '[]'::json)::text, "
        "COALESCE(json_agg(DISTINCT tools_hash) FILTER (WHERE tools_hash IS NOT NULL AND tools_hash <> ''), '[]'::json)::text, "
        "COALESCE(SUM(CASE WHEN system_hash IS NOT NULL AND system_hash <> '' THEN 1 ELSE 0 END),0), "
        "COALESCE(SUM(CASE WHEN tools_hash IS NOT NULL AND tools_hash <> '' THEN 1 ELSE 0 END),0) "
        "FROM llm_usage" + _where(start, end)
    )
    out = _run_psql(dsn, sql)
    fields = (out.strip().splitlines() or ["0|0|0|0|0|0|0|[]|[]|0|0"])[-1].split("|")
    if len(fields) != 11:
        raise RuntimeError("unexpected psql output: %r" % out[:200])
    calls, inp, outp, cache_read, cache_write, uncached, stable, system_hashes, tools_hashes, system_requests, tools_requests = fields
    usage = {
        "calls": int(calls),
        "input_tokens": int(inp),
        "output_tokens": int(outp),
        "cache_read_tokens": int(cache_read),
        "cache_write_tokens": int(cache_write),
        "uncached_input_tokens": int(uncached),
        "prefix_stable_tokens_estimate": int(stable),
        "system_hashes": _parse_hash_list(system_hashes),
        "tools_hashes": _parse_hash_list(tools_hashes),
        "system_hash_requests": int(system_requests),
        "tools_hash_requests": int(tools_requests),
        # Provider-equivalent: prompt tokens already include cached tokens.
        "total_tokens": int(inp) + int(outp),
    }
    return usage


def query_requests(dsn: str, start: float | None = None, end: float | None = None,
                   limit: int | None = None) -> list:
    """Return per-request instrumentation rows from llm_usage, oldest first."""
    sql = (
        "SELECT id, COALESCE(extract(epoch from ts),0), COALESCE(worker,''), "
        "COALESCE(role,''), COALESCE(model,''), input_tokens, output_tokens, "
        "cache_read, cache_write, COALESCE(system_hash,''), COALESCE(tools_hash,''), "
        "prefix_stable_tokens_estimate, "
        "COALESCE(uncached_input_tokens, GREATEST(input_tokens - cache_read - cache_write, 0)), "
        "COALESCE(usage_status,'legacy_unknown') "
        "FROM llm_usage" + _where(start, end) + " ORDER BY id"
    )
    if limit is not None:
        sql += " LIMIT %d" % int(limit)
    out = _run_psql(dsn, sql)
    rows = []
    for line in out.strip().splitlines():
        if not line.strip():
            continue
        fields = line.split("|")
        if len(fields) != 14:
            raise RuntimeError("unexpected psql row output: %r" % line[:200])
        (row_id, ts_epoch, worker, role, model, inp, outp, cache_read, cache_write,
         system_hash, tools_hash, stable, uncached, usage_status) = fields
        rows.append({
            "id": int(row_id),
            "ts_unix": float(ts_epoch or 0),
            "worker": worker or None,
            "role": role or None,
            "model": model or None,
            "system_hash": system_hash,
            "tools_hash": tools_hash,
            "input_tokens": int(inp),
            "output_tokens": int(outp),
            "cache_read_tokens": int(cache_read),
            "cache_write_tokens": int(cache_write),
            "prefix_stable_tokens_estimate": int(stable.strip()) if (stable or "").strip() else None,
            "uncached_input_tokens": int(uncached),
            "usage_status": usage_status or "legacy_unknown",
        })
    return rows


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dsn", required=True)
    parser.add_argument("--start", type=float)
    parser.add_argument("--end", type=float)
    parser.add_argument("--tag", default="")
    parser.add_argument("--out", default="")
    parser.add_argument("--no-requests", action="store_true",
                        help="omit the per-request rows (aggregate-only manifest)")
    parser.add_argument("--request-limit", type=int, default=None,
                        help="cap per-request rows included in the manifest")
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
        "cache_instrumentation": {
            "prefix_stable_estimate_basis": PREFIX_STABLE_ESTIMATE_BASIS,
            "prefix_stable_estimate_is_server_cache_hit": PREFIX_STABLE_IS_SERVER_CACHE_HIT,
            "server_cache_read_source": "provider_reported llm_usage.cache_read",
            "server_cache_write_source": "provider_reported llm_usage.cache_write",
            "uncached_input_formula": "max(input_tokens - cache_read - cache_write, 0)",
        },
    }
    if not args.no_requests:
        manifest["requests"] = query_requests(
            args.dsn, args.start, args.end, limit=args.request_limit)
    text = json.dumps(manifest, ensure_ascii=False, indent=2) + "\n"
    if args.out:
        with open(args.out, "w", encoding="utf-8") as fh:
            fh.write(text)
    else:
        sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
