#!/usr/bin/env python3
"""
Simulated work phase: employees make realistic role-based LLM calls to the
Qwen2-0.5B model through their apikeys for a set duration (default ~10 min).

Each worker thread loops for the whole duration, picking a random user+key
each iteration, sending a role-appropriate prompt, then resting a realistic
interval before its next call. This yields sustained, realistic metered usage
across all ~297 keys.
"""
import concurrent.futures
import json
import os
import random
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import util
from company import build_department_list
from pinyin import username_for
from prompts import random_prompt

STATE_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "state.json")
DURATION = float(os.environ.get("WORK_SECONDS", "600"))
WORKERS = int(os.environ.get("WORK_WORKERS", "20"))
MINDELAY = float(os.environ.get("WORK_MINDELAY", "1.5"))
MAXDELAY = float(os.environ.get("WORK_MAXDELAY", "5.0"))
SEED = int(os.environ.get("SEED", "42"))

state = json.load(open(STATE_FILE)) if os.path.exists(STATE_FILE) else {}
apikeys_f = os.path.join(os.path.dirname(os.path.abspath(__file__)), "apikeys.json")
usage_map = json.load(open(apikeys_f)) if os.path.exists(apikeys_f) else {}

# username -> job role
job_map = {}
for d in build_department_list():
    for m in d["members"]:
        base = username_for(m["surname"], m["given"])
        uname = base
        i = 1
        while uname not in state.get("users", {}) and i < 10:
            i += 1
            uname = f"{base}{i}"
        job_map[uname] = m["job"]

roster = [{"key": usage_map[c], "job": job_map.get(c.split("||")[0], "后端工程师"),
           "user": c.split("||")[0]} for c in usage_map]
random.seed(SEED)

lock = threading.Lock()
counts = {"ok": 0, "err": 0, "tokens": 0, "users_touched": set()}
start = time.time()


def make_messages(job):
    prompt = random_prompt(job, random)
    if random.random() < 0.25:
        return [
            {"role": "system", "content": "你是一名资深的中文技术助手，回答简洁、准确、结构化。"},
            {"role": "user", "content": "先做一件事：" + random_prompt(job, random)},
            {"role": "assistant", "content": "好的，我已经了解任务背景。"},
            {"role": "user", "content": prompt},
        ]
    return [{"role": "user", "content": prompt}]


def worker(wid):
    while time.time() - start < DURATION:
        item = random.choice(roster)
        max_tokens = random.randint(40, 200)
        res, status = util.infer_chat(item["key"], make_messages(item["job"]),
                                      max_tokens=max_tokens, timeout=180)
        with lock:
            if status == 200:
                counts["ok"] += 1
                counts["users_touched"].add(item["user"])
                if isinstance(res, dict) and "usage" in res:
                    counts["tokens"] += res["usage"].get("total_tokens", 0)
            else:
                counts["err"] += 1
        # realistic inter-call rest
        time.sleep(random.uniform(MINDELAY, MAXDELAY))
    # final status line
    with lock:
        counts["done_workers"] = counts.get("done_workers", 0) + 1


def main():
    print(f"[work] {len(roster)} keys, {WORKERS} workers, {DURATION:.0f}s", flush=True)
    with concurrent.futures.ThreadPoolExecutor(max_workers=WORKERS) as ex:
        futs = [ex.submit(worker, i) for i in range(WORKERS)]
        # report periodically
        next_report = time.time()
        while any(not f.done() for f in futs):
            time.sleep(10)
            now = time.time()
            if now >= next_report:
                with lock:
                    print(f"[work] {now-start:.0f}s ok={counts['ok']} err={counts['err']} "
                          f"tokens~{counts['tokens']} users_touched={len(counts['users_touched'])}", flush=True)
                next_report = now + 20
        for f in futs:
            f.result()
    print(f"[work] FINAL ok={counts['ok']} err={counts['err']} tokens~{counts['tokens']} "
          f"users_touched={len(counts['users_touched'])}", flush=True)


if __name__ == "__main__":
    main()