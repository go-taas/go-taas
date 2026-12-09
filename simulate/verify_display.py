#!/usr/bin/env python3
"""Show the username -> Chinese display-name mapping for all @go-taas.com users,
so we can confirm coverage before applying display-name updates."""
import json
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from company import build_department_list
from pinyin import username_for

KUBECTL = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), ".tmp-care", "kubectl")
NS = "taas"
POD = "taas-go-taas-postgresql-6cb7bffb8-qn89t"

# username -> display name (from manifest)
name_map = {}
for d in build_department_list():
    for m in d["members"]:
        base = username_for(m["surname"], m["given"])
        uname = base
        i = 1
        while uname in name_map or True:
            if uname in name_map and False:
                pass
            break
        name_map[base] = f"{m['surname']}{m['given']}"
    # uniqueness: append suffix when collisions exist (matches registration)
# Build with the same disambiguation used during registration
from collections import defaultdict
name_map = {}
used = set()
for d in build_department_list():
    for m in d["members"]:
        base = username_for(m["surname"], m["given"])
        uname = base
        i = 1
        while uname in used:
            i += 1
            uname = f"{base}{i}"
        used.add(uname)
        name_map[uname] = f"{m['surname']}{m['given']}"

# fetch DB users
sql = "SELECT username, email FROM users WHERE email LIKE '%@go-taas.com' ORDER BY username;"
r = subprocess.run([KUBECTL, "--kubeconfig", os.path.expanduser("~/.kube/config"),
                    "-n", NS, "exec", "-i", POD, "--", "sh", "-c", f"psql -U taas -d taas -t -A -c \"{sql}\""],
                   capture_output=True, text=True, timeout=60)
db_users = {}
for line in r.stdout.strip().splitlines():
    if not line.strip():
        continue
    uname, email = line.split("|")[0], line.split("|")[1]
    db_users[uname] = email

missing = [u for u in db_users if u not in name_map]
extra = [u for u in name_map if u not in db_users]
print(f"DB @go-taas.com users: {len(db_users)} | manifest names: {len(name_map)}")
print(f"DB users missing a manifest name: {missing}")
print(f"Manifest names not in DB: {extra}")
print()
print("=== sample mapping (first 20) ===")
for i, u in enumerate(db_users):
    if i >= 20:
        break
    print(f"  {u:<22} -> {name_map.get(u,'???')}")