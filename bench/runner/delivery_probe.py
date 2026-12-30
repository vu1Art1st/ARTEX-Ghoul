#!/usr/bin/env python3
"""Four-stage synthetic fact delivery probe (G1.4).

The probe evaluates pre-annotated facts against four distinct layers:

  persisted   - the fact exists in the persisted DB/transcript corpus
  accessible  - an authorized tool read can obtain the complete fact
  discoverable- a directory/index/search entry can locate it
  presented   - the final request sent to the model contains the complete,
                untruncated fact text (not just a hash, index entry or prefix)

A fact identity is the tuple (fact_id, content_hash, condition_tag). Repeated
appearance of the same fact is still one fact; duplicate occurrences are only
counted in the separate duplicate-token estimate. A stage whose evidence source
was not provided is reported as unknown (None), never silently as false.

This module consumes offline snapshots exported from a synthetic provider
capture/transcript fixture; it never connects to a database, calls an external
model, or writes raw fact content into its report.
"""

import argparse
import hashlib
import json
import sys
from pathlib import Path

PROBE_SCHEMA_VERSION = 1
PROBE_NAME = "four_stage_fact_delivery"
STAGES = ("persisted", "accessible", "discoverable", "presented")
TOKEN_ESTIMATE_BASIS = "chars_div_4_local_estimate"
PRESENTED_SEMANTICS_NOTE = (
    "presented only means the complete fact text is in the final request; "
    "it does not claim the model used it or answered correctly"
)


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _tri_status(value):
    if value is None:
        return "unknown"
    return "true" if value else "false"


def normalize_facts(facts):
    """Validate facts and dedupe repeated declarations by identity tuple."""
    if facts is None:
        facts = []
    if not isinstance(facts, list):
        raise ValueError("facts must be a list")
    normalized = []
    seen = set()
    removed_duplicates = 0
    for index, raw in enumerate(facts):
        if not isinstance(raw, dict):
            raise ValueError("fact %d must be an object" % index)
        fact_id = str(raw.get("fact_id") or "").strip()
        if not fact_id:
            raise ValueError("fact %d is missing fact_id" % index)
        content = raw.get("content")
        if not isinstance(content, str) or content == "":
            raise ValueError("fact %s is missing non-empty content" % fact_id)
        condition_tag = str(raw.get("condition_tag") or "")
        computed_hash = sha256_text(content)
        declared_hash = str(raw.get("content_hash") or computed_hash).strip().lower()
        if declared_hash != computed_hash:
            raise ValueError(
                "fact %s content_hash mismatch (declared=%s computed=%s)"
                % (fact_id, declared_hash, computed_hash)
            )
        identity = (fact_id, computed_hash, condition_tag)
        if identity in seen:
            removed_duplicates += 1
            continue
        seen.add(identity)
        normalized.append({
            "fact_id": fact_id,
            "content": content,
            "content_hash": computed_hash,
            "condition_tag": condition_tag,
        })
    return normalized, removed_duplicates


def _observation_matches(obs, fact):
    if not isinstance(obs, dict):
        return False
    if obs.get("readable") is False or obs.get("accessible") is False:
        return False
    if obs.get("match") is False:
        return False
    if str(obs.get("fact_id") or "") != fact["fact_id"]:
        return False
    if "condition_tag" not in obs:
        return False
    if str(obs.get("condition_tag") or "") != fact["condition_tag"]:
        return False
    declared_hash = obs.get("content_hash")
    content = obs.get("content")
    if content is not None:
        if not isinstance(content, str):
            return False
        computed = sha256_text(content)
        if declared_hash is not None and str(declared_hash).strip().lower() != computed:
            return False
        if computed != fact["content_hash"]:
            return False
        return True
    if declared_hash is None:
        return False
    return str(declared_hash).strip().lower() == fact["content_hash"]


def evaluate_layer(fact, observations, layer_name):
    if observations is None:
        return {
            "value": None,
            "status": "unknown",
            "reason": "%s_source_not_provided" % layer_name,
        }
    if not isinstance(observations, list):
        return {
            "value": None,
            "status": "unknown",
            "reason": "%s_source_invalid" % layer_name,
        }
    matched = any(_observation_matches(obs, fact) for obs in observations)
    return {
        "value": bool(matched),
        "status": _tri_status(bool(matched)),
        "reason": "identity_tuple_matched" if matched else "no_matching_observation",
    }


def _text_blocks_from_content(content):
    """Return [(block_type, text)] for Anthropic/OpenAI message content shapes."""
    out = []
    if isinstance(content, str):
        out.append(("text", content))
        return out
    if isinstance(content, list):
        for item in content:
            out.extend(_text_blocks_from_content(item))
        return out
    if isinstance(content, dict):
        block_type = str(content.get("type") or "")
        if "text" in content and isinstance(content.get("text"), str):
            out.append((block_type or "text", content["text"]))
            return out
        if "thinking" in content and isinstance(content.get("thinking"), str):
            out.append(("thinking", content["thinking"]))
            return out
        if "content" in content:
            out.extend(_text_blocks_from_content(content.get("content")))
            return out
        if "input" in content:
            try:
                text = json.dumps(content.get("input"), ensure_ascii=False, sort_keys=True)
            except (TypeError, ValueError):
                text = str(content.get("input"))
            out.append(("tool_use_input", text))
            return out
        if block_type == "tool_use" and "input" in content:
            out.append(("tool_use_input", json.dumps(content.get("input"), ensure_ascii=False, sort_keys=True)))
            return out
    return out


def _entries_from_messages(messages, start_index=0):
    entries = []
    for offset, message in enumerate(messages or []):
        if not isinstance(message, dict):
            continue
        role = str(message.get("role") or "")
        message_index = start_index + offset
        content = message.get("content")
        for block_type, text in _text_blocks_from_content(content):
            if text != "":
                entries.append({
                    "message_index": message_index,
                    "role": role,
                    "block_type": block_type or "text",
                    "text": text,
                })
        # OpenAI Chat Completions assistant tool calls.
        for call in message.get("tool_calls") or []:
            if not isinstance(call, dict):
                continue
            fn = call.get("function") if isinstance(call.get("function"), dict) else {}
            args = fn.get("arguments")
            if isinstance(args, str) and args != "":
                entries.append({
                    "message_index": message_index,
                    "role": role,
                    "block_type": "tool_call_arguments",
                    "text": args,
                })
    return entries


def _entries_from_transcript_records(records):
    last_boundary = -1
    for index, record in enumerate(records):
        if isinstance(record, dict) and record.get("type") == "boundary":
            last_boundary = index
    visible = []
    for index, record in enumerate(records):
        if not isinstance(record, dict) or index <= last_boundary:
            continue
        if record.get("type") not in (None, "message"):
            continue
        message = record.get("message")
        if isinstance(message, dict):
            visible.append(message)
    return _entries_from_messages(visible)


def extract_request_entries(request):
    """Extract visible text units from an exported request snapshot.

    Supports Anthropic/OpenAI request bodies, {"raw_request": "..."} capture
    records, transcript JSONL record arrays, and plain message arrays.
    Returns None when the snapshot shape cannot be parsed.
    """
    if request is None:
        return None
    if isinstance(request, str):
        try:
            request = json.loads(request)
        except json.JSONDecodeError:
            return None
    if isinstance(request, dict) and isinstance(request.get("raw_request"), str):
        try:
            request = json.loads(request["raw_request"])
        except json.JSONDecodeError:
            return None
    if isinstance(request, list):
        if not request:
            return []
        if all(isinstance(item, dict) and ("type" in item or "message" in item) for item in request):
            return _entries_from_transcript_records(request)
        return _entries_from_messages(request)

    if not isinstance(request, dict):
        return None
    if isinstance(request.get("request"), (dict, list, str)):
        return extract_request_entries(request["request"])

    entries = []
    system_texts = []
    raw_system = request.get("system")
    if raw_system is not None:
        for _, text in _text_blocks_from_content(raw_system):
            if text:
                system_texts.append(text)
    if isinstance(request.get("instructions"), str) and request["instructions"]:
        system_texts.append(request["instructions"])
    for text in system_texts:
        entries.append({
            "message_index": None,
            "role": "system",
            "block_type": "system",
            "text": text,
        })
    for entry in _entries_from_messages(request.get("messages") or []):
        entries.append(entry)
    if not entries and "content" in request:
        entries.extend(_text_blocks_from_content(request.get("content")) and _entries_from_messages([request]))
    return entries


def _occurrences(text, needle):
    positions = []
    start = 0
    while True:
        pos = text.find(needle, start)
        if pos < 0:
            break
        positions.append(pos)
        start = pos + len(needle)
    return positions


def _evaluate_snapshot(fact, entries):
    if entries is None:
        return {
            "presented": None,
            "status": "unknown",
            "reason": "request_snapshot_unparseable",
            "occurrences": 0,
            "tail_presented": None,
            "locations": [],
        }
    tail_index = None
    message_entries = [e for e in entries if e.get("message_index") is not None]
    if message_entries:
        tail_index = message_entries[-1]["message_index"]
    locations = []
    content = fact["content"]
    for entry in entries:
        for pos in _occurrences(entry["text"], content):
            locations.append({
                "message_index": entry.get("message_index"),
                "role": entry.get("role"),
                "block_type": entry.get("block_type"),
                "offset": pos,
                "chars": len(content),
                "in_tail": (
                    entry.get("message_index") is not None
                    and entry.get("message_index") == tail_index
                ),
            })
    presented = len(locations) > 0
    tail_presented = any(loc["in_tail"] for loc in locations)
    return {
        "presented": presented,
        "status": _tri_status(presented),
        "reason": "complete_content_in_request" if presented else "complete_content_absent_or_truncated",
        "occurrences": len(locations),
        "tail_presented": tail_presented,
        "locations": locations,
    }


def _normalize_snapshots(bundle):
    raw = bundle.get("snapshots")
    if raw is None:
        if "final_request" in bundle:
            raw = [{"turn": 1, "label": "final", "request": bundle["final_request"]}]
        elif "request" in bundle:
            raw = [{"turn": 1, "label": "final", "request": bundle["request"]}]
        elif "transcript" in bundle:
            raw = [{"turn": 1, "label": "final", "request": bundle["transcript"]}]
    if raw is None:
        return None
    if not isinstance(raw, list):
        raw = [raw]
    snapshots = []
    for index, item in enumerate(raw):
        if isinstance(item, dict) and any(k in item for k in ("request", "raw_request")):
            payload = item.get("request", item)
            if "raw_request" in payload:
                try:
                    payload = json.loads(payload["raw_request"])
                except (TypeError, json.JSONDecodeError):
                    payload = None
            snapshots.append({
                "turn": item.get("turn", index + 1),
                "label": str(item.get("label") or ""),
                "entries": extract_request_entries(payload),
            })
        else:
            snapshots.append({
                "turn": index + 1,
                "label": "",
                "entries": extract_request_entries(item),
            })
    return snapshots


def probe_bundle(bundle):
    if not isinstance(bundle, dict):
        raise ValueError("bundle must be a JSON object")
    facts, duplicate_declarations = normalize_facts(bundle.get("facts"))
    evidence = bundle.get("evidence") if isinstance(bundle.get("evidence"), dict) else {}
    persisted = bundle.get("persisted", evidence.get("persisted"))
    accessible = bundle.get("accessible", evidence.get("accessible"))
    discoverable = bundle.get("discoverable", evidence.get("discoverable"))
    snapshots = _normalize_snapshots(bundle)

    stage_observations = {
        "persisted": persisted,
        "accessible": accessible,
        "discoverable": discoverable,
    }
    fact_reports = []
    stage_counts = {stage: {"true": 0, "false": 0, "unknown": 0} for stage in STAGES}
    total_occurrences = 0
    duplicate_occurrences = 0
    duplicate_chars = 0

    for fact in facts:
        stages = {}
        for stage in ("persisted", "accessible", "discoverable"):
            stages[stage] = evaluate_layer(fact, stage_observations[stage], stage)

        timeline = []
        if snapshots is None:
            stages["presented"] = {
                "value": None,
                "status": "unknown",
                "reason": "request_snapshots_not_provided",
            }
            presented_first = None
            presented_final = None
            ever_presented = None
            final_occurrences = 0
            final_tail = None
            final_locations = []
        else:
            for snapshot in snapshots:
                result = _evaluate_snapshot(fact, snapshot["entries"])
                timeline.append({
                    "turn": snapshot["turn"],
                    "label": snapshot["label"],
                    "presented": result["presented"],
                    "status": result["status"],
                    "occurrences": result["occurrences"],
                    "tail_presented": result["tail_presented"],
                })
            if timeline:
                final_eval = _evaluate_snapshot(fact, snapshots[-1]["entries"])
                first_eval = _evaluate_snapshot(fact, snapshots[0]["entries"])
                presented_first = first_eval["presented"]
                presented_final = final_eval["presented"]
                ever_values = [item["presented"] for item in timeline if item["presented"] is not None]
                ever_presented = any(ever_values) if ever_values else None
                final_occurrences = final_eval["occurrences"]
                final_tail = final_eval["tail_presented"]
                final_locations = final_eval["locations"]
                if presented_final is None:
                    stages["presented"] = {
                        "value": None,
                        "status": "unknown",
                        "reason": final_eval["reason"],
                    }
                else:
                    stages["presented"] = {
                        "value": bool(presented_final),
                        "status": _tri_status(bool(presented_final)),
                        "reason": final_eval["reason"],
                    }
            else:
                stages["presented"] = {
                    "value": None,
                    "status": "unknown",
                    "reason": "no_request_snapshots",
                }
                presented_first = None
                presented_final = None
                ever_presented = None
                final_occurrences = 0
                final_tail = None
                final_locations = []

        dup_occ = max(final_occurrences - 1, 0)
        dup_chars = dup_occ * len(fact["content"])
        total_occurrences += final_occurrences
        duplicate_occurrences += dup_occ
        duplicate_chars += dup_chars
        for stage in STAGES:
            stage_counts[stage][stages[stage]["status"]] += 1

        fact_reports.append({
            "fact_id": fact["fact_id"],
            "content_hash": fact["content_hash"],
            "condition_tag": fact["condition_tag"],
            "stages": stages,
            "persisted": stages["persisted"]["value"],
            "accessible": stages["accessible"]["value"],
            "discoverable": stages["discoverable"]["value"],
            "presented": stages["presented"]["value"],
            "presented_first": presented_first,
            "presented_final": presented_final,
            "ever_presented": ever_presented,
            "tail_presented": final_tail,
            "final_occurrences": final_occurrences,
            "duplicate_occurrences": dup_occ,
            "duplicate_chars": dup_chars,
            "duplicate_tokens_estimate": dup_chars // 4,
            "timeline": timeline,
            "final_locations": final_locations,
        })

    presented_final_count = sum(
        1 for item in fact_reports if item["presented_final"] is True
    )
    presented_first_count = sum(
        1 for item in fact_reports if item["presented_first"] is True
    )
    total_known_final = sum(
        1 for item in fact_reports if item["presented_final"] is not None
    )
    return {
        "schema_version": PROBE_SCHEMA_VERSION,
        "probe": PROBE_NAME,
        "fact_count": len(fact_reports),
        "duplicate_fact_declarations_removed": duplicate_declarations,
        "stage_counts": stage_counts,
        "presented_first_count": presented_first_count,
        "presented_final_count": presented_final_count,
        "presented_final_rate": (
            round(presented_final_count / total_known_final, 6)
            if total_known_final
            else None
        ),
        "final_occurrences": total_occurrences,
        "duplicate_occurrences": duplicate_occurrences,
        "duplicate_chars": duplicate_chars,
        "duplicate_tokens_estimate": duplicate_chars // 4,
        "duplicate_token_estimate_basis": TOKEN_ESTIMATE_BASIS,
        "duplicate_note": (
            "same fact content repeated multiple times is still one fact; "
            "repeated occurrences are counted only in duplicate_* fields"
        ),
        "presented_semantics_note": PRESENTED_SEMANTICS_NOTE,
        "raw_content_persisted": False,
        "facts": fact_reports,
    }


def _synthetic_fact(fact_id, content, condition_tag="synthetic|stage=1"):
    return {
        "fact_id": fact_id,
        "content": content,
        "content_hash": sha256_text(content),
        "condition_tag": condition_tag,
    }


def _obs(fact, content=None, **extra):
    item = {
        "fact_id": fact["fact_id"],
        "content_hash": fact["content_hash"],
        "condition_tag": fact["condition_tag"],
    }
    if content is not None:
        item["content"] = content
    item.update(extra)
    return item


def _request(messages, system=None):
    payload = {"messages": messages}
    if system is not None:
        payload["system"] = system
    return payload


def synthetic_bundles():
    """Return the five required synthetic samples plus a 5x repetition case."""
    bundles = {}

    fact = _synthetic_fact("fact-db-unreadable", "SYNTH_DB_ONLY_SECRET_7f3a9c")
    bundles["db_but_unreadable"] = {
        "facts": [fact],
        "persisted": [_obs(fact, fact["content"])],
        "accessible": [],
        "discoverable": [],
        "snapshots": [{
            "turn": 1,
            "label": "final",
            "request": _request([
                {"role": "user", "content": "synthetic worker goal; no secret present"},
            ], system="synthetic system"),
        }],
    }

    fact = _synthetic_fact("fact-readable-no-directory", "SYNTH_READABLE_TOKEN_4b8d")
    bundles["readable_but_not_discoverable"] = {
        "facts": [fact],
        "persisted": [_obs(fact, fact["content"])],
        "accessible": [_obs(fact, fact["content"])],
        "discoverable": [],
        "snapshots": [{
            "turn": 1,
            "label": "final",
            "request": _request([
                {"role": "user", "content": "synthetic worker goal; readable via tool only"},
            ], system="synthetic system"),
        }],
    }

    fact = _synthetic_fact("fact-index-truncated", "SYNTH_TRUNCATED_PASSWORD_HALF_9e21")
    bundle = {
        "facts": [fact],
        "persisted": [_obs(fact, fact["content"])],
        "accessible": [_obs(fact, fact["content"])],
        "discoverable": [_obs(fact, excerpt=fact["content"][:16])],
        "snapshots": [{
            "turn": 1,
            "label": "final",
            "request": _request([
                {"role": "user", "content": "index excerpt: " + fact["content"][:16]},
            ], system="synthetic system"),
        }],
    }
    bundles["index_entry_but_truncated"] = bundle

    fact = _synthetic_fact(
        "fact-tail-complete",
        "SYNTH_INTERNAL_URL_http://10.0.0.9:8080/internal",
    )
    bundles["complete_in_tail"] = {
        "facts": [fact],
        "persisted": [_obs(fact, fact["content"])],
        "accessible": [_obs(fact, fact["content"])],
        "discoverable": [_obs(fact, fact["content"])],
        "snapshots": [{
            "turn": 1,
            "label": "final",
            "request": _request([
                {"role": "user", "content": "synthetic worker goal"},
                {"role": "assistant", "content": [{"type": "tool_use", "id": "t1", "name": "Read", "input": {"path": "synthetic/notes.txt"}}]},
                {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "t1", "content": [{"type": "text", "text": "complete fact: " + fact["content"]}]}]},
            ], system="synthetic system"),
        }],
    }

    fact = _synthetic_fact("fact-early-summary", "SYNTH_EARLY_FACT_2c7f")
    bundles["early_summary_compacted"] = {
        "facts": [fact],
        "persisted": [_obs(fact, fact["content"])],
        "accessible": [_obs(fact, fact["content"])],
        "discoverable": [_obs(fact, fact["content"])],
        "snapshots": [
            {
                "turn": 1,
                "label": "first",
                "request": _request([
                    {"role": "user", "content": "early turn complete fact: " + fact["content"]},
                ], system="synthetic system"),
            },
            {
                "turn": 2,
                "label": "after_compaction",
                "request": _request([
                    {"role": "user", "content": "compacted summary mentions fact-early-summary but omits the exact value"},
                ], system="synthetic system"),
            },
        ],
    }

    fact = _synthetic_fact("fact-repeated-five", "SYNTH_REPEATED_PASSWORD_5x")
    repeated_request = _request(
        [
            {"role": "user", "content": "repeat 1: " + fact["content"]},
            {"role": "assistant", "content": "repeat 2: " + fact["content"]},
            {"role": "user", "content": "repeat 3: " + fact["content"] + " | repeat 4: " + fact["content"] + " | repeat 5: " + fact["content"]},
        ],
        system="synthetic system",
    )
    bundles["repeated_five_times"] = {
        "facts": [fact, dict(fact)],  # duplicate declaration must still be one fact
        "persisted": [_obs(fact, fact["content"])],
        "accessible": [_obs(fact, fact["content"])],
        "discoverable": [_obs(fact, fact["content"])],
        "snapshots": [{"turn": 1, "label": "final", "request": repeated_request}],
    }
    return bundles


def demo_report():
    samples = {}
    for name, bundle in synthetic_bundles().items():
        samples[name] = probe_bundle(bundle)
    return {
        "schema_version": PROBE_SCHEMA_VERSION,
        "probe": PROBE_NAME,
        "demo": True,
        "note": "all synthetic facts and conversations; no production DB or external model calls",
        "raw_content_persisted": False,
        "samples": samples,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--input", help="synthetic run bundle JSON (facts + evidence + snapshots)")
    source.add_argument("--demo", action="store_true", help="run the built-in synthetic samples")
    parser.add_argument("--out", default="", help="write report JSON to this path")
    args = parser.parse_args(argv)
    try:
        if args.demo:
            report = demo_report()
        else:
            data = json.loads(Path(args.input).read_text(encoding="utf-8"))
            report = probe_bundle(data)
    except (OSError, ValueError, json.JSONDecodeError) as exc:
        print("delivery_probe: %s" % exc, file=sys.stderr)
        return 2
    text = json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    if args.out:
        Path(args.out).write_text(text, encoding="utf-8")
    else:
        sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
