#!/usr/bin/env python3
"""
Create additional apikeys so every user ends up with 2-3 meaningful keys.

setup.py stores STATE[apikeys][dept][username] = {"key","project"} (the base
key). This pass appends extra keys keyed "extra0","extra1" under the same
user entry, so the final shape is:

    apikeys[dept][username] = {
        "__base__": {"key","project"},
        "extra0": {"key","project"},
        ...
    }

Resumable via state.json.
"""
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import util
from company import build_department_list
from pinyin import username_for

STATE_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "state.json")

EXTRA_KEY_NAMES = {
    "后端工程师": ["日常开发密钥", "生产调试密钥"],
    "架构师": ["系统设计密钥", "评审辅助密钥"],
    "平台开发": ["开发联调密钥", "发布验证密钥"],
    "前端工程师": ["界面联调密钥", "原型演示密钥"],
    "算法工程师": ["实验运行密钥", "微调评估密钥"],
    "NLP算法工程师": ["语料处理密钥", "实验运行密钥"],
    "评测工程师": ["评测执行密钥", "基准对比密钥"],
    "提示词工程师": ["提示词调优密钥", "模板验证密钥"],
    "数据工程师": ["数据清洗密钥", "ETL任务密钥"],
    "数据分析师": ["报表计算密钥", "临时分析密钥"],
    "SRE": ["告警分析密钥", "容量评估密钥"],
    "SRE工程师": ["告警分析密钥", "容量评估密钥"],
    "DevOps工程师": ["发布流水线密钥", "环境巡检密钥"],
    "网关工程师": ["路由调试密钥", "流量验证密钥"],
    "测试开发": ["接口测试密钥", "回归执行密钥"],
    "测试工程师": ["功能测试密钥", "异常验证密钥"],
    "性能测试工程师": ["压测执行密钥", "指标分析密钥"],
    "产品经理": ["PRD草稿密钥", "需求分析密钥"],
}
DEFAULT_EXTRAS = ["业务开发密钥", "数据分析密钥"]


def role_extra_names(job):
    for k in EXTRA_KEY_NAMES:
        if k in job:
            return EXTRA_KEY_NAMES[k]
    return DEFAULT_EXTRAS


def normalize_user_entry(entry):
    """Coerce apikey[s][dept][user] into {suffix: {key,project}} map."""
    if not entry:
        return {}
    if "__base__" in entry or "extra0" in entry:
        return entry
    # setup wrote a bare single-key dict {key,project}
    return {"__base__": {"key": entry.get("key"), "project": entry.get("project")}}


def main():
    state = json.load(open(STATE_FILE))
    users_map = state.get("users", {})          # username -> user_id
    heads = state.get("heads", {})              # dept -> token
    apikeys = state.setdefault("apikeys", {})
    done_key = set(state.get("extra_keys_done", []))

    # dept -> list of {username, user_id, job, is_head}
    username_info = {}
    for d in build_department_list():
        for m in d["members"]:
            base = username_for(m["surname"], m["given"])
            username, i = base, 1
            while username not in users_map and i < 10:
                i += 1
                username = f"{base}{i}"
            if username in users_map:
                username_info.setdefault(d["key"], []).append({
                    "username": username, "user_id": users_map[username],
                    "job": m["job"], "is_head": m["is_head"]})

    for dept, members in username_info.items():
        head_token = heads.get(dept, {}).get("token")
        if not head_token:
            head = next(x for x in members if x["is_head"])
            obj = util.login_user(head["username"], head["password"], head["email"])
            heads.setdefault(dept, {})["token"] = obj["sessionToken"]
            head_token = obj["sessionToken"]
            json.dump(state, open(STATE_FILE, "w"), ensure_ascii=False, indent=2)

        projects = state.get("projects", {}).get(dept, {})
        project_ids = list(projects.values()) if projects else ["0"]
        org_id = state.get("orgs", {}).get(dept)

        for m in members:
            username = m["username"]
            if username in done_key:
                continue
            entry = normalize_user_entry(apikeys.get(dept, {}).get(username))
            apikeys.setdefault(dept, {})[username] = entry
            proj = project_ids[(len(entry) or 1) % len(project_ids)]
            for idx, nm in enumerate(role_extra_names(m["job"])):
                if len(entry) >= 3:
                    break
                # ensure <= 3 total keys (base + extras)
                body = {"name": nm, "rateLimitRpm": 0, "rateLimitTpm": 0,
                        "ownerUserId": m["user_id"], "projectId": proj}
                res = util.APIClient().call("POST", "/api/v1/admin/auth/api-keys",
                                            body, token=head_token,
                                            headers={"X-Organization-Id": org_id})
                obj = util.APIClient().ok(res)
                if not obj:
                    print(f"[extrakey] FAILED {username} {nm}: {res[0]}", flush=True)
                    continue
                entry[f"extra{idx}"] = {"key": obj["apiKey"], "keyId": obj["keyId"], "project": proj}
                print(f"[extrakey] {username} + {nm}", flush=True)
            done_key.add(username)
            state["extra_keys_done"] = list(done_key)
            json.dump(state, open(STATE_FILE, "w"), ensure_ascii=False, indent=2)

    # flat map for work phase: composite key "username||suffix"
    flat = {}
    for dept, umap in state.get("apikeys", {}).items():
        for uname, info in umap.items():
            for suffix, kinfo in normalize_user_entry(info).items():
                if kinfo and kinfo.get("key"):
                    flat[f"{uname}||{suffix}"] = kinfo["key"]
    json.dump(flat, open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "apikeys.json"), "w"),
              ensure_ascii=False, indent=2)
    print(f"[extrakey] wrote apikeys.json with {len(flat)} key entries")


if __name__ == "__main__":
    main()