#!/usr/bin/env python3
"""Set Chinese display names on all simulated @go-taas.com users.

For each user: login via a redis-injected email code, then PATCH the user's
profile (admin surface for org-admins/heads, user surface for members) with
their Chinese display name from company.py. Resumable via state_display.json.
"""
import json
import os
import subprocess
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import util
from company import build_department_list
from pinyin import username_for

STATE_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "state_display.json")
USER_PASS = "GnoJk#9qW2vZ"
KUBECTL = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), ".tmp-care", "kubectl")
NS = "taas"
POD = "taas-go-taas-postgresql-6cb7bffb8-qn89t"


def build_manifest():
    """username -> {name, is_head, email(hint)} from company.py."""
    m = {}
    used = set()
    for d in build_department_list():
        for mem in d["members"]:
            base = username_for(mem["surname"], mem["given"])
            uname = base
            i = 1
            while uname in used:
                i += 1
                uname = f"{base}{i}"
            used.add(uname)
            m[uname] = {
                "name": f"{mem['surname']}{mem['given']}",
                "is_head": mem["is_head"],
            }
    return m


def fetch_db_emails():
    """Return dict username -> email for all @go-taas.com users."""
    sql = "SELECT username, email FROM users WHERE email LIKE '%@go-taas.com';"
    r = subprocess.run([KUBECTL, "--kubeconfig", os.path.expanduser("~/.kube/config"),
                        "-n", NS, "exec", "-i", POD, "--", "sh", "-c",
                        f"psql -U taas -d taas -t -A -c \"{sql}\""],
                       capture_output=True, text=True, timeout=60)
    out = {}
    for line in r.stdout.strip().splitlines():
        if not line.strip():
            continue
        u, e = line.split("|")[0], line.split("|")[1]
        out[u] = e
    return out


def update_profile(token, display_name, realm):
    surface = "/api/v1/admin/auth/profile" if realm == "admin" else "/api/v1/auth/profile"
    c = util.APIClient(); c.set_token(token)
    res = c.call("PATCH", surface, {"displayName": display_name})
    obj = util.APIClient().ok(res)
    return obj


def main():
    manifest = build_manifest()
    emails = fetch_db_emails()
    state = json.load(open(STATE_FILE)) if os.path.exists(STATE_FILE) else {}

    done = set(state.get("done", []))
    all_users = sorted(manifest.keys())
    remaining = [u for u in all_users if u not in done and u in emails]

    print(f"manifest users: {len(manifest)} | db emails: {len(emails)} | to do: {len(remaining)}", flush=True)
    ok = 0
    for i, username in enumerate(remaining):
        info = manifest[username]
        email = emails[username]
        try:
            obj = util.login_user(username, USER_PASS, email)
            token, realm = obj["sessionToken"], obj.get("realm", "user")
        except Exception as e:
            print(f"[login] FAILED {username}: {e}", flush=True)
            time.sleep(1)
            continue
        try:
            up = update_profile(token, info["name"], realm)
            if not up:
                print(f"[prof] FAILED {username}: no response", flush=True)
                continue
            done.add(username)
            state["done"] = sorted(done)
            json.dump(state, open(STATE_FILE, "w"), ensure_ascii=False, indent=2)
            ok += 1
            print(f"[ok] {username} -> {info['name']} (realm={realm})", flush=True)
        except Exception as e:
            print(f"[prof] FAILED {username}: {e}", flush=True)
            time.sleep(1)
    print(f"[display] applied {ok} display names; {len(done)} total done", flush=True)


if __name__ == "__main__":
    main()