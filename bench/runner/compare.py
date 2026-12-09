#!/usr/bin/env python3
"""Compare two bench run-sets and decide whether an update is effective.

Examples:
  # Score one tag
  python3 bench/runner/compare.py score --tag baseline

  # Baseline vs candidate (both produced by run.py --suite default)
  python3 bench/runner/compare.py compare --baseline-tag baseline --candidate-tag cand1

  # Explicit files (e.g. archived run sets)
  python3 bench/runner/compare.py compare --baseline bench/runs/a.json bench/runs/b.json \
      --candidate bench/runs/c.json bench/runs/d.json --out bench/reports/compare.md
"""

import argparse
import json
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from metrics import aggregate, compare_runsets, format_comparison  # noqa: E402

BENCH_DIR = Path(__file__).resolve().parents[1]
RUN_DIR = BENCH_DIR / "runs"
REPORT_DIR = BENCH_DIR / "reports"


def load_all() -> list:
    records = []
    for path in sorted(RUN_DIR.glob("*.json")):
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (json.JSONDecodeError, OSError) as exc:
            print("[compare] skip %s: %s" % (path, exc), file=sys.stderr)
            continue
        if isinstance(data, dict) and data.get("fixture") and data.get("snapshot"):
            data["_path"] = str(path)
            records.append(data)
    return records


def select(records, tag=None, suite=None, fixtures=None) -> list:
    out = records
    if tag:
        out = [r for r in out if str(r.get("tag")) == tag]
    if suite:
        out = [r for r in out if str(r.get("suite")) == suite]
    if fixtures:
        wanted = set(fixtures)
        out = [r for r in out if str(r.get("fixture_id")) in wanted]
    return out


def cmd_score(args) -> int:
    records = select(load_all(), args.tag, args.suite, args.fixtures)
    if not records:
        print("[compare] no run records matched", file=sys.stderr)
        return 2
    agg = aggregate(records)
    md = ["# GhoulBench 指标（tag=%s）" % (args.tag or "*"), ""]
    md.append("runs=%d passed=%d tokens=%d" % (
        agg["metrics"]["runs"], agg["metrics"]["passed"], agg["metrics"]["tokens_total"]))
    md.append("")
    md.append("| 指标 | 值 |")
    md.append("| --- | ---: |")
    from metrics import METRIC_SPECS, format_value
    for key, label, _, _, _, _ in METRIC_SPECS:
        md.append("| %s | %s |" % (label, format_value(key, agg["metrics"].get(key))))
    print("\n".join(md))
    if args.out:
        Path(args.out).write_text("\n".join(md) + "\n", encoding="utf-8")
    return 0


def cmd_compare(args) -> int:
    if args.baseline_files or args.candidate_files:
        baseline = [json.loads(Path(p).read_text(encoding="utf-8")) for p in args.baseline_files]
        candidate = [json.loads(Path(p).read_text(encoding="utf-8")) for p in args.candidate_files]
    else:
        records = select(load_all(), None, args.suite, args.fixtures)
        if not args.baseline_tag or not args.candidate_tag:
            print("[compare] need --baseline-tag and --candidate-tag (or explicit files)", file=sys.stderr)
            return 2
        baseline = [r for r in records if str(r.get("tag")) == args.baseline_tag]
        candidate = [r for r in records if str(r.get("tag")) == args.candidate_tag]

    base_agg = aggregate(baseline)
    cand_agg = aggregate(candidate)
    result = compare_runsets(base_agg, cand_agg)

    # Model/commit mismatch makes a comparison hard to attribute.
    base_commits = base_agg.get("commits") or []
    cand_commits = cand_agg.get("commits") or []
    base_models = sorted({(r.get("llm") or {}).get("model") for r in baseline if (r.get("llm") or {}).get("model")})
    cand_models = sorted({(r.get("llm") or {}).get("model") for r in candidate if (r.get("llm") or {}).get("model")})
    warnings = []
    if base_models and cand_models and base_models != cand_models:
        warnings.append("模型不同：%s vs %s" % (base_models, cand_models))
    if base_commits and cand_commits and set(base_commits) != set(cand_commits):
        warnings.append("commit 不同：%s vs %s" % (base_commits, cand_commits))
    result["warnings"] = warnings

    report = format_comparison(result)
    if warnings:
        report += "\n## 注意\n" + "\n".join("- " + w for w in warnings) + "\n"
    print(report)

    if args.out or not args.no_write:
        REPORT_DIR.mkdir(parents=True, exist_ok=True)
        out = Path(args.out) if args.out else REPORT_DIR / (
            "compare-%s-%s-vs-%s.md" % (time.strftime("%Y%m%d-%H%M%S"), args.baseline_tag, args.candidate_tag))
        out.write_text(report + "\n", encoding="utf-8")
        json_out = out.with_suffix(".json")
        json_out.write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
        print("\n[compare] wrote %s" % out)
        print("[compare] wrote %s" % json_out)

    if result["verdict"] == "regression":
        return 1
    if result["verdict"] == "inconclusive":
        return 2
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="Ghoul bench metrics / update-effectiveness gate")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("score", help="aggregate one tag into the ten metrics")
    p.add_argument("--tag")
    p.add_argument("--suite")
    p.add_argument("--fixtures", nargs="*")
    p.add_argument("--out")
    p.set_defaults(func=cmd_score)

    p = sub.add_parser("compare", help="compare baseline and candidate run-sets")
    p.add_argument("--baseline-tag")
    p.add_argument("--candidate-tag")
    p.add_argument("--baseline", dest="baseline_files", nargs="*")
    p.add_argument("--candidate", dest="candidate_files", nargs="*")
    p.add_argument("--suite")
    p.add_argument("--fixtures", nargs="*")
    p.add_argument("--out")
    p.add_argument("--no-write", action="store_true")
    p.set_defaults(func=cmd_compare)

    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
