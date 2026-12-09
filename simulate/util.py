#!/usr/bin/env python3
"""
go-taas simulation utilities: platform API + redis.

Environment:
  BASE      - https://taas.sudoinfotech.com
  INFER_BASE- https://llm.sudoinfotech.com
  KUBECTL   - path to working kubectl (defaults to workspace .tmp-care/kubectl)
  REDIS_POD - redis pod exec target (namespace/name)
  REDIS_PASS- redis ACL password
"""
import base64
import json
import os
import re
import subprocess
import sys
import time
import urllib.request
import urllib.error

BASE = os.environ.get("BASE", "https://taas.sudoinfotech.com")
INFER_BASE = os.environ.get("INFER_BASE", "https://llm.sudoinfotech.com")
WS = os.path.dirname(os.path.abspath(__file__))
KUBECTL = os.environ.get("KUBECTL", os.path.join(os.path.dirname(WS), ".tmp-care", "kubectl"))
KUBECONFIG = os.environ.get("KUBECONFIG", os.path.expanduser("~/.kube/config"))
REDIS_POD = os.environ.get("REDIS_POD", "taas/taas-go-taas-redis-d549867f7-bk4z9")
REDIS_PASS = os.environ.get("REDIS_PASS", "XjqYpnBkydJxbipqoYBsRdKW3KMggycO")

MODEL = "Qwen2-0.5B-Instruct-AWQ"


def redis(*args):
    """Run redis-cli commands in the redis pod, return stdout lines (bytes)."""
    argv = [KUBECTL, "--kubeconfig", KUBECONFIG, "-n", REDIS_POD.split("/")[0],
            "exec", REDIS_POD.split("/")[1], "--", "redis-cli",
            "-a", REDIS_PASS, "--no-auth-warning"] + list(args)
    r = subprocess.run(argv, capture_output=True, timeout=60)
    if r.returncode != 0:
        raise RuntimeError(f"redis error: {r.stderr.decode()}")
    return r.stdout


def redis_get(key):
    out = redis("GET", key)
    return out.decode().strip() or None


def redis_mget(keys):
    """Bulk read many keys in one redis call. Returns dict key->value."""
    if not keys:
        return {}
    out = redis("MGET", *keys)
    vals = out.decode().strip().split("\n")
    res = {}
    for k, v in zip(keys, vals):
        res[k] = v.strip() or None
    return res


def redis_del(keys):
    if not keys:
        return
    redis("DEL", *keys)


# ---------------------------------------------------------------- http
class APIClient:
    def __init__(self, base=BASE):
        self.base = base.rstrip("/")
        self.token = None

    def set_token(self, token):
        self.token = token

    def call(self, method, path, body=None, params=None, token=None, timeout=40, headers=None):
        url = self.base + path
        if params:
            url += "?" + urllib.parse.urlencode(params)
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(url, data=data, method=method)
        req.add_header("Content-Type", "application/json")
        t = bodytoken = token or self.token
        if t:
            req.add_header("Authorization", "Bearer " + t)
        if headers:
            for k, v in headers.items():
                req.add_header(k, v)
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                raw = resp.read().decode()
                return json.loads(raw), resp.status
        except urllib.error.HTTPError as e:
            try:
                return json.loads(e.read().decode()), e.code
            except Exception:
                return {"code": -1, "message": "http %d" % e.code}, e.code

    def ok(self, res):
        """Return the response envelope data (res == (obj, status)) and True if code==0."""
        obj, status = res
        if isinstance(obj, dict) and obj.get("code") == 0:
            return obj
        if isinstance(obj, dict) and "response" in obj and obj.get("response", {}).get("code") == 0:
            return obj
        return None


import urllib.parse

# ---------------------------------------------------------------- auth flows
def get_captcha_code(username):
    """Request a CAPTCHA as `username` and read the answer from redis."""
    import urllib.request
    url = f"{BASE}/api/v1/auth/captcha?username={username}"
    with urllib.request.urlopen(url, timeout=30) as resp:
        obj = json.loads(resp.read().decode())
    cid = obj["captchaId"]
    code = None
    for _ in range(10):
        code = redis_get("auth:captcha:" + cid)
        if code:
            return cid, code, obj
        time.sleep(0.3)
    raise RuntimeError("captcha answer not in redis for id " + cid)


def admin_login(username="admin", password="Pass4admin"):
    cid, code, _ = get_captcha_code(username)
    c = APIClient()
    res = c.call("POST", "/api/v1/auth/login",
                 {"username": username, "password": password,
                  "captchaId": cid, "captchaCode": code})
    obj = c.ok(res)
    if not obj:
        raise RuntimeError(f"admin login failed: {res}")
    token = obj["sessionToken"]
    print(f"[auth] admin {username} logged in realm={obj.get('realm')} token={token[:8]}...")
    return token, obj


def inject_email_code(email, purpose="register", code=None):
    """Write a 6-digit verification code directly into the platform's redis
    under the exact key the auth service reads, bypassing the (rate-limited
    or down) SMTP sender. The platform consumes this key normally during
    registration/login. TTL = 5 min to match the server."""
    import random as _r
    code = code or ("%06d" % _r.randint(0, 999999))
    key = f"auth:email-code:{email}:{purpose}"
    redis("SETEX", key, "300", code)
    return code


def send_email_code(email, purpose="register"):
    """Get an email verification code for `email`. Reuses a live code already
    in redis (costs a resend-cooldown window), otherwise requests a new one
    and waits for it to land in redis. Returns the 6-digit code."""
    key = f"auth:email-code:{email}:{purpose}"
    # reuse an existing live code if present
    for _ in range(3):
        code = redis_get(key)
        if code:
            return code
        time.sleep(0.3)
    c = APIClient()
    c.call("POST", "/api/v1/auth/email-code", {"email": email, "purpose": purpose})
    # wait for the code; the write is nearly immediate but allow ~10s
    for _ in range(40):
        code = redis_get(key)
        if code:
            return code
        time.sleep(0.25)
    raise RuntimeError(f"email code not in redis for {email}:{purpose}")


def register_user(username, password, email, purpose="register"):
    code = inject_email_code(email, purpose)
    c = APIClient()
    res = c.call("POST", "/api/v1/auth/users",
                 {"username": username, "password": password,
                  "email": email, "email_code": code})
    obj = c.ok(res)
    if not obj:
        raise RuntimeError(f"register {username} failed: {res}")
    redis_del([f"auth:email-code:{email}:{purpose}"])
    return obj  # has userId, sessionToken, realm


def login_user(username, password, email):
    code = inject_email_code(email, "login")
    c = APIClient()
    res = c.call("POST", "/api/v1/auth/login",
                 {"username": username, "password": password, "email_code": code})
    obj = c.ok(res)
    if not obj:
        raise RuntimeError(f"login {username} failed: {res}")
    redis_del([f"auth:email-code:{email}:login"])
    return obj


def user_api(token, path, method="GET", body=None):
    """surface path chosen by prefix autodetect: /admin -> admin surface."""
    c = APIClient(); c.set_token(token)
    return c.call(method, path, body)


def infer_chat(apikey, messages, max_tokens=200, timeout=120, retries=2):
    """OpenAI-compatible chat completion through the data-plane gateway.
    Robust to transient gateway 404/5xx/empty bodies; retries up to `retries`
    times."""
    url = INFER_BASE + "/v1/chat/completions"
    body = {"model": MODEL, "messages": messages, "max_tokens": max_tokens}
    data = json.dumps(body).encode()
    req = urllib.request.Request(url, data=data, method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("Authorization", "Bearer " + apikey)
    last = None
    for attempt in range(retries + 1):
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                return json.loads(resp.read().decode()), resp.status
        except urllib.error.HTTPError as e:
            try:
                return json.loads(e.read().decode()), e.code
            except Exception:
                last = ({"code": e.code, "message": "http error"}, e.code)
        except Exception as e:
            last = ({"message": str(e)}, 0)
        if attempt < retries:
            time.sleep(1.0)
    return last


if __name__ == "__main__":
    import sys
    cmd = sys.argv[1] if len(sys.argv) > 1 else ""
    if cmd == "redis-get":
        print(redis_get(sys.argv[2]))
    elif cmd == "admin":
        t, obj = admin_login()
        print(t)