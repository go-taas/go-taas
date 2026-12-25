# SGLang 原生 PD Serving

Go TaaS 对 SGLang 的 Prefill/Decode（PD）采用独立于 KServe vLLM PD preset 的原生部署路径。控制器负责 P/D Engine Group、Kubernetes 资源和 SGLang Router 的生命周期；SGLang Router 负责 worker 发现、请求分派和 bootstrap 协调；SGLang Engine 负责模型执行及 KV 传输。

> 当前实现范围：控制面代码、StatefulSet/Service/Router 资源生成、角色级 TP/PP 计算和配置校验已实现。NVIDIA GPU 集群上的 NIXL/RDMA、多节点 collective、真实 KV 传输、故障注入和压测仍必须在 GPU 集群完成，不能以 Go 单元测试代替。

## 架构

```text
Client / Model Router
        |
        v
SGLang Router Service
        |
        +-- Router replica 0
        +-- Router replica 1
        |
        +-- Kubernetes EndpointSlice discovery
                |
                +-- Prefill leader Service 0 --> Prefill StatefulSet group 0
                |                                  rank 0..N-1
                +-- Prefill leader Service 1 --> Prefill StatefulSet group 1
                |                                  rank 0..N-1
                +-- Decode leader Service 0  --> Decode StatefulSet group 0
                |                                  rank 0..M-1
                +-- Decode leader Service 1  --> Decode StatefulSet group 1
                                                   rank 0..M-1

Prefill Engine ===== NIXL / Mooncake PD transfer =====> Decode Engine
      |
      +-- HiCache L1/L2 (engine-local GPU/Host cache)
      +-- HiCache L3 (external storage backend / KV pool)
```

### Kubernetes 资源

每个模型服务创建：

- 两个 StatefulSet：`prefill` 和 `decode`，每个角色独立计算节点数。
- 两个 headless Service：只用于 StatefulSet rank 的稳定 DNS 和 distributed rendezvous，不参与 Router worker discovery。
- 每个逻辑 Engine Group 一个 leader Service，只选择该组 rank 0。
- StatefulSet 使用 `OnDelete`；Pod template hash 变化时，控制器会将同一逻辑 Engine Group 的全部 rank 一起删除重建，避免 TP/PP collective 在混合版本下运行。当前同一角色的所有过期 group 会并发重启，因此不是零停机蓝绿升级。Router 只看到每组一个 worker endpoint，避免把 TP/PP rank 错当成独立模型副本。
- 一个 `sgl-router` Deployment（默认 2 副本）、内部 Router Service（`<service>-sgl-router-svc`）和稳定前端 Service（`<service>-svc`）。
- 稳定前端 Service 只在所有 Engine Group endpoint 和 Router `/readyz` 就绪后切换到 Router Pods；升级预热期间保留旧前端后端。
- Router 专用 ServiceAccount、Role、RoleBinding，允许在本命名空间读取 Pods、Services、Endpoints 和 EndpointSlices。

对于一个角色，StatefulSet Pod 数量为：

```text
role_pod_count = role_replica_groups × (TP × PP / GPUPerPod)
```

`TP × PP` 必须能被 `GPUPerPod` 整除。每个副本组的 rank 使用 StatefulSet ordinal 计算：

```text
rank       = ordinal % nodes_per_group
group_base = floor(ordinal / nodes_per_group) × nodes_per_group
master     = <statefulset>-<group_base>.<headless-service>.<namespace>.svc
```

每个副本组单独 rendezvous。Prefill 和 Decode 的节点数、TP、PP 可以不同。

## TP / PP 配置

使用现有 `RoleEngineArgs`，不需要新增数据库列或 protobuf 字段。全局 `TensorParallelSize` / `PipelineParallelSize` 是默认值；SGLang PD 可以分别在 `prefill` 和 `decode` 的 `EngineArgs` 覆盖 `tp-size`、`pp-size`。

示例（概念 JSON，具体字段按现有 InferenceService API 的 `role_engine_args` 结构传入）：

```json
[
  {
    "role": "prefill",
    "engine_args": {
      "tp-size": "8",
      "pp-size": "2",
      "disaggregation-transfer-backend": "mooncake"
    }
  },
  {
    "role": "decode",
    "engine_args": {
      "tp-size": "4",
      "pp-size": "1",
      "disaggregation-transfer-backend": "mooncake"
    }
  }
]
```

上例假设 `GPUPerPod=2`，则 Prefill 每个逻辑副本组需要 8 个 Pod，Decode 每组需要 2 个 Pod。`PrefillReplicas` 和 `DecodeReplicas` 表示逻辑 Engine Group 数量，而不是 StatefulSet Pod 总数。

**当前 SGLang PD 运行时约束：**

- Decode `pp-size` 必须为 1。
- Prefill `pp-size > 1` 当前仅允许使用 Mooncake PD transfer backend。
- Prefill 和 Decode 必须使用相同的 `disaggregation-transfer-backend`。
- MLA 模型的异构 TP 配置需要满足 SGLang 对 Decode TP 不小于 Prefill TP 的约束。对于支持 staging buffer 的非 MLA + Mooncake 异构 TP 场景，应按 SGLang 文档在 P/D 两侧配置 `SGLANG_DISAGG_STAGING_BUFFER=1`；不要对 MLA 模型盲目启用。
- NIXL 是控制器的默认 PD transfer backend；如果使用 NIXL，SGLang 镜像必须包含可用的 NIXL 后端和匹配的 UCX/NIXL 依赖。
- 当前一个服务使用同一个 `GPUPerPod`，但 P/D 的 TP、PP 和节点数可以独立。

这些限制是对当前 SGLang PD 能力的保守校验，不代表平台永久限制。升级 SGLang 后，应先通过 GPU E2E 测试确认新组合，再放宽校验。

## PD transfer backend 与网络

默认参数：

```text
Prefill: --disaggregation-mode prefill
         --disaggregation-transfer-backend nixl
         --disaggregation-bootstrap-port 8998
Decode:  --disaggregation-mode decode
         --disaggregation-transfer-backend nixl
```

两侧 backend 必须一致。Prefill bootstrap port 默认 8998，并通过 Pod annotation `sglang.ai/bootstrap-port` 暴露给 Router discovery。分布式 Engine Group 使用 `--nnodes`、`--node-rank`、`--dist-init-addr`。

NIXL 数据传输主要依赖 UCX 网络配置。RDMA 环境需要检查 `UCX_TLS`、`UCX_NET_DEVICES`、网卡/PCIe 拓扑、DRA DeviceClass 和 Pod 网络策略。`NCCL_SOCKET_IFNAME` 不能代替 UCX/NIXL 配置。网络策略必须允许同组 Engine Pod 间 rendezvous、bootstrap 及 NIXL/UCX 数据流量；具体数据端口以所用 SGLang/NIXL 版本为准。

## KV Cache Pool / Store

必须区分两条路径：

1. **PD KV transfer**：Prefill 将本次请求产生的 KV 传给 Decode，使用 `disaggregation-transfer-backend`（例如 NIXL 或 Mooncake）。
2. **HiCache L3 Store**：把可复用 KV 放入外部存储层，用于跨请求前缀复用/缓存分层，使用 `hicache-storage-backend`。它不是 PD transfer backend。

当前控制器通过现有 `EngineArgs` / `RoleEngineArgs` 透传 HiCache 参数。配置 `hicache-storage-backend` 时，会自动补上 `--enable-hierarchical-cache`。SGLang PD 支持两种模式：

- **Prefill-only HiCache**：只在 Prefill role 设置 L3 backend，适合共享 System Prompt / 前缀缓存。
- **Full HiCache + Decode async offload**：Prefill 和 Decode 设置相同的 L3 backend，并且 Decode role 必须设置 `disaggregation-decode-enable-offload-kvcache=flag:true`。控制器会校验两侧 backend 一致，避免只开启一半。

Prefill-only 示例（`role_engine_args` 结构）：

```json
[
  {
    "role": "prefill",
    "engine_args": {
      "hicache-storage-backend": "mooncake",
      "hicache-write-policy": "write_through",
      "hicache-mem-layout": "page_first_direct",
      "hicache-io-backend": "direct"
    },
    "env": {
      "MOONCAKE_TE_META_DATA_SERVER": "http://mooncake-meta.infra.svc:8080/metadata",
      "MOONCAKE_GLOBAL_SEGMENT_SIZE": "<segment-size-in-bytes>",
      "MOONCAKE_PROTOCOL": "rdma",
      "MOONCAKE_DEVICE": "mlx5_0",
      "MOONCAKE_MASTER": "mooncake-master.infra.svc:50051"
    }
  }
]
```

Full HiCache 模式下，Decode role 使用相同的 `hicache-storage-backend` 和 Mooncake 环境变量，并额外设置：

```json
{
  "disaggregation-decode-enable-offload-kvcache": "flag:true"
}
```

跨 TP 部署共享同一 HiCache store 时，SGLang 可通过 `hicache-storage-backend-extra-config` 配置 `tp_lcm_size`。例如共享缓存的 TP 集合为 4 和 8，LCM 为 8；是否需要该选项取决于模型结构和后端布局（例如 MHA + Mooncake + `page_head`）。不要在不同模型或不兼容 KV 布局之间盲目共享同一个 namespace。

控制器可通过 `controller.mooncakePool` 配置按 namespace 共享的 Mooncake Pool：自动部署单副本 `mooncake_master`（内嵌 HTTP metadata endpoint）及多个 `mooncake_store_service` StatefulSet Pod；等待 Master 和所有 Store Pod Ready 后才启动 SGLang Engine。Store Pod 各自贡献 `globalSegmentSize`，Engine 端 HiCache 客户端设置 `global_segment_size=0`，并通过 `MOONCAKE_LOCAL_HOSTNAME=status.hostIP` 注册可达地址。Prefill 默认启用 Mooncake HiCache L3；Decode 异步 offload 可通过 `enableDecodeHiCache` 显式启用。当 `enableMultiTenants=true` 时，控制器会通过 Master tenant-quota API 注册 OrganizationID（缺失时使用 ServiceID），并将其作为 `tenant_id`；`tenantQuotaBytes` 是每个组织的固定配额。这要求外部 etcd 集群，以及编译时启用了 `STORE_USE_ETCD=ON` 的 Mooncake 镜像。若未启用严格多租户，Mooncake 会忽略 tenant ID，所有对象仍落在 default namespace。`tenant_id` 只是缓存命名空间/配额标识，不是认证凭证；必须通过 NetworkPolicy 和可信工作负载边界保护 Master 与 metadata endpoint，不能直接暴露到公网。
每个组织使用相同的固定配额，部署时必须结合预期租户数和 Store 总容量进行规划；当前控制器尚未实现跨租户的总配额预算约束。

该实现目前是 namespace 级共享 Pool，不是用户可创建的 KV Pool CRD/API；Master 当前为单副本，尚未实现 Master etcd HA、Store 节点 DRA/RDMA 自动分配、按项目动态配额、配额生命周期 API、SSD/HF3FS 持久化和租户用量计量。启用 Pool 时必须指定自建 Mooncake 镜像，该镜像需同时包含 `mooncake_master` 与 `python -m mooncake.mooncake_store_service`。
## Router 配置

Router 使用独立 Rust 镜像，不复用 SGLang Python Engine 镜像。默认值：

```yaml
controller:
  config:
    controller:
      sglangRouterImage: lmsysorg/sgl-router:latest
      sglangRouterArgs: []
```

生产环境请把镜像固定为经过验证的版本。`sglangRouterArgs` 是控制器级配置，会应用到所有原生 SGLang PD 服务；当前没有按模型单独配置 Router 参数的 API。默认 Router 使用 `power_of_two`，不加载 tokenizer。要使用本地 KV prefix cache：

```yaml
sglangRouterArgs:
  - --policy
  - cache_aware
```

多 Router 副本各自维护本地 KV tree。冷启动时不自动配置 peer bootstrap，避免所有副本同时启动时互相等待。若在滚动升级时确定已有热副本，可通过 `sglangRouterArgs` 显式配置 `--kv-peer-selector kubernetes.io/service-name={{router_service}}`；`{{router_service}}` 会被替换为当前模型内部 Router Service（`<service>-sgl-router-svc`）名称；稳定的 TaaS 前端 Service（`<service>-svc`）只在 Router 就绪后切换到 Router Pods。若使用外部 KV Indexer：

```yaml
sglangRouterArgs:
  - --policy
  - cache_aware
  - --cache-prefix-provider
  - indexer
  - --kv-indexer-endpoint
  - http://sgl-kv-indexer.infra.svc:8080
```

外部 Indexer 模式不使用 Router peer KV-tree bootstrap。`session_aware` 在多 Router 副本下需要负载均衡层提供 session sticky routing。

## 部署与验收

1. 确认 SGLang Engine 镜像版本、NIXL/Mooncake backend、CUDA/UCX 版本兼容。
2. 确认 `controller.config.controller.sglangRouterImage` 指向与 Engine/Router 协议兼容的 Router 版本。
3. 在一个 GPU 节点上先跑 1P1D、TP=1、PP=1，验证 Router discovery、bootstrap 和 KV transfer。
4. 扩展为多个 P/D 逻辑副本组，确认 Router 的 worker 列表只出现每个组的 rank 0。
5. 分别增加 Prefill/Decode TP，验证节点数、rank、master DNS 和 collective 建组。
6. Prefill PP>1 时切换 Mooncake backend，并确认 Decode PP=1。
7. 接入 HiCache L3 Store，检查命中率、读写延迟、缓存容量、租户隔离和故障行为。
8. 注入 P/D worker、Router、NIXL/UCX、外部 Store 故障，验证请求失败、恢复和流量切换。

控制器单元测试覆盖角色拓扑计算、参数校验、StatefulSet/leader Service/Router/RBAC 资源生成。真实 GPU E2E、RDMA 带宽、TTFT/TPOT、KV 命中率、Store 恢复和滚动升级仍属于部署验收，不由单元测试替代。
