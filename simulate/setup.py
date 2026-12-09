#!/usr/bin/env python3
"""
One-time provisioning of the simulated company on the live platform.

Phases (each persisted to simulate/state.json so a rerun resumes):
 1. create orgs (departments) with the platform admin
 2. register all users (email code read from redis)
 3. add org memberships (head=admin, others=member)
 4. log in each head (org-admin session) -> create projects -> create
    apikeys for every member, assigned to a project with owner_user_id
"""
import json
import os
import sys
import time
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import util
from company import build_department_list
from pinyin import username_for

STATE_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "state.json")
ADMIN_USER = "admin"
ADMIN_PASS = "Pass4admin"
USER_PASS = "GnoJk#9qW2vZ"   # realistic-ish password satisfying policy
LIMIT_DEPTS = os.environ.get("LIMIT_DEPTS")  # e.g. "platform,algorithm"
STATE = {}


def load_state():
    global STATE
    if os.path.exists(STATE_FILE):
        with open(STATE_FILE) as f:
            STATE = json.load(f)


def save_state():
    with open(STATE_FILE, "w") as f:
        json.dump(STATE, f, ensure_ascii=False, indent=2)


def build_users():
    """Flatten departments -> users list with unique usernames/emails."""
    users = []
    used = set()
    deps = build_department_list()
    limit = set(LIMIT_DEPTS.split(",")) if LIMIT_DEPTS else None
    for d in deps:
        if limit and d["key"] not in limit:
            continue
        for m in d["members"]:
            base = username_for(m["surname"], m["given"])
            username = base
            i = 1
            while username in used:
                i += 1
                username = f"{base}{i}"
            used.add(username)
            email = f"{username}@go-taas.com"
            if m["is_head"]:
                email = f"head.{username}@go-taas.com"
            users.append({
                "dept": d["key"],
                "username": username,
                "email": email,
                "password": USER_PASS,
                "display_name": f"{m['surname']}{m['given']}",
                "job": m["job"],
                "is_head": m["is_head"],
                "org_role": m["org_role"],
                "user_id": STATE.get("users", {}).get(username),
            })
    return deps, users


# ---------------------------------------------------------------- phase 1
def phase_create_orgs(admin, deps):
    """Create departments if not yet present, cache org id by dept key."""
    for d in deps:
        if d["key"] in STATE.get("orgs", {}):
            continue
        body = {"displayName": d["name"], "description": d["desc"]}
        res = admin.call("POST", "/api/v1/admin/tenancy/organizations", body,
                         token=admin.token)
        obj = admin.ok(res)
        if not obj:
            print(f"[org] FAILED create {d['name']}: {res}")
            raise SystemExit(1)
        org_id = obj["organization"]["organizationId"]
        STATE.setdefault("orgs", {})[d["key"]] = org_id
        save_state()
        print(f"[org] {d['name']} -> {org_id}")
    return STATE["orgs"]


# ---------------------------------------------------------------- phase 2
def phase_register_users(users):
    """Register each user; cache user_id + (optional) token."""
    for cu in users:
        if cu["user_id"]:
            continue
        try:
            obj = util.register_user(cu["username"], cu["password"], cu["email"])
        except Exception as e:
            print(f"[reg] FAILED {cu['username']}: {e}")
            # maybe cooldown; retry once after short wait
            time.sleep(2)
            try:
                obj = util.register_user(cu["username"], cu["password"], cu["email"])
            except Exception as e2:
                print(f"[reg] FATAL {cu['username']}: {e2}")
                save_state()
                raise
        cu["user_id"] = obj["userId"]
        STATE.setdefault("users", {})[cu["username"]] = obj["userId"]
        save_state()
        print(f"[reg] {cu['username']} -> {obj['userId'][:8]}")


# ---------------------------------------------------------------- phase 3
def phase_memberships(admin, users_by_dept, orgs):
    """Add org members. heads=admin, others=member. Cache membership state."""
    seen = set(STATE.get("membership", []))
    for dept, members in users_by_dept.items():
        org_id = orgs[dept]
        for m in members:
            key = (dept, m["username"])
            if key in seen:
                continue
            body = {"userId": m["user_id"], "role": m["org_role"]}
            res = admin.call("POST", f"/api/v1/admin/tenancy/organizations/{org_id}/members",
                             body, token=admin.token)
            obj = admin.ok(res)
            if not obj:
                print(f"[member] FAILED add {m['username']} -> {dept}: {res}")
                # continue; may already be present
                time.sleep(0.3)
                continue
            seen.add(key)
            STATE["membership"] = sorted(seen)
            save_state()
            print(f"[member] {m['username']} ({m['org_role']}) -> {dept}")


# ---------------------------------------------------------------- phase 4
def phase_head_and_keys(admin, deps, users_by_dept, orgs, projects_state):
    """For each dept: head login -> projects -> apikeys for all members."""
    for d in deps:
        dept = d["key"]
        if dept not in users_by_dept:
            continue
        members = users_by_dept[dept]
        head = [m for m in members if m["is_head"]][0]
        org_id = orgs[dept]

        head_obj = STATE.get("heads", {}).get(dept)
        if not head_obj:
            obj = util.login_user(head["username"], head["password"], head["email"])
            STATE.setdefault("heads", {})[dept] = {"token": obj["sessionToken"],
                                                   "realm": obj.get("realm")}
            save_state()
            head_obj = STATE["heads"][dept]
        head_token = head_obj["token"]

        # ---- create projects
        projs = STATE.setdefault("projects", {}).get(dept, {})
        if not projs:
            created = {}
            for p in d["projects"]:
                body = {"organizationId": org_id, "displayName": p["name"], "description": p["desc"]}
                res = admin.call("POST", "/api/v1/admin/tenancy/projects", body,
                                 token=head_token)
                obj = admin.ok(res)
                if not obj:
                    print(f"[proj] FAILED create {p['name']} in {dept}: {res}")
                    raise SystemExit(1)
                pid = obj["project"]["projectId"]
                created[p["name"]] = pid
                print(f"[proj] {p['name']} -> {pid[:8]}")
            STATE.setdefault("projects", {})[dept] = created
            projs = created
            save_state()

        # ---- create apikeys for each member (assigned to first project)
        project_ids = list(projs.values())
        keys_done = set(STATE.setdefault("keys", {}).get(dept, []))
        for idx, m in enumerate(members):
            if m["username"] in keys_done:
                continue
            # rotate projects so members spread across the dept's projects
            proj = project_ids[idx % len(project_ids)]
            key_name = f"{m['job']}专用密钥"
            body = {"name": key_name, "rateLimitRpm": 0, "rateLimitTpm": 0,
                    "ownerUserId": m["user_id"], "projectId": proj}
            res = admin.call("POST", "/api/v1/admin/auth/api-keys", body,
                             token=head_token, headers={"X-Organization-Id": org_id})
            obj = admin.ok(res)
            if not obj:
                print(f"[key] FAILED {m['username']}: {res}")
                time.sleep(0.3)
                continue
            STATE.setdefault("keys", {}).setdefault(dept, []).append(m["username"])
            STATE.setdefault("apikeys", {})[dept] = STATE.get("apikeys", {}).get(dept, {})
            STATE["apikeys"][dept][m["username"]] = {
                "key": obj["apiKey"], "keyId": obj["keyId"], "project": proj}
            save_state()
            print(f"[key] {m['username']} ({m['job']}) <- {key_name}")

    # emit a machine-readable map of username -> apikey for the work phase
    emit_apikey_map()


def emit_apikey_map():
    flat = {}
    for dept, users_map in STATE.get("apikeys", {}).items():
        for username, info in users_map.items():
            flat[username] = info["key"]
    with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "apikeys.json"), "w") as f:
        json.dump(flat, f, ensure_ascii=False, indent=2)
    print(f"[map] wrote apikeys.json with {len(flat)} keys")


def main():
    load_state()
    deps, users = build_users()
    users_by_dept = {}
    for u in users:
        users_by_dept.setdefault(u["dept"], []).append(u)

    admin = util.APIClient()
    if STATE.get("admin_token"):
        admin.set_token(STATE["admin_token"])
    if not STATE.get("admin_token"):
        token, _ = util.admin_login(ADMIN_USER, ADMIN_PASS)
        admin.set_token(token)
        STATE["admin_token"] = token
        save_state()

    orgs = phase_create_orgs(admin, deps)
    print(f"=== orgs: {len(orgs)} ===")

    phase_register_users(users)
    phase_memberships(admin, users_by_dept, orgs)
    phase_head_and_keys(admin, deps, users_by_dept, orgs, STATE)

    # final all-users and apikey counts
    done_users = sum(1 for u in users if u["user_id"])
    print(f"=== provisioning complete: {done_users} users, "
          f"{len(STATE.get('apikeys', {}).get('keys', [])) if False else sum(len(v) for v in STATE.get('apikeys', {}).values())} apikeys ===")


if __name__ == "__main__":
    main()