#!/usr/bin/env python3
"""Frozen, reproducible bench manifest for a run tag.

The manifest stores only non-sensitive identifiers and digests: git commit and
worktree diff hash, provider/model/base_url (credentials stripped), actual
response model id (or a reason when it was not observed), request parameters,
SHA-256 digests of the normalized system prompt and tool schemas, price-table
version, time/cost limits, retry/concurrency configuration and the fixture
version summary. Prompt text, tool schemas, API keys, cookies and bodies are
never written to the manifest.
"""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import urlsplit, urlunsplit

REPO_DIR = Path(__file__).resolve().parents[2]
BENCH_DIR = REPO_DIR / "bench"
RUN_DIR = BENCH_DIR / "runs"
FIXTURE_DIR = BENCH_DIR / "fixtures"

MANIFEST_SCHEMA_VERSION = 1
RETRY_KEYS = (
    "connect_attempts", "connect_interval_ms",
    "empty_attempts", "empty_interval_ms",
    "stream_attempts", "stream_interval_ms",
)
CONCURRENCY_KEYS = ("repeats", "slots", "concurrency", "max_parallel")


def canonical_json(value) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def normalize_text(value) -> str:
    if isinstance(value, list):
        value = "\n\n".join(str(item) for item in value)
    elif not isinstance(value, str):
        value = canonical_json(value)
    text = value.replace("\r\n", "\n").replace("\r", "\n")
    lines = [line.rstrip() for line in text.split("\n")]
    return "\n".join(lines).strip("\n")


def hash_system_prompt(system) -> str:
    if system is None:
        system = ""
    return sha256_text(normalize_text(system))


def hash_tool_schemas(tools) -> str:
    if tools is None:
        tools = []
    if isinstance(tools, dict):
        payload = {name: tools[name] for name in sorted(tools)}
    else:
        payload = tools
    return sha256_text(canonical_json(payload))


def _text_from_blocks(value) -> str:
    """Extract text from Anthropic/OpenAI system content shapes."""
    if isinstance(value, str):
        return value
    if isinstance(value, list):
        parts = [_text_from_blocks(item) for item in value]
        return "\n\n".join(part for part in parts if part)
    if isinstance(value, dict):
        if isinstance(value.get("text"), str):
            return value["text"]
        if "content" in value:
            return _text_from_blocks(value["content"])
    return ""


def parse_llm_request(raw_request) -> dict:
    """Extract the manifest-relevant parts of one captured model request.

    Returns only normalized system prompt text, provider-neutral tool schemas,
    requested parameters, and a parsed flag. The raw message history, tool
    results and any credentials in the body are never returned.
    """
    result = {
        "parsed": False,
        "system_prompt": "",
        "tool_schemas": [],
        "params": {"temperature": None, "top_p": None, "max_tokens": None},
    }
    if not raw_request:
        return result
    try:
        payload = json.loads(raw_request) if isinstance(raw_request, str) else raw_request
    except (TypeError, json.JSONDecodeError):
        return result
    if not isinstance(payload, dict):
        return result
    result["parsed"] = True
    system_parts = []
    if payload.get("system") is not None:
        system_parts.append(_text_from_blocks(payload.get("system")))
    if isinstance(payload.get("instructions"), str):
        system_parts.append(payload["instructions"])
    messages = payload.get("messages")
    if isinstance(messages, list):
        for message in messages:
            if isinstance(message, dict) and message.get("role") in ("system", "developer"):
                system_parts.append(_text_from_blocks(message.get("content")))
    result["system_prompt"] = normalize_text("\n\n".join(p for p in system_parts if p))

    raw_tools = payload.get("tools")
    tools = []
    if isinstance(raw_tools, list):
        for tool in raw_tools:
            if not isinstance(tool, dict):
                continue
            fn = tool.get("function") if isinstance(tool.get("function"), dict) else None
            if fn:
                name = fn.get("name")
                description = fn.get("description") or ""
                schema = fn.get("parameters") or {}
            else:
                name = tool.get("name")
                description = tool.get("description") or ""
                schema = tool.get("input_schema")
                if schema is None:
                    schema = tool.get("parameters") or {}
            if not name:
                continue
            tools.append({"name": str(name), "description": str(description),
                          "input_schema": schema})
    result["tool_schemas"] = tools
    for key in ("temperature", "top_p"):
        if key in payload:
            result["params"][key] = payload[key]
    for key in ("max_tokens", "max_completion_tokens", "max_output_tokens"):
        if key in payload and payload[key] is not None:
            result["params"]["max_tokens"] = payload[key]
            break
    return result


def _model_from_obj(value) -> str:
    if isinstance(value, dict):
        model = value.get("model")
        if isinstance(model, str) and model.strip():
            return model.strip()
        for key in ("message", "response"):
            found = _model_from_obj(value.get(key))
            if found:
                return found
    elif isinstance(value, list):
        for item in value:
            found = _model_from_obj(item)
            if found:
                return found
    return ""


def extract_actual_model_id(raw_response) -> str:
    """Read the model id the provider actually answered with (JSON or SSE)."""
    if not raw_response:
        return ""
    text = raw_response if isinstance(raw_response, str) else str(raw_response)
    text = text.strip()
    if not text:
        return ""
    try:
        found = _model_from_obj(json.loads(text))
        if found:
            return found
    except json.JSONDecodeError:
        pass
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith("event:"):
            continue
        if line.startswith("data:"):
            payload = line[5:].strip()
        elif line.startswith("{"):
            payload = line
        else:
            continue
        if payload == "[DONE]":
            continue
        try:
            found = _model_from_obj(json.loads(payload))
        except json.JSONDecodeError:
            continue
        if found:
            return found
    match = re.search(r'"model"\s*:\s*"([^"\n]+)"', text)
    return match.group(1) if match else ""


def runtime_metadata_from_details(records, records_available=None) -> dict:
    """Aggregate runtime prompt/tool-schema hashes and the response model id."""
    prompt_hashes = set()
    tool_hashes = set()
    model_ids = set()
    roles = set()
    reasons = set()
    params = {"temperature": None, "top_p": None, "max_tokens": None}
    parsed_requests = 0
    sampled = 0
    for record in records or []:
        if not isinstance(record, dict):
            continue
        sampled += 1
        role = str(record.get("worker") or record.get("profile_name") or "")
        if role:
            roles.add(role)
        parsed = parse_llm_request(record.get("raw_request") or "")
        if parsed["parsed"]:
            parsed_requests += 1
            prompt_hashes.add(hash_system_prompt(parsed["system_prompt"]))
            tool_hashes.add(hash_tool_schemas(parsed["tool_schemas"]))
            if not parsed["system_prompt"]:
                reasons.add("system_prompt_empty_in_raw_request")
            for key, value in parsed["params"].items():
                if params.get(key) is None and value is not None:
                    params[key] = value
        else:
            reasons.add("raw_request_unavailable")
        model_id = extract_actual_model_id(record.get("raw_response") or "")
        if model_id:
            model_ids.add(model_id)
        else:
            reasons.add("actual_model_id_missing_in_raw_response")
    if sampled == 0:
        reasons.add("no_llm_records_captured")
    prompt_variants = sorted(prompt_hashes)
    tool_variants = sorted(tool_hashes)
    models = sorted(model_ids)
    if not models:
        reason = "no llm_records captured" if sampled == 0 else "no model field in captured raw_response"
    elif len(models) > 1:
        reason = "multiple model ids observed: " + ",".join(models)
    else:
        reason = ""
    return {
        "source": "ghoul_llm_records",
        "records_available": records_available if records_available is not None else sampled,
        "records_sampled": sampled,
        "requests_parsed": parsed_requests,
        "roles": sorted(roles),
        "system_prompt_sha256": sha256_text(canonical_json(prompt_variants)) if prompt_variants else "",
        "system_prompt_variants": len(prompt_variants),
        "tool_schemas_sha256": sha256_text(canonical_json(tool_variants)) if tool_variants else "",
        "tool_schema_variants": len(tool_variants),
        "actual_model_id": models[0] if len(models) == 1 else ",".join(models),
        "actual_model_id_reason": reason,
        "actual_model_ids": models,
        "params": params,
        "reasons": sorted(reasons),
    }


def safe_tag(tag: str) -> str:
    cleaned = re.sub(r"[^A-Za-z0-9_.-]+", "_", str(tag or "manual")).strip("._")
    return cleaned or "manual"


def sanitize_base_url(url) -> str:
    if not url:
        return ""
    raw = str(url).strip()
    try:
        parts = urlsplit(raw)
    except ValueError:
        return ""
    host = parts.hostname or ""
    if not host:
        return ""
    if ":" in host and not host.startswith("["):
        host = "[" + host + "]"
    try:
        port = parts.port
    except ValueError:
        port = None
    netloc = host + (":%d" % port if port else "")
    # Drop userinfo and query/fragment: either can carry credentials/tokens.
    return urlunsplit((parts.scheme, netloc, parts.path, "", ""))


def _git(repo_dir: Path, *args) -> bytes:
    try:
        proc = subprocess.run(
            ["git", "-C", str(repo_dir), *args],
            capture_output=True, timeout=15,
        )
        return proc.stdout if proc.returncode == 0 else b""
    except (OSError, subprocess.SubprocessError):
        return b""


def git_info(repo_dir=None) -> dict:
    repo = Path(repo_dir) if repo_dir else REPO_DIR
    commit = _git(repo, "rev-parse", "HEAD").decode("utf-8", "replace").strip() or "unknown"
    tracked_diff = _git(repo, "diff", "--binary", "HEAD")
    untracked_raw = _git(repo, "ls-files", "--others", "--exclude-standard", "-z")
    untracked = {}
    for raw_name in untracked_raw.split(b"\0"):
        if not raw_name:
            continue
        name = raw_name.decode("utf-8", "replace")
        path = repo / name
        try:
            untracked[name] = sha256_bytes(path.read_bytes())
        except OSError:
            untracked[name] = "unreadable"
    worktree = {
        "tracked_diff_sha256": sha256_bytes(tracked_diff),
        "tracked_diff_bytes": len(tracked_diff),
        "untracked_sha256": untracked,
    }
    return {
        "commit": commit,
        "worktree_diff_sha256": sha256_text(canonical_json(worktree)),
        "worktree": worktree,
    }


def fixture_version_summary(paths=None) -> dict:
    if paths is None:
        paths = sorted(FIXTURE_DIR.glob("*.json")) if FIXTURE_DIR.exists() else []
    entries = {}
    for path in sorted(Path(p) for p in paths):
        try:
            raw = path.read_bytes()
        except OSError:
            continue
        fixture_id = path.stem
        try:
            parsed = json.loads(raw.decode("utf-8"))
            if isinstance(parsed, dict) and parsed.get("id"):
                fixture_id = str(parsed["id"])
        except (UnicodeDecodeError, json.JSONDecodeError):
            pass
        entries[fixture_id] = sha256_bytes(raw)
    return {
        "count": len(entries),
        "fixtures": entries,
        "digest": sha256_text(canonical_json(entries)),
    }


def _pick(mapping, keys):
    if not isinstance(mapping, dict):
        return {}
    return {key: mapping.get(key) for key in keys if key in mapping}


def _limited(mapping, keys):
    if not isinstance(mapping, dict):
        return {}
    return {key: mapping[key] for key in keys if key in mapping}


def build_manifest(config: dict, *, repo_dir=None, fixture_paths=None,
                   collected_at=None) -> dict:
    cfg = config or {}
    params = cfg.get("params") if isinstance(cfg.get("params"), dict) else cfg
    runtime = cfg.get("runtime") if isinstance(cfg.get("runtime"), dict) else {}
    runtime_params = runtime.get("params") if isinstance(runtime.get("params"), dict) else {}
    limits = cfg.get("limits") if isinstance(cfg.get("limits"), dict) else cfg
    if runtime:
        actual_model_id = str(runtime.get("actual_model_id") or "")
        actual_reason = str(runtime.get("actual_model_id_reason") or "")
    else:
        actual_model_id = str(cfg.get("actual_model_id") or "")
        actual_reason = str(cfg.get("actual_model_id_reason") or "")
    if not actual_model_id and not actual_reason:
        actual_reason = "not_observed"
    def param(name):
        value = runtime_params.get(name)
        return value if value is not None else params.get(name)
    system_prompt_sha256 = runtime.get("system_prompt_sha256") or \
        hash_system_prompt(cfg.get("system_prompt"))
    tool_schemas_sha256 = runtime.get("tool_schemas_sha256") or \
        hash_tool_schemas(cfg.get("tool_schemas", cfg.get("tools")))
    runtime_capture = {
        "source": str(runtime.get("source") or "configured_input"),
        "records_available": runtime.get("records_available"),
        "records_sampled": runtime.get("records_sampled"),
        "requests_parsed": runtime.get("requests_parsed"),
        "roles": runtime.get("roles") or [],
        "system_prompt_variants": runtime.get("system_prompt_variants"),
        "tool_schema_variants": runtime.get("tool_schema_variants"),
        "actual_model_ids": runtime.get("actual_model_ids") or
        ([actual_model_id] if actual_model_id else []),
        "reasons": runtime.get("reasons") or [],
    }
    model_info = {
        "provider": str(cfg.get("provider") or ""),
        "model": str(cfg.get("model") or ""),
        "base_url": sanitize_base_url(cfg.get("base_url")),
        "actual_model_id": actual_model_id,
        "actual_model_id_reason": actual_reason,
    }
    if cfg.get("providers"):
        model_info["providers"] = cfg.get("providers")
    if cfg.get("provider_routing"):
        model_info["provider_routing"] = cfg.get("provider_routing")
    manifest = {
        "schema_version": MANIFEST_SCHEMA_VERSION,
        "git": git_info(repo_dir),
        "model": model_info,
        "params": {
            "temperature": param("temperature"),
            "top_p": param("top_p"),
            "max_tokens": param("max_tokens"),
        },
        "system_prompt_sha256": system_prompt_sha256,
        "tool_schemas_sha256": tool_schemas_sha256,
        "runtime_capture": runtime_capture,
        "price_table_version": str(cfg.get("price_table_version") or "unversioned"),
        "limits": {
            "time_limit_seconds": limits.get("time_limit_seconds"),
            "cost_limit": limits.get("cost_limit"),
            "currency": limits.get("currency"),
        },
        "retry": _pick(cfg.get("retry"), RETRY_KEYS),
        "concurrency": _pick(cfg.get("concurrency"), CONCURRENCY_KEYS),
        "fixtures": fixture_version_summary(fixture_paths),
        "collected_at": collected_at or cfg.get("collected_at") or
        datetime.now(timezone.utc).isoformat(timespec="seconds"),
    }
    manifest["manifest_sha256"] = manifest_digest(manifest)
    return manifest


def manifest_digest(manifest: dict) -> str:
    stable = {k: v for k, v in manifest.items()
              if k not in ("manifest_sha256", "collected_at")}
    return sha256_text(canonical_json(stable))


def write_tag_manifest(tag: str, manifest: dict, run_dir=None) -> Path:
    base = Path(run_dir) if run_dir else RUN_DIR
    path = base / safe_tag(tag) / "manifest.json"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(manifest, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
                    encoding="utf-8")
    return path


def load_tag_manifest(tag: str, run_dir=None):
    if not tag:
        return None
    base = Path(run_dir) if run_dir else RUN_DIR
    path = base / safe_tag(tag) / "manifest.json"
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return None
    return data if isinstance(data, dict) else None


def _env_get(environ, name, default=""):
    value = environ.get(name, default)
    return value.strip() if isinstance(value, str) else default


def _env_int(environ, name):
    value = _env_get(environ, name)
    try:
        return int(value) if value != "" else None
    except ValueError:
        return None


def _env_float(environ, name):
    value = _env_get(environ, name)
    try:
        return float(value) if value != "" else None
    except ValueError:
        return None


def config_from_env(environ=None, *, repeats=1, slots=None) -> dict:
    env = os.environ if environ is None else environ
    system_prompt = ""
    prompt_file = _env_get(env, "BENCH_SYSTEM_PROMPT_FILE")
    if prompt_file and Path(prompt_file).exists():
        system_prompt = Path(prompt_file).read_text(encoding="utf-8")
    elif _env_get(env, "BENCH_SYSTEM_PROMPT"):
        system_prompt = _env_get(env, "BENCH_SYSTEM_PROMPT")
    tool_schemas = []
    tools_file = _env_get(env, "BENCH_TOOL_SCHEMAS_FILE")
    if tools_file and Path(tools_file).exists():
        try:
            tool_schemas = json.loads(Path(tools_file).read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            tool_schemas = []
    actual_model_id = _env_get(env, "BENCH_ACTUAL_MODEL_ID")
    retry = {key: None for key in RETRY_KEYS}
    for key in RETRY_KEYS:
        retry[key] = _env_int(env, "BENCH_RETRY_" + key.upper())
    concurrency = {
        "repeats": int(repeats),
        "slots": slots if slots is not None else (_env_int(env, "BENCH_CONCURRENCY") or 1),
    }
    return {
        "provider": _env_get(env, "GHOUL_LLM_PROVIDER") or _env_get(env, "ARTEX_LLM_PROVIDER"),
        "model": _env_get(env, "GHOUL_LLM_MODEL") or _env_get(env, "ARTEX_LLM_MODEL"),
        "base_url": _env_get(env, "GHOUL_LLM_BASE_URL") or _env_get(env, "ARTEX_LLM_BASE_URL"),
        "actual_model_id": actual_model_id,
        "actual_model_id_reason": "" if actual_model_id else "not_observed: no provider response model id recorded",
        "params": {
            "temperature": _env_float(env, "BENCH_TEMPERATURE"),
            "top_p": _env_float(env, "BENCH_TOP_P"),
            "max_tokens": _env_int(env, "BENCH_MAX_TOKENS"),
        },
        "system_prompt": system_prompt,
        "tool_schemas": tool_schemas,
        "price_table_version": _env_get(env, "BENCH_PRICE_TABLE_VERSION") or "unversioned",
        "limits": {
            "time_limit_seconds": _env_int(env, "BENCH_TIME_LIMIT_SECONDS") or _env_int(env, "BENCH_DEFAULT_TIMEOUT"),
            "cost_limit": _env_float(env, "BENCH_COST_LIMIT"),
            "currency": _env_get(env, "BENCH_CURRENCY") or None,
        },
        "retry": retry,
        "concurrency": concurrency,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tag", default="", help="write bench/runs/<tag>/manifest.json")
    parser.add_argument("--config", default="", help="JSON config file; default is environment")
    parser.add_argument("--runs-dir", default=str(RUN_DIR))
    parser.add_argument("--repo-dir", default=str(REPO_DIR))
    parser.add_argument("--fixtures", nargs="*")
    parser.add_argument("--stdout", action="store_true")
    args = parser.parse_args()
    if args.config:
        config = json.loads(Path(args.config).read_text(encoding="utf-8"))
    else:
        config = config_from_env()
    manifest = build_manifest(config, repo_dir=args.repo_dir, fixture_paths=args.fixtures or None)
    if args.tag:
        path = write_tag_manifest(args.tag, manifest, args.runs_dir)
        print(str(path))
    if args.stdout or not args.tag:
        sys.stdout.write(json.dumps(manifest, ensure_ascii=False, indent=2, sort_keys=True) + "\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
