#!/usr/bin/env python3
"""Add the provider keys from a local .env to a running llm-aggregator.

    python3 scripts/upload-keys.py https://api.llm.dhafinfawwaz.com
    python3 scripts/upload-keys.py URL --env-file path/.env --dry-run

Reads every <api_key_env> variable of configs/config.example.yaml (and its
_2.._9 siblings) from the env file, then POSTs each one to URL/api/keys with
validate on, so the Provider checks the key before it is stored. The admin
token comes from $AGG_TOKEN or a hidden prompt (AGG_ADMIN_TOKEN on the
deploy, or PROXY_AUTH_TOKEN when there is none).

Keys travel only in HTTPS request bodies: never on a command line, in a URL
or in the output. Output names the variable, the Provider and the result
(the server's masked form for added keys). --dry-run sends nothing.
Standard library only.
"""
import argparse
import getpass
import json
import os
import re
import sys
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def provider_envs(config_path):
    """Map api_key_env -> provider id from the bundled config."""
    out, current = {}, None
    for line in open(config_path, encoding="utf-8"):
        m = re.match(r"\s*-\s+id:\s*\"?([\w.-]+)\"?", line)
        if m:
            current = m.group(1)
            continue
        m = re.match(r"\s+api_key_env:\s*\"?(\w+)\"?", line)
        if m and current:
            out[m.group(1)] = current
    return out


def read_env(path):
    values = {}
    for line in open(path, encoding="utf-8"):
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        k = k.strip().removeprefix("export ").strip()
        v = v.strip().strip("\"'")
        if v:
            values[k] = v
    return values


def post(url, token, body):
    req = urllib.request.Request(
        url, data=json.dumps(body).encode(), method="POST",
        headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        try:
            return e.code, json.loads(e.read() or b"{}")
        except ValueError:
            return e.code, {}


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("url", help="base URL of the proxy, e.g. https://api.llm.example.com")
    ap.add_argument("--env-file", default=os.path.join(ROOT, ".env"))
    ap.add_argument("--config", default=os.path.join(ROOT, "configs", "config.example.yaml"))
    ap.add_argument("--dry-run", action="store_true", help="list what would be sent; send nothing")
    args = ap.parse_args()

    envs = provider_envs(args.config)
    values = read_env(args.env_file)
    plan = []
    for name in sorted(values):
        base = re.sub(r"_[2-9]$", "", name)
        if base in envs:
            plan.append((name, envs[base]))
    if not plan:
        sys.exit(f"upload-keys: no provider key variables found in {args.env_file}")

    print(f"upload-keys: {len(plan)} key(s) from {args.env_file}:")
    for name, provider in plan:
        print(f"  {name} -> {provider}")
    if args.dry_run:
        return

    if not args.url.startswith("https://") and not re.match(r"http://(localhost|127\.0\.0\.1|\[::1\])[:/]", args.url + "/"):
        sys.exit("upload-keys: refusing to send keys over plain http to a remote host; use https")
    token = os.environ.get("AGG_TOKEN") or getpass.getpass("Admin token (input hidden): ")
    if not token:
        sys.exit("upload-keys: no token")

    endpoint = args.url.rstrip("/") + "/api/keys"
    failed = 0
    for name, provider in plan:
        code, d = post(endpoint, token, {"provider": provider, "secret": values[name], "label": name, "validate": True})
        err = d.get("error")
        msg = err.get("message", "") if isinstance(err, dict) else (err or "")
        if code == 201:
            print(f"  {name}: added as {d.get('id')} ({d.get('secret')})")
        elif code == 409:
            print(f"  {name}: already there")
        elif code in (401, 403):
            sys.exit(f"upload-keys: {code} from the proxy: {msg or 'check the token'}")
        else:
            failed += 1
            print(f"  {name}: HTTP {code} {msg}")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
