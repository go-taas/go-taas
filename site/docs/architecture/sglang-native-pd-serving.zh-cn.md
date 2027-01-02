# SGLang 原生 Prefill-Decode 分离式服务

## 概述

Go TaaS 支持 SGLang 原生 Prefill-Decode（PD）分离式服务。在该模式下，Prefill 和 Decode 作为两个独立的 Worker 角色部署。Prefill Worker 负责处理输入 Prompt 并计算生成所需的 KV Cache；Decode Worker 接收传递过来的 KV Cache，并继续执行自回归 Token 生成。

该集成保留 SGLang 原生 PD 数据路径，由 Go TaaS 负责 Kubernetes 侧的服务生命周期、角色级 Engine 配置以及 Router 集成。

本文介绍 PD 服务架构、Go TaaS 的职责边界，以及 SGLang PD KV 传输与可选 Mooncake HiCache 集成之间的关系。

## 架构

```text
                         Client
                           |
                           v
                    SGLang Router
                     /          \
                    /            \
             Prefill role     Decode role
                 |                |
                 v                v
          SGLang Prefill     SGLang Decode
                 |                ^
                 |                |
                 +---- KV --------+
                  transfer path

       Optional HiCache / external Mooncake service
                 ^                ^
                 |                |
           Prefill client    Decode client
                 \                /
                  \--------------/
```

图中包含两条逻辑上独立的缓存路径：

- **PD KV 传输路径**：将当前请求对应的 KV Cache 从 Prefill 传递给 Decode，使 Decode 能够继续生成。
- **HiCache 路径**：提供额外的 KV Cache 存储与复用能力。启用后，SGLang Worker 作为 Mooncake Client，与独立部署和运维的 Mooncake 服务通信。

Mooncake HiCache 不能替代原生 PD KV 传输路径。

## 组件与职责

### Go TaaS Controller

Controller 负责协调服务工作负载及其 Kubernetes 资源。在原生 PD 服务中，主要职责包括：

- 协调 Prefill 和 Decode 两种 Worker 角色。
- 为不同角色设置对应的 SGLang Engine 参数和环境变量。
- 在创建或更新工作负载之前校验 PD 相关配置。
- 为 PD 部署配置 SGLang Router。
- 在启用外部 Mooncake 集成时，设置 SGLang Worker 消费端的 Mooncake HiCache 配置。

Controller 不实现 SGLang KV 传输协议。运行时 PD 请求流程由 SGLang Runtime 和 Router 负责。

### Prefill Worker

Prefill Worker 处理输入 Prompt，并计算 Prompt 对应的 KV Cache。它参与配置好的 SGLang PD 传输机制，使生成的 KV Cache 能够被 Decode 侧使用。

启用 Mooncake HiCache 后，Prefill Worker 还可以将 Mooncake 用作 HiCache 存储后端。这是独立于当前 PD 请求 KV 传输的另一条缓存路径。

### Decode Worker

Decode Worker 消费 PD 传输路径交付的 KV Cache，并执行自回归 Token 生成。

Decode 侧 HiCache 可以单独配置。启用 Prefill 侧 HiCache 并不意味着 Decode 侧 HiCache 会自动启用。只有在部署的 SGLang 版本和实际运行需求明确要求 Decode 侧缓存卸载或复用时，才应启用该选项。

### SGLang Router

Router 是分离式服务面向请求的入口组件。它根据 SGLang Router 的实现和配置，将请求分发到 Prefill、Decode Worker，并协调 PD 服务流程。

Go TaaS 负责提供 Router 配置及其工作负载集成，不替代 Router 的运行时调度逻辑。

## Kubernetes 生命周期与 Engine Group 扩缩容

SGLang 原生 PD 不创建 `LLMInferenceService`。该路径的 Kubernetes 生命周期由 Controller 管理：每个角色一个 StatefulSet 和 Headless Service；每个逻辑 Engine Group 一个 rank-0 discovery Service；以及带独立 ServiceAccount、Role、RoleBinding 的 Router Deployment/Service。只有 Router 和所有必需的 leader endpoint 健康后，稳定 frontend Service 才切换到 Router。

角色配置的副本数是**逻辑 Engine Group 数量**，不是 StatefulSet Pod 数：

`statefulset replicas = role Engine Groups × role PodGroupSize`

例如 Prefill 每组包含 8 个 rank Pod，目标从 2 组扩到 3 组时，StatefulSet Pod 数从 16 变为 24，Decode 保持不变。缩容时先撤销受影响组的 discovery Service，再 patch StatefulSet，确保 Kubernetes 删除该组 rank 前 Router 已停止向该组发送新请求。

Prefill 与 Decode 的目标相互独立。默认自动扩缩 Decode；Prefill 需要在服务策略中设置 `prefill_enabled: true`。配置 Prometheus 后，Controller 按角色汇总就绪 rank-0 Pod 上新鲜的 `sglang:num_queue_reqs` 与 `sglang:num_running_reqs`。不带 role 的旧版并发报告仍映射到 Decode。只有匹配的 reconcile 成功后才提交 pending 目标；新需求覆盖旧目标，失败的 reconcile 释放对应 pending 标记以便重试。原生 PD 每个角色至少保留一个 Engine Group，当前不支持缩容到零。

## 原生 PD KV 传输

原生 PD 路径将 Prompt 处理与 Token 生成分离：

1. Router 接收请求。
2. Prompt 被发送到 Prefill Worker。
3. Prefill Worker 计算 Prompt KV Cache。
4. KV Cache 通过配置的 SGLang PD 传输后端传递给目标 Decode Worker。
5. Decode Worker 使用收到的 KV Cache 继续生成 Token。
6. 响应通过服务链路返回给客户端。

KV 传输路径属于当前请求的执行生命周期。因此，传输路径的可用性、兼容性和性能是 PD 服务正常工作的前提。

具体使用哪一种传输机制以及对应的运行时参数，由 SGLang 版本和部署中的 PD 配置决定。Prefill 与 Decode 的配置必须相互兼容，并符合所选传输后端的要求。

### Prefill 和 Decode 是不同的角色

两种角色承担不同的运行时职责，可以使用不同的 Engine 参数和资源规格。角色级配置必须只应用于对应的 Worker。

不能假设 Prefill 可用的参数也一定适用于 Decode。特别是 Decode 侧 HiCache 与默认的 Prefill 侧 HiCache 行为相互独立，需要单独控制。

## Mooncake HiCache：外部依赖模式

### 集成边界

Mooncake 被视为外部依赖。Go TaaS 只负责配置 SGLang Mooncake Client，不负责安装、部署或管理 Mooncake 基础设施。

外部 Mooncake 服务需要独立部署和运维。其 Master、Store 组件，服务端点、容量、可用性、认证信息及网络连通性，均不属于本次 Go TaaS 集成所管理的生命周期。

Go TaaS 不创建或协调 Mooncake Master/Store StatefulSet 或 Service，不创建 Mooncake Pool，不注册 Tenant Quota，也不管理 Mooncake 基础设施副本数。

### Consumer 侧配置

启用 Mooncake 集成后，Go TaaS 将外部服务配置传递给 SGLang Worker。Consumer 配置包括：

- 外部 Mooncake Master RPC 地址。
- 外部 Mooncake Metadata 服务地址。
- Mooncake 传输协议。
- RDMA 场景下可选的设备名称。
- 是否启用 Decode 侧 HiCache。

对应配置字段如下：

| 字段 | 用途 |
|---|---|
| `enabled` | 启用 Consumer 侧 Mooncake HiCache 配置。 |
| `masterServerAddress` | 外部 Mooncake Master RPC 端点，包含主机和端口。 |
| `metadataServer` | 外部 Mooncake Metadata HTTP 端点。 |
| `protocol` | Mooncake 传输协议，例如 `rdma` 或 `tcp`。 |
| `deviceName` | 可选 RDMA 设备名称，在所选传输协议需要时使用。 |
| `enableDecodeHiCache` | 显式启用 Decode 侧 HiCache。 |

配置示例：

```yaml
controller:
  config:
    controller:
      mooncake:
        enabled: true
        masterServerAddress: "mooncake-master.mooncake-system.svc:50051"
        metadataServer: "http://mooncake-master.mooncake-system.svc:8080/metadata"
        protocol: rdma
        deviceName: mlx5_0
        enableDecodeHiCache: false
```

示例中的地址仅用于说明配置结构。实际部署时，应替换为外部 Mooncake 服务运维方提供的地址、协议和设备名称。

当 `enabled` 为 `false` 时，Go TaaS 不应用 Mooncake Consumer 配置。当 `enabled` 为 `true` 时，必须提供外部服务端点，并确保 SGLang Worker 运行环境能够访问这些端点。所选协议及设备配置也必须与 Worker 节点和外部 Mooncake 部署相匹配。

### HiCache Engine 配置

Consumer 集成会将 SGLang HiCache 的存储后端配置为 Mooncake，并通过 SGLang HiCache Backend 的额外配置传入外部服务参数。

最终 Engine 参数会应用到对应的 SGLang Worker 角色。对于用户已经设置的 Engine 参数，需要检查是否存在冲突，避免 Go TaaS 静默生成含义不明确或互相矛盾的 HiCache 配置。

默认情况下，该集成将 HiCache 配置应用于 Prefill 角色。Decode 侧 HiCache 由 `enableDecodeHiCache` 显式控制。这样可以避免在没有运维决策的情况下，默认引入 Decode 侧额外的缓存行为。

SGLang Engine 参数的具体名称和可接受值可能随版本变化。应使用支持 Mooncake HiCache Backend 的 SGLang 版本，并根据该版本的官方文档核对参数。

### 网络与运行环境前置条件

启用 Consumer 集成之前，外部 Mooncake 服务运维方需要确保：

- Mooncake Master RPC 端点可访问。
- Metadata 服务端点可访问。
- Mooncake Client 与 Server 版本相互兼容。
- SGLang Worker 与 Mooncake 服务之间的网络连通性满足要求。
- 当 `protocol` 为 `rdma` 时，RDMA 设备可用且配置正确。
- Mooncake Client 所需的权限、运行时库和设备访问能力已经具备。

Kubernetes Service 名称能够解析，并不代表 Worker 一定可以访问对应服务。应在目标集群中检查 DNS、路由、端口、NetworkPolicy、节点级 RDMA 配置以及服务健康状态。

Go TaaS 只配置 Consumer，不负责部署或修复外部服务。外部 Mooncake 部署出现故障时，应由其运维方负责排查和恢复。

## PD KV 传输与 HiCache 的区别

两条路径解决的是不同问题：

| 对比项 | 原生 PD KV 传输 | Mooncake HiCache |
|---|---|---|
| 主要目的 | 将当前请求的 KV Cache 从 Prefill 传递给 Decode | 在当前 PD 交接之外存储和复用 Cache |
| 服务要求 | 所选 PD 服务模式所必需 | 可选 |
| 主要参与组件 | SGLang Prefill、Decode 及 PD 传输机制 | SGLang HiCache Client 和外部 Mooncake 服务 |
| Go TaaS 管理范围 | PD Worker 与 Router 配置 | 仅 Consumer 配置 |
| Mooncake 基础设施生命周期 | 不涉及 | 不由 Go TaaS 管理 |

当 Prefill Worker 在请求执行期间被替换或发生故障时，问题属于 PD 传输和请求恢复范畴。存在共享 HiCache 后端，并不自动保证替代 Prefill Worker 能够恢复正在执行的请求，也不代表所需 KV 状态已经持久化并能立即使用。具体恢复语义取决于 SGLang PD 实现、传输后端、缓存一致性以及故障发生时的时序。

同样，启用 Mooncake HiCache 并不能免除对原生 PD 传输路径的配置和验证。

## 并行度与兼容性

Prefill 和 Decode 的并行度必须符合所选 SGLang PD 实现及传输机制的要求。应将 Tensor Parallel、Pipeline Parallel、模型配置和 Worker 拓扑作为一个整体进行校验，而不是孤立地检查两个角色。

如果当前实现使用 `tp_lcm_size` 等基于最小公倍数的兼容性约束，应遵循 Controller 中的校验规则以及对应 SGLang 版本的要求。不能仅凭副本数量相同就认定配置兼容，还需要考虑并行维度及运行时约束。

KV Cache 布局和传输兼容性也遵循相同原则。Kubernetes 工作负载成功启动，并不代表 Prefill 和 Decode 一定能够成功交换 KV Cache。

## 部署与故障排查

### 推荐部署顺序

1. 如果需要使用 HiCache，先确认外部 Mooncake 服务已经独立部署并处于健康状态。
2. 确认目标 SGLang Worker 节点能够访问 Master RPC 和 Metadata 端点。
3. 检查传输协议；使用 RDMA 时，还需要检查设备和节点级配置。
4. 配置 SGLang PD Prefill、Decode 角色，并确保模型及并行度设置兼容。
5. 配置并验证原生 PD KV 传输路径。
6. 只有在外部依赖就绪后，才启用 Mooncake Consumer 侧 HiCache。
7. 除非有明确需求，初始部署时保持 Decode 侧 HiCache 关闭。
8. 分别验证请求路由、Prefill 到 Decode 的 KV 传输、Token 生成和 HiCache 行为。

### 故障排查参考

| 现象 | 优先检查项 |
|---|---|
| 启用 Mooncake 后 Worker 启动失败 | SGLang 版本支持情况、Engine 参数格式、Client 依赖库、环境变量和端点配置 |
| Master 连接失败 | Master RPC 地址、DNS、端口连通性、NetworkPolicy 和外部服务健康状态 |
| Metadata 查询失败 | Metadata 端点、HTTP 连通性、服务路由和版本兼容性 |
| RDMA 初始化失败 | 协议选择、设备名称、节点驱动、设备暴露和运行时权限 |
| PD 请求无法从 Prefill 进入 Decode | 原生 PD 传输配置、角色兼容性、Router 行为及 Worker 日志；不要直接将其判断为 HiCache 故障 |
| Cache 未按预期复用 | HiCache 配置、Mooncake Client/Server 兼容性、Metadata 服务、Cache Key/布局兼容性及 SGLang 日志 |
| 启用 Decode HiCache 后 Decode 行为变化 | Decode 专属 Engine 参数、资源压力和外部 Mooncake 服务状态 |

## 范围与非目标

本集成提供 Go TaaS 侧的 SGLang 原生 PD 服务能力，以及可选的 Mooncake Consumer 侧 HiCache 配置。

本集成不负责：

- 部署或升级 Mooncake Master、Store。
- 创建或管理 Mooncake Pool。
- 管理 Mooncake Tenant 注册和 Quota 生命周期。
- 保证 Prefill 或 Decode Worker 故障后正在执行的请求一定能够恢复。
- 替代 SGLang 原生 PD KV 传输机制。
- 替代外部 Mooncake 运维方承担监控、容量规划、安全和可用性保障职责。

## 总结

Go TaaS 负责管理 SGLang PD 服务工作负载、角色级配置以及 Router 集成。SGLang 原生 PD 机制负责将当前请求的 KV Cache 从 Prefill 传递给 Decode。作为可选能力，SGLang Worker 可以使用独立部署的 Mooncake 服务作为 HiCache Backend。本集成仅覆盖 Consumer 侧：Go TaaS 配置外部服务端点和 Client 行为，Mooncake 基础设施的部署与生命周期仍由外部系统负责。
