# -*- coding: utf-8 -*-
"""Professional layered architecture diagram (flat-icon style) -> SVG -> PNG."""
import sys
from xml.sax.saxutils import escape

W, H = 1240, 1004
FONT = ("font-family=\"'Helvetica Neue', Helvetica, Arial, 'PingFang SC', "
        "'Noto Sans CJK SC', 'Microsoft YaHei', 'WenQuanYi Zen Hei', sans-serif\"")

C_BG, C_INK, C_MUTED = "#ffffff", "#111827", "#6b7280"
C_BLUE, C_GREEN, C_PURPLE = "#2563eb", "#059669", "#9333ea"

SECT = {
 "acc":  dict(fill="#fbfcfe", stroke="#dde5ef", head="#475569"),
 "ctrl": dict(fill="#f7f8ff", stroke="#c7d2fe", head="#4338ca"),
 "data": dict(fill="#f4fdf8", stroke="#a7f3d0", head="#047857"),
 "mw":   dict(fill="#fffdf4", stroke="#fde68a", head="#92400e"),
 "dep":  dict(fill="#f8fafc", stroke="#cbd5e1", head="#334155"),
}
NODE = {
 "cl":   dict(fill="#ffffff", stroke="#cbd5e1", ink=C_INK),
 "ing":  dict(fill="#0f766e", stroke="#0f766e", ink="#ffffff"),
 "cp":   dict(fill="#eef2ff", stroke="#a5b4fc", ink="#312e81"),
 "core": dict(fill="#e0e7ff", stroke="#818cf8", ink="#312e81"),
 "dp":   dict(fill="#ecfdf5", stroke="#6ee7b7", ink="#064e3b"),
 "deep": dict(fill="#d1fae5", stroke="#34d399", ink="#064e3b"),
 "mw":   dict(fill="#fffbeb", stroke="#fcd34d", ink="#78350f"),
 "dep":  dict(fill="#f1f5f9", stroke="#cbd5e1", ink="#334155"),
}

T = {
 "en": dict(
  title="go-taas Platform Architecture",
  subtitle="Control plane and inference data plane in one Kubernetes cluster",
  acc="01 · ACCESS", ctrl="02 · CONTROL PLANE", data="03 · DATA PLANE",
  mw="04 · MIDDLEWARE & STORAGE", dep="05 · PLATFORM DEPENDENCIES · HELM CHART",
  ingress="North–South Ingress\nEnvoy Gateway · TLS termination · split by hostname",
  n_console="Web Console\noperator + tenant consoles · OIDC SSO",
  n_agent="Agents & SDKs\nOpenAI-compatible · Python / Go / Node · SSE",
  n_rest="REST · CLI · GitOps\nOpenAPI 3.1 · taas CLI · Agent Skill",
  s_console=("Console", "nginx · Vite bundle · BFF (no direct DB access)"),
  s_cgw=("Control Gateway  (grpc-gateway)", "HTTP  /api/v1 · /api/v1/admin  →  gRPC"),
  s_srv=("TaaS Server — one Deployment · one gRPC process", "26 in-process modules, grouped by domain:"),
  s_ctrl=("TaaS Controller", "K8s operator · reconcile · inventory · health · warmup"),
  s_igw=("Inference Gateway — Envoy", "Wasm plugin: auth · rate limit · metering · tracing"),
  s_mr=("Model Router", "/v1/… → the model's workload Service"),
  s_ks=("KServe serving stack", "LLMInferenceService · InferencePool\nprefill/decode · KV-cache routing"),
  s_eng=("Inference engines", "vLLM · SGLang · TensorRT-LLM / MindIE · in-house"),
  groups=["Identity & Access — auth · tenancy · account",
          "Catalog & Serving — model · image · infer · runtime · routing · provider",
          "Commerce — metering · billing",
          "Platform Ops — accelerator · cluster · resourcemetrics · observability",
          "                    tracing · fault · vgpu · optimization",
          "Integrations & Content — audit · webhook · notification · batch",
          "                    prompt · evaluation · docs"],
  pg=("PostgreSQL", "source of truth"), rd=("Redis", "cache · rate limit · locks"),
  mq=("RabbitMQ", "jobs · metering · settlement"),
  st=("Object storage", "JuiceFS / MinIO · model weights"),
  hr=("Harbor", "engine image registry"),
  d1=("HAMi", "GPU slicing"), d2=("Volcano", "gang scheduling"),
  d3=("GPU / NPU Operator", "drivers · device plugin"),
  d4=("Observability", "Prometheus · OTel · Loki"),
  e_access="HTTPS · SSE · API Key · OIDC", e_ctrl="console / control host", e_data="inference host",
  e_wasm=("auth verify · usage", "(gRPC / internal API)"),
  e_recon=("reconcile → serving", "(K8s objects)"),
  e_state="state · ledger · jobs", e_weights="read weights",
  lg_flow="control flow", lg_data="data plane", lg_async="async / callback",
 ),
 "zh": dict(
  title="go-taas 平台架构",
  subtitle="控制面与推理数据面共处一个 Kubernetes 集群",
  acc="01 · 接入层", ctrl="02 · 控制面", data="03 · 数据面",
  mw="04 · 中间件与存储", dep="05 · 平台依赖 · HELM CHART",
  ingress="南北向入口\nEnvoy Gateway · TLS 终结 · 按域名分流",
  n_console="Web 控制台\n运维控制台 + 租户控制台 · OIDC SSO",
  n_agent="智能体 & SDK\nOpenAI 兼容 · Python / Go / Node · SSE",
  n_rest="REST · CLI · GitOps\nOpenAPI 3.1 · taas CLI · Agent Skill",
  s_console=("控制台", "nginx · Vite bundle · BFF（不直连数据库）"),
  s_cgw=("控制网关（grpc-gateway）", "HTTP  /api/v1 · /api/v1/admin  →  gRPC"),
  s_srv=("TaaS Server — 单 Deployment · 统一 gRPC 进程", "26 个进程内模块，按域分组："),
  s_ctrl=("TaaS Controller", "K8s Operator · 调和 · 清点 · 健康 · 预热"),
  s_igw=("推理网关 — Envoy", "Wasm 插件：鉴权 · 限流 · 计量 · 追踪"),
  s_mr=("Model Router", "/v1/… → 模型工作负载 Service"),
  s_ks=("KServe 服务栈", "LLMInferenceService · InferencePool\nprefill/decode · KV Cache 路由"),
  s_eng=("推理引擎", "vLLM · SGLang · TensorRT-LLM / MindIE · 自研"),
  groups=["身份与租户 — auth · tenancy · account",
          "目录与推理 — model · image · infer · runtime · routing · provider",
          "商业化 — metering · billing",
          "平台运维 — accelerator · cluster · resourcemetrics · observability",
          "                    tracing · fault · vgpu · optimization",
          "集成与内容 — audit · webhook · notification · batch",
          "                    prompt · evaluation · docs"],
  pg=("PostgreSQL", "业务真源"), rd=("Redis", "缓存 · 限流 · 锁"),
  mq=("RabbitMQ", "任务 · 计量 · 结算"),
  st=("对象存储", "JuiceFS / MinIO · 模型权重"),
  hr=("Harbor", "推理引擎镜像仓库"),
  d1=("HAMi", "GPU 切分"), d2=("Volcano", "Gang Scheduling"),
  d3=("GPU / NPU Operator", "驱动 · 设备插件"),
  d4=("可观测栈", "Prometheus · OTel · Loki"),
  e_access="HTTPS · SSE · API Key · OIDC", e_ctrl="控制台 / 控制域名", e_data="推理域名",
  e_wasm=("校验 Key · 上报用量", "（gRPC / 内部 API）"),
  e_recon=("调和 → 服务对象", "（K8s 对象）"),
  e_state="状态 · 账本 · 任务", e_weights="读取权重",
  lg_flow="控制流", lg_data="数据面", lg_async="异步 / 回调",
 ),
}

def rect(x, y, w, h, fill, stroke, rx=8, sw=1.4, dash=None):
    a = (f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{rx}" ry="{rx}" '
         f'fill="{fill}" stroke="{stroke}" stroke-width="{sw}"')
    if dash: a += f' stroke-dasharray="{dash}"'
    return a + '/>'

def text(x, y, s, size=14, fill=C_INK, weight="400", anchor="middle"):
    return (f'<text x="{x}" y="{y}" {FONT} font-size="{size}" fill="{fill}" '
            f'font-weight="{weight}" text-anchor="{anchor}">{escape(s)}</text>')

def node(x, y, w, h, title, sub="", kind="cl", rx=8, tsize=13.5, ssize=11.5):
    p = NODE[kind]
    out = [rect(x, y, w, h, p["fill"], p["stroke"], rx=rx, sw=1.5)]
    if sub:
        lines = sub.split("\n")
        tblock = tsize + 4 + len(lines) * (ssize + 2)
        ty = y + (h - tblock) / 2 + tsize
        out.append(text(x + w / 2, ty, title, size=tsize, fill=p["ink"], weight="600"))
        yy = ty + ssize + 4
        for ln in lines:
            out.append(text(x + w / 2, yy, ln, size=ssize, fill=p["ink"]))
            yy += ssize + 2
    else:
        out.append(text(x + w / 2, y + h / 2 + tsize * 0.36, title, size=tsize,
                        fill=p["ink"], weight="600"))
    return "\n".join(out)

def section(x, y, w, h, label, kind):
    p = SECT[kind]
    return "\n".join([rect(x, y, w, h, p["fill"], p["stroke"], rx=12, sw=1.3, dash="6 4"),
                      text(x + 18, y + 22, label, size=11.5, fill=p["head"], weight="700", anchor="start")])

def arrow(pts, color=C_BLUE, dash=None, marker="arrow"):
    d = f"M {pts[0][0]},{pts[0][1]}" + "".join(f" L {x},{y}" for x, y in pts[1:])
    a = (f'<path d="{d}" fill="none" stroke="{color}" stroke-width="1.7" '
         f'marker-end="url(#{marker})" stroke-linejoin="round" stroke-linecap="round"')
    if dash: a += f' stroke-dasharray="{dash}"'
    return a + '/>'

def tw(s, size):
    w = 0.0
    for ch in s:
        w += size * (1.0 if ord(ch) > 0x2E80 else 0.55)
    return w


def label(x, y, s, size=10.5, anchor="middle", fill=C_MUTED):
    bw = tw(s, size) + 12
    left = x - bw / 2 if anchor == "middle" else x - 4
    return "\n".join([
        f'<rect x="{left:.1f}" y="{y - size - 1.5}" width="{bw:.1f}" height="{size + 6}" '
        f'fill="{C_BG}" opacity="0.93" rx="3"/>',
        text(x, y, s, size=size, fill=fill, anchor=anchor)])

def build(lang):
    t = T[lang]; L = []
    L.append(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" '
             f'height="{H}" role="img" aria-label="{escape(t["title"])}">')
    L.append('<defs>')
    for mid, col in (("arrow", C_BLUE), ("arrowG", C_GREEN), ("arrowP", C_PURPLE)):
        L.append(f'  <marker id="{mid}" markerWidth="10" markerHeight="7" refX="9" refY="3.5" '
                 f'orient="auto"><polygon points="0 0, 10 3.5, 0 7" fill="{col}"/></marker>')
    L.append('</defs>')
    L.append(f'<rect width="{W}" height="{H}" fill="{C_BG}"/>')

    # title
    L.append(text(W / 2, 46, t["title"], size=27, fill=C_INK, weight="700"))
    L.append(text(W / 2, 72, t["subtitle"], size=13, fill=C_MUTED))
    L.append(f'<line x1="40" y1="90" x2="{W-40}" y2="90" stroke="#e5e7eb" stroke-width="1"/>')

    # ---- 01 ACCESS ----
    L.append(section(40, 104, W - 80, 110, t["acc"], "acc"))
    aw, ah, gap = 340, 56, 30
    total = 3 * aw + 2 * gap
    ax0 = (W - total) / 2
    for i, n in enumerate(("n_console", "n_agent", "n_rest")):
        ti, si = t[n].split("\n", 1)
        L.append(node(ax0 + i * (aw + gap), 138, aw, ah, ti, si, kind="cl"))

    # ---- ingress ----
    ing_w, ing_h, ing_y = 480, 62, 238
    ing_x = (W - ing_w) / 2
    L.append(node(ing_x, ing_y, ing_w, ing_h, *t["ingress"].split("\n", 1), kind="ing"))
    L.append(arrow([(W / 2, 214), (W / 2, ing_y)]))
    L.append(label(W / 2 + 10, 230, t["e_access"], anchor="start"))

    # ---- plane containers ----
    py, ph = 330, 378
    ctrl_x, ctrl_w = 40, 490
    data_x, data_w = 710, 490
    L.append(section(ctrl_x, py, ctrl_w, ph, t["ctrl"], "ctrl"))
    L.append(section(data_x, py, data_w, ph, t["data"], "data"))

    ix, iw = ctrl_x + 34, ctrl_w - 68
    # Console
    L.append(node(ix, 358, iw, 42, *t["s_console"], kind="cp"))
    L.append(arrow([(ix + iw/2, 400), (ix + iw/2, 420)]))
    # Control gateway
    L.append(node(ix, 420, iw, 42, *t["s_cgw"], kind="cp"))
    L.append(arrow([(ix + iw/2, 462), (ix + iw/2, 482)]))
    # Server (with grouped modules)
    sy, sh = 482, 140
    L.append(rect(ix, sy, iw, sh, NODE["core"]["fill"], NODE["core"]["stroke"], sw=1.8))
    L.append(text(ix + iw/2, sy + 23, t["s_srv"][0], size=13.3, fill=NODE["core"]["ink"], weight="700"))
    L.append(text(ix + iw/2, sy + 41, t["s_srv"][1], size=10.8, fill=NODE["core"]["ink"]))
    gy = sy + 58
    for g in t["groups"]:
        cont = g.startswith("  ")
        L.append(text(ix + (40 if cont else 14), gy, g.strip(),
                      size=(8.9 if cont else 9.3), fill=NODE["core"]["ink"], anchor="start"))
        gy += 13.2
    L.append(arrow([(ix + iw/2, sy + sh), (ix + iw/2, 636)]))
    # Controller
    L.append(node(ix, 636, iw, 50, *t["s_ctrl"], kind="cp"))

    # Data plane chain
    dx, dw = data_x + 34, data_w - 68
    L.append(node(dx, 358, dw, 54, *t["s_igw"], kind="dp"))
    L.append(arrow([(dx + dw/2, 412), (dx + dw/2, 432)], color=C_GREEN, marker="arrowG"))
    L.append(node(dx, 432, dw, 46, *t["s_mr"], kind="dp"))
    L.append(arrow([(dx + dw/2, 478), (dx + dw/2, 494)], color=C_GREEN, marker="arrowG"))
    L.append(node(dx, 494, dw, 62, *t["s_ks"], kind="dp"))
    L.append(arrow([(dx + dw/2, 556), (dx + dw/2, 574)], color=C_GREEN, marker="arrowG"))
    L.append(node(dx, 574, dw, 54, *t["s_eng"], kind="deep"))

    # ingress -> each plane (vertical, aligned inside each container)
    L.append(arrow([(ctrl_x + ctrl_w/2, ing_y + ing_h), (ctrl_x + ctrl_w/2, py)]))
    L.append(label(ctrl_x + ctrl_w/2 + 10, 322, t["e_ctrl"], anchor="start"))
    L.append(arrow([(data_x + data_w/2, ing_y + ing_h), (data_x + data_w/2, py)],
                   color=C_GREEN, marker="arrowG"))
    L.append(label(data_x + data_w/2 + 10, 322, t["e_data"], anchor="start"))

    # ---- inter-plane connectors (clean, in the centre corridor) ----
    mid = (ctrl_x + ctrl_w + data_x) / 2
    # data plane -> control plane (auth verify / usage)
    L.append(arrow([(data_x, 524), (ctrl_x + ctrl_w, 524)], color=C_PURPLE, dash="5 3", marker="arrowP"))
    L.append(label(mid, 516, t["e_wasm"][0]))
    L.append(label(mid, 503, t["e_wasm"][1]))
    # control plane -> data plane (reconcile)
    L.append(arrow([(ctrl_x + ctrl_w, 664), (data_x, 664)]))
    L.append(label(mid, 656, t["e_recon"][0]))
    L.append(label(mid, 643, t["e_recon"][1]))

    # ---- 04 MIDDLEWARE ----
    mw_y, mw_h = 752, 104
    L.append(section(40, mw_y, W - 80, mw_h, t["mw"], "mw"))
    items = [t["pg"], t["rd"], t["mq"], t["st"], t["hr"]]
    nw, ng = 198, 26
    ntotal = len(items) * nw + (len(items) - 1) * ng
    nx0 = (W - ntotal) / 2
    for i, (a, b) in enumerate(items):
        L.append(node(nx0 + i * (nw + ng), mw_y + 32, nw, 58, a, b, kind="mw", tsize=12.8))

    # plane -> middleware
    L.append(arrow([(172, py + ph), (172, mw_y)]))
    L.append(label(182, mw_y - 12, t["e_state"], anchor="start"))
    L.append(arrow([(844, py + ph), (844, mw_y)], color=C_GREEN, marker="arrowG"))
    L.append(label(854, mw_y - 12, t["e_weights"], anchor="start"))

    # ---- 05 PLATFORM DEPENDENCIES ----
    dep_y, dep_h = 880, 84
    L.append(section(40, dep_y, W - 80, dep_h, t["dep"], "dep"))
    ditems = [t["d1"], t["d2"], t["d3"], t["d4"]]
    dnw, dng = 258, 26
    dtotal = len(ditems) * dnw + (len(ditems) - 1) * dng
    dx0 = (W - dtotal) / 2
    for i, (a, b) in enumerate(ditems):
        L.append(node(dx0 + i * (dnw + dng), dep_y + 32, dnw, 44, a, b, kind="dep", tsize=12.5))

    # ---- legend ----
    ly = 988
    L.append(f'<line x1="44" y1="{ly-4}" x2="70" y2="{ly-4}" stroke="{C_BLUE}" stroke-width="1.7" marker-end="url(#arrow)"/>')
    L.append(text(78, ly, t["lg_flow"], size=10.5, fill=C_MUTED, anchor="start"))
    L.append(f'<line x1="176" y1="{ly-4}" x2="202" y2="{ly-4}" stroke="{C_GREEN}" stroke-width="1.7" marker-end="url(#arrowG)"/>')
    L.append(text(210, ly, t["lg_data"], size=10.5, fill=C_MUTED, anchor="start"))
    L.append(f'<line x1="300" y1="{ly-4}" x2="326" y2="{ly-4}" stroke="{C_PURPLE}" stroke-width="1.7" stroke-dasharray="5 3" marker-end="url(#arrowP)"/>')
    L.append(text(334, ly, t["lg_async"], size=10.5, fill=C_MUTED, anchor="start"))

    L.append('</svg>')
    return "\n".join(L)

def main():
    import os
    out_dir = os.path.dirname(os.path.abspath(__file__))
    for lang in ("en", "zh"):
        svg_path = os.path.join(out_dir, f"architecture-{lang}.svg")
        png_path = os.path.join(out_dir, f"architecture-{lang}.png")
        svg = build(lang)
        with open(svg_path, "w", encoding="utf-8") as f:
            f.write(svg)
        print("wrote", svg_path)
        try:
            import cairosvg
        except ImportError:
            print("cairosvg not installed; SVG written but PNG skipped")
            continue
        # 2x scale for retina / docs
        cairosvg.svg2png(url=svg_path, write_to=png_path, scale=2)
        print("wrote", png_path)


if __name__ == "__main__":
    main()
