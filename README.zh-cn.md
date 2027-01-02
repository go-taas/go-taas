<p align="center">
  <img src="assets/brand/logo.svg" width="110" alt="" />
</p>

# Go TaaS

**Token as a Service —— 基于 Kubernetes、面向智能体与应用的开源大模型推理服务与计量计费平台**

[![官方网站](https://img.shields.io/badge/Website-go--taas.com-007F86.svg)](https://go-taas.com)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](./LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8.svg)](https://golang.org/)
[![PRs Welcome](https://img.shields.io/badge/PRs-Welcome-brightgreen.svg)](./CONTRIBUTING.md)

**Go TaaS** 是一个在 Kubernetes 上提供大模型推理与计费服务的开源平台。管理员在多种异构加速卡上部署开源模型（Qwen、DeepSeek、LLaMA 等），并按「模型 × 卡型」灵活定价；智能体与 SDK 通过 OpenAI 兼容 API 消费模型，按 API Key 隔离，按 token 计量并异步结算。

**English | [简体中文](./README.zh-cn.md)**

## 目录

- [特性](#特性)
- [架构](#架构)
- [技术栈](#技术栈)
- [快速开始](#快速开始)
- [使用示例](#使用示例)
- [文档](#文档)
- [路线图](#路线图)
- [参与贡献](#参与贡献)
- [社区](#社区)
- [致谢](#致谢)
- [许可证](#许可证)

## 特性

下表每一能力都在普通用户控制台和/或 admin 控制台有对应界面，并配有端到端测试套件。

**平台基础**

| 领域 | 能力 |
| --- | --- |
| 异构算力 | 统一纳管多种异构加速卡（厂商无关）；节点打标、Device Plugin 与驱动部署由各厂商 GPU Operator 完成。**加速器清单**实时上报各节点加速器机队健康状态，**兼容性矩阵**记录「模型 × 引擎 × 卡型」的支持情况。 |
| 控制面 / 数据面分离 | 管理 API 与推理 API 由两个独立网关承载，推理链路扩缩容、升级或降级时平台管理能力不受影响。 |
| 双控制台，一致体验 | 面向租户的**普通用户控制台**位于 `/`（API `/api/v1/*`），面向运维的 **admin 控制台**位于 `/admin`（API `/api/v1/admin/*`），各自独立会话、独立登录与基于角色的路由。 |
| 存储与网络分层 | Longhorn 承载集群状态，MinIO + JuiceFS 承载权重与镜像；集群内运行 CNI Pod 网络，提供 ClusterIP Service 与 CoreDNS 服务发现、Envoy Gateway + TLS 入口与 NetworkPolicy 隔离；控制面走常规以太网，推理可选 RDMA（RoCE / InfiniBand）。 |

**模型与推理**

| 领域 | 能力 |
| --- | --- |
| 模型目录与一键部署 | 登记并版本化模型，从任一控制台或 API 一键部署；平台经消息队列与 Kubernetes Controller 编排推理工作负载，无需手写 YAML，并内置版本历史与回滚。 |
| 推理镜像管理 | 统一登记、版本化并维护各受支持加速卡的引擎镜像适配关系，节点级预热缩短冷启动。 |
| OpenAI 兼容 API | `/v1/chat/completions`、`/v1/completions`、`/v1/embeddings` 由基于 Envoy 的网关承载；鉴权、计量与路由运行在 Wasm 插件中，推理流量不经过业务进程。 |
| 分布式推理运行时 | 平台级服务形态：vLLM 使用 KServe **LLMInferenceService**；SGLang 原生 Prefill/Decode（PD）由 Controller 管理 StatefulSet、每个 Engine Group 的发现 Service 与 SGLang Router。多机副本保持 rank 分组，PD 两种角色可独立扩缩容；管理控制台可查看运行时组件健康与模型。 |
| vGPU 切分池 | 基于 **HAMI** 的 GPU 切分：通过标签把节点划入切分池，定义切片模板（显存 / 算力百分比），让多个小推理作业以 binpack 或 spread 策略共调度到同一块物理 GPU；管理控制台可查看池利用率与每服务的切片分配。HAMi 仅用于 GPU 切分，暂未使用其异构卡纳管、设备插件与调度能力。 |
| 外部模型提供方 | 登记第三方大模型提供方（DeepSeek / OpenAI / OpenAI 兼容），通过五态连通性探测（`ok` / `unauthorized` / `unreachable` / `error` / `unknown`）验证可用性，维护上游模型清单并发布到目录；API Key 只写不可读、加密落库，租户经同一套 OpenAI 兼容计费网关消费。 |
| 路由与容灾 | **路由策略**按序使用健康部署，在同一模型内做有界故障转移与可重试失败分类，绝不静默替换模型或版本。 |
| 智能模型路由 | **路由组**（虚拟模型名，如 `auto-chat`）按序编排真实目录模型候选，支持加权、成本优先、时延优先三种策略与关键词/正则意图规则，并保留可筛选的决策轨迹；响应始终记录实际服务的真实模型。 |
| 弹性伸缩 | 由 Controller 运行时自动扩缩容器根据负载信号调整副本；在服务拓扑支持时可缩容到零。SGLang 原生 PD 每个角色至少保留一个 Engine Group。 |
| 压测 | 对推理服务发起压测，查看吞吐、时延与 tokens/秒 结果。 |
| 批量推理 | 提交 JSONL 批量请求，异步按折扣价处理，监控进度并下载结果/错误文件。 |

**计费、计量与分析**

| 领域 | 能力 |
| --- | --- |
| Token 计量与计费 | 网关侧计量 token 用量（prompt / completion / cached / reasoning），生成防篡改凭单，按 API Key 异步结算。 |
| 灵活定价 | 「模型 × 卡型」价格矩阵，输入/输出 token 分别定价，支持阶梯价与套餐包；余额（预付费）与额度（后付费）两种账户模式。 |
| 支付与发票 | 支付、发票与自动充值，完整账单流水。 |
| 用量与成本分析 | 用量看板、按请求成本归集、按 API Key 用量分析、含趋势与「每 token 成本」的成本分析，以及用量/成本预测。 |
| 账单报表 | 按组织 / Key / 模型生成并下载用量与账单 CSV 报表，支持定时报表历史。 |
| 成本优化 | 基于平台自身已结算用量、价格与部署数据的确定性规则引擎，产出可排序、可量化、可忽略的成本节省建议 —— 更便宜模型替换、迁移批量推理、空闲服务缩容到零、缓存命中率提升 —— 每条建议都直达可操作页面。 |

**租户、权限与治理**

| 领域 | 能力 |
| --- | --- |
| 多租户 | 全平台组织 / 项目两级隔离，含组织成员、角色与邀请（RBAC）。 |
| 服务配额管理 | 按组织的三维资源配额 —— 并发推理请求数（429 + `Retry-After`）、每日批量作业数与单请求最大输出 token 数 —— 支持档位预设、fail-closed 强制与可审计的变更历史。 |
| 租户级模型授权 | 限定每个租户可消费的目录模型。 |
| API Key | 全生命周期（创建 / 列出 / 吊销），加盐哈希存储，支持每 Key 限流、组织支出上限，以及每 Key **模型范围限定**，让泄露或过权的 Key 无法访问未授权模型。 |
| SSO 联邦认证 | 插件化身份提供方 —— OIDC/OAuth 2.0、SAML 2.0 与 LDAP/LDAPS —— 支持账号绑定、JIT 预置与属性到角色的映射。 |
| 审计与数据治理 | 审计日志与活动导出、部署历史审计，以及符合 GDPR 的数据导出（用量、账单、请求日志，JSON/CSV）。 |

**可观测与自动化**

| 领域 | 能力 |
| --- | --- |
| 可观测 | 按模型查看时延 / 吞吐 / 错误率 / token 吞吐看板，按服务查看 CPU / 内存 / GPU 资源指标，并可查看推理服务日志。 |
| 请求链路追踪 | 端到端下钻单条推理请求（请求 → 网关 → 推理服务），查看分阶段时延（TTFT、生成、总时延）与按 request-id 检索。 |
| 健康与错误 | 平台组件健康与依赖状态，以及错误分析（错误码/率趋势、Top 原因与下钻）。 |
| 故障诊断与自动容错 | 检测推理服务、节点与加速卡故障，确定性归类根因，自动执行恢复（重启 / 重新调度），排水需运维确认；每个事件在管理控制台都有完整时间线，受影响服务对租户展示降级状态横幅。 |
| 事件与自动化 | 出站 Webhook（部署、伸缩、计费、支出上限、余额不足事件）支持签名密钥、重试策略与投递日志；通知中心支持按用户偏好与阈值告警。 |
| 多集群管理 | 注册并管理推理集群，查看集群健康与工作负载分布，并把模型部署路由到不同集群。 |

**提示词工具**

| 领域 | 能力 |
| --- | --- |
| 提示词库 | 创建、版本化、归类、搜索与复用提示词模板；在 playground 中打开；查看每个提示词的用量统计。 |
| Playground 与对比 | 交互式 playground，以及对同一提示词的多模型并排对比（时延 / token / 成本）。 |
| 提示词评测 | 维护基于变量的测试用例，用指定模型运行某个提示词版本，使用确定性检查或人工评审打分，并对比可复现的运行结果。 |
| API 文档浏览器与 SDK 快速开始 | 控制台内的交互式 API 参考，含端点列表、请求/响应示例与「在控制台试用」；并提供 OpenAI 兼容代码片段（Python / Node / curl）与 API Key 配置的快速开始页面。 |

## 架构

<p align="center">
  <img src="./assets/architecture/architecture-zh.png" alt="go-taas 平台架构：控制面 Envoy 将 / 与 /admin 路由到 taas-console、/api/v1/* 路由到 taas-server；数据面 Envoy 前置 Wasm 插件、可选 model-router 与 vLLM/SGLang 引擎；PostgreSQL、RabbitMQ、Redis、多副本 controller 与 Kubernetes 资源" title="go-taas 平台架构" width="100%" />
</p>

<sub>Editable source: <a href="./assets/architecture/architecture-zh.svg">architecture-zh.svg</a></sub>

- 流量按受众经**两个独立的 Envoy 网关**进入：**控制面 Envoy**（Chart 自建的 `taas-console` Gateway，`https://taas.example.com`）终止 TLS，把 `/` 与 `/admin` 交给 `taas-console`（静态页面与管理 / 用户控制台），把 `/api/v1/*` 直达 `taas-server`；**数据面 Envoy**（`taas-inference`，`https://llm.example.com`）经 Wasm 插件承载 `/v1/chat` 与 SSE 推理流量。每个 Gateway 各配独立的 `EnvoyProxy`（独立的 Envoy Deployment 与 Service），两个平面不共用 Envoy 进程。
- 推理流量经 **Envoy 数据面 → Wasm 插件（鉴权 · 限流 · 计量 · 路由）→ model-router（可选第二跳：按模型选端点，或转发外部模型）→ vLLM / SGLang 引擎**。Model Router 是无状态 Deployment，控制面滚动发布不会中断在途生成。
- API 按受众分区：普通用户控制台及其租户调用 `/api/v1/*`，`/api/v1/admin/*` 专供 admin 控制台；携带错误面会话的请求会在进入任何 handler 之前被拒绝。
- **`taas-server` 在单个 Deployment 中运行 20+ 微服务（26 个模块）** —— `auth`、`tenancy`、`account`、`model`、`image`、`infer`、`runtime`、`routing`、`provider`、`metering`、`billing`、`batch`、`audit`、`webhook`、`notification`、`observability`、`tracing`、`resourcemetrics`、`accelerator`、`cluster`、`optimization`、`prompt`、`evaluation`、`fault`、`vgpu`、`docs` —— 模块间进程内调用，并经 **RabbitMQ** 把期望状态与任务交给 `taas-controller`。
- **`taas-controller` 以多副本运行并通过 Lease 选主**：消费 RabbitMQ 并按引擎调谐资源：vLLM 使用 KServe `LLMInferenceService` / `InferencePool`，SGLang PD 使用原生 Prefill/Decode StatefulSet 与 SGLang Router，另负责权重下载 / 预热 `Job`。运行时 Autoscaler 将并发或角色队列观测转成普通期望状态事件；副本变化、就绪状态与清理仍由同一套 Reconciler 管理。PostgreSQL 是业务真源，RabbitMQ 承载期望状态与任务，Redis 提供缓存与限流。
- 鉴权、计量与路由运行在数据面 Envoy 的 **Wasm 插件**中，推理流量不经过业务进程。
- 数据面 Wasm 插件通过 **gRPC 调用 `auth` 模块**校验每个 API Key，两级缓存（Wasm 本地 TTL 缓存 → Redis）支撑；超时或 `auth` 不可用时按 fail-closed 拒绝。
- **集群网络**：Pod 之间经集群 CNI 网络通信并使用 ClusterIP Service 与 CoreDNS 服务发现；南北向流量经两个独立的 Envoy Gateway + TLS 终结进入；NetworkPolicy 隔离控制面、数据面与租户命名空间；推理数据链路可选走 **RDMA 网络**（RoCE / InfiniBand），控制面保持常规以太网。
- 推理服务与控制面共享**同一个 Kubernetes 集群**，通过 Namespace、节点标签与污点/容忍度隔离。

组件职责、网关设计与协作流程详见[架构设计文档](./site/docs/design/architecture.zh-cn.md)。

## 技术栈

| 层次 | 选型 |
| --- | --- |
| 后端 | Go、gRPC + grpc-gateway、GORM |
| 数据 | PostgreSQL、Redis（兼容 Valkey）、RabbitMQ |
| 控制面网关 | grpc-gateway —— 从 Protobuf 生成 HTTP/JSON 与 OpenAPI |
| 数据面网关 | Envoy + Wasm |
| 存储 | Longhorn 承载集群状态；MinIO + JuiceFS 承载推理权重与镜像 |
| 网络 | 集群 CNI Pod 网络 + ClusterIP Service + CoreDNS 服务发现；Envoy Gateway + TLS 终结承载南北向入口；NetworkPolicy 提供命名空间隔离。控制面走常规以太网；推理可选 RDMA（RoCE / InfiniBand） |
| 编排 | Kubernetes + client-go |
| 推理引擎 | vLLM / SGLang / TensorRT-LLM 等主流引擎，适配多种异构加速卡 |
| 前端（`web/`） | React 18 + TypeScript + Vite + Phosphor Icons —— 单一 SPA，同时承载普通用户与 admin 两套控制台 |
| 测试 | Go 单元测试与 FVT 套件（`test/fvt`）、Nightwatch 浏览器端到端套件（`test/e2e`） |

## 快速开始

完整且经过验证的安装路径 —— 集群前置条件、每个第三方组件及其官方安装文档、生产 values 文件、
带域名与证书的控制台暴露、首次使用清单 —— 见
**[在 Kubernetes 上安装 Go TaaS](./site/docs/getting-started/installation.zh-cn.md)**
（[English](./site/docs/getting-started/installation.md)）。快速路径如下：

### 1. Kubernetes（已有集群可跳过）

参考部署运行在 **[RKE2](https://docs.rke2.io/install/quickstart)** 上；k3s、kind 以及托管
Kubernetes（EKS/GKE/AKS）同样可用。要求：Kubernetes 1.25+，且存在默认 StorageClass。
GPU 节点需安装 NVIDIA GPU Operator（或厂商 device plugin），使 `nvidia.com/gpu` 可分配。

### 2. 第三方组件

请使用它们各自的 Chart 安装 —— 平台不内置这些组件：

| 组件 | 用途 | 官方安装文档 |
| --- | --- | --- |
| Gateway API CRD + Envoy Gateway | Chart 自建的控制面（`taas-console`）与数据面（`taas-inference`）Gateway 与 TLS，各自配独立 EnvoyProxy | [Gateway API](https://gateway-api.sigs.k8s.io/guides/) · [Envoy Gateway](https://gateway.envoyproxy.io/docs/install/install-helm/) |
| KServe | vLLM 推理服务（`LLMInferenceService`、`InferencePool`、内置预设）；SGLang 原生 PD 由 Go TaaS 直接调谐 | [KServe 安装](https://kserve.github.io/docs/install/kserve) |
| Volcano | Gang 调度与优先级抢占 | [Volcano](https://volcano.sh/en/docs/installation/) |
| JuiceFS CSI（或任意 RWX 存储） | 控制面与推理 Pod 共享的模型权重 | [JuiceFS CSI](https://juicefs.com/docs/csi/getting_started/) |
| Harbor（可选） | 把外部镜像导入/上传到自有仓库 | [Harbor](https://goharbor.io/docs/2.11.0/install-config/) |
| kube-prometheus-stack（可选） | 指标与延迟页面 | [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack) |
| HAMi（可选） | 仅 GPU 切分（vGPU 切分）；暂未使用其异构卡纳管、设备插件与调度 | [HAMi](https://project-hami.io/docs/get-started/deploy-with-helm) |
| cert-manager（可选） | 签发控制台与推理域名证书 | [cert-manager](https://cert-manager.io/docs/installation/helm/) |

只要**控制台**的话，除集群与一个 StorageClass 外不需要安装任何组件。

### 3. 安装平台

```bash
git clone https://github.com/go-taas/go-taas.git
cd go-taas

helm install taas deploy/helm/go-taas \
  --namespace taas --create-namespace \
  --set auth.seedSso.adminLocalPassword='<YourStr0ng!Pass>'
```

默认配置下 Chart 会在集群内置备 PostgreSQL、Redis 与 RabbitMQ，把凭据生成到发布的 Secret 中，
并在平台自有账号体系中初始化管理员 `admin` —— 不需要任何 IdP（`dependencies.keycloak.mode`
默认为 `disabled`）。用于真实部署时，请复制带注释的
[生产 values 文件](./site/docs/getting-started/installation.zh-cn.md#51-values-文件)，补上共享权重 PVC、
Harbor 仓库与 Volcano 调度配置。

### 4. 打开控制台

```bash
kubectl --namespace taas port-forward svc/taas-go-taas-console 8080:8080
# 用户控制台：http://127.0.0.1:8080/ · 管理控制台：http://127.0.0.1:8080/admin
```

用 `admin` 与 `auth.seedSso.adminLocalPassword` 中的密码登录。要通过真实域名暴露，开启
[由 Chart 拥有的控制面 Gateway](./site/docs/getting-started/installation.zh-cn.md#方案-b--由-chart-拥有的控制面-gateway-taas-console)
（`console.gateway.enabled`，`taas-console` 及其独立 `EnvoyProxy`），或挂一个
[手工 HTTPRoute](./site/docs/getting-started/installation.zh-cn.md#方案-c--在共享平台-gateway-上手工创建-httproute)，
并务必带上 `timeouts.request: 900s`（模型与镜像上传都是长时间传输）。

> 资源名由发布名与 Chart 名拼接：发布名 `taas` + Chart `go-taas` 得到 `taas-go-taas-server`、
> `taas-go-taas-postgresql` 等。

### 环境要求（源码构建）

- Go 1.26+
- golangci-lint v2
- buf
- Node.js 20+（前端，`web/`）
- Docker 与 Docker Compose（本地环境）
- Git

### 从源码构建

```bash
git clone https://github.com/go-taas/go-taas.git
cd go-taas

make pbgen   # 生成 Protobuf 代码（gRPC stubs + grpc-gateway + OpenAPI）
make deps    # 更新依赖
make lint    # 静态检查
make ut      # 单元测试
make fvt     # 功能验证测试
make build   # 构建二进制
make test    # 完整测试目标
```

### Docker Compose（开发环境）

面向有本地 Kubernetes 上下文的机器的一键体验环境：控制面（含控制台）+ PostgreSQL + Redis +
消息队列 + 挂载共享模型权重文件系统的 JuiceFS 客户端。它是开发环境，不是安装方式 —— 需要多人
共享的部署请使用 Helm Chart。

```bash
cp .env.example .env   # 填写 Harbor 与 JuiceFS/MinIO 配置（见下）
make compose-up    # 构建镜像（含控制台）并启动本地环境
make compose-ps    # 查看环境状态
make compose-logs  # 跟踪日志（或：make compose-logs SERVICE=taas-server）
make compose-down  # 停止并删除环境
```

环境通过 `.env` 读取配置（该文件已被 git 忽略，完整变量见 `.env.example`）：

- `HARBOR_URL` / `HARBOR_USERNAME` / `HARBOR_PASSWORD` —— 镜像导入流程推送
  引擎镜像的内部 Harbor 地址（所有导入镜像都落在 `taas` 项目下）。
- `JUICE_FS_*` —— 模型权重文件系统（MinIO 桶 + Redis 元数据）。控制面把它
  挂载到 `/data/weights`，推理 Pod 通过集群 StorageClass 读取同一文件系统。
- `WEIGHTS_STORAGE_CLASS` —— controller 用来创建共享 `model-weights` PVC 的
  JuiceFS StorageClass。

`make compose-up` 会自动创建环境所需的 Kubernetes 资源（通过
`deploy/compose/scripts/cluster-up.sh`）：MinIO 桶、JuiceFS 文件系统、
`taas` 命名空间、`juicefs-taas-models` StorageClass 与 secret、
`model-weights` PVC、Redis NodePort（集群 Redis 是 ClusterIP 服务，宿主机
无法直连，因此通过 NodePort 暴露到节点 IP 的 `:30379`），以及加速器节点
标签。`make compose-down` 会删除 compose 环境（含数据库卷）并清理上述全部
集群资源（通过 `deploy/compose/scripts/cluster-down.sh`）。

控制台由 `taas-server` 提供，与 API 同源（无需 CORS 配置）：**普通用户
控制台** 位于 `http://localhost:9091/`，**admin 控制台** 位于
`http://localhost:9091/admin`。用户类 API 位于 `/api/v1/*`（登录、注册
在 `/api/v1/auth/*`）；管理类 API 位于 `/api/v1/admin/*`。
网关端口：`9091`（HTTP/JSON + 控制台）、`9090`（gRPC）、`9092`（指标/健康检查）。

另发布独立的 `taas-console` 镜像（nginx 承载同一 Vite 产物，`/api/` 反代到网关），
供前端与控制面独立扩缩容、独立发布的部署场景使用：

```bash
make docker-build    # 构建 taas-server、taas-controller 与 taas-console 三个镜像
# 运行（通过 TASS_PROXY_PASS 指向网关）：
docker run -p 8080:8080 -e TASS_PROXY_PASS=http://<网关地址>:9091 \
  ghcr.io/go-taas/go-taas/taas-console:latest
```

受限网络下可为镜像构建指定国内镜像源：

```bash
make compose-up GOPROXY=https://goproxy.cn,direct NPM_REGISTRY=https://registry.npmmirror.com
```

### Helm Chart 参考

所有 values —— 外接 PostgreSQL / Redis / RabbitMQ、使用已有 Secret 提供凭据、资源标签、数据面
Gateway 与网关插件 —— 都记录在 Chart 的 [README](./deploy/helm/go-taas/README.zh-cn.md)
（[English](./deploy/helm/go-taas/README.md)）中。本地可用以下目标校验 Chart：

```bash
make helm-lint        # lint Chart（含 values schema）
make helm-template    # 用默认 values 渲染全部模板
```

### 离线 / 气隙安装

平台可在完全无外网的环境中安装与运行。在联网的中转主机上构建或拉取镜像并推入自有仓库、打包
Helm Chart 并准备权重；进入气隙环境后从本地 Chart 安装。运行期平台不会自行发起任何公网下载：
模型权重既可以归档上传到共享权重目录，也可以由显式触发的任务从网络可达的模型中心获取。

```bash
# 联网中转主机：构建并推送平台镜像
make docker-build docker-push IMAGE_REPO=hub.sudoinfotech.com/taas IMAGE_TAG=<version>
helm package deploy/helm/go-taas          # 把 .tgz 带入气隙环境

# 气隙环境：从打包好的 Chart 安装
helm install taas ./go-taas-<version>.tgz \
  --namespace taas --create-namespace -f taas-offline-values.yaml
```

完整流程 —— 仓库导出/推送与拉取密钥、第三方 Chart 与镜像的镜像方式、构建期语言镜像源、共享权重
目录布局、两条模型导入路径、离线 values 文件与验证 —— 见
**[离线 / 气隙部署](./site/docs/deployment/offline-air-gap.zh-cn.md)**
（[English](./site/docs/deployment/offline-air-gap.md)）。

## 使用示例

### Python（OpenAI SDK）

```python
from openai import OpenAI

client = OpenAI(
    base_url="https://<your-taas-host>/v1",
    api_key="sk-xxxxxxxx",
)

resp = client.chat.completions.create(
    model="qwen2.5-7b",
    messages=[{"role": "user", "content": "你好，介绍一下你自己。"}],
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
    "messages": [{"role": "user", "content": "你好！"}]
  }'
```

## 文档

项目官方网站为 **[go-taas.com](https://go-taas.com)**。在**[文档浏览器](https://go-taas.com/docs.html)**中阅读完整文档集 —— 支持搜索、中英双语、目录导航与图表渲染 —— 也可直接打开单个文档：

| 文档 | 语言 |
| --- | --- |
| [文档浏览器](https://go-taas.com/docs.html) | English / 中文 |
| [安装与部署指南](./site/docs/getting-started/installation.zh-cn.md) | 中文 |
| [Installation and deployment guide](./site/docs/getting-started/installation.md) | English |
| [Architecture Design](./site/docs/design/architecture.md) | English |
| [架构设计文档](./site/docs/design/architecture.zh-cn.md) | 中文 |
| [离线 / 气隙部署](./site/docs/deployment/offline-air-gap.zh-cn.md) | 中文 |
| [Offline and Air-Gapped Deployment](./site/docs/deployment/offline-air-gap.md) | English |
| [致谢与开源项目](./site/docs/getting-started/acknowledgements.zh-cn.md) | 中文 |
| [Acknowledgements and Open-Source Projects](./site/docs/getting-started/acknowledgements.md) | English |

[`site/docs/`](./site/docs) 目录包含完整文档集，浏览器渲染的正是这些文件：

- [`site/docs/getting-started/`](./site/docs/getting-started) —— 安装与部署指南与版本路线图（英文 + `zh-cn`）。
- [`site/docs/deployment/`](./site/docs/deployment) —— 基础安装之外的部署文档，首篇为离线 / 气隙部署（英文 + `zh-cn`）。
- [`site/docs/design/`](./site/docs/design) —— 每个特性点的产品/UI 设计文档（英文 + `zh-cn`）。
- [`site/docs/architecture/`](./site/docs/architecture) —— 每个特性点的架构与详细设计文档（英文 + `zh-cn`）。
- `site/docs/api/` —— 按服务生成的 OpenAPI/Swagger 规范（auth、model、infer、billing 等），由 `make pbgen` 生成，不入库。

## 路线图

路线图按大版本组织平台能力：**v2.0.0** 进行中，**v3.0.0** 与 **v4.0.0** 规划中。

### v2.0.0 — 🚧 进行中

| # | 能力 |
| --- | --- |
| 01 | 异构算力纳管 |
| 02 | 推理镜像管理 |
| 03 | 模型管理 |
| 04 | 推理服务管理 |
| 05 | 参数模板管理 |
| 06 | 外部模型供应商接入 |
| 07 | Token 计量与计费 |
| 08 | 模型定价 |
| 09 | 账单管理 |
| 10 | 租户、配额、API Key 与审计 |

### v3.0.0 — 📋 规划中

| # | 能力 |
| --- | --- |
| 11 | vGPU 切分池管理 |
| 12 | 推理服务自动扩缩容 |
| 13 | SSO 联邦认证 |
| 14 | 可观测与链路追踪 |
| 15 | 批量推理 |
| 16 | 数据治理 |
| 17 | 智能模型路由 |
| 18 | 故障诊断与自动容错 |
| 19 | 多集群管理 |

### v4.0.0 — 📋 规划中

| # | 能力 |
| --- | --- |
| 20 | SDK/CLI/Skill |
| 22 | 租户强隔离、专属节点池 |
| 23 | KV Cache 池化 |
| 24 | 参数自动调优 |
| 25 | 合规 |
| 26 | 多模态 |
| 27 | 绿色算力 |

## 参与贡献

欢迎各种形式的贡献 —— 代码、文档、缺陷报告与功能建议。开发环境、提交规范与 PR 指引见 [CONTRIBUTING.md](./CONTRIBUTING.md)，中文版见 [CONTRIBUTING.zh-cn.md](./CONTRIBUTING.zh-cn.md)。

- 遵循 [Conventional Commits](https://www.conventionalcommits.org/zh-hans/)（由 commitlint 校验）
- 提交前运行 `make lint` 与 `make ut`
- 缺陷报告与功能请求请使用 issue 模板
- 第一次参与？挑一个 `good first issue`，在 Discussions 里打个招呼

## 社区

- [官方网站](https://go-taas.com) —— 项目主页与文档浏览器
- [GitHub Issues](https://github.com/go-taas/go-taas/issues) —— 缺陷报告与功能请求
- [GitHub Discussions](https://github.com/go-taas/go-taas/discussions) —— 问题与开放讨论
- [治理规则](./GOVERNANCE.zh-cn.md) —— 角色、权限、晋升与决策机制
- [维护者名册](./MAINTAINERS.zh-cn.md) —— 当前角色持有者、领域归属与评审服务等级
- [Team 与权限配置](./GITHUB-TEAMS.zh-cn.md) —— 组织 Team、仓库权限、`CODEOWNERS` 与分支规则集的配置方法
- [角色阶梯](./CONTRIBUTING.zh-cn.md#社区角色与成长) —— 从贡献者成长为维护者的路径；非代码贡献同样计入

## 致谢

Go TaaS 站在开源社区的肩膀上。感谢以下上游社区：

- **平台基础：** [Kubernetes](https://kubernetes.io) —— 整个平台运行的容器编排基座；[KServe](https://github.com/kserve/kserve) —— 推理服务所基于的服务运行时（`LLMInferenceService`、`InferencePool`）；[Envoy Gateway](https://gateway.envoyproxy.io) 与 [Gateway API](https://gateway-api.sigs.k8s.io) —— 控制台/数据面入口与 TLS；[Volcano](https://volcano.sh) —— gang 调度与优先级抢占；[HAMi](https://project-hami.io) —— 加速器层的 GPU 切分（vGPU 切分）；[cert-manager](https://cert-manager.io) —— 证书签发
- **推理引擎：** [vLLM](https://github.com/vllm-project/vllm) 与 [SGLang](https://github.com/sgl-project/sglang) —— 平台部署与弹性伸缩的 OpenAI 兼容推理运行时
- **模型与存储：** [Hugging Face Hub](https://huggingface.co/docs/hub) 与 [ModelScope](https://modelscope.cn) —— 模型权重与元数据；[JuiceFS](https://juicefs.com) —— 共享模型权重文件系统；[MinIO](https://min.io) —— JuiceFS 后端对象存储；[Harbor](https://goharbor.io) —— 镜像导入流程推送的目标内部镜像仓库
- **状态与消息：** [PostgreSQL](https://www.postgresql.org) —— 系统记录库；[Redis](https://redis.io) —— 缓存、配额与限流；[RabbitMQ](https://www.rabbitmq.com) —— 控制面消息总线；[Keycloak](https://www.keycloak.org) —— 可选 OIDC 单点登录
- **Go 依赖：** [gRPC](https://grpc.io) 与 [grpc-gateway](https://grpc-ecosystem.github.io/grpc-gateway) —— API 契约、HTTP/JSON 转码与 OpenAPI；[GORM](https://gorm.io) —— 持久化；[Prometheus client_golang](https://github.com/prometheus/client_golang)、[client-go](https://github.com/kubernetes/client-go) 与 [Zap](https://github.com/uber-go/zap)
- **Web 控制台：** [React](https://react.dev)、[TypeScript](https://www.typescriptlang.org)、[Vite](https://vite.dev) 与 [Phosphor Icons](https://phosphoricons.com)
- **可观测性：** [Prometheus](https://prometheus.io)、[OpenTelemetry](https://opentelemetry.io)，以及可选的 [Grafana](https://grafana.com)

每个项目的官方主页、平台具体依赖它的部分以及依赖声明所在文件，见
**[致谢与开源项目](./site/docs/getting-started/acknowledgements.zh-cn.md)**
（[English](./site/docs/getting-started/acknowledgements.md)）。

## 许可证

Go TaaS 基于 [Apache License 2.0](./LICENSE) 许可发布。
