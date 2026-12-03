# 控制器高可用 —— 需求分析与设计

| 属性 | 内容 |
| --- | --- |
| 特性点 | 控制器高可用 —— 以多副本 Deployment 运行 reconciler，通过 `coordination.k8s.io` Lease 选举唯一活跃副本，使节点或 Pod 故障在一个 lease 周期内被吸收，而不是让 reconcile 完全停止 |
| 文档范围 | 需求分析与选举设计（基于 client-go 选举器的 Lease 主备选举、lease 时序及其安全余量、非 leader 副本的职责、故障切换时的重放契约）、控制器配置（`controller.leaderElection`）、Helm 变更（副本数、命名空间级 lease Role、PodDisruptionBudget、拓扑打散）、故障模式，以及编号验收标准 |
| 负责模块 | `pkg/k8s`（基于 Lease 的选举封装）、`apps/controller`（仅在成为 leader 时运行 reconciler）、`pkg/config`（选举配置）、`deploy/helm/go-taas`（副本数、环境变量接线、lease RBAC、PDB、打散） |
| 相关文档 | [架构设计](./architecture.zh-cn.md) —— 第 2.7 节 Controller、第 3.1 节 控制面网关 · [模型目录与一键部署](./model-catalog-deployment.zh-cn.md) —— 控制器消费的期望状态事件 · [模型存储、传输与预热](./model-storage-transfer-warmup.zh-cn.md) —— 在 leader 上运行的 Job 与 LocalModel reconciler · [部署历史与审计](./deployment-history-audit.zh-cn.md) —— 故障切换后运维查看的 reconcile 轨迹 |
| 状态 | 已实现 |

---

## 1. 背景

### 1.1 单副本控制器何时成为问题

控制器是唯一写入服务对象的组件：它消费 `infer.services.changes`、`image.warmups`、`model.transfers` 与 `model.warmups`，并运行发布加速器清单、运行时健康、集群健康、资源采样与 Pod 失败通知的采集器。它一直以单副本 Deployment 交付，这意味着：

- **节点排水或滚动更新会直接停止 reconcile。** 期望状态事件持续排队，却没有控制器去应用；服务更新会一直停在 pending，直到 Pod 恢复。
- **Pod 重启会丢失进行中的工作。** 队列的 at-least-once 投递本来就是恢复机制（未确认消息会重新入队），但在替代 Pod 被调度之前，没有其他消费者接手。
- **无法水平扩容。** 第二个副本会消费同一条流并并发 reconcile 同一批资源 —— 一个对象两个写入方。

### 1.2 这里的"高可用"含义

这不是无状态 Web 层：任一时刻只能有一个副本拥有集群写入权。因此高可用意味着**所有权快速、自动地交接**，而不是并行服务：

1. 至少存在两个副本，并在集群允许时调度到不同节点。
2. 它们竞争一个 Lease；同一时刻只有一个持有。
3. 持有者执行全部 reconcile；其余为热备，不占用队列消费者、不运行 reconcile 循环。
4. 持有者失效后，热备在 lease 过期后（受 `leaseDuration` 上界约束）取得 lease，订阅并重放失效副本尚未确认的消息，以及没有消费者在线期间发布的消息（期望状态队列为持久化队列）。

---

## 2. 设计决策

| # | 决策 | 理由 |
| --- | --- | --- |
| D1 | **主备选举使用 `coordination.k8s.io/v1` Lease**，作为任何并行化工作之前对 reconciler 的生产级加固。 | Lease 是 Kubernetes 自身控制面选举所用的原语：小、命名空间级、续约开销低，且任何运维都能用 `kubectl get lease` 读到。用 Kubernetes 而不是消息队列作为"谁活跃"的单一事实来源，使其在 broker 重启后依然有效。 |
| D2 | **只有 leader 运行 reconciler、消费者与采集器。** 其余副本启动进程、通过 lease 预检后等待。 | 两个副本消费同一主题会变成竞争消费者：每条消息被随机一个副本处理，没有顺序，一个对象两个写入方。lease 是互斥锁，而"等待时什么都不做"正是热备不产生负载的原因。 |
| D3 | **leader 无法续约时立刻停止工作并退出进程。** 失去 lease 的副本以非零码退出，容器重启为新的热备。 | lease 转移后仍继续 reconcile 的持有者就是脑裂：两个控制器写同一批对象。在 `renewDeadline`（先于 lease 过期）停止，保证旧 leader 在他人可获取 lease 之前已静默。为此封装**关闭了 client-go 的 release-on-cancel**：它在 `renew()` 内部、`Run` 返回之前释放 lease，而 leader 的工作只由 `Run` 的 defer cancel 停止 —— 于是释放尝试阻塞期间（最长 `renewDeadline`）工作仍在继续，热备可能在这段时间取得已过期 lease。关闭后，续约放弃即刻取消工作。随后退出是释放队列消费者的干净方式，其未确认消息会回到队列交给新 leader。 |
| D4 | **故障切换靠队列重放，而不是数据库 resync。** RabbitMQ 使用手动确认与 `prefetch=1`，消息只在处理函数返回后才确认；处理中途失效的 leader 会留下未确认消息，broker 会重投给下一个 leader。 | 事件流已携带完整期望状态（变更事件即 spec），因此重放正是数据库扫描会重建的内容 —— 且无需第二条可能分叉的代码路径。reconcile 是幂等的（应用期望状态），重复投递无害。 |
| D9 | **控制器的期望状态消费者使用持久化队列**（`taas.durable.<subject>`，durable 且不自动删除，并带 7 天 `x-expires` 上界）；其余组件沿用既有自动删除队列。 | 普通队列是 auto-delete：最后一个消费者断开即消失，上一个 leader 失效到下一个取得 lease 之间发布的事件会被丢弃 —— 这是仅靠 lease 无法覆盖的唯一空窗。持久化队列会把这些事件留到下一个 leader 订阅。使用独立名称可避免用冲突参数重复声明既有非持久队列（broker 会拒绝），`x-expires` 限制被卸载组件遗留的存储。 |
| D5 | **优雅关闭时显式交接 lease**：封装先清空持有者（仅当自己仍持有时）**再**停止工作，使滚动更新在一个轮询周期内交接，而不必等待 lease 过期。 | 控制器重启的常见场景是滚动发布而非崩溃。在 SIGTERM 时释放，把写入空窗限制在 Pod 终止的几秒内，而不是 `leaseDuration`。把它放在 client-go 的 cancel 路径之外，才能保证顺序是"先释放、再停止"，而不是"尝试释放、同时继续 reconcile"。 |
| D6 | **选举是配置而非编译期模式**：`controller.leaderElection.enabled`，含 lease 名称、命名空间、身份与时序；身份和命名空间默认取自 downward API（`POD_NAME`、`POD_NAMESPACE`）。 | 单副本安装（compose、小型测试集群）必须能不带 lease 运行。从 Pod 派生身份，避免出现与其命名对象不一致的第二配置来源。 |
| D7 | **Chart 默认两副本、PodDisruptionBudget 与拓扑打散。** 打散使用 `ScheduleAnyway`，单节点集群仍能调度两个 Pod。 | 高可用必须是 `helm install` 的默认结果，否则只有细心的运维才享受得到。`ScheduleAnyway` 保证本项目自身的单节点开发集群仍可用。 |
| D8 | **lease 权限使用命名空间级 Role**，而不是往现有 ClusterRole 加规则。 | lease 位于 release 命名空间；集群级 lease 授权会让控制器去竞争它根本用不到的 lease。最小权限也让 ClusterRole 的 RBAC 评审保持不变。 |

---

## 3. 行为

### 3.1 启动

1. 进程像以前一样加载配置并构建客户端（reconciler 已接线但未启动）。
2. 启用选举时，校验时序余量（`renewDeadline < leaseDuration`、`retryPeriod < renewDeadline`）并对 lease 做 `get` 预检。缺少 RBAC 规则会在启动时给出点名 `coordination.k8s.io/leases` 的错误，而不是留下一个静默的热备。
3. 启动选举器。热备每隔 `retryPeriod` 轮询并记录 `attempting to acquire leader lease ...`。

### 3.2 成为 leader

取得 lease 后，选举器在一个"随主备状态结束"的 context 上运行控制器：订阅、transfer Job reconciler、warmup reconciler、加速器/运行时/集群采集器、资源采样器与 Pod 失败检测器。leader 每隔 `retryPeriod` 续约。

### 3.3 交接

| 事件 | 检测方式 | 结果 |
| --- | --- | --- |
| 优雅关闭（SIGTERM） | 进程取消自身 context | lease 立即释放；热备在下一次轮询（≈ `retryPeriod`）取得 |
| leader Pod 消亡 / 节点失联 | 持有者不再续约 | `leaseDuration`（默认 15s）无续约后热备取得 |
| leader 无法访问 API server | 续约失败 | leader 在 `renewDeadline`（默认 10s）停止工作并退出 —— 续约放弃即取消工作 context，因此不会与在 `leaseDuration`（15s）取得 lease 的热备重叠；API server 不可达期间它无法重新取得 |
| lease 被抢 / 冲突（在余量下不应发生） | 续约更新被拒绝 | 旧 leader 在 `renewDeadline` 停止并以非零码退出 |

### 3.4 交接计数器（`leaseTransitions`）

`kubectl get lease` 中的 `spec.leaseTransitions` 是 client-go 维护的**接手计数器**，不是心跳：

- 正常续约只重写 `renewTime`，计数器不变；
- 某个副本接手一个"上一次状态属于别人"的 lease 时递增 —— 这正是运维想统计的交接次数；
- **优雅释放会重写记录**（清空持有者，使热备立即接手），此时必须把计数器一起带过去。释放不是一次接手，写回零值会让每次滚动重启都像"第一次接手"。本实现按 client-go 自身 release 的做法保留该值；
- 因此它在优雅交接之间保持单调，可作为运行期信号（对增长速率告警以发现 leader 抖动）。

但它仍不是审计账本：它统计的是接手次数而非释放次数；删除 Lease（重装、重建命名空间）会将其清零；也不记录是谁、为什么释放。审计账本是审计日志，计数器只回答"当前 leader 是否稳定"。

### 3.5 热备不做什么

不订阅（没有队列消费者，队列把消息留给 leader）、不运行 reconcile 循环、不运行采集器、不采样资源。它唯一的工作是每隔 `retryPeriod` 读一次 lease，因此两个副本每秒只多几次请求，而不是多一份 reconcile 负载。

---

## 4. 配置

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `controller.leaderElection.enabled` | `configs/controller.yaml` 中 `false`，Chart 中 `true` | 开启选举；多副本运行时必须开启 |
| `controller.leaderElection.leaseName` | `taas-controller`（Chart：控制器名称） | Lease 对象名称 |
| `controller.leaderElection.namespace` | `POD_NAMESPACE`，Chart：release 命名空间 | Lease 所在命名空间 |
| `controller.leaderElection.identity` | `POD_NAME`，其次主机名 | 记录为持有者身份的值 |
| `controller.leaderElection.leaseDuration` | `15s` | 持有者可以不续约的时长 |
| `controller.leaderElection.renewDeadline` | `10s` | 持有者放弃续约前的重试时长 |
| `controller.leaderElection.retryPeriod` | `2s` | 尝试获取/续约的间隔 |

Helm 额外提供：`replicaCount: 2`、PodDisruptionBudget（`minAvailable: 1`，仅在副本数 > 1 时创建）、跨节点的偏好拓扑打散（`ScheduleAnyway`）、`POD_NAME`/`POD_NAMESPACE` downward API 环境变量，以及在 release 命名空间授予 lease `get/list/watch/create/update/patch` 的命名空间级 Role/RoleBinding。

---

## 5. 故障模式

| 故障 | 现象 | 行为 |
| --- | --- | --- |
| 缺少 lease RBAC | Pod 启动即退出，错误点名 `coordination.k8s.io/leases` | 快速失败；这是部署配置问题，不是集群问题 |
| Lease API 不可用（API server 故障） | leader 无法续约 | 在 `renewDeadline` 停止 reconcile；不会针对过期 lease 发起写入 |
| 两个副本在同一节点 | 节点故障同时影响两者 | 集群有空间时拓扑打散会分开它们；单节点集群接受共同命运 |
| reconcile 时长超过主备任期 | 进行中的 reconcile 被取消 | 处理函数返回错误，消息被 nack 并重投给新 leader |
| 反复切换 | leader 抖动 | lease 的 `leaderTransitions` 计数（优雅释放时保留，见 §3.4）与控制器日志（`started leading`、`leadership lost`）使其可见；PVC/队列不受影响 |

---

## 6. 验收标准

| # | 标准 | 测试 |
| --- | --- | --- |
| AC1 | 两个副本运行；同一时刻只有一个持有 Lease 并 reconcile；热备只记录获取 lease 的尝试且不运行 reconcile 循环 | FVT + 线上检查（`kubectl get lease`） |
| AC2 | 删除 leader Pod 后 lease 转移到热备，reconcile 无需人工干预恢复 | 线上故障切换检查 |
| AC3 | 滚动重启无需等待 lease 过期即可交接（优雅释放） | 线上 `helm upgrade` / `kubectl rollout restart` 检查 |
| AC4 | 无法续约的 leader 在 `renewDeadline` 内停止 reconcile 并以非零码退出 | 单元测试（`ErrLeadershipLost`） |
| AC5 | 从未当选的热备不消费任何队列消息 | 单元测试 + broker 检查 |
| AC9 | 期望状态队列为持久化队列（`taas.durable.<subject>`，非 auto-delete），leader 之间发布的事件会投递给下一个 leader | 单元测试（`QueueDeclare` 参数） |
| AC6 | `renewDeadline >= leaseDuration` 或 `retryPeriod >= renewDeadline` 在启动时被拒绝 | 单元测试 |
| AC7 | lease 位于 release 命名空间，RBAC 为命名空间级 | `helm template` |
| AC8 | 仅在 `replicaCount > 1` 时渲染 PodDisruptionBudget | `helm template` |
