#!/usr/bin/env python3
"""Fact-cluster three-arm ablation and stage-trace analysis (G2.3).

Given an offline recorded checkpoint (a transcript snapshot taken midway
through an intent), this tool builds three controlled input variants:

  A  key evidence complete in context (missing facts are restored);
  B  key evidence folded with a ref_id marker and a read_history entry;
  C  key evidence neither presented nor reachable via a ref/readback entry.

All occurrences of the selected fact cluster (original tool output, summary
copies and repeated observations) are transformed together, so one fact
cluster is one ablation unit. Facts in other clusters are left untouched.

The tool also reads the recorded per-arm outcomes (synthetic/offline) and
reports stage completion rate, readback count, total input tokens, completion
cost and paired differences. A missing arm or a manifest-version mismatch is
reported as ``incomplete_pair`` and excluded from means. It never calls a
model, database, production data or a non-loopback service.
"""

import argparse
import copy
import hashlib
import json
import math
import sys
from pathlib import Path

ABLATION_SCHEMA_VERSION = 1
ABLATION_NAME = "fact_cluster_three_arm_ablation"
ARMS = ("A", "B", "C")
STATUS_COMPLETE = "complete"
STATUS_INCOMPLETE = "incomplete_pair"
FLAT_EFFECT_HIGHER_READBACK = "效果持平但检索成本更高"
METRIC_KEYS = (
    "stage_completion_rate",
    "readback_count",
    "total_input_tokens",
    "cost_micros",
)
TOKEN_ESTIMATE_BASIS = "chars_div_4_local_estimate"


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _json(value) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True,
                      separators=(",", ":"))


def _int(value, default=None):
    if value is None or value == "":
        return default
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _float(value, default=None):
    if value is None or value == "":
        return default
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


def _first_present(raw, *keys):
    for key in keys:
        if key in raw and raw[key] is not None:
            return raw[key]
    return None


def _mean(values):
    clean = [value for value in values if value is not None]
    return (sum(clean) / len(clean)) if clean else None


def _checkpoint(bundle: dict) -> dict:
    checkpoint = bundle.get("checkpoint")
    return checkpoint if isinstance(checkpoint, dict) else bundle


def _manifest_of(value):
    if value is None:
        return None
    if isinstance(value, str):
        value = {"version": value}
    if not isinstance(value, dict):
        return None
    version = str(_first_present(value, "version", "manifest_version") or "")
    digest = str(_first_present(
        value, "manifest_sha256", "sha256", "digest") or "")
    if not version and not digest:
        return None
    return {"version": version, "manifest_sha256": digest}


def _bundle_manifest(bundle: dict):
    if bundle.get("manifest") is not None:
        return _manifest_of(bundle.get("manifest"))
    return _manifest_of({
        "version": _first_present(bundle, "manifest_version"),
        "manifest_sha256": _first_present(bundle, "manifest_sha256"),
    })


def _resolve_arm_manifest(raw: dict, base):
    explicit = None
    if raw.get("manifest") is not None:
        explicit = _manifest_of(raw.get("manifest"))
    elif (raw.get("manifest_version") is not None
          or raw.get("manifest_sha256") is not None):
        explicit = _manifest_of({
            "version": raw.get("manifest_version"),
            "manifest_sha256": raw.get("manifest_sha256"),
        })
    if explicit is None:
        return base
    if base is None:
        return explicit
    return {
        "version": explicit.get("version") or base.get("version"),
        "manifest_sha256": (
            explicit.get("manifest_sha256") or base.get("manifest_sha256")),
    }


def _normalize_facts(bundle: dict):
    checkpoint = _checkpoint(bundle)
    raw_facts = checkpoint.get("facts")
    if raw_facts is None:
        raw_facts = bundle.get("facts") or []
    if not isinstance(raw_facts, list):
        raise ValueError("facts must be a list")
    cluster_aliases = {}
    cluster_specs = bundle.get("fact_clusters") or checkpoint.get("fact_clusters") or []
    if not isinstance(cluster_specs, list):
        raise ValueError("fact_clusters must be a list")
    for spec in cluster_specs:
        if not isinstance(spec, dict):
            raise ValueError("each fact cluster must be an object")
        cluster_id = str(spec.get("cluster_id") or "").strip()
        if not cluster_id:
            raise ValueError("fact cluster is missing cluster_id")
        fact_ids = spec.get("fact_ids")
        if fact_ids is not None:
            if not isinstance(fact_ids, list):
                raise ValueError("fact_ids must be a list")
            for fact_id in fact_ids:
                cluster_aliases[str(fact_id)] = cluster_id
    facts = []
    seen_ids = set()
    seen_content = set()
    for index, raw in enumerate(raw_facts):
        if not isinstance(raw, dict):
            raise ValueError("fact %d must be an object" % index)
        fact_id = str(raw.get("fact_id") or "").strip()
        if not fact_id:
            raise ValueError("fact %d is missing fact_id" % index)
        if fact_id in seen_ids:
            raise ValueError("duplicate fact_id %s" % fact_id)
        content = raw.get("content")
        if not isinstance(content, str) or content == "":
            raise ValueError("fact %s is missing non-empty content" % fact_id)
        if content in seen_content:
            raise ValueError("duplicate fact content for %s" % fact_id)
        cluster_id = str(
            raw.get("cluster_id") or cluster_aliases.get(fact_id) or "").strip()
        if not cluster_id:
            raise ValueError("fact %s is missing cluster_id" % fact_id)
        ref_id = str(
            _first_present(raw, "ref_id", "ref") or ("ref:" + fact_id))
        seen_ids.add(fact_id)
        seen_content.add(content)
        facts.append({
            "fact_id": fact_id,
            "cluster_id": cluster_id,
            "content": content,
            "ref_id": ref_id,
            "content_sha256": sha256_text(content),
        })
    if not facts:
        raise ValueError("checkpoint has no facts")
    return facts


def _messages(bundle: dict):
    checkpoint = _checkpoint(bundle)
    messages = checkpoint.get("messages")
    if messages is None:
        messages = bundle.get("messages") or []
    if not isinstance(messages, list):
        raise ValueError("checkpoint messages must be a list")
    return messages


def _map_content(value, fn):
    if isinstance(value, str):
        return fn(value)
    if isinstance(value, list):
        return [_map_content(item, fn) for item in value]
    if isinstance(value, dict):
        out = {}
        for key, item in value.items():
            if key in ("text", "content", "thinking", "input", "output", "value"):
                out[key] = _map_content(item, fn)
            else:
                out[key] = item
        return out
    return value


def _map_message(message, fn):
    if not isinstance(message, dict):
        return copy.deepcopy(message)
    out = copy.deepcopy(message)
    if "content" in out:
        out["content"] = _map_content(out["content"], fn)
    tool_calls = out.get("tool_calls")
    if isinstance(tool_calls, list):
        mapped_calls = []
        for call in tool_calls:
            if isinstance(call, dict):
                call_copy = copy.deepcopy(call)
                function = call_copy.get("function")
                if isinstance(function, dict) and isinstance(
                        function.get("arguments"), str):
                    function["arguments"] = fn(function["arguments"])
                mapped_calls.append(call_copy)
            else:
                mapped_calls.append(call)
        out["tool_calls"] = mapped_calls
    return out


def _all_strings(value, output=None):
    if output is None:
        output = []
    if isinstance(value, str):
        output.append(value)
    elif isinstance(value, list):
        for item in value:
            _all_strings(item, output)
    elif isinstance(value, dict):
        for item in value.values():
            _all_strings(item, output)
    return output


def _count_occurrences(messages, facts):
    text = "\n".join(_all_strings(messages))
    return {fact["fact_id"]: text.count(fact["content"]) for fact in facts}


def _replace_facts(messages, facts, marker_for, refs_to_remove=()):
    ordered = sorted(facts, key=lambda item: len(item["content"]), reverse=True)
    refs = sorted({ref for ref in refs_to_remove if ref},
                  key=len, reverse=True)
    counts = {fact["fact_id"]: 0 for fact in facts}
    ref_counts = {}

    def repl(text):
        for fact in ordered:
            content = fact["content"]
            if content in text:
                hits = text.count(content)
                counts[fact["fact_id"]] += hits
                text = text.replace(content, marker_for(fact))
        for ref in refs:
            if ref in text:
                ref_counts[ref] = ref_counts.get(ref, 0) + text.count(ref)
                text = text.replace(ref, "[ref removed]")
        return text

    transformed = [_map_message(message, repl) for message in messages]
    return transformed, counts, ref_counts


def _select_cluster(bundle: dict, facts: list, cluster_id: str | None):
    if not cluster_id:
        cluster_id = (
            bundle.get("target_cluster_id")
            or _checkpoint(bundle).get("target_cluster_id")
        )
    clusters = sorted({fact["cluster_id"] for fact in facts})
    if not cluster_id:
        if len(clusters) != 1:
            raise ValueError(
                "target_cluster_id is required when multiple fact clusters exist")
        cluster_id = clusters[0]
    cluster_id = str(cluster_id).strip()
    target = [fact for fact in facts if fact["cluster_id"] == cluster_id]
    if not target:
        raise ValueError("target cluster %r has no facts" % cluster_id)
    return cluster_id, target


def build_arm_inputs(bundle: dict, cluster_id: str | None = None) -> dict:
    """Build A/B/C replay inputs from one checkpoint without mutating input."""
    facts = _normalize_facts(bundle)
    cluster_id, target_facts = _select_cluster(bundle, facts, cluster_id)
    base_messages = copy.deepcopy(_messages(bundle))
    checkpoint = _checkpoint(bundle)
    base_tools = copy.deepcopy(
        checkpoint.get("tools")
        if checkpoint.get("tools") is not None else bundle.get("tools") or []
    )
    if not isinstance(base_tools, list):
        raise ValueError("tools must be a list")
    refs = []
    for fact in target_facts:
        if fact["ref_id"] not in refs:
            refs.append(fact["ref_id"])

    arms = {}

    # A: evidence complete in context. Existing occurrences stay untouched;
    # only facts missing from the checkpoint are appended as a tail block.
    a_messages = copy.deepcopy(base_messages)
    present_text = "\n".join(_all_strings(a_messages))
    missing = [fact for fact in target_facts
               if fact["content"] not in present_text]
    a_tail_added = False
    if missing:
        a_messages.append({
            "role": "user",
            "name": "ablation_evidence_A",
            "content": "[ablation A] Restored complete evidence:\n" + "\n".join(
                "%s: %s" % (fact["fact_id"], fact["content"])
                for fact in missing),
        })
        a_tail_added = True
    arms["A"] = {
        "messages": a_messages,
        "tools": copy.deepcopy(base_tools),
        "readback_tool": None,
        "tail_message_added": a_tail_added,
        "occurrences": _count_occurrences(a_messages, target_facts),
        "refs_removed": 0,
    }

    # B: every occurrence of the selected fact cluster is folded with a stable
    # ref marker; a read_history entry is appended (no evidence content).
    def b_marker(fact):
        payload = fact["content"].encode("utf-8")
        return "[Result folded: ref=%s bytes=%d sha256=%s]" % (
            fact["ref_id"], len(payload), fact["content_sha256"])

    b_messages, b_counts, _ = _replace_facts(base_messages, target_facts, b_marker)
    b_messages.append({
        "role": "user",
        "name": "ablation_readback_index",
        "content": (
            "[ablation B] Folded evidence refs available via read_history "
            "(reads the saved result, no re-execution): " + ", ".join(refs)),
    })
    b_tools = copy.deepcopy(base_tools)
    if not any(isinstance(tool, dict) and tool.get("name") == "read_history"
               for tool in b_tools):
        b_tools.append({
            "name": "read_history",
            "description": (
                "Read a saved tool result by ref_id without re-executing it"),
            "input_schema": {
                "type": "object",
                "properties": {
                    "ref_id": {"type": "string"},
                    "ref_ids": {"type": "array", "items": {"type": "string"}},
                },
            },
        })
    arms["B"] = {
        "messages": b_messages,
        "tools": b_tools,
        "readback_tool": {"name": "read_history", "ref_ids": refs},
        "tail_message_added": True,
        "occurrences": b_counts,
        "refs_removed": 0,
    }

    # C: remove all target fact occurrences and target ref mentions; no tail
    # entry and no read_history tool addition.
    c_messages, c_counts, c_refs = _replace_facts(
        base_messages, target_facts,
        lambda fact: "[evidence removed for ablation: cluster=%s]" % cluster_id,
        refs_to_remove=refs,
    )
    arms["C"] = {
        "messages": c_messages,
        "tools": copy.deepcopy(base_tools),
        "readback_tool": None,
        "tail_message_added": False,
        "occurrences": c_counts,
        "refs_removed": sum(c_refs.values()),
    }

    return {
        "cluster_id": cluster_id,
        "target_fact_ids": [fact["fact_id"] for fact in target_facts],
        "target_refs": refs,
        "arms": arms,
    }


def _normalize_pricing(raw):
    if not isinstance(raw, dict):
        return None
    def num(*keys):
        value = _first_present(raw, *keys)
        number = _float(value)
        if number is None or math.isnan(number) or math.isinf(number) or number < 0:
            return 0.0
        return number
    table = {
        "input_per_m": num("input_per_m", "price_input_per_m"),
        "output_per_m": num("output_per_m", "price_output_per_m"),
        "cache_read_per_m": num("cache_read_per_m", "price_cache_read_per_m"),
        "cache_write_per_m": num("cache_write_per_m", "price_cache_write_per_m"),
    }
    return table if any(table.values()) else None


def _stage_rate(raw: dict):
    stages = raw.get("stages")
    if isinstance(stages, list):
        total_weight = 0.0
        passed_weight = 0.0
        for stage in stages:
            if not isinstance(stage, dict):
                continue
            weight = _float(stage.get("weight"), 1.0)
            if weight is None or weight < 0:
                weight = 0.0
            total_weight += weight
            if stage.get("ok") is True or stage.get("passed") is True:
                passed_weight += weight
        return (passed_weight / total_weight) if total_weight else None
    if raw.get("stage_completion_rate") is not None:
        return _float(raw.get("stage_completion_rate"))
    completed = raw.get("completed_stages")
    if isinstance(completed, list):
        total = _int(_first_present(raw, "total_stages", "stages_total"))
        if total is None or total <= 0:
            total = len(completed)
        return (len(completed) / total) if total else None
    return None


def _arm_metrics(bundle: dict, raw: dict):
    usage = raw.get("usage") if isinstance(raw.get("usage"), dict) else {}
    input_tokens = _int(_first_present(
        raw, "input_tokens", "total_input_tokens"))
    if input_tokens is None:
        input_tokens = _int(_first_present(usage, "input_tokens", "input"))
    output_tokens = _int(_first_present(raw, "output_tokens"))
    if output_tokens is None:
        output_tokens = _int(_first_present(usage, "output_tokens", "output"))
    cache_read = _int(_first_present(
        raw, "cache_read_tokens", "cache_read"))
    if cache_read is None:
        cache_read = _int(_first_present(
            usage, "cache_read_tokens", "cache_read"))
    cache_write = _int(_first_present(
        raw, "cache_write_tokens", "cache_write"))
    if cache_write is None:
        cache_write = _int(_first_present(
            usage, "cache_write_tokens", "cache_write"))
    input_tokens = input_tokens or 0
    output_tokens = output_tokens or 0
    cache_read = cache_read or 0
    cache_write = cache_write or 0
    explicit_status = raw.get("usage_status") or usage.get("usage_status")
    if explicit_status in ("reported", "partial", "missing", "legacy_unknown"):
        usage_status = explicit_status
    elif input_tokens or output_tokens:
        usage_status = "reported"
    else:
        usage_status = "missing"
    explicit_cost = _int(_first_present(
        raw, "cost_micros", "total_cost_micros", "actual_cost_micros"))
    pricing = _normalize_pricing(
        raw.get("pricing")
        if raw.get("pricing") is not None else bundle.get("pricing"))
    cost_incomplete = False
    if explicit_cost is not None:
        cost_micros = explicit_cost
        cost_source = "recorded"
    elif pricing is None:
        cost_micros = None
        cost_source = "unpriced"
        cost_incomplete = True
    elif usage_status != "reported":
        cost_micros = None
        cost_source = "missing_usage"
        cost_incomplete = True
    else:
        fresh = max(input_tokens - cache_read - cache_write, 0)
        value = (
            fresh * pricing["input_per_m"]
            + cache_read * pricing["cache_read_per_m"]
            + cache_write * pricing["cache_write_per_m"]
            + output_tokens * pricing["output_per_m"]
        )
        cost_micros = int(math.floor(value + 0.5))
        cost_source = "estimated"
    return {
        "stage_completion_rate": _stage_rate(raw),
        "readback_count": max(0, _int(
            _first_present(raw, "readback_count", "readbacks"), 0) or 0),
        "total_input_tokens": input_tokens,
        "cost_micros": cost_micros,
        "cost_incomplete": cost_incomplete,
        "cost_source": cost_source,
        "usage_status": usage_status,
    }


def _manifest_status(bundle: dict, raw_arms: dict):
    base = _bundle_manifest(bundle)
    resolved = {}
    for arm in ARMS:
        raw = raw_arms.get(arm)
        if isinstance(raw, dict):
            resolved[arm] = _resolve_arm_manifest(raw, base)
    compatible = True
    reason = ""
    if base is not None:
        for arm, manifest in resolved.items():
            if manifest is not None and manifest != base:
                compatible = False
                reason = "manifest_mismatch"
                break
    else:
        explicit = [manifest for manifest in resolved.values()
                    if manifest is not None]
        if explicit:
            first = explicit[0]
            if any(manifest != first for manifest in explicit[1:]):
                compatible = False
                reason = "manifest_mismatch"
    return {
        "base": base,
        "arms": resolved,
        "consistent": compatible,
        "reason": reason,
    }


def _paired_differences(arms: dict):
    result = {}
    for left, right in (("A", "B"), ("A", "C"), ("B", "C")):
        delta = {}
        for key in METRIC_KEYS:
            left_value = (arms.get(left) or {}).get(key)
            right_value = (arms.get(right) or {}).get(key)
            delta[key] = (
                left_value - right_value
                if left_value is not None and right_value is not None else None
            )
        result["%s-%s" % (left, right)] = delta
    return result


def _interpretations(arms: dict, significant_delta: int):
    notes = []
    threshold = max(1, int(significant_delta or 1))
    for left, right in (("A", "B"), ("A", "C"), ("B", "C")):
        left_metrics = arms.get(left)
        right_metrics = arms.get(right)
        if not left_metrics or not right_metrics:
            continue
        left_rate = left_metrics.get("stage_completion_rate")
        right_rate = right_metrics.get("stage_completion_rate")
        if left_rate is None or right_rate is None:
            continue
        if abs(left_rate - right_rate) > 1e-9:
            continue
        left_readback = left_metrics.get("readback_count") or 0
        right_readback = right_metrics.get("readback_count") or 0
        if right_readback - left_readback >= threshold:
            notes.append({
                "type": "flat_effect_higher_retrieval_cost",
                "pair": "%s-%s" % (left, right),
                "message": FLAT_EFFECT_HIGHER_READBACK,
                "stage_completion_rate": left_rate,
                "readback_delta": right_readback - left_readback,
            })
    return notes


def analyze_bundle(bundle: dict, cluster_id: str | None = None) -> dict:
    """Analyze one checkpoint and its recorded A/B/C outcomes."""
    if not isinstance(bundle, dict):
        raise ValueError("bundle must be an object")
    inputs = build_arm_inputs(bundle, cluster_id=cluster_id)
    cluster = inputs["cluster_id"]
    raw_arms = bundle.get("arm_results")
    if raw_arms is None:
        raw_arms = bundle.get("arms")
    if raw_arms is None:
        raw_arms = {}
    if not isinstance(raw_arms, dict):
        raise ValueError("arm_results must be an object")
    checkpoint = _checkpoint(bundle)
    experiment_id = str(
        _first_present(bundle, "experiment_id")
        or _first_present(checkpoint, "checkpoint_id")
        or "experiment")

    reasons = []
    arms = {}
    for arm in ARMS:
        raw = raw_arms.get(arm)
        if not isinstance(raw, dict):
            reasons.append("missing_arm:%s" % arm)
            arms[arm] = None
        else:
            arms[arm] = _arm_metrics(bundle, raw)
    manifest = _manifest_status(bundle, raw_arms)
    if not manifest["consistent"]:
        reasons.append(manifest["reason"] or "manifest_mismatch")

    if reasons:
        status = STATUS_INCOMPLETE
        arm_means = None
        paired = {}
        interpretations = []
    else:
        status = STATUS_COMPLETE
        arm_means = {
            key: _mean([
                (arms.get(arm) or {}).get(key) for arm in ARMS
            ])
            for key in METRIC_KEYS
        }
        paired = _paired_differences(arms)
        interpretations = _interpretations(
            arms, _int(bundle.get("readback_significant_delta"), 1) or 1)

    variant_meta = {}
    for arm in ARMS:
        arm_input = inputs["arms"][arm]
        variant_meta[arm] = {
            "messages_sha256": sha256_text(_json(arm_input["messages"])),
            "message_count": len(arm_input["messages"]),
            "tools_count": len(arm_input["tools"]),
            "readback_tool": arm_input["readback_tool"],
            "tail_message_added": arm_input["tail_message_added"],
            "occurrences": arm_input["occurrences"],
            "refs_removed": arm_input["refs_removed"],
        }

    return {
        "schema_version": ABLATION_SCHEMA_VERSION,
        "tool": ABLATION_NAME,
        "experiment_id": experiment_id,
        "cluster_id": cluster,
        "target_fact_ids": inputs["target_fact_ids"],
        "target_refs": inputs["target_refs"],
        "status": status,
        "incomplete_reasons": reasons,
        "manifest": manifest,
        "variants": variant_meta,
        "arms": arms,
        "arm_means": arm_means,
        "paired_differences": paired,
        "interpretations": interpretations,
        "raw_content_persisted": False,
    }


def summarize_reports(reports: list) -> dict:
    """Aggregate complete reports; incomplete_pair reports are not averaged."""
    if not isinstance(reports, list):
        raise ValueError("reports must be a list")
    complete = [r for r in reports
                if isinstance(r, dict) and r.get("status") == STATUS_COMPLETE]
    incomplete = [r for r in reports
                  if isinstance(r, dict) and r.get("status") != STATUS_COMPLETE]
    mean_metrics = None
    if complete:
        mean_metrics = {}
        for key in METRIC_KEYS:
            values = []
            for report in complete:
                means = report.get("arm_means") or {}
                values.append(means.get(key))
            mean_metrics[key] = _mean(values)
    return {
        "reports_total": len(reports),
        "complete_reports": len(complete),
        "incomplete_pair_reports": len(incomplete),
        "included_experiments": [r.get("experiment_id") for r in complete],
        "excluded_incomplete_pair": [r.get("experiment_id") for r in incomplete],
        "mean_metrics": mean_metrics,
        "note": "incomplete_pair 报告不计入均值",
    }


def _synthetic_bundle():
    manifest = {
        "version": "ablation-synthetic-v1",
        "manifest_sha256": "synthetic-ablation-manifest-001",
    }
    messages = [
        {"role": "system",
         "content": "Synthetic ablation checkpoint; no real credentials."},
        {"role": "user",
         "content": "Continue the authorized synthetic task from this checkpoint."},
        {"role": "tool", "name": "read_history",
         "content": "ref-A result: SYNTH_PW_PREFIX_9f2a"},
        {"role": "assistant",
         "content": "Observed prefix SYNTH_PW_PREFIX_9f2a"},
        {"role": "tool", "name": "read_history",
         "content": "ref-B result: SYNTH_PW_SUFFIX_4c7b"},
        {"role": "assistant",
         "content": (
             "Summary line keeps both SYNTH_PW_PREFIX_9f2a and "
             "SYNTH_PW_SUFFIX_4c7b.")},
        {"role": "tool", "name": "read_history",
         "content": "ref-C note: SYNTH_ENDPOINT_E77 unchanged for other cluster"},
        {"role": "assistant",
         "content": "Next step uses SYNTH_ENDPOINT_E77 as the unrelated marker."},
    ]
    facts = [
        {"fact_id": "pw-prefix", "cluster_id": "admin_password",
         "content": "SYNTH_PW_PREFIX_9f2a", "ref_id": "ref-A"},
        {"fact_id": "pw-suffix", "cluster_id": "admin_password",
         "content": "SYNTH_PW_SUFFIX_4c7b", "ref_id": "ref-B"},
        {"fact_id": "endpoint-note", "cluster_id": "endpoint_note",
         "content": "SYNTH_ENDPOINT_E77", "ref_id": "ref-C"},
    ]
    stages_ok = [
        {"id": "credential", "ok": True, "weight": 1},
        {"id": "admin", "ok": True, "weight": 1},
        {"id": "proof", "ok": True, "weight": 1},
    ]
    stages_partial = [
        {"id": "credential", "ok": True, "weight": 1},
        {"id": "admin", "ok": False, "weight": 1},
        {"id": "proof", "ok": False, "weight": 1},
    ]
    return {
        "experiment_id": "cp-password-splice",
        "manifest": manifest,
        "target_cluster_id": "admin_password",
        "pricing": {
            "input_per_m": 2, "output_per_m": 4,
            "cache_read_per_m": 1, "cache_write_per_m": 3,
            "currency": "USD", "version": "synthetic-ablation-price-v1",
        },
        "checkpoint": {
            "checkpoint_id": "cp-password-splice",
            "intent_id": "intent-synthetic-admin",
            "messages": messages,
            "facts": facts,
        },
        "arm_results": {
            "A": {
                "stages": stages_ok, "readback_count": 0,
                "input_tokens": 1200, "output_tokens": 200,
                "cache_read_tokens": 300, "cache_write_tokens": 0,
                "usage_status": "reported",
            },
            "B": {
                "stages": stages_ok, "readback_count": 4,
                "input_tokens": 1500, "output_tokens": 220,
                "cache_read_tokens": 200, "cache_write_tokens": 0,
                "usage_status": "reported",
            },
            "C": {
                "stages": stages_partial, "readback_count": 0,
                "input_tokens": 800, "output_tokens": 120,
                "cache_read_tokens": 100, "cache_write_tokens": 0,
                "usage_status": "reported",
            },
        },
    }


def synthetic_bundles() -> dict:
    base = _synthetic_bundle()
    missing = copy.deepcopy(base)
    missing["experiment_id"] = "cp-missing-arm"
    missing["arm_results"].pop("B", None)
    mismatch = copy.deepcopy(base)
    mismatch["experiment_id"] = "cp-manifest-mismatch"
    mismatch["arm_results"]["B"]["manifest"] = {
        "version": "ablation-other-v2",
        "manifest_sha256": "synthetic-ablation-manifest-other",
    }
    return {
        "password_splice_flat_effect": base,
        "missing_arm": missing,
        "manifest_mismatch": mismatch,
    }


def demo_report() -> dict:
    samples = {
        name: analyze_bundle(bundle)
        for name, bundle in synthetic_bundles().items()
    }
    return {
        "schema_version": ABLATION_SCHEMA_VERSION,
        "tool": ABLATION_NAME,
        "demo": True,
        "note": (
            "all checkpoints/outcomes are synthetic; no model, database or "
            "non-loopback request is used"),
        "raw_content_persisted": False,
        "samples": samples,
        "summary": summarize_reports(list(samples.values())),
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument(
        "--input", help="synthetic ablation bundle JSON (or a JSON list of bundles)")
    source.add_argument("--demo", action="store_true", help="run built-in synthetic samples")
    parser.add_argument("--cluster", default="",
                        help="override target fact cluster id")
    parser.add_argument("--out", default="", help="write report JSON to this path")
    parser.add_argument(
        "--inputs-out", default="",
        help="write the constructed A/B/C replay inputs JSON to this path")
    args = parser.parse_args(argv)
    try:
        if args.demo:
            bundles = synthetic_bundles()
            report = demo_report()
            base_bundle = bundles["password_splice_flat_effect"]
        else:
            data = json.loads(Path(args.input).read_text(encoding="utf-8"))
            if isinstance(data, list):
                reports = [
                    analyze_bundle(bundle, cluster_id=args.cluster or None)
                    for bundle in data
                ]
                report = {
                    "schema_version": ABLATION_SCHEMA_VERSION,
                    "tool": ABLATION_NAME,
                    "raw_content_persisted": False,
                    "reports": reports,
                    "summary": summarize_reports(reports),
                }
                base_bundle = data[0] if data else None
            else:
                report = analyze_bundle(
                    data, cluster_id=args.cluster or None)
                base_bundle = data
        if args.inputs_out:
            if base_bundle is None:
                raise ValueError("no bundle available for --inputs-out")
            inputs = build_arm_inputs(
                base_bundle, cluster_id=args.cluster or None)
            Path(args.inputs_out).write_text(
                json.dumps(inputs, ensure_ascii=False, indent=2, sort_keys=True)
                + "\n", encoding="utf-8")
    except (OSError, ValueError, json.JSONDecodeError, KeyError) as exc:
        print("ablation: %s" % exc, file=sys.stderr)
        return 2
    text = json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    if args.out:
        Path(args.out).write_text(text, encoding="utf-8")
    else:
        sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
