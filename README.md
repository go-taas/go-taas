<p align="center">
  <img src="assets/brand/logo.svg" width="110" alt="" />
</p>

# Go TaaS

**Token as a Service — an open-source LLM inference and metering/billing platform for AI agents and applications, built on Kubernetes**

[![Website](https://img.shields.io/badge/Website-go--taas.com-007F86.svg)](https://go-taas.com)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](./LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8.svg)](https://golang.org/)
[![PRs Welcome](https://img.shields.io/badge/PRs-Welcome-brightgreen.svg)](./CONTRIBUTING.md)

**Go TaaS** is an open-source platform for serving and billing large language models on Kubernetes. Administrators deploy open-source models (Qwen, DeepSeek, LLaMA, etc.) on a range of heterogeneous accelerators and price them per model and card type. Agents and SDKs consume the models through an OpenAI-compatible API, with per-API-Key isolation, token metering, and settlement.

**English | [简体中文](./README.zh-cn.md)**

## Table of Contents

- [Features](#features)
- [Architecture](#architecture)
- [Tech Stack](#tech-stack)
- [Getting Started](#getting-started)
- [Usage](#usage)
- [Documentation](#documentation)
- [Roadmap](#roadmap)
- [Contributing](#contributing)
- [Community](#community)
- [Acknowledgements](#acknowledgements)
- [License](#license)

## Features

Every capability below ships a console surface on the end-user and/or admin
console and is covered by an end-to-end test suite.

**Platform foundations**

| Area | Capability |
| --- | --- |
| Heterogeneous compute | Unified management of multiple heterogeneous accelerator cards (vendor-agnostic): node labeling, Device Plugins, and driver deployment are delegated to each vendor's GPU Operator. A live **accelerator inventory** reports per-node accelerator fleet health, and a **compatibility matrix** records which model × engine × card-type combinations are supported. |
| Control plane / data plane separation | Management APIs and inference APIs are served by separate gateways, so platform operations stay available while the inference path scales, upgrades, or degrades. |
| Two consoles, one product | A dedicated **end-user console** at `/` (API `/api/v1/*`) for tenants, and a separate **admin console** at `/admin` (API `/api/v1/admin/*`) for operators — each with its own session, login flow, and role-based routing. |
| Tiered storage and networking | Longhorn for cluster state, MinIO + JuiceFS for weights and images; the cluster runs a CNI pod network with ClusterIP Services and CoreDNS discovery, Envoy Gateway entry with TLS, and NetworkPolicy isolation; standard Ethernet for the control plane, optional RDMA (RoCE / InfiniBand) for inference. |

**Models and inference**

| Area | Capability |
| --- | --- |
| Model catalog & one-click deployment | Register and version models, then deploy with one click from either console or the API; the platform provisions inference workloads through a message queue and a Kubernetes controller, with no hand-written YAML. Version history and rollback are built in. |
| Inference image management | Register, version, and map engine images across the supported accelerator cards, with node-level pre-pulling to shorten cold starts. |
| Distributed inference runtime | Platform-level serving: vLLM workloads use KServe **LLMInferenceService**; native SGLang Prefill/Decode (PD) uses controller-managed StatefulSets, per-Engine-Group discovery Services and an SGLang Router. Multi-node replicas preserve rank groups, while PD roles can scale independently. The admin console inspects runtime component health and the models registered with the runtime. |
| vGPU slicing pools | **HAMI**-based GPU slicing: label nodes into slicing pools, define slice templates (memory / core percentages), and co-schedule multiple small inference jobs onto a single physical GPU with binpack or spread placement — pool utilization and per-service slice assignment visible in the admin console. HAMi is used **only** for GPU slicing; its heterogeneous accelerator management, device plugin and scheduling features are not used. |
| OpenAI-compatible API | `/v1/chat/completions` is the public data-plane endpoint (streaming included) served by an Envoy-based gateway; authentication, metering, and routing run in Wasm plugins, so inference traffic never passes through business processes. Other OpenAI endpoints are not yet exposed by the public router — see the compatibility boundary in `site/docs/architecture/data-plane-gateway-plugin.md`. |
| External model providers | Register third-party LLM providers (DeepSeek / OpenAI / OpenAI-compatible), verify connectivity with a five-state probe (`ok` / `unauthorized` / `unreachable` / `error` / `unknown`), curate the upstream model list, and publish models into the catalog — write-only API keys encrypted at rest, and tenants consume them through the same metered OpenAI-compatible gateway. |
| Routing & resilience | Ordered **routing policies** over healthy deployments with bounded same-model failover and retryable-failure categories — no silent model or version substitution. |
| Intelligent model routing | **Routing groups** (virtual model names such as `auto-chat`) over an ordered candidate list of real catalog models, with weighted / cost-priority / latency-priority strategies, keyword-and-regex intent rules, and a filterable decision trail; responses always record the served real model. |
| Autoscaling | Controller-managed horizontal autoscaling driven by load signals, with scale-to-zero where the serving topology supports it. Native SGLang PD keeps at least one Engine Group per role. |
| Load testing | Run a load test against an inference service and view throughput, latency, and tokens-per-second results. |
| Batch inference | Submit a JSONL batch of requests, process it asynchronously at a discounted rate, monitor progress, and download result/error files. |

**Billing, metering and analytics**

| Area | Capability |
| --- | --- |
| Token metering and billing | Token usage (prompt / completion / cached / reasoning) is metered at the gateway, recorded as tamper-proof vouchers, and settled asynchronously per API Key. |
| Flexible pricing | A model × card-type price matrix with separate input/output token rates, tiered pricing, and packages; balance (prepaid) and quota (postpaid) account modes. |
| Payments and invoices | Payments, invoices, and auto-recharge top-ups, with a full billing ledger. |
| Usage and cost analytics | Usage dashboards, per-request cost attribution, per-API-key usage analytics, cost analytics with trends and cost-per-token, and usage/cost forecasting. |
| Billing reports | Generate and download per-org / per-key / per-model usage and billing reports as CSV, with scheduled report history. |
| Cost optimization | A deterministic, rule-based engine that reads settled usage, price, and deployment data and produces ranked, quantified, dismissible savings recommendations — cheaper-model substitution, batch migration, idle-service scale-to-zero, and cache-hit improvement — each linked to the page where the operator can act. |

**Tenancy, access and governance**

| Area | Capability |
| --- | --- |
| Multi-tenancy | Organization/project isolation across the whole platform, with organization members, roles, and invitations (RBAC). |
| Service quota management | Per-organization quotas on three dimensions — concurrent inference requests (429 + `Retry-After`), batch jobs per day, and maximum output tokens per request — with tier presets, fail-closed enforcement, and an audited change history. |
| Per-tenant model authorization | Restrict which catalog models each tenant may consume. |
| API Keys | Full lifecycle (create / list / revoke), salted-hash storage, per-key rate limits, org spend limits, and per-key **model scoping** so a leaked or over-broad key cannot reach unauthorized models. |
| SSO federation | Pluggable identity providers — OIDC/OAuth 2.0, SAML 2.0, and LDAP/LDAPS — with account binding, JIT provisioning, and attribute-to-role mapping. |
| Audit & data governance | Audit logging and activity export, deployment history & audit, and GDPR-style data export (usage, billing, request logs) as JSON/CSV. |

**Observability and automation**

| Area | Capability |
| --- | --- |
| Observability | Per-model latency / throughput / error-rate / token-throughput dashboards, per-service CPU / memory / GPU resource metrics, and inference service log viewing. |
| Request tracing | Drill into individual inference requests end-to-end (request → gateway → inference service) with per-phase latency breakdown (TTFT, generation, total) and request-id lookup. |
| Health & errors | Platform component health and dependency status, plus error analysis (code/rate trends, top causes, and drill-down). |
| Fault diagnosis & auto-recovery | Detect inference-service, node, and accelerator failures, classify the root cause deterministically, and recover automatically (restart / reschedule) with operator-confirmed drain; every incident is a timeline in the admin console, and tenants see a degraded-status banner on affected services. |
| Events & automation | Outbound webhooks (deployment, autoscaling, billing, spend-limit, and balance-low events) with signing secrets, retry policy, and a delivery log; plus a notification center with per-user preferences and threshold alerts. |
| Multi-cluster management | Register and manage inference clusters, view cluster health and workload placement, and route model deployments across clusters. |

**Prompt tooling**

| Area | Capability |
| --- | --- |
| Prompt library | Create, version, organize, search, and reuse prompt templates; open a prompt in the playground; per-prompt usage stats. |
| Playground & comparison | Interactive playground, plus side-by-side model comparison on the same prompt with latency / token / cost per model. |
| Prompt evaluation | Curate variable-based test cases, run a saved prompt version against a model, score with deterministic checks or manual review, and compare repeatable run results. |
| API docs explorer & SDK quickstart | An in-console interactive API reference with endpoint lists, request/response examples, and try-it-in-console; plus a quickstart page with OpenAI-compatible snippets (Python / Node / curl) and API-key setup. |

## Architecture

<p align="center">
  <img src="./assets/architecture/architecture-en.png" alt="go-taas platform architecture: the control-plane Envoy routes / and /admin to taas-console and /api/v1/* to taas-server; the data-plane Envoy fronts a Wasm plugin, optional model-router and vLLM/SGLang engines; PostgreSQL, RabbitMQ, Redis, a multi-replica controller and Kubernetes resources" title="go-taas Platform Architecture" width="100%" />
</p>

<sub>Editable source: <a href="./assets/architecture/architecture-en.svg">architecture-en.svg</a></sub>

- Traffic is split by audience through **two independent Envoy gateways**: the **control-plane Envoy** (the chart-owned `taas-console` Gateway, `https://taas.example.com`) terminates TLS, routes `/` and `/admin` to `taas-console` (static pages and the admin / user console) and sends `/api/v1/*` straight to `taas-server`; the **data-plane Envoy** (`taas-inference`, `https://llm.example.com`) carries `/v1/chat` and SSE inference traffic through the Wasm plugin. Each Gateway has its own `EnvoyProxy` — its own Envoy Deployment and Service — so the two planes never share an Envoy process.
- Inference traffic flows **Envoy data plane → Wasm plugin (auth · rate limits · metering · routing) → model-router (optional second hop: pick an endpoint by model or forward an external model) → vLLM / SGLang engines**. The model router is a stateless Deployment, so a control-plane rollout never interrupts an in-flight generation.
- APIs are partitioned by audience: the end-user console and its tenants call `/api/v1/*`, while `/api/v1/admin/*` is reserved for the admin console. A request that carries a session from the wrong surface is rejected before any handler runs.
- **`taas-server` runs the 20+ microservices (26 modules) in a single Deployment** — `auth`, `tenancy`, `account`, `model`, `image`, `infer`, `runtime`, `routing`, `provider`, `metering`, `billing`, `batch`, `audit`, `webhook`, `notification`, `observability`, `tracing`, `resourcemetrics`, `accelerator`, `cluster`, `optimization`, `prompt`, `evaluation`, `fault`, `vgpu`, and `docs` — which call each other in-process and hand desired state and jobs to `taas-controller` through **RabbitMQ**.
- **`taas-controller` runs multiple replicas with Lease leader election**: it consumes RabbitMQ and reconciles engine-specific resources: KServe `LLMInferenceService` / `InferencePool` for vLLM, native Prefill/Decode StatefulSets and the SGLang Router for SGLang PD, plus weight-download / warmup `Job`s. Its runtime autoscaler turns concurrency or role-queue observations into ordinary desired-state events; the same reconciler owns scale changes, readiness and teardown. PostgreSQL is the source of truth, RabbitMQ carries desired state and jobs, and Redis provides caching and rate limiting.
- Authentication, metering, and routing run in **Wasm plugins** at the data-plane Envoy, so inference traffic never passes through business processes.
- The data-plane Wasm plugin verifies every API Key by **calling the `auth` module over gRPC**, backed by a two-level cache (Wasm-local TTL cache, then Redis); on timeout or `auth` unavailability it fails closed.
- **Cluster networking**: pods communicate over the cluster CNI network with ClusterIP Services and CoreDNS-based service discovery; north-south traffic enters through the two independent Envoy gateways with TLS termination; NetworkPolicies isolate the control plane, data plane, and tenant namespaces; and the inference data path can be placed on an optional **RDMA fabric** (RoCE / InfiniBand) while the control plane stays on standard Ethernet.
- Inference services and the control plane share **one Kubernetes cluster**, isolated through Namespaces, node labels, and taints/tolerations.

See the [Architecture Design](./site/docs/design/architecture.md) for component responsibilities, gateway design, and collaboration flows.

## Tech Stack

| Layer | Choice |
| --- | --- |
| Backend | Go, gRPC + grpc-gateway, GORM |
| Data | PostgreSQL, Redis (Valkey-compatible), RabbitMQ |
| Control plane gateway | grpc-gateway — HTTP/JSON and OpenAPI generated from Protobuf |
| Data plane gateway | Envoy + Wasm |
| Storage | Longhorn for cluster state; MinIO + JuiceFS for inference weights and images |
| Network | Cluster CNI pod network with ClusterIP Services and CoreDNS discovery; Envoy Gateway with TLS termination for north-south entry; NetworkPolicy namespace isolation. Standard Ethernet for the control plane; RDMA (RoCE / InfiniBand) optional for inference |
| Orchestration | Kubernetes + client-go |
| Inference engines | vLLM / SGLang / TensorRT-LLM and other mainstream engines, adapted to multiple heterogeneous accelerator cards |
| Frontend (`web/`) | React 18 + TypeScript + Vite + Phosphor Icons — a single SPA serving both the end-user and admin consoles |
| Testing | Go unit tests + FVT suites (`test/fvt`) and Nightwatch browser end-to-end suites (`test/e2e`) |

## Getting Started

The full, verified path — cluster prerequisites, every third-party component with its official
installation link, the production values file, console exposure with DNS and TLS, and the first-run
checklist — lives in **[Installing Go TaaS on Kubernetes](./site/docs/getting-started/installation.md)**
([中文](./site/docs/getting-started/installation.zh-cn.md)). The quick path:

### 1. Kubernetes (skip if you have a cluster)

The reference deployment runs on **[RKE2](https://docs.rke2.io/install/quickstart)**; k3s, kind and
managed Kubernetes (EKS/GKE/AKS) work too. Requirements: Kubernetes 1.25+ with a default
StorageClass. GPU nodes need the NVIDIA GPU Operator (or the vendor's device plugin) so
`nvidia.com/gpu` is allocatable.

### 2. Third-party components

Install these with their own charts — the platform does not vendor them:

| Component | Needed for | Official installation guide |
| --- | --- | --- |
| Gateway API CRDs + Envoy Gateway | the chart-owned control-plane (`taas-console`) and data-plane (`taas-inference`) Gateways with TLS, each with its own EnvoyProxy | [Gateway API](https://gateway-api.sigs.k8s.io/guides/) · [Envoy Gateway](https://gateway.envoyproxy.io/docs/install/install-helm/) |
| KServe | vLLM serving (`LLMInferenceService`, `InferencePool`, presets); SGLang native PD is reconciled directly by Go TaaS | [KServe installation](https://kserve.github.io/docs/install/kserve) |
| Volcano | gang scheduling + priority preemption | [Volcano](https://volcano.sh/en/docs/installation/) |
| JuiceFS CSI (or any RWX storage) | model weights shared by the control plane and inference pods | [JuiceFS CSI](https://juicefs.com/docs/csi/getting_started/) |
| Harbor (optional) | image import / upload into your own registry | [Harbor](https://goharbor.io/docs/2.11.0/install-config/) |
| kube-prometheus-stack (optional) | metrics and latency pages | [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack) |
| HAMi (optional) | GPU slicing only (vGPU partitioning); its heterogeneous accelerator management, device plugin and scheduler are not used | [HAMi](https://project-hami.io/docs/get-started/deploy-with-helm) |
| cert-manager (optional) | issuing the console and inference certificates | [cert-manager](https://cert-manager.io/docs/installation/helm/) |

The **console alone** needs none of them beyond a cluster and a StorageClass.

### 3. Install the platform

```bash
git clone https://github.com/go-taas/go-taas.git
cd go-taas

helm install taas deploy/helm/go-taas \
  --namespace taas --create-namespace \
  --set auth.seedSso.adminLocalPassword='<YourStr0ng!Pass>'
```

With no further overrides the chart provisions in-cluster PostgreSQL, Redis and RabbitMQ, generates
their credentials into the release Secret, and seeds the platform administrator `admin` in its own
account store — no IdP required (`dependencies.keycloak.mode: disabled` is the default). For a real
deployment, copy the annotated [production values file](./site/docs/getting-started/installation.md#51-the-values-file)
and add the shared weights PVC, the Harbor registry and the Volcano scheduling block.

### 4. Open the console

```bash
kubectl --namespace taas port-forward svc/taas-go-taas-console 8080:8080
# end-user console: http://127.0.0.1:8080/ · admin console: http://127.0.0.1:8080/admin
```

Sign in as `admin` with the password from `auth.seedSso.adminLocalPassword`. To expose it on a real
hostname, enable the [chart-owned control-plane Gateway](./site/docs/getting-started/installation.md#option-b--control-plane-gateway-owned-by-the-chart-taas-console)
(`console.gateway.enabled`, `taas-console` + its own `EnvoyProxy`), or attach a
[manual HTTPRoute](./site/docs/getting-started/installation.md#option-c--manual-httproute-on-the-shared-platform-gateway)
with `timeouts.request: 900s` (model and image uploads are long transfers).

> Resource names are prefixed with the release name and the chart name: release `taas` + chart
> `go-taas` gives `taas-go-taas-server`, `taas-go-taas-postgresql`, and so on.

### Prerequisites (building from source)

- Go 1.26+
- golangci-lint v2
- buf
- Node.js 20+ (frontend, `web/`)
- Docker + Docker Compose (for the local stack)
- Git

### Build from Source

```bash
git clone https://github.com/go-taas/go-taas.git
cd go-taas

make pbgen   # generate Protobuf code (gRPC stubs + grpc-gateway + OpenAPI)
make deps    # update dependencies
make lint    # static checks
make ut      # unit tests
make fvt     # functional verification tests
make build   # build the binary
make test    # full test target
```

### Docker Compose (development stack)

A one-command experience environment for a machine with a local Kubernetes context: control plane
(with console), PostgreSQL, Redis, the message queue, and a JuiceFS client that mounts the shared
model-weights filesystem. It is a development environment, not an installation path — use the Helm
chart for anything shared.

```bash
cp .env.example .env   # fill in Harbor + JuiceFS/MinIO values (see below)
make compose-up    # build images (console included) and start the local stack
make compose-ps    # show stack status
make compose-logs  # follow logs (or: make compose-logs SERVICE=taas-server)
make compose-down  # stop and remove the stack
```

The stack reads `.env` (git-ignored; see `.env.example` for the full list):

- `HARBOR_URL` / `HARBOR_USERNAME` / `HARBOR_PASSWORD` — the internal
  container registry the image-import flow pushes engine images into
  (all imports land in the `taas` project).
- `JUICE_FS_*` — the JuiceFS model-weights filesystem (MinIO bucket +
  Redis metadata) that the control plane mounts at `/data/weights` and
  the inference pods read through the cluster StorageClass.
- `WEIGHTS_STORAGE_CLASS` — the JuiceFS-backed StorageClass the
  controller provisions the shared `model-weights` PVC from.

`make compose-up` creates the Kubernetes resources the stack needs
automatically (via `deploy/compose/scripts/cluster-up.sh`): the MinIO
bucket, the JuiceFS filesystem, the `taas` namespace, the
`juicefs-taas-models` StorageClass + secret, the `model-weights` PVC, the
Redis NodePort (the cluster Redis is ClusterIP-only, so it is published
on the node IP at `:30379`), and the accelerator node labels.
`make compose-down` removes the compose stack (including the database
volume) and cleans up all of those cluster resources (via
`deploy/compose/scripts/cluster-down.sh`).

The console is served by `taas-server`, same origin as the API (no CORS setup
needed): the **end-user console** at `http://localhost:9091/` and the **admin
console** at `http://localhost:9091/admin`. End-user APIs live under
`/api/v1/*` (login and signup under `/api/v1/auth/*`); management APIs live
under `/api/v1/admin/*`. The gateway listens on `9091` (HTTP/JSON + console),
`9090` (gRPC) and `9092` (metrics/healthz).

A standalone `taas-console` image (nginx serving the same Vite bundle, with
`/api/` reverse-proxied to the gateway) is also published for deployments that
scale or release the frontend independently of the control plane:

```bash
make docker-build    # builds taas-server, taas-controller and taas-console
# run it (point TASS_PROXY_PASS at the gateway):
docker run -p 8080:8080 -e TASS_PROXY_PASS=http://<gateway-host>:9091 \
  ghcr.io/go-taas/go-taas/taas-console:latest
```

On restricted networks, point the image build at local mirrors:

```bash
make compose-up GOPROXY=https://goproxy.cn,direct NPM_REGISTRY=https://registry.npmmirror.com
```

### Helm chart reference

Every value — external PostgreSQL / Redis / RabbitMQ, credentials from an existing Secret, resource
labels, the data-plane Gateway and the gateway plugin — is documented in the chart's
[README](./deploy/helm/go-taas/README.md) ([中文](./deploy/helm/go-taas/README.zh-cn.md)). Local
validation renders and lints the chart:

```bash
make helm-lint        # lint the chart (values schema included)
make helm-template    # render all templates with default values
```

### Offline / air-gapped installation

The platform installs and runs with no outbound internet access. On a connected staging host, build
or pull the images into your registry, stage the Helm chart and the weights; inside the air-gapped
network, install from the local chart. At runtime the platform starts no public download on its
own: model weights are either uploaded as an archive onto the shared weights volume, or fetched by
an explicitly triggered job from a hub your network can reach.

```bash
# connected staging host: build and push the platform images
make docker-build docker-push IMAGE_REPO=hub.sudoinfotech.com/taas IMAGE_TAG=<version>
helm package deploy/helm/go-taas          # carry the .tgz into the air-gapped network

# air-gapped network: install from the packaged chart
helm install taas ./go-taas-<version>.tgz \
  --namespace taas --create-namespace -f taas-offline-values.yaml
```

The full procedure — registry export/push and pull secrets, third-party chart and image mirroring,
build-time language mirrors, the shared weights layout, both model-import paths, the offline values
file, and verification — is in **[Offline and Air-Gapped Deployment](./site/docs/deployment/offline-air-gap.md)**
([中文](./site/docs/deployment/offline-air-gap.zh-cn.md)).

## Usage

### Python (OpenAI SDK)

```python
from openai import OpenAI

client = OpenAI(
    base_url="https://<your-taas-host>/v1",
    api_key="sk-xxxxxxxx",
)

resp = client.chat.completions.create(
    model="qwen2.5-7b",
    messages=[{"role": "user", "content": "Hello, introduce yourself."}],
)
print(resp.choices[0].message.content)
```

### cURL

```bash
curl https://<your-taas-host>/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-xxxxxxxx" \
  -d '{
    "model": "qwen2.5-7b",
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

## Documentation

The project website is **[go-taas.com](https://go-taas.com)**. Read the documentation in the **[documentation browser](https://go-taas.com/docs.html)** — a
searchable, bilingual reader with a table of contents and rendered diagrams — or open a
document directly:

| Document | Language |
| --- | --- |
| [Documentation browser](https://go-taas.com/docs.html) | English / 中文 |
| [Installation and deployment guide](./site/docs/getting-started/installation.md) | English |
| [安装与部署指南](./site/docs/getting-started/installation.zh-cn.md) | 中文 |
| [Architecture Design](./site/docs/design/architecture.md) | English |
| [架构设计文档](./site/docs/design/architecture.zh-cn.md) | 中文 |
| [Offline and Air-Gapped Deployment](./site/docs/deployment/offline-air-gap.md) | English |
| [离线 / 气隙部署](./site/docs/deployment/offline-air-gap.zh-cn.md) | 中文 |
| [Acknowledgements and Open-Source Projects](./site/docs/getting-started/acknowledgements.md) | English |
| [致谢与开源项目](./site/docs/getting-started/acknowledgements.zh-cn.md) | 中文 |

The [`site/docs/`](./site/docs) directory carries the full documentation set — the same
files the browser renders:

- [`site/docs/getting-started/`](./site/docs/getting-started) — the installation and deployment guide and the release roadmap (EN + `zh-cn`).
- [`site/docs/deployment/`](./site/docs/deployment) — deployment guides beyond the base install, starting with offline / air-gapped installation (EN + `zh-cn`).
- [`site/docs/design/`](./site/docs/design) — product/UI design documents, one per feature point (EN + `zh-cn`).
- [`site/docs/architecture/`](./site/docs/architecture) — architecture and detailed design documents, one per feature point (EN + `zh-cn`).
- `site/docs/api/` — OpenAPI/Swagger specs per service (auth, model, infer, billing, …), generated by `make pbgen` and not committed.

## Roadmap

The roadmap groups platform capabilities into major releases. **v2.0.0** is in
progress; **v3.0.0** and **v4.0.0** are planned.

### v2.0.0 — 🚧 In progress

| # | Capability |
| --- | --- |
| 01 | Heterogeneous compute management |
| 02 | Inference image management |
| 03 | Model management |
| 04 | Inference service management |
| 05 | Parameter template management |
| 06 | External model provider integration |
| 07 | Token metering & billing |
| 08 | Model pricing |
| 09 | Billing management |
| 10 | Tenancy, quotas, API keys & audit |

### v3.0.0 — 📋 Planned

| # | Capability |
| --- | --- |
| 11 | vGPU slicing pool management |
| 12 | Inference service autoscaling |
| 13 | SSO federation |
| 14 | Observability & tracing |
| 15 | Batch inference |
| 16 | Data governance |
| 17 | Intelligent model routing |
| 18 | Fault diagnosis & auto-recovery |
| 19 | Multi-cluster management |

### v4.0.0 — 📋 Planned

| # | Capability |
| --- | --- |
| 20 | SDK / CLI / Skill |
| 22 | Strong tenant isolation & dedicated node pools |
| 23 | KV Cache pooling |
| 24 | Automatic parameter tuning |
| 25 | Compliance |
| 26 | Multimodal support |
| 27 | Green computing |

## Contributing

Contributions of all kinds are welcome — code, documentation, bug reports, and feature ideas. See [CONTRIBUTING.md](./CONTRIBUTING.md) for the development setup, commit conventions, and pull request guidelines, and [CONTRIBUTING.zh-cn.md](./CONTRIBUTING.zh-cn.md) for the Chinese version.

- Follow [Conventional Commits](https://www.conventionalcommits.org/) (validated by commitlint)
- Run `make lint` and `make ut` before submitting
- Use the issue templates for bug reports and feature requests
- New here? Pick a `good first issue` and say hello in Discussions

## Community

- [Website](https://go-taas.com) — project homepage and documentation browser
- [GitHub Issues](https://github.com/go-taas/go-taas/issues) — bug reports and feature requests
- [GitHub Discussions](https://github.com/go-taas/go-taas/discussions) — questions and open discussion
- [Governance](./GOVERNANCE.md) — roles, permissions, promotion, and decision-making
- [Maintainers](./MAINTAINERS.md) — current role holders, area ownership, and review service levels
- [Team & permission setup](./GITHUB-TEAMS.md) — how the organization teams, permissions, `CODEOWNERS`, and branch ruleset are configured
- [Role ladder](./CONTRIBUTING.md#community-roles-and-growth) — how to grow from contributor to maintainer; non-code contributions count

## Acknowledgements

Go TaaS stands on the shoulders of the open-source community. We gratefully acknowledge:

- **Platform foundation:** [Kubernetes](https://kubernetes.io) — the container-orchestration foundation the whole platform runs on; [KServe](https://github.com/kserve/kserve) — the serving runtime inference services are built on (`LLMInferenceService`, `InferencePool`); [Envoy Gateway](https://gateway.envoyproxy.io) and the [Gateway API](https://gateway-api.sigs.k8s.io) — console/data-plane entry with TLS; [Volcano](https://volcano.sh) — gang scheduling and priority preemption; [HAMi](https://project-hami.io) — GPU slicing (vGPU partitioning) for the accelerator tier; [cert-manager](https://cert-manager.io) — certificate issuance
- **Serving engines:** [vLLM](https://github.com/vllm-project/vllm) and [SGLang](https://github.com/sgl-project/sglang) — the OpenAI-compatible inference runtimes the platform deploys and scales
- **Models and storage:** [Hugging Face Hub](https://huggingface.co/docs/hub) and [ModelScope](https://modelscope.cn) — model weights and metadata; [JuiceFS](https://juicefs.com) — the shared model-weights filesystem; [MinIO](https://min.io) — object storage behind JuiceFS; [Harbor](https://goharbor.io) — the internal image registry the import flow pushes to
- **State and messaging:** [PostgreSQL](https://www.postgresql.org) — the system of record; [Redis](https://redis.io) — cache, quotas and rate limits; [RabbitMQ](https://www.rabbitmq.com) — the control-plane message bus; [Keycloak](https://www.keycloak.org) — optional OIDC single sign-on
- **Go libraries:** [gRPC](https://grpc.io) and [grpc-gateway](https://grpc-ecosystem.github.io/grpc-gateway) — the API contract, HTTP/JSON transcoding and OpenAPI; [GORM](https://gorm.io) — persistence; [Prometheus client_golang](https://github.com/prometheus/client_golang), [client-go](https://github.com/kubernetes/client-go) and [Zap](https://github.com/uber-go/zap)
- **Web console:** [React](https://react.dev), [TypeScript](https://www.typescriptlang.org), [Vite](https://vite.dev) and [Phosphor Icons](https://phosphoricons.com)
- **Observability:** [Prometheus](https://prometheus.io), [OpenTelemetry](https://opentelemetry.io) and, optionally, [Grafana](https://grafana.com)

The detailed list — each project's official page, the concrete part of the platform that depends on
it, and the file where that dependency is declared — is in
**[Acknowledgements and Open-Source Projects](./site/docs/getting-started/acknowledgements.md)**
([中文](./site/docs/getting-started/acknowledgements.zh-cn.md)).

## License

Go TaaS is licensed under the [Apache License 2.0](./LICENSE).