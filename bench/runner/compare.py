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
from metrics import (  # noqa: E402
    aggregate, compare_runsets, format_comparison, format_stage_times)
import manifest as bench_manifest  # noqa: E402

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


def load_campaign_tokens(tag: str | None) -> dict | None:
    if not tag:
        return None
    path = RUN_DIR / ("campaign-%s.json" % tag)
    if not path.exists():
        return None
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
        usage = data.get("llm_usage") if isinstance(data, dict) else None
        return usage if isinstance(usage, dict) else None
    except (json.JSONDecodeError, OSError):
        return None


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


def _manifest_digests(records, tag=None, run_dir=None) -> set:
    digests = set()
    for record in records:
        digest = record.get("manifest_sha256")
        if digest:
            digests.add(str(digest))
    doc = bench_manifest.load_tag_manifest(tag, run_dir) if tag else None
    if doc and doc.get("manifest_sha256"):
        digests.add(str(doc["manifest_sha256"]))
    return digests


def manifest_incompatibility(baseline, candidate, baseline_tag=None,
                             candidate_tag=None, run_dir=None) -> dict:
    """Return whether two run-sets lack a shared frozen manifest.

    Legacy run records without any manifest remain comparable; as soon as one
    side carries a manifest digest, both sides must agree on exactly one digest.
    """
    base = _manifest_digests(baseline, baseline_tag, run_dir)
    cand = _manifest_digests(candidate, candidate_tag, run_dir)
    info = {"baseline": sorted(base), "candidate": sorted(cand)}
    if not base and not cand:
        info.update({"incompatible": False, "status": "legacy_unavailable"})
        return info
    if not base or not cand:
        info.update({"incompatible": True, "status": "one_side_missing"})
        return info
    if len(base) > 1 or len(cand) > 1 or base != cand:
        info.update({"incompatible": True, "status": "digest_mismatch"})
        return info
    info.update({"incompatible": False, "status": "matched"})
    return info


def cmd_score(args) -> int:
    records = select(load_all(), args.tag, args.suite, args.fixtures)
    if not records:
        print("[compare] no run records matched", file=sys.stderr)
        return 2
    override = load_campaign_tokens(args.tag)
    agg = aggregate(records, token_override=override)
    md = ["# GhoulBench 指标（tag=%s）" % (args.tag or "*"), ""]
    md.append("runs=%d passed=%d tokens=%d source=%s" % (
        agg["metrics"]["runs"], agg["metrics"]["passed"], agg["metrics"]["tokens_total"],
        agg["metrics"].get("tokens_source", "unknown")))
    md.append("")
    md.append("| 指标 | 值 |")
    md.append("| --- | ---: |")
    from metrics import DIAGNOSTIC_METRIC_SPECS, METRIC_SPECS, format_value
    for key, label, _, _, _, _ in METRIC_SPECS:
        md.append("| %s | %s |" % (label, format_value(key, agg["metrics"].get(key))))
    md.append("")
    md.append("G2.2 诊断指标（不进入原十条主指标判定）：")
    md.append("")
    md.append("| 指标 | 值 |")
    md.append("| --- | ---: |")
    for key, label, _ in DIAGNOSTIC_METRIC_SPECS:
        md.append("| %s | %s |" % (
            label, format_value(key, agg["metrics"].get(key))))
    md.append("")
    md.append("- 阶段耗时：%s" % format_stage_times(
        agg["metrics"].get("time_to_stage_seconds")))
    md.append("- 费用完整性：incomplete=%s source=%s subtotal=%s" % (
        agg["metrics"].get("cost_incomplete"),
        agg["metrics"].get("cost_source"),
        format_value("cost_per_solved_task",
                     agg["metrics"].get("cost_priced_subtotal_micros"))))
    if agg["metrics"].get("findings_total"):
        md.append("")
        md.append("额外发现诊断：")
        md.append("- 当前 GT 之外但匹配已知漏洞类的 Finding（`out_of_scope_finding`）：%s（%d 个）" % (
            format_value("out_of_scope_finding_rate",
                         agg["metrics"].get("out_of_scope_finding_rate")),
            agg["metrics"].get("findings_out_of_scope", 0)))
        md.append("- 真正误报（`false_positive`）：%d 个" % (
            agg["metrics"].get("findings_false_positive", 0)))
        md.append("> 额外发现只作诊断，不参与更新判定。")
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

    base_override = load_campaign_tokens(args.baseline_tag) if args.baseline_tag else None
    cand_override = load_campaign_tokens(args.candidate_tag) if args.candidate_tag else None
    base_agg = aggregate(baseline, token_override=base_override)
    cand_agg = aggregate(candidate, token_override=cand_override)
    result = compare_runsets(base_agg, cand_agg)

    manifest_check = manifest_incompatibility(
        baseline, candidate, args.baseline_tag, args.candidate_tag,
    )
    result["manifest"] = manifest_check
    if manifest_check["incompatible"]:
        result["verdict"] = "incomparable_manifest"
        result["effective"] = False
        result["reasons"].append(
            "incomparable_manifest（%s）：基线=%s 候选=%s" % (
                manifest_check["status"],
                manifest_check["baseline"], manifest_check["candidate"]))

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
    if result["verdict"] in ("inconclusive", "incomparable_manifest"):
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
