#!/usr/bin/env python3
"""Source-version fidelity and pre/post-archive reconciliation observer (G1.6).

This is a synthetic, read-only observer for the storage semantics implemented in:
  * norma/transcript/transcript.go (append-only JSONL, boundary-aware view)
  * agent/coldgraph.go and agent/compaction.go (cold-node digest grouping)
  * db/digest.go (digest covers edges and member ids)
  * db/planner_handoff.go (versioned handoff snapshot fields)

It builds a source manifest keyed by
    source_id + version + field_path + content_sha256
linking originals, derived summaries and coverage members, and records exactly
which source versions each summary references. It consumes offline synthetic
bundles only; it never connects to a database, calls a model, or rewrites the
input material.

Effective delivery is intentionally conservative:
  * a summary derived from A v1 cannot represent the current A v2;
  * stale references and unresolved/disconnected references are not valid;
  * a summary that lacks a required condition (for example platform/version)
    cannot raise the effective delivery rate;
  * repeated occurrences count as one presented field but duplicate tokens are
    reported separately, split into cached and uncached tokens, and byte counts
    are always reported alongside token estimates when no tokenizer is supplied.
"""

import argparse
import hashlib
import json
import sys
from pathlib import Path

OBSERVER_SCHEMA_VERSION = 1
OBSERVER_NAME = "source_version_fidelity_archive_reconcile"
TOKEN_ESTIMATE_BASIS = "chars_div_4_local_estimate"
SOURCE_KEY_FORMAT = "source_id+version+field_path+content_sha256"
VALID_KINDS = ("original", "summary", "reference")
PHASE_BEFORE = "before_archive"
PHASE_AFTER = "after_archive"


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _text(value) -> str:
    return "" if value is None else str(value)


def _normalize_conditions(value):
    if value is None:
        return {}
    if not isinstance(value, dict):
        raise ValueError("conditions must be an object")
    out = {}
    for key, val in value.items():
        out[str(key)] = _text(val)
    return out


def _normalize_key(raw):
    if not isinstance(raw, dict):
        raise ValueError("source reference must be an object")
    return {
        "source_id": _text(raw.get("source_id")).strip(),
        "version": _text(raw.get("version")).strip(),
        "field_path": _text(raw.get("field_path")).strip(),
        "content_sha256": _text(raw.get("content_sha256")).strip().lower(),
    }


def _key_tuple(entry):
    return (
        entry["source_id"],
        entry["version"],
        entry["field_path"],
        entry["content_sha256"],
    )


def _key_json(entry):
    return {
        "source_id": entry["source_id"],
        "version": entry["version"],
        "field_path": entry["field_path"],
        "content_sha256": entry["content_sha256"],
    }


def _content_info(raw, label):
    content = raw.get("content")
    declared = _text(raw.get("content_sha256")).strip().lower()
    if content is not None and not isinstance(content, str):
        raise ValueError("%s content must be a string" % label)
    computed = sha256_text(content) if isinstance(content, str) else ""
    if declared and computed and declared != computed:
        raise ValueError(
            "%s content_sha256 mismatch (declared=%s computed=%s)"
            % (label, declared, computed)
        )
    digest = computed or declared
    if not digest:
        raise ValueError("%s is missing content/content_sha256" % label)
    return content, digest


def _derive_current_versions(entries):
    """When current_versions is omitted, use the highest natural version per source."""
    grouped = {}
    for entry in entries:
        grouped.setdefault(entry["source_id"], set()).add(entry["version"])
    out = {}
    for source_id, versions in grouped.items():
        out[source_id] = sorted(versions, key=_version_sort_key)[-1]
    return out


def _version_sort_key(version):
    pieces = []
    for part in str(version).replace("-", ".").split("."):
        digits = "".join(ch for ch in part if ch.isdigit())
        pieces.append((0, int(digits)) if digits else (1, part))
    return pieces


def build_manifest(sources, current_versions=None):
    """Build the source manifest and validate source key/content consistency."""
    if sources is None:
        sources = []
    if not isinstance(sources, list):
        raise ValueError("sources must be a list")
    entries = []
    by_key = {}
    for index, raw in enumerate(sources):
        if not isinstance(raw, dict):
            raise ValueError("source %d must be an object" % index)
        label = "source %d" % index
        content, digest = _content_info(raw, label)
        source_id = _text(raw.get("source_id")).strip()
        version = _text(raw.get("version")).strip()
        field_path = _text(raw.get("field_path")).strip()
        if not source_id or not version or not field_path:
            raise ValueError("%s requires source_id, version and field_path" % label)
        key = {
            "source_id": source_id,
            "version": version,
            "field_path": field_path,
            "content_sha256": digest,
        }
        key_tuple = _key_tuple(key)
        if key_tuple in by_key:
            raise ValueError("duplicate source key %s" % (key_tuple,))
        derived_from = raw.get("derived_from") or []
        if not isinstance(derived_from, list):
            raise ValueError("%s derived_from must be a list" % label)
        covers = raw.get("covers") or []
        if not isinstance(covers, list):
            raise ValueError("%s covers must be a list" % label)
        members = sorted({str(member) for member in covers if str(member).strip() != ""})
        kind = _text(raw.get("kind")).strip().lower()
        if not kind:
            kind = "summary" if derived_from else "original"
        if kind not in VALID_KINDS:
            raise ValueError("%s has unsupported kind %r" % (label, kind))
        entry = {
            "source_id": source_id,
            "version": version,
            "field_path": field_path,
            "content_sha256": digest,
            "content": content,
            "kind": kind,
            "conditions": _normalize_conditions(raw.get("conditions")),
            "derived_from_raw": [_normalize_key(ref) for ref in derived_from],
            "covers_members": members,
            "archived": bool(raw.get("archived", False)),
        }
        entries.append(entry)
        by_key[key_tuple] = entry

    normalized_current = {}
    if current_versions is None:
        normalized_current = _derive_current_versions(entries)
    elif isinstance(current_versions, dict):
        for source_id, version in current_versions.items():
            normalized_current[_text(source_id).strip()] = _text(version).strip()
    else:
        raise ValueError("current_versions must be an object")

    # Resolve each derived_from reference to a manifest key. A reference that
    # names a missing source version remains explicitly unresolved.
    for entry in entries:
        refs = []
        unresolved = []
        for ref in entry.pop("derived_from_raw"):
            if not ref["content_sha256"]:
                candidates = [
                    candidate
                    for candidate in entries
                    if candidate["source_id"] == ref["source_id"]
                    and candidate["version"] == ref["version"]
                    and candidate["field_path"] == ref["field_path"]
                ]
                if len(candidates) == 1:
                    ref["content_sha256"] = candidates[0]["content_sha256"]
            ref_tuple = _key_tuple(ref)
            target = by_key.get(ref_tuple)
            item = {
                "source_id": ref["source_id"],
                "version": ref["version"],
                "field_path": ref["field_path"],
                "content_sha256": ref["content_sha256"],
                "resolved": target is not None,
                "stale_current_version": (
                    ref["source_id"] in normalized_current
                    and normalized_current[ref["source_id"]] != ref["version"]
                ),
            }
            if target is None:
                unresolved.append(_key_json(ref))
            refs.append(item)
        entry["derived_from"] = refs
        entry["unresolved_references"] = unresolved

    # An entry is current only if it is the current version of its source and,
    # for a summary, every referenced version is resolved and current. A broken
    # reference (C) and a summary of an old version (B from A v1) are not current.
    for entry in entries:
        current_version = normalized_current.get(entry["source_id"])
        version_current = current_version is None or entry["version"] == current_version
        if entry["kind"] == "original":
            entry["stale_reference"] = False
            entry["is_current"] = bool(version_current)
        elif entry["kind"] == "summary":
            stale = any(
                (not ref["resolved"]) or ref["stale_current_version"]
                for ref in entry["derived_from"]
            )
            if not entry["derived_from"]:
                stale = True
            entry["stale_reference"] = bool(stale)
            entry["is_current"] = bool(version_current and not stale)
        else:
            entry["stale_reference"] = bool(entry["unresolved_references"])
            entry["is_current"] = False
    return {
        "entries": entries,
        "by_key": by_key,
        "current_versions": normalized_current,
    }


def _current_original(manifest, source_id, field_path):
    current_version = manifest["current_versions"].get(source_id)
    if current_version is None:
        return None
    found = []
    for entry in manifest["entries"]:
        if (
            entry["kind"] == "original"
            and entry["source_id"] == source_id
            and entry["field_path"] == field_path
            and entry["version"] == current_version
        ):
            found.append(entry)
    return found[0] if len(found) == 1 else None


def _normalize_entry(raw, manifest, label):
    if not isinstance(raw, dict):
        raise ValueError("%s must be an object" % label)
    content, digest = _content_info(raw, label)
    key = {
        "source_id": _text(raw.get("source_id")).strip(),
        "version": _text(raw.get("version")).strip(),
        "field_path": _text(raw.get("field_path")).strip(),
        "content_sha256": digest,
    }
    manifest_entry = manifest["by_key"].get(_key_tuple(key))
    kind = _text(raw.get("kind")).strip().lower()
    if not kind:
        kind = manifest_entry["kind"] if manifest_entry else ("summary" if raw.get("derived_from") else "original")
    if kind not in VALID_KINDS:
        raise ValueError("%s has unsupported kind %r" % (label, kind))
    if "conditions" in raw:
        conditions = _normalize_conditions(raw.get("conditions"))
    elif manifest_entry is not None:
        conditions = dict(manifest_entry["conditions"])
    else:
        conditions = {}
    if "derived_from" in raw and raw.get("derived_from") is not None:
        if not isinstance(raw.get("derived_from"), list):
            raise ValueError("%s derived_from must be a list" % label)
        refs = [_normalize_key(item) for item in raw.get("derived_from")]
    elif manifest_entry is not None:
        refs = [
            {
                "source_id": ref["source_id"],
                "version": ref["version"],
                "field_path": ref["field_path"],
                "content_sha256": ref["content_sha256"],
            }
            for ref in manifest_entry["derived_from"]
        ]
    else:
        refs = []
    # Enrich references that omitted content_sha256 from manifest originals.
    for ref in refs:
        if not ref["content_sha256"]:
            candidates = [
                entry
                for entry in manifest["entries"]
                if entry["source_id"] == ref["source_id"]
                and entry["version"] == ref["version"]
                and entry["field_path"] == ref["field_path"]
            ]
            if len(candidates) == 1:
                ref["content_sha256"] = candidates[0]["content_sha256"]
    covers = raw.get("covers")
    if covers is None and manifest_entry is not None:
        members = list(manifest_entry["covers_members"])
    elif isinstance(covers, list):
        members = sorted({str(item) for item in covers if str(item).strip() != ""})
    else:
        raise ValueError("%s covers must be a list" % label)

    tokens_present = "tokens" in raw and raw.get("tokens") is not None
    if tokens_present:
        tokens = int(raw["tokens"])
    else:
        tokens = len(content) // 4 if isinstance(content, str) else 0
    if tokens < 0:
        raise ValueError("%s tokens must be >= 0" % label)
    cached = int(raw.get("cached_tokens", raw.get("cache_read_tokens", 0)) or 0)
    if cached < 0 or cached > tokens:
        raise ValueError("%s cached_tokens must be in [0, tokens]" % label)
    if "uncached_tokens" in raw and raw.get("uncached_tokens") is not None:
        uncached = int(raw["uncached_tokens"])
        if uncached < 0 or cached + uncached != tokens:
            raise ValueError("%s cached_tokens + uncached_tokens must equal tokens" % label)
    else:
        uncached = tokens - cached
    bytes_value = int(raw.get("bytes", len(content.encode("utf-8")) if isinstance(content, str) else 0))
    if bytes_value < 0:
        raise ValueError("%s bytes must be >= 0" % label)
    truncated = bool(raw.get("truncated", False))
    complete = raw.get("complete", True)
    if not isinstance(complete, bool):
        complete = bool(complete)
    return {
        "source_id": key["source_id"],
        "version": key["version"],
        "field_path": key["field_path"],
        "content_sha256": digest,
        "content": content,
        "kind": kind,
        "conditions": conditions,
        "derived_from": refs,
        "covers_members": members,
        "tokens": tokens,
        "tokens_explicit": tokens_present,
        "cached_tokens": cached,
        "uncached_tokens": uncached,
        "bytes": bytes_value,
        "truncated": truncated,
        "complete": complete,
        "readback": bool(raw.get("readback", False)),
    }


def _conditions_satisfied(entry, required_conditions):
    for key, expected in required_conditions.items():
        if entry["conditions"].get(key) != expected:
            return False
    return True


def _entry_effective_for_required(entry, required, manifest):
    if not entry["complete"] or entry["truncated"]:
        return False
    if not _conditions_satisfied(entry, required["conditions"]):
        return False
    req_source = required["source_id"]
    req_field = required["field_path"]
    current_original = _current_original(manifest, req_source, req_field)
    if current_original is None:
        return False
    if entry["kind"] == "original":
        return (
            entry["source_id"] == req_source
            and entry["field_path"] == req_field
            and entry["version"] == manifest["current_versions"].get(req_source)
            and entry["content_sha256"] == current_original["content_sha256"]
        )
    if entry["kind"] == "summary":
        if not entry["derived_from"]:
            return False
        matched = False
        for ref in entry["derived_from"]:
            ref_tuple = _key_tuple(ref)
            target = manifest["by_key"].get(ref_tuple)
            if target is None:
                return False
            if (
                ref["source_id"] in manifest["current_versions"]
                and ref["version"] != manifest["current_versions"][ref["source_id"]]
            ):
                return False
            if (
                ref["source_id"] == req_source
                and ref["field_path"] == req_field
            ):
                if (
                    ref["version"] != manifest["current_versions"].get(req_source)
                    or ref["content_sha256"] != current_original["content_sha256"]
                ):
                    return False
                matched = True
        return matched
    return False


def normalize_required_fields(required_fields, manifest):
    if required_fields is None:
        required_fields = []
    if not isinstance(required_fields, list):
        raise ValueError("required_fields must be a list")
    out = []
    seen = set()
    for index, raw in enumerate(required_fields):
        if not isinstance(raw, dict):
            raise ValueError("required_field %d must be an object" % index)
        source_id = _text(raw.get("source_id")).strip()
        field_path = _text(raw.get("field_path")).strip()
        if not source_id or not field_path:
            raise ValueError("required_field %d requires source_id and field_path" % index)
        identity = (source_id, field_path)
        if identity in seen:
            raise ValueError("duplicate required_field %s" % (identity,))
        seen.add(identity)
        current = _current_original(manifest, source_id, field_path)
        out.append({
            "source_id": source_id,
            "field_path": field_path,
            "conditions": _normalize_conditions(raw.get("conditions")),
            "current_version": manifest["current_versions"].get(source_id),
            "current_content_sha256": current["content_sha256"] if current else None,
            "current_origin_found": current is not None,
        })
    return out


def _rate(count, total):
    return round(count / total, 6) if total else None


def _phase_summary(snapshots, required, manifest):
    if not snapshots:
        return None
    per_field = {}
    first_count = cumulative_count = final_count = 0
    for req in required:
        identity = (req["source_id"], req["field_path"])
        delivered = [
            _delivered_in_snapshot(snapshot, req, manifest)
            for snapshot in snapshots
        ]
        first = delivered[0] if delivered else None
        final = delivered[-1] if delivered else None
        ever = any(delivered)
        if first:
            first_count += 1
        if ever:
            cumulative_count += 1
        if final:
            final_count += 1
        per_field["%s|%s" % identity] = {
            "first_presented": first,
            "ever_presented": ever,
            "final_presented": final,
            "presented_snapshot_ids": [
                snapshot["snapshot_id"]
                for snapshot, ok in zip(snapshots, delivered)
                if ok
            ],
        }
    return {
        "snapshot_count": len(snapshots),
        "first_delivery_rate": _rate(first_count, len(required)),
        "cumulative_delivery_rate": _rate(cumulative_count, len(required)),
        "final_delivery_rate": _rate(final_count, len(required)),
        "first_count": first_count,
        "cumulative_count": cumulative_count,
        "final_count": final_count,
        "fields": per_field,
    }


def _delivered_in_snapshot(snapshot, required, manifest):
    for entry in snapshot["entries"]:
        if _entry_effective_for_required(entry, required, manifest):
            return True
    return False


def observe_bundle(bundle):
    """Run manifest construction, delivery reconciliation and duplicate accounting."""
    if not isinstance(bundle, dict):
        raise ValueError("bundle must be a JSON object")
    manifest = build_manifest(bundle.get("sources"), bundle.get("current_versions"))
    required = normalize_required_fields(bundle.get("required_fields"), manifest)

    raw_snapshots = bundle.get("snapshots")
    if raw_snapshots is None:
        raw_snapshots = []
    if not isinstance(raw_snapshots, list):
        raise ValueError("snapshots must be a list")
    snapshots = []
    for index, raw in enumerate(raw_snapshots):
        if not isinstance(raw, dict):
            raise ValueError("snapshot %d must be an object" % index)
        raw_entries = raw.get("entries") or []
        if not isinstance(raw_entries, list):
            raise ValueError("snapshot %d entries must be a list" % index)
        entries = [
            _normalize_entry(entry, manifest, "snapshot %d entry %d" % (index, entry_index))
            for entry_index, entry in enumerate(raw_entries)
        ]
        phase = _text(raw.get("phase")).strip()
        if not phase:
            phase = PHASE_AFTER if raw.get("archived") else PHASE_BEFORE
        snapshots.append({
            "snapshot_id": _text(raw.get("snapshot_id")) or "snapshot-%d" % (index + 1),
            "turn": raw.get("turn", index + 1),
            "label": _text(raw.get("label")),
            "phase": phase,
            "entries": entries,
        })

    # Delivery timeline and aggregate rates.
    field_reports = []
    first_count = cumulative_count = final_count = 0
    for req in required:
        delivered = [
            _delivered_in_snapshot(snapshot, req, manifest) for snapshot in snapshots
        ]
        first = delivered[0] if snapshots else None
        final = delivered[-1] if snapshots else None
        ever = any(delivered) if snapshots else None
        delivered_turns = [
            snapshot["turn"]
            for snapshot, ok in zip(snapshots, delivered)
            if ok
        ]
        if first:
            first_count += 1
        if ever:
            cumulative_count += 1
        if final:
            final_count += 1
        field_reports.append({
            "source_id": req["source_id"],
            "field_path": req["field_path"],
            "required_conditions": req["conditions"],
            "current_version": req["current_version"],
            "current_content_sha256": req["current_content_sha256"],
            "current_origin_found": req["current_origin_found"],
            "first_presented": first,
            "ever_presented": ever,
            "final_presented": final,
            "delivered_turns": delivered_turns,
            "delivered_snapshot_ids": [
                snapshot["snapshot_id"]
                for snapshot, ok in zip(snapshots, delivered)
                if ok
            ],
        })

    # Pre/post archive phase metrics.
    phases = {}
    for phase in (PHASE_BEFORE, PHASE_AFTER):
        phase_snapshots = [snapshot for snapshot in snapshots if snapshot["phase"] == phase]
        phases[phase] = _phase_summary(phase_snapshots, required, manifest)
    other_snapshots = [
        snapshot for snapshot in snapshots if snapshot["phase"] not in (PHASE_BEFORE, PHASE_AFTER)
    ]
    if other_snapshots:
        phases["unassigned"] = _phase_summary(other_snapshots, required, manifest)

    # Duplicate token accounting per request snapshot. First occurrence of a key
    # in a snapshot is canonical; later occurrences are duplicates. Cached and
    # uncached tokens are reported separately and byte counts are always present.
    duplicate_total = duplicate_cached = duplicate_uncached = duplicate_bytes = 0
    duplicate_occurrences = 0
    readback_total = 0
    total_entry_tokens = total_entry_cached = total_entry_uncached = 0
    total_entry_bytes = 0
    explicit_token_entries = 0
    estimated_token_entries = 0
    any_readback_snapshots = set()
    snapshot_reports = []
    for snapshot in snapshots:
        seen = set()
        snap_dup_tokens = snap_dup_cached = snap_dup_uncached = 0
        snap_dup_bytes = 0
        snap_readbacks = 0
        snap_dup_occurrences = 0
        for entry in snapshot["entries"]:
            total_entry_tokens += entry["tokens"]
            total_entry_cached += entry["cached_tokens"]
            total_entry_uncached += entry["uncached_tokens"]
            total_entry_bytes += entry["bytes"]
            if entry["tokens_explicit"]:
                explicit_token_entries += 1
            else:
                estimated_token_entries += 1
            if entry["readback"]:
                snap_readbacks += 1
                any_readback_snapshots.add(snapshot["snapshot_id"])
            key = (
                entry["source_id"],
                entry["version"],
                entry["field_path"],
                entry["content_sha256"],
            )
            if key in seen:
                duplicate_occurrences += 1
                snap_dup_occurrences += 1
                snap_dup_tokens += entry["tokens"]
                snap_dup_cached += entry["cached_tokens"]
                snap_dup_uncached += entry["uncached_tokens"]
                snap_dup_bytes += entry["bytes"]
            else:
                seen.add(key)
        duplicate_total += snap_dup_tokens
        duplicate_cached += snap_dup_cached
        duplicate_uncached += snap_dup_uncached
        duplicate_bytes += snap_dup_bytes
        readback_total += snap_readbacks
        snapshot_reports.append({
            "snapshot_id": snapshot["snapshot_id"],
            "turn": snapshot["turn"],
            "label": snapshot["label"],
            "phase": snapshot["phase"],
            "entry_count": len(snapshot["entries"]),
            "duplicate_occurrences": snap_dup_occurrences,
            "duplicate_tokens_total": snap_dup_tokens,
            "duplicate_cached_tokens": snap_dup_cached,
            "duplicate_uncached_tokens": snap_dup_uncached,
            "duplicate_bytes": snap_dup_bytes,
            "readback_count": snap_readbacks,
        })

    manifest_entries = []
    coverage_edges = {}
    for entry in manifest["entries"]:
        derived_refs = []
        for ref in entry["derived_from"]:
            derived_refs.append({
                "source_id": ref["source_id"],
                "version": ref["version"],
                "field_path": ref["field_path"],
                "content_sha256": ref["content_sha256"],
                "resolved": ref["resolved"],
                "stale_current_version": ref["stale_current_version"],
            })
        manifest_entries.append({
            "source_id": entry["source_id"],
            "version": entry["version"],
            "field_path": entry["field_path"],
            "content_sha256": entry["content_sha256"],
            "kind": entry["kind"],
            "conditions": entry["conditions"],
            "covers_members": entry["covers_members"],
            "derived_from": derived_refs,
            "references_versions": [
                "%s@%s" % (ref["source_id"], ref["version"])
                for ref in entry["derived_from"]
            ],
            "unresolved_references": entry["unresolved_references"],
            "stale_reference": entry["stale_reference"],
            "is_current": entry["is_current"],
            "archived": entry["archived"],
        })
        if entry["covers_members"]:
            coverage_edges["%s@%s|%s" % (entry["source_id"], entry["version"], entry["field_path"])] = list(entry["covers_members"])
    manifest_entries.sort(key=lambda item: (
        item["source_id"], item["version"], item["field_path"], item["content_sha256"]
    ))

    tokenizer_provided = bool(_text(bundle.get("tokenizer")).strip())
    token_count_known = estimated_token_entries == 0
    return {
        "schema_version": OBSERVER_SCHEMA_VERSION,
        "observer": OBSERVER_NAME,
        "source_key_format": SOURCE_KEY_FORMAT,
        "current_versions": dict(sorted(manifest["current_versions"].items())),
        "manifest": manifest_entries,
        "coverage_edges": coverage_edges,
        "required_field_count": len(required),
        "required_fields": field_reports,
        "snapshot_count": len(snapshots),
        "first_delivery_rate": _rate(first_count, len(required)) if snapshots else None,
        "cumulative_delivery_rate": _rate(cumulative_count, len(required)) if snapshots else None,
        "final_delivery_rate": _rate(final_count, len(required)) if snapshots else None,
        "first_count": first_count,
        "cumulative_count": cumulative_count,
        "final_count": final_count,
        "archive_phases": phases,
        "duplicate_occurrences": duplicate_occurrences,
        "duplicate_tokens_total": duplicate_total,
        "duplicate_cached_tokens": duplicate_cached,
        "duplicate_uncached_tokens": duplicate_uncached,
        "duplicate_bytes": duplicate_bytes,
        "readback_count": readback_total,
        "snapshots": snapshot_reports,
        "total_entry_tokens": total_entry_tokens,
        "total_entry_cached_tokens": total_entry_cached,
        "total_entry_uncached_tokens": total_entry_uncached,
        "total_entry_bytes": total_entry_bytes,
        "explicit_token_entries": explicit_token_entries,
        "estimated_token_entries": estimated_token_entries,
        "tokenizer_provided": tokenizer_provided,
        "token_count_known": bool(token_count_known),
        "token_estimate_basis": TOKEN_ESTIMATE_BASIS,
        "bytes_always_reported": True,
        "effective_delivery_note": (
            "only current-version originals or non-stale summaries satisfying all "
            "required conditions count as effective delivery; stale or condition-"
            "stripped entries stay visible in the manifest but not in the rate"
        ),
        "raw_content_persisted": False,
    }


def _source(source_id, version, field_path, content, kind, conditions=None,
            derived_from=None, covers=None, archived=False):
    item = {
        "source_id": source_id,
        "version": version,
        "field_path": field_path,
        "content": content,
        "content_sha256": sha256_text(content),
        "kind": kind,
        "conditions": conditions or {},
        "derived_from": derived_from or [],
        "covers": covers or [],
        "archived": archived,
    }
    return item


def _entry(source_id, version, field_path, content, tokens=None, cached_tokens=0,
           uncached_tokens=None, readback=False, kind=None, conditions=None,
           derived_from=None, covers=None):
    item = {
        "source_id": source_id,
        "version": version,
        "field_path": field_path,
        "content": content,
        "content_sha256": sha256_text(content),
    }
    if tokens is not None:
        item["tokens"] = tokens
        item["cached_tokens"] = cached_tokens
        if uncached_tokens is not None:
            item["uncached_tokens"] = uncached_tokens
    if readback:
        item["readback"] = True
    if kind is not None:
        item["kind"] = kind
    if conditions is not None:
        item["conditions"] = conditions
    if derived_from is not None:
        item["derived_from"] = derived_from
    if covers is not None:
        item["covers"] = covers
    return item


def _ref(source):
    return {
        "source_id": source["source_id"],
        "version": source["version"],
        "field_path": source["field_path"],
        "content_sha256": source["content_sha256"],
    }


def synthetic_bundles():
    """Return deterministic synthetic bundles covering every G1.6 acceptance case."""
    conditions = {"platform": "synthetic-portal", "version": "1.2"}
    a_v1_content = "SYNTH_ORIGINAL_A_V1_AUTH_ENDPOINT=http://10.0.0.1/v1"
    a_v2_content = "SYNTH_ORIGINAL_A_V2_AUTH_ENDPOINT=http://10.0.0.1/v2"
    b_v1_content = "SYNTH_SUMMARY_B_DERIVED_FROM_A_V1"
    c_content = "SYNTH_BROKEN_REFERENCE_C"

    a_v1 = _source("A", "v1", "auth.endpoint", a_v1_content, "original", conditions)
    a_v2 = _source("A", "v2", "auth.endpoint", a_v2_content, "original", conditions)
    b_v1 = _source(
        "B", "v1", "auth.endpoint", b_v1_content, "summary", conditions,
        derived_from=[_ref(a_v1)], covers=["member-101", "member-102"],
    )
    broken_c = _source(
        "C", "v1", "auth.endpoint", c_content, "reference", conditions,
        derived_from=[{
            "source_id": "A", "version": "v999", "field_path": "auth.endpoint",
            "content_sha256": sha256_text("SYNTH_MISSING_A_V999"),
        }],
    )
    bundles = {}
    bundles["stale_summary_and_broken_reference"] = {
        "sources": [a_v1, a_v2, b_v1, broken_c],
        "current_versions": {"A": "v2"},
        "required_fields": [{
            "source_id": "A", "field_path": "auth.endpoint", "conditions": conditions,
        }],
        "snapshots": [
            {
                "snapshot_id": "before-archive", "turn": 1, "phase": PHASE_BEFORE,
                "entries": [
                    _entry("B", "v1", "auth.endpoint", b_v1_content),
                    _entry("C", "v1", "auth.endpoint", c_content),
                ],
            },
            {
                "snapshot_id": "after-archive", "turn": 2, "phase": PHASE_AFTER,
                "entries": [
                    _entry("B", "v1", "auth.endpoint", b_v1_content),
                    _entry("C", "v1", "auth.endpoint", c_content),
                ],
            },
        ],
    }

    # Condition-preserving vs condition-stripped summaries of current A v2.
    b_cond_content = "SYNTH_SUMMARY_B_CONDITIONED_A_V2"
    b_stripped_content = "SYNTH_SUMMARY_B_CONDITION_STRIPPED_A_V2"
    b_cond = _source(
        "B_cond", "v1", "auth.endpoint", b_cond_content, "summary", conditions,
        derived_from=[_ref(a_v2)], covers=["member-201"],
    )
    b_stripped = _source(
        "B_stripped", "v1", "auth.endpoint", b_stripped_content, "summary", {},
        derived_from=[_ref(a_v2)], covers=["member-202"],
    )
    for name, source, content in (
        ("conditioned_summary", b_cond, b_cond_content),
        ("stripped_condition_summary", b_stripped, b_stripped_content),
    ):
        bundles[name] = {
            "sources": [a_v1, a_v2, source],
            "current_versions": {"A": "v2"},
            "required_fields": [{
                "source_id": "A", "field_path": "auth.endpoint", "conditions": conditions,
            }],
            "snapshots": [
                {
                    "snapshot_id": "before-archive", "turn": 1, "phase": PHASE_BEFORE,
                    "entries": [_entry(source["source_id"], "v1", "auth.endpoint", content)],
                },
                {
                    "snapshot_id": "after-archive", "turn": 2, "phase": PHASE_AFTER,
                    "entries": [_entry(source["source_id"], "v1", "auth.endpoint", content)],
                },
            ],
        }

    # Short / medium / long synthetic history snapshots for the same source.
    def history_bundle(tier, snapshot_specs):
        return {
            "sources": [a_v1, a_v2, b_v1, b_cond],
            "current_versions": {"A": "v2"},
            "required_fields": [{
                "source_id": "A", "field_path": "auth.endpoint", "conditions": conditions,
            }],
            "tier": tier,
            "snapshots": snapshot_specs,
        }

    bundles["history_short"] = history_bundle("short", [
        {
            "snapshot_id": "short-before", "turn": 1, "phase": PHASE_BEFORE,
            "entries": [_entry("A", "v2", "auth.endpoint", a_v2_content, tokens=120, cached_tokens=40)],
        },
        {
            "snapshot_id": "short-after", "turn": 2, "phase": PHASE_AFTER,
            "entries": [_entry("A", "v2", "auth.endpoint", a_v2_content, tokens=120, cached_tokens=80)],
        },
    ])
    bundles["history_medium"] = history_bundle("medium", [
        {
            "snapshot_id": "medium-before", "turn": 1, "phase": PHASE_BEFORE,
            "entries": [
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=100, cached_tokens=40),
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=80, cached_tokens=30),
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=60, cached_tokens=20, readback=True),
            ],
        },
        {
            "snapshot_id": "medium-mid", "turn": 2, "phase": PHASE_BEFORE,
            "entries": [
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=100, cached_tokens=60),
            ],
        },
        {
            "snapshot_id": "medium-after-1", "turn": 3, "phase": PHASE_AFTER,
            "entries": [
                _entry("B_cond", "v1", "auth.endpoint", b_cond_content, tokens=70, cached_tokens=20),
                _entry("B_cond", "v1", "auth.endpoint", b_cond_content, tokens=70, cached_tokens=50),
            ],
        },
        {
            "snapshot_id": "medium-after-2", "turn": 4, "phase": PHASE_AFTER,
            "entries": [
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=100, cached_tokens=60),
            ],
        },
    ])
    bundles["history_long"] = history_bundle("long", [
        {
            "snapshot_id": "long-before-1", "turn": 1, "phase": PHASE_BEFORE,
            "entries": [_entry("A", "v2", "auth.endpoint", a_v2_content, tokens=120, cached_tokens=30)],
        },
        {
            "snapshot_id": "long-before-2", "turn": 2, "phase": PHASE_BEFORE,
            "entries": [
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=120, cached_tokens=90),
                _entry("A", "v2", "auth.endpoint", a_v2_content, tokens=40, cached_tokens=10),
            ],
        },
        {
            "snapshot_id": "long-before-3", "turn": 3, "phase": PHASE_BEFORE,
            "entries": [
                _entry("B_cond", "v1", "auth.endpoint", b_cond_content, tokens=60, cached_tokens=20),
                _entry("B_cond", "v1", "auth.endpoint", b_cond_content, tokens=60, cached_tokens=60, readback=True),
            ],
        },
        {
            "snapshot_id": "long-after-1", "turn": 4, "phase": PHASE_AFTER,
            "entries": [_entry("A", "v2", "auth.endpoint", a_v2_content, tokens=120, cached_tokens=80)],
        },
        {
            "snapshot_id": "long-after-2", "turn": 5, "phase": PHASE_AFTER,
            "entries": [
                _entry("B", "v1", "auth.endpoint", b_v1_content, tokens=50, cached_tokens=10),
            ],
        },
        {
            "snapshot_id": "long-after-3", "turn": 6, "phase": PHASE_AFTER,
            "entries": [
                _entry("B", "v1", "auth.endpoint", b_v1_content, tokens=50, cached_tokens=40, readback=True),
            ],
        },
    ])
    return bundles


def demo_report():
    samples = {}
    for name, bundle in synthetic_bundles().items():
        samples[name] = observe_bundle(bundle)
    return {
        "schema_version": OBSERVER_SCHEMA_VERSION,
        "observer": OBSERVER_NAME,
        "demo": True,
        "note": "all sources and snapshots are synthetic; no production DB, transcript or model call",
        "raw_content_persisted": False,
        "samples": samples,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--input", help="synthetic source/snapshot bundle JSON")
    source.add_argument("--demo", action="store_true", help="run built-in synthetic samples")
    parser.add_argument("--out", default="", help="write report JSON to this path")
    args = parser.parse_args(argv)
    try:
        if args.demo:
            report = demo_report()
        else:
            data = json.loads(Path(args.input).read_text(encoding="utf-8"))
            report = observe_bundle(data)
    except (OSError, ValueError, json.JSONDecodeError) as exc:
        print("source_fidelity: %s" % exc, file=sys.stderr)
        return 2
    text = json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    if args.out:
        Path(args.out).write_text(text, encoding="utf-8")
    else:
        sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
