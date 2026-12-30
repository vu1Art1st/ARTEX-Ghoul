#!/usr/bin/env python3
"""Multi-provider bench LLM configuration and per-task profile rotation.

Bench can configure several LLM profiles at once (for example the same model
behind different gateway pools) and assign them to tasks in rotation, with the
remaining profiles kept as a task-level failover chain.

Two environment forms are supported:
  BENCH_LLM_PROVIDERS=cn:hy4.1-flash,global:hy4.1-flash,cn:hy4.1-flash-paid
    (bare model names, or name=model entries; provider/base_url/key come from the
     existing GHOUL_LLM_PROVIDER/GHOUL_LLM_BASE_URL/OPENAI_API_KEY settings)
  BENCH_LLM_PROVIDERS_JSON=[{"name":"cn","provider":"openai",
    "model":"cn:hy4.1-flash","base_url":"...","api_key_env":"OPENAI_API_KEY"}]
"""

import json
import os
import re
from urllib.parse import urlsplit, urlunsplit


def _get(env, name, default=""):
    value = env.get(name, default)
    return value.strip() if isinstance(value, str) else default


def _truthy(value, default=True):
    text = str(value or "").strip().lower()
    if not text:
        return default
    return text not in ("0", "false", "no", "off")


def _sanitize_name(value):
    text = re.sub(r"[^A-Za-z0-9_.-]+", "-", str(value or "").strip()).strip("-")
    return text or "provider"


def _default_provider(env):
    return _get(env, "GHOUL_LLM_PROVIDER") or _get(env, "ARTEX_LLM_PROVIDER") or "openai"


def _default_base_url(env):
    return _get(env, "GHOUL_LLM_BASE_URL") or _get(env, "ARTEX_LLM_BASE_URL")


def _default_api_key(env, provider):
    if str(provider).lower() == "anthropic":
        return _get(env, "ANTHROPIC_API_KEY") or _get(env, "GHOUL_LLM_API_KEY")
    return _get(env, "OPENAI_API_KEY") or _get(env, "GHOUL_LLM_API_KEY")


def _clean_base_url(url):
    text = str(url or "").strip()
    if not text:
        return ""
    parts = urlsplit(text)
    if not parts.scheme or not parts.netloc:
        return text
    host = parts.hostname or ""
    if ":" in host and not host.startswith("["):
        host = "[" + host + "]"
    if parts.port:
        host += ":%d" % parts.port
    return urlunsplit((parts.scheme, host, parts.path, "", ""))


def _entry(env, raw, index, total):
    if not isinstance(raw, dict):
        raise ValueError("provider entry %d must be an object" % index)
    model = str(raw.get("model") or "").strip()
    if not model:
        raise ValueError("provider entry %d is missing model" % index)
    provider = str(raw.get("provider") or raw.get("format") or _default_provider(env)).strip()
    if not provider:
        raise ValueError("provider entry %d is missing provider/format" % index)
    name = str(raw.get("name") or "").strip()
    if not name:
        name = "bench-" + _sanitize_name(model)
    base_url = str(raw.get("base_url") or _default_base_url(env)).strip()
    if "api_key" in raw and raw.get("api_key") is not None:
        api_key = str(raw.get("api_key") or "").strip()
    elif raw.get("api_key_env"):
        api_key = _get(env, str(raw.get("api_key_env")))
    else:
        api_key = _default_api_key(env, provider)
    if not api_key:
        raise ValueError("provider %r has no api key (set api_key_env or OPENAI_API_KEY/ANTHROPIC_API_KEY)" % name)
    streaming = _truthy(raw.get("streaming"), _truthy(_get(env, "GHOUL_LLM_STREAM"), True)) if "streaming" in raw else _truthy(_get(env, "GHOUL_LLM_STREAM"), True)
    priority = raw.get("priority")
    if priority is None:
        priority = total - index + 1
    return {
        "name": name,
        "provider": provider,
        "model": model,
        "base_url": base_url,
        "proxy": str(raw.get("proxy") or _get(env, "GHOUL_LLM_PROXY")).strip(),
        "api_key": api_key,
        "streaming": streaming,
        "priority": int(priority),
        "pool_exclude": bool(raw.get("pool_exclude", False)),
        "max_tokens": int(raw.get("max_tokens") or 0),
        "context_window_k": int(raw.get("context_window_k") or 0),
        "thinking_type": str(raw.get("thinking_type") or ""),
        "reasoning_effort": str(raw.get("reasoning_effort") or ""),
        "rate_per_second": float(raw.get("rate_per_second") or 0),
        "rate_per_minute": float(raw.get("rate_per_minute") or 0),
    }


def load_providers(env=None):
    """Return configured bench providers in priority order, or [] for legacy single env."""
    env = os.environ if env is None else env
    raw_json = _get(env, "BENCH_LLM_PROVIDERS_JSON")
    entries = []
    if raw_json:
        try:
            parsed = json.loads(raw_json)
        except json.JSONDecodeError as exc:
            raise ValueError("BENCH_LLM_PROVIDERS_JSON is not valid JSON: %s" % exc)
        if not isinstance(parsed, list) or not parsed:
            raise ValueError("BENCH_LLM_PROVIDERS_JSON must be a non-empty list")
        for index, item in enumerate(parsed, 1):
            entries.append(_entry(env, item, index, len(parsed)))
    else:
        raw_list = _get(env, "BENCH_LLM_PROVIDERS")
        if not raw_list:
            return []
        tokens = [part.strip() for part in re.split(r"[,;\n]+", raw_list) if part.strip()]
        if not tokens:
            return []
        for index, token in enumerate(tokens, 1):
            if "=" in token:
                name, model = token.split("=", 1)
                name, model = name.strip(), model.strip()
            else:
                name, model = "", token.strip()
            entries.append(_entry(env, {"name": name, "model": model}, index, len(tokens)))
    seen = {}
    for entry in entries:
        base = entry["name"]
        count = seen.get(base, 0)
        if count:
            entry["name"] = "%s-%d" % (base, count + 1)
        seen[base] = count + 1
    return entries


def profile_body(provider, existing_id=None):
    body = {
        "name": provider["name"],
        "format": provider["provider"],
        "base_url": provider["base_url"],
        "proxy": provider["proxy"],
        "model": provider["model"],
        "api_key": provider["api_key"],
        "streaming": provider["streaming"],
        "priority": provider["priority"],
        "pool_exclude": provider["pool_exclude"],
        "max_tokens": provider["max_tokens"],
        "context_window_k": provider["context_window_k"],
        "thinking_type": provider["thinking_type"],
        "reasoning_effort": provider["reasoning_effort"],
        "rate_per_second": provider["rate_per_second"],
        "rate_per_minute": provider["rate_per_minute"],
    }
    if existing_id:
        body["id"] = existing_id
    return body


def sync_profiles(client, providers):
    """Create/update all configured profiles through the Ghoul API and return ids."""
    if not providers:
        return []
    status, payload = client.request("GET", "/api/llm/profiles")
    if status != 200 or not isinstance(payload, dict):
        raise SystemExit("list llm profiles failed (%s): %s" % (status, payload))
    existing = {}
    for item in payload.get("profiles") or []:
        if isinstance(item, dict) and item.get("name"):
            existing[str(item["name"])] = int(item.get("id") or 0)
    ids = []
    for provider in providers:
        existing_id = existing.get(provider["name"]) or None
        status, result = client.request("POST", "/api/llm/profiles", profile_body(provider, existing_id))
        if status != 200 or not isinstance(result, dict) or not result.get("id"):
            raise SystemExit("save llm profile %s failed (%s): %s" % (provider["name"], status, result))
        ids.append(int(result["id"]))
    status, payload = client.request("POST", "/api/llm/profiles/active", {"id": ids[0]})
    if status != 200:
        raise SystemExit("activate llm profile %s failed (%s): %s" % (providers[0]["name"], status, payload))
    return ids


def task_chain(profile_ids, index):
    """Rotate the primary profile per task, keeping the rest as failover chain."""
    ids = list(profile_ids or [])
    if not ids:
        return []
    offset = index % len(ids)
    return ids[offset:] + ids[:offset]


def provider_for_index(providers, index):
    if not providers:
        return None
    return providers[index % len(providers)]


def assign_provider(providers, profile_ids, index, preferred=""):
    """Return (chain_ids, selected_provider, chain_names) for one task.

    With no preferred provider, rotate the primary round-robin. With a preferred
    name or model id, every task starts on that provider while the remaining
    configured providers stay as its failover chain.
    """
    if not providers:
        return [], None, []
    preferred = str(preferred or "").strip()
    if preferred:
        selected_index = None
        for idx, provider in enumerate(providers):
            if preferred in (provider.get("name"), provider.get("model")):
                selected_index = idx
                break
        if selected_index is None:
            raise ValueError("BENCH_LLM_PRIMARY_PROVIDER %r does not match a configured provider" % preferred)
        order = [selected_index] + [i for i in range(len(providers)) if i != selected_index]
    else:
        offset = index % len(providers)
        order = list(range(offset, len(providers))) + list(range(offset))
    chain_providers = [providers[i] for i in order]
    chain_ids = [profile_ids[i] for i in order] if profile_ids else []
    return chain_ids, chain_providers[0], [p["name"] for p in chain_providers]


def manifest_entries(providers):
    return [
        {
            "name": p["name"],
            "provider": p["provider"],
            "model": p["model"],
            "base_url": _clean_base_url(p["base_url"]),
        }
        for p in providers or []
    ]


def describe(providers):
    return ", ".join("%s=%s/%s" % (p["name"], p["provider"], p["model"]) for p in providers or [])
