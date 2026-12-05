#!/usr/bin/env python3
"""Regenerate pkg/agg/admin/provider_notes.json (fork) from the freellm library's providers.yaml.

    python3 scripts/gen-provider-notes.py [path/to/providers.yaml]

Maps freellm provider ids to upstream ids (same id, else same key env var, else ALIASES) and keeps
what the UI shows next to a Provider: display name, signup link, steps to get a key, documented limits.
Needs PyYAML.
"""
import json, os, sys
import yaml

SRC = os.path.expanduser(sys.argv[1] if len(sys.argv) > 1 else
                         "~/tsunamiadvisor/expired-patent-opportunity-agent/llm/src/freellm/providers.yaml")
ALIASES = {"cloudflare": "cloudflare-workers-ai"}  # freellm id -> upstream id, where neither id nor env matches

root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
upstream = yaml.safe_load(open(os.path.join(root, "configs/config.example.yaml")))["providers"]
ids = {p["id"] for p in upstream}
by_env = {p["api_key_env"]: p["id"] for p in upstream if p.get("api_key_env")}

notes = {}
for fid, p in yaml.safe_load(open(SRC))["providers"].items():
    uid = fid if fid in ids else by_env.get(p.get("key_env")) or ALIASES.get(fid)
    if not uid:
        continue
    notes[uid] = {k: p[k] for k in ("name", "signup_url", "steps", "limits") if p.get(k)}

out = os.path.join(root, "pkg/agg/admin/provider_notes.json")
with open(out, "w") as f:
    json.dump(dict(sorted(notes.items())), f, indent=2, ensure_ascii=False)
    f.write("\n")
print(f"{len(notes)} providers -> {os.path.relpath(out, root)}")
