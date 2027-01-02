# go-taas Helm Chart

将 Go TaaS 控制面部署到 Kubernetes，并把所有第三方依赖的连接方式变成 values 配置项：Chart 既可以自行置备单副本的 PostgreSQL / Redis / RabbitMQ / Keycloak，也可以让控制面连接运维托管的外部服务。

## Chart 部署的资源

| 资源 | 生成条件 | 说明 |
| --- | --- | --- |
| `Deployment/<release>-server` | 始终 | `taas-server`：gRPC（9090）、REST 网关（9091）、指标与健康检查（9092）；服务端镜像仅提供 API，不内嵌前端 |
| `Service/<release>-server` | 始终 | 默认 ClusterIP；同时发布 gRPC 与监控端口 |
| `Deployment/<release>-console` | `console.enabled` | `taas-console`：独立前端（nginx 提供 Vite 产物），并把 `/api/` 代理到服务端网关 |
| `Service/<release>-console` | `console.enabled` | 默认 ClusterIP；控制台的 HTTP 端口 |
| `Gateway/taas-console`、`HTTPRoute/taas-console`、`EnvoyProxy/taas-console` | `console.gateway.enabled` | 控制面入口：用 TLS 承载 `console.hostname`，把 `/api/` 直接路由到服务端网关、`/` 路由到控制台 Service，并把 Envoy Service/Deployment 固定为 `taas-console` |
| `Gateway/taas-inference`、`EnvoyProxy/taas-inference` | `dataPlane.enabled` | 数据面入口：用 TLS 承载推理域名，拥有独立的 Envoy Service/Deployment；服务端在其上发布 `HTTPRoute/taas-data-plane` |
| `ServiceAccount`、`ClusterRole`、`ClusterRoleBinding` | `controller.rbac.create` | 控制器调谐推理负载所需的权限 |
| `Deployment/<release>-controller` | 始终 | 消费期望状态消息流并驱动 Kubernetes |
| `Namespace/<推理命名空间>` | `controller.createNamespace` | 控制器管理的命名空间，取自 `controller.config.controller.namespace` |
| `Secret/<release>-secrets` | 未设置 `secrets.existingSecret` 时 | 依赖密码与静态加密主密钥 |
| `ConfigMap/<release>-config-overrides` | `configOverrides` | 在镜像内置配置之后合并的原始配置文件 |
| PostgreSQL / Redis / RabbitMQ / Keycloak 的 `Deployment` + `Service` + `PersistentVolumeClaim` | 各依赖 `mode: internal` 时 | 面向评估与小规模安装的单副本实例 |

Chart 不创建 Ingress。对外暴露方式由 `taasServer.service.type`（`ClusterIP`、`NodePort`、`LoadBalancer`）决定，或在网关端口前自行添加 Ingress。


## SGLang PD 原生运行时

使用 `pd` 拓扑的 SGLang 服务由 Controller 的 Kubernetes 原生 Runtime
管理：分别创建 Prefill、Decode StatefulSet、角色级 Headless/发现 Service
以及 SGLang Router，并在服务删除时统一清理。vLLM 仍走 KServe `LLMInferenceService` 生命周期；没有原生 Controller 路径的
其他引擎继续走既有生命周期。

SGLang PD 的自动扩缩容默认仅调整 Decode。若要为单个服务启用 Prefill
独立扩缩容，请在该服务的 autoscaling 策略中设置 `prefill_enabled: true`，
通过 `UpdateInferenceServiceAutoscaling` 更新。该开关按服务生效，默认关闭，
不会改变既有服务的 Decode-only 行为。

配置 Prometheus 后，Controller 从就绪的 rank-0 Pod 按角色采集新鲜的队列请求数与运行中请求数；缺失或过期的角色指标不会触发扩缩容。SGLang PD 的角色副本数表示逻辑 Engine Group 数，StatefulSet 副本数等于组数乘以每组 rank Pod 数。两个角色都至少保留一个 Engine Group，当前不支持缩容到零。

Controller 必须拥有 `controller.rbac.create: true` 渲染出的权限。
原生 PD 除常规推理负载权限外，还需要在推理命名空间管理 StatefulSet、
Service、ServiceAccount、Role 和 RoleBinding。如果配置
`controller.rbac.existingClusterRole`，请确保自定义 ClusterRole 包含
`templates/rbac-controller.yaml` 中的完整规则。

多副本 Controller 必须保持 `controller.leaderElection.enabled: true`
（Chart 默认开启）。只有持有 Lease 的实例会消费期望状态事件并运行
Autoscaler，避免多个实例同时计算扩缩容目标或并发操作同一组 StatefulSet。
单副本且不需要 HA 时可以关闭 Leader Election。

## 推理网关插件（鉴权与计量）

`gatewayPlugin.enabled` 会给推理网关挂上一个 Wasm 过滤器，校验 API Key 并上报词元用量，使推理流量在数据面
即完成鉴权，而不是被无条件转发。它**默认关闭**：开启后网关会开始拒绝未验证的请求，属于现有安装应当主动选择
的行为变更。

```yaml
gatewayPlugin:
  enabled: true
  # 留空时 Chart 会把共享令牌生成到 Release Secret；填入则复用它。
  token: ""
  protectedPrefixes: ["/v1/"]
  cacheTTL: 30s          # 判定结果的复用时长（每个 Envoy worker）
  verifyTimeout: 500ms   # 超时即失败关闭（拒绝请求）
  failOpen: false        # 插件故障时阻断流量，而不是放行
  internalHostname: taas-internal.invalid   # 过滤器调用的路由；不进入 DNS
```

它会创建：一个专用的数据面 `Gateway`、一个针对数据面 `HTTPRoute` 的 `EnvoyExtensionPolicy`，以及给过滤器
自身内部调用用的 `HTTPRoute`。过滤器产物内置于服务端镜像并由其提供，因此一次发布只对应一个插件版本。更换产物
需要重启数据面 Envoy Deployment —— Envoy 按 worker 缓存 Wasm 虚拟机，重启也是重新拉取代码的过程。全新安装
时这一步自动完成。

## 每个平面各有自己的网关

Chart 可以同时拥有两个南北向 `Gateway`，每个都配独立的 `EnvoyProxy`（因此各自拥有独立的 Envoy Service 与 Deployment），
管理流量与推理流量不会共用代理或生命周期：

| | 控制面 | 数据面 |
| --- | --- | --- |
| Gateway | `taas-console`（本 Chart，`console.gateway.enabled`） | `taas-inference`（本 Chart，`dataPlane.enabled`） |
| 路由 | `HTTPRoute/taas-console`（本 Chart） | `HTTPRoute/taas-data-plane`（服务端发布） |
| 承载 | 控制台域名：`/api/` 直达服务端网关，`/` 到控制台 Service | 仅推理域名 |
| EnvoyProxy → Envoy Service/Deployment | `taas-console` | `taas-inference` |
| 地址 | 独立的 LoadBalancer 地址 | 独立的 LoadBalancer 地址 |

两个网关都**默认关闭**：默认渲染不创建任何 Gateway API 或 Envoy Gateway 对象。启用任一网关都需要先安装
Gateway API CRD 与 Envoy Gateway，并在 Release 命名空间准备覆盖对应域名的 TLS Secret。

### 控制面 Gateway（`taas-console`）

```yaml
console:
  hostname: taas.example.com
  gateway:
    enabled: true
    name: taas-console          # Gateway、HTTPRoute 与 EnvoyProxy 的名称
    className: eg
    tlsSecretName: taas-console-tls
    requestTimeout: 900s        # 模型/镜像上传是长请求
    envoyService:
      loadBalancerIP: 10.0.0.10 # 可选；Gateway 重建后仍保持 DNS 有效
```

Chart 为控制面创建三个对象：`Gateway`；挂到其 `https` 监听器、按路径拆分控制台域名的 `HTTPRoute`；
以及把代理的 Service 与 Deployment 固定为 `taas-console` 的 `EnvoyProxy`。路由按路径拆分：

| 路径 | 后端 | 原因 |
| --- | --- | --- |
| `/api/` | `<release>-server` Service，端口 `taasServer.service.gateway.port`（9091） | API 流量直达服务端 REST 网关，不再绕经控制台 nginx |
| `/` | `<release>-console` Service，端口 `console.service.port`（8080） | SPA 静态资源与 history 回退（`/`、`/admin/...`） |

`/api/` 末尾的斜杠很关键：`/api-keys`、`/api-docs` 这类前端路由必须留在控制台后端。两条规则都使用
`console.gateway.requestTimeout`（900s），因为模型与镜像上传是 `/api/` 上的长请求。控制台镜像在被直接访问
（端口转发、NodePort、LoadBalancer）时仍会自行把 `/api/` 代理到服务端；在这个 Gateway 上 API 不再多一跳。
监听器会固定 `console.hostname`（与推理域名不同，控制台域名是 Chart 配置项），避免域名不匹配时静默返回其他站点的证书。

1. 在 Release 命名空间创建 TLS Secret：

   ```bash
   kubectl -n <namespace> create secret tls taas-console-tls \
     --cert=fullchain.pem --key=privkey.pem
   ```

   可用 `console.gateway.tlsSecretName` 改名。

2. 查看控制面 Gateway 地址，并把 `console.hostname` 的 DNS 指向它：

   ```bash
   kubectl -n <namespace> get gateway taas-console \
     -o jsonpath='{.status.addresses[0].value}'
   ```

该地址与推理 Gateway 的不同；把控制台域名指到 `taas-inference` 会返回 404，因为推理网关没有控制台路由。
使用内置 Keycloak 时，请把 `dependencies.keycloak.internal.redirectUri` 与 `webOrigin` 设为控制台地址。
在气隙集群中，请把 `console.gateway.envoyImage`（以及数据面代理的 `dataPlane.gateway.envoyImage`）设为镜像后的
Envoy 镜像：Envoy Gateway 默认从自己的仓库拉取 Envoy 镜像，离线节点无法访问。
`console.gateway.enabled` 为 false（默认）时，仍按[暴露控制台](#暴露控制台)一节通过平台 Gateway 或 Service 暴露控制台。

### 数据面 Gateway（`taas-inference`）

`dataPlane.enabled` 会创建数据面 `Gateway` 及其独立的 `EnvoyProxy`。它使用 Envoy Gateway 自带的 GatewayClass
（`dataPlane.gateway.className`，默认 `eg`），并且**不会**在监听器上固定推理域名：域名是控制台的设置项，由服务端写入路由，
因此修改域名无需 `helm upgrade`。

运维需要提供两样东西：

1. **Release 命名空间中的 TLS Secret**，覆盖推理域名：

   ```bash
   kubectl -n <namespace> create secret tls taas-inference-tls \
     --cert=fullchain.pem --key=privkey.pem
   ```

   Chart 不管理它：证书的生命周期长于发布，通常由域名管理者轮换。可用
   `dataPlane.gateway.tlsSecretName` 改名。

2. **指向数据面 Gateway 地址的 DNS 记录**，该地址与控制台的不同：

   ```bash
   kubectl -n <namespace> get gateway taas-inference \
     -o jsonpath='{.status.addresses[0].value}'
   ```

   指到控制台网关会返回 404：推理在那里没有任何路由。

若设置了 `gatewayPlugin.pluginSha256`，摘要不一致的产物会被拒绝。当 URL 指向本 Release 自己的服务端时请
留空：Helm 会先应用策略、后滚动新 Pod，固定摘要会一直失败到滚动结束。

插件**关闭**时安装行为不变：网关照常转发请求，无论是否带 Bearer 令牌。

项目链接：[官方网站](https://go-taas.com) ·
[文档](https://go-taas.com/docs.html) ·
[源码](https://github.com/go-taas/go-taas) ·
[社区支持](https://github.com/go-taas/go-taas/discussions)。

## SSO 与内置 Keycloak

`dependencies.keycloak.mode` 有三个取值，只有后两个会安装任何东西：

| 取值 | 行为 |
| --- | --- |
| `disabled`（**默认**） | 不部署也不 seed 任何 IdP；平台自有账号体系是唯一登录方式，靠 seed 的 `admin` 账号登录 |
| `internal` | Chart 置备单副本 Keycloak；首次启动时 `taas-server` 会 seed 出 `go-taas` realm 的客户端（`go-taas-console`）与 `admin`/`admin` 用户（带 `admin` realm 角色），auth 的 Migrate 钩子插入对应的 SSO 提供商记录 |
| `external` | 不部署 Keycloak；把 `dependencies.keycloak.external` 中的 issuer / client / redirect URI seed 进提供商记录，控制台对着你的 IdP 登录 |

seed 的**本地**账号（`admin` + `auth.seedSso.adminLocalPassword`）在任何模式下都会创建，因为平台自有账号体系必须能在没有外部 IdP 时工作。`internal` 模式下的 `admin`/`admin` 是 *Keycloak* 的账号，本地账号仍然使用本地密码。

若要通过网关或 Ingress 暴露控制台，请把 redirect URI 与 web origin 设置为公网地址：

```yaml
dependencies:
  keycloak:
    internal:
      redirectUri: "https://taas.example.com/api/v1/auth/sso/*"
      webOrigin: "https://taas.example.com"
```

内置 Keycloak 以 uid 1000 运行；Chart 会设置 `fsGroup: 1000` 使数据 PVC 可写，并在管理端口（`dependencies.keycloak.internal.managementPort`，默认 9000）暴露健康检查端点，供就绪/存活探针使用。

若要使用已有 IdP 而非内置实例，把 `dependencies.keycloak.mode` 设为 `external`，并提供 issuer、client id、client secret 与 redirect URI。此时 Chart 不创建 Keycloak 的 Deployment/Service/PVC，并把 SSO seed 指向外部 IdP。

> **生产注意**：seed 出来的凭据仅用于评估 —— 本地管理员的 `auth.seedSso.adminLocalPassword`，以及
> `mode: internal` 时 Keycloak 的 `admin`/`admin`。公开暴露控制台前请两者都修改：本地密码在账号的
> 个人资料页修改（或安装前写入 values 文件），Keycloak 的密码在 Keycloak 管理控制台修改。完全不用 IdP 时，
> 保持 `dependencies.keycloak.mode: disabled`（默认值）即可。

### 内置的本地 admin 账号

首次启动时平台会在**自己的账号系统**中 seed 一个 `admin` 账号（不依赖外部 IdP）：初始密码以 Argon2id 哈希写入 `users` 表。通过一级配置项 `auth.seedSso.adminLocalPassword` 设置（默认 `Pass4admin`）：

```bash
helm upgrade --install taas deploy/helm/go-taas --namespace taas \
  --set auth.seedSso.adminLocalPassword='YourStr0ng!Pass'
```

密码需满足平台策略：至少 8 位，且至少包含大写字母、小写字母、数字、特殊符号中的三类。seed 是幂等的——只在密码缺失时写入，不会覆盖运维已修改的密码。平台管理员登录时免邮箱验证码，保证引导管理员始终可登录。

## 资源标签

Chart 创建的每个资源都带 Kubernetes 推荐标签：

| 标签 | 取值 |
| --- | --- |
| `helm.sh/chart` | `<chart>-<version>` |
| `app.kubernetes.io/name` | Chart 名称（`go-taas`，可用 `nameOverride` 覆盖） |
| `app.kubernetes.io/instance` | Release 名称 |
| `app.kubernetes.io/version` | Chart 的 `appVersion` |
| `app.kubernetes.io/managed-by` | Chart 资源为 `Helm`，Controller 创建的资源为 `taas-controller` |
| `app.kubernetes.io/part-of` | `go-taas` |
| `app.kubernetes.io/component` | `server`、`controller`、`postgresql`、`redis`、`rabbitmq` 或 `keycloak` |

平台自有键统一使用项目自己的 DNS 前缀 `go-taas.com/`（取自官方网站）。不要使用项目并不拥有的域名（已弃用的 `taas.go-taas.github.io/` 与 `go-taas.io/`）：标签前缀应当能被使用方解析。

| 键 | 设置位置 | 含义 |
| --- | --- | --- |
| `go-taas.com/service-id` | 推理 Deployment、Service、Pod、ModelClaim | 所属推理服务 |
| `go-taas.com/replica-index` | 推理 Pod | 掩码后的副本序号 |
| `go-taas.com/accelerator`、`go-taas.com/accelerator-type` | 节点（可选） | 厂商 operator 没有可用标签时覆盖加速卡厂商或卡型；推理 Pod 按厂商自己的 `present`/`product` 标签调度 |
| `go-taas.com/driver-version`、`go-taas.com/device-plugin` | 节点 | 加速卡驱动与 device-plugin 健康信号 |
| `go-taas.com/model`、`go-taas.com/model-id`、`go-taas.com/origin` | ModelClaim | 模型名、目录 ID，以及 Claim 来自服务还是注册 |
| `go-taas.com/task-type`、`go-taas.com/task-id` | 镜像预热 Job | 预热任务标识 |
| `go-taas.com/model-transfer`、`go-taas.com/model-transfer-id` | 模型搬运 Job | 搬运标识与所属记录 |
| `go-taas.com/model-warmup-seed`、`go-taas.com/model-warmup-node`、`go-taas.com/model-cache-id` | 预热播种 Job | 播种任务、目标节点与缓存记录标识 |
| `go-taas.com/model-name`、`go-taas.com/model-version`、`go-taas.com/source-uri`、`go-taas.com/backend` | `LocalModelCache` 注解 | 预热缓存的来源元数据 |
| `go-taas.com/role` | compose 集群资源 | 存储卷、Secret 或命名空间的静态角色 |
| `go-taas.com/vgpu-pool` | 节点 | vGPU 池成员（`vgpu.hami.poolLabelPrefix`，可配置） |

出现在 selector 中的键属于 API 面：改动会滚动受影响的工作负载，因此按迁移处理，而不是改名。`taasServer.podLabels`、`controller.podLabels` 与各依赖的 `podLabels` 用于追加标签，不会覆盖上表。

## 环境要求

* Kubernetes 1.25+，且存在默认 StorageClass
* Helm 3.8+（模板使用了 `dig`）或 Helm 4.x
* 创建集群级对象的权限（Chart 会创建 ClusterRole 与 ClusterRoleBinding）

### 第三方组件

Chart 部署平台本身，不部署其基础设施。以下组件需用各自的 Chart 独立安装，并遵循其官方文档：

| 组件 | 用途 | 相关 values | 官方安装文档 |
| --- | --- | --- | --- |
| Gateway API CRD + Envoy Gateway | Chart 自建的控制面/数据面 Gateway，以及数据面网关插件 | `console.gateway.enabled`、`dataPlane.enabled`、`gatewayPlugin.enabled` | [Gateway API](https://gateway-api.sigs.k8s.io/guides/) · [Envoy Gateway](https://gateway.envoyproxy.io/docs/install/install-helm/) |
| Envoy AI Gateway（扩展） | 提供 `InferencePool` 后端与 endpoint picker 注入；`dataPlane.epp.enabled` 依赖它 | `dataPlane.epp.enabled` | [Envoy AI Gateway](https://aigateway.envoyproxy.io/) |
| KServe | 推理服务：`LLMInferenceService`（模型副本、灰度发布、流量拆分） | `dataPlane.backend`、`controller.config.runtime.gateway.*` | [KServe](https://kserve.github.io/docs/) |
| Volcano | Gang 调度与优先级抢占；values 中引用的 PriorityClass | `controller.config.controller.scheduling` | [Volcano](https://volcano.sh/en/docs/installation/) |
| JuiceFS CSI（或任意 ReadWriteMany 存储类） | 服务端与推理 Pod 共享的同一套模型权重 | `controller.config.controller.weights.storageClass`、`taasServer.extraVolumes` | [JuiceFS CSI](https://juicefs.com/docs/csi/getting_started/) |
| Harbor（可选） | 镜像导入 / 上传到自有仓库 | `harbor`（或 `taasServer.harbor`） | [Harbor](https://goharbor.io/docs/2.11.0/install-config/) |
| kube-prometheus-stack（可选） | 指标与延迟页面 | `monitoring.prometheusURL` | [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack) |
| HAMi（可选） | 仅 GPU 切分（vGPU 切分）；暂未使用其异构卡纳管、设备插件与调度 | `vgpu.hami.*`（配置文件） | [HAMi](https://project-hami.io/docs/get-started/deploy-with-helm) |
| cert-manager（可选） | 签发控制台与推理域名证书 | — | [cert-manager](https://cert-manager.io/docs/installation/helm/) |

默认值让必需项降为零：`console.gateway.enabled`、`dataPlane.enabled`、`gatewayPlugin.enabled` 为关闭，`harbor.hostname` 为空，
`controller.config.controller.scheduling` 为空时推理 Pod 使用集群默认调度器。包含 Chart 无法代劳的集群
准备的逐步路径见[安装与部署指南](../../../site/docs/getting-started/installation.zh-cn.md)。

## 安装

```bash
helm install taas deploy/helm/go-taas \
  --namespace taas --create-namespace \
  --set auth.seedSso.adminLocalPassword='<YourStr0ng!Pass>'
```

在不做其他覆盖时，Release 会在集群内置备 PostgreSQL、Redis 与 RabbitMQ，把它们的凭据（以及加密主密钥）
生成到 Chart Secret 中，并把控制面自动连上去。默认**不部署** Keycloak（`dependencies.keycloak.mode:
disabled`）：平台在自己的账号体系中 seed 管理员 `admin`，密码取自 `auth.seedSso.adminLocalPassword`，
因此不需要任何 IdP 即可登录。密码需满足策略（至少 8 位，且大写/小写/数字/符号中至少三类）。控制器管理的
命名空间为 `taas-infer`。

资源名由发布名与 Chart 名拼接：发布名 `taas` + Chart `go-taas` 得到 `taas-go-taas-server`、
`taas-go-taas-controller`、`taas-go-taas-postgresql` 等。不确定时直接查服务：

```bash
kubectl --namespace taas get svc -l app.kubernetes.io/component=server
kubectl --namespace taas port-forward svc/taas-go-taas-console 8080:8080
# 控制台：http://127.0.0.1:8080/ · 管理控制台：http://127.0.0.1:8080/admin
# 用 "admin" 与 auth.seedSso.adminLocalPassword 登录
```

服务端在依赖不可达时会快速失败退出，由 Kubernetes 重启；因此全新安装时，内置的 PostgreSQL、Redis、
RabbitMQ 尚在启动期间服务端可能重启一两次，随后自动收敛。控制器不配置探针：它不提供 HTTP 服务，
且镜像内没有 shell。

### 暴露控制台

Chart 把控制台部署为独立的 `Deployment/<release>-console` 与 `Service/<release>-console`（nginx 提供 Vite 产物，
并把 `/api/` 代理到服务端网关）。开启 `console.gateway.enabled` 后，Chart 还会创建控制面 `Gateway/taas-console`、
对应的 `HTTPRoute` 与 `EnvoyProxy`，此时只需提供 TLS Secret 与 DNS；该路由把 `/api/` 直接送到服务端网关、把 `/` 送到控制台 Service（见[每个平面各有自己的网关](#每个平面各有自己的网关)）。
未开启 `console.gateway.enabled` 时，Chart 不为控制台创建 Ingress 或 HTTPRoute，请把它挂载到为你的域名终止 TLS 的 Gateway 上。
下面的示例保持同样的路径拆分，避免 API 多绕一跳 nginx；只把 `/` 路由到控制台 Service 也可以工作，因为控制台 nginx 会代理 `/api/`（参见
[Gateway API 与 Envoy Gateway](../../../site/docs/getting-started/installation.zh-cn.md#31-gateway-api-与-envoy-gateway)）：

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: taas-console
  namespace: taas
spec:
  parentRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: envoy-gateway
      namespace: envoy-gateway-system
      sectionName: https
  hostnames:
    - taas.example.com
  rules:
    - matches:
        - path:
            type: PathPrefix
            value: /api/
      backendRefs:
        - kind: Service
          name: taas-go-taas-server
          port: 9091
      timeouts:
        request: 900s      # 模型与镜像上传都是长时间的单次请求
    - matches:
        - path:
            type: PathPrefix
            value: /
      backendRefs:
        - kind: Service
          name: taas-go-taas-console
          port: 8080
      timeouts:
        request: 900s
```

控制台 nginx 在被直接访问时仍把 `/api/` 代理到服务端网关（`TASS_PROXY_PASS`，默认 `<release>-server` Service），
所以只写一条 `/` 到控制台的路由也能工作；上面的拆分让公网入口上的 API 不必多绕一跳。也可以把
`console.service.type` 设为 `NodePort` 或 `LoadBalancer`，并在前面放自己的代理；无论哪种方式，
都应在控制台之前终止 TLS。

## 连接外部依赖

把某个依赖的 `mode` 设为 `external`，并在其 `external` 段描述连接信息。模式按依赖独立生效，因此可以是「托管数据库 + 集群内缓存」的组合：

```yaml
dependencies:
  postgresql:
    mode: external
    maxOpenConns: 64
    external:
      host: taas-pg.example.rds.amazonaws.com
      port: 5432
      database: taas
      username: taas
      password: ""              # 建议改用 secrets.existingSecret
      sslMode: require

  redis:
    mode: external
    database: 1                 # 逻辑库序号
    external:
      host: taas-valkey.example.cache.amazonaws.com
      port: 6379
      password: ""

  rabbitmq:
    mode: external
    namespace: taas-prod        # 按环境隔离主题/主题空间
    external:
      url: amqp://guest:guest@rabbitmq.example.internal:5672/
```

此时 Chart 不再渲染这些依赖的任何资源，而是通过 `CONFIG_*` 环境变量把控制面指向配置的地址（`CONFIG_DB_MASTER_HOST`、`CONFIG_REDIS_HOST`、`CONFIG_MQ_URL` 等）。

### 使用已有的 Secret 提供凭据

设置 `secrets.existingSecret` 即可让凭据不落在 values 文件中（External Secrets、Sealed Secrets、Vault 等）。此时 Chart 不创建 Secret，而是从该 Secret 读取以下键：

| 键 | 用途 |
| --- | --- |
| `postgresql-password` | `CONFIG_DB_MASTER_PASSWORD` |
| `redis-password` | `CONFIG_REDIS_PASSWORD`（实例未启用认证时为 `""`） |
| `webhook-secret-encryption-key` | `CONFIG_WEBHOOK_SECRETENCRYPTIONKEY`（可选；仅在通过其他方式配置该密钥时可省略） |
| `provider-secret-encryption-key` | `CONFIG_PROVIDER_SECRETENCRYPTIONKEY`（可选，规则同上） |
| `payment-secret-encryption-key` | `CONFIG_BILLING_PAYMENT_SECRETENCRYPTIONKEY`（可选，规则同上；保护真实支付渠道的 PSP 凭据） |

```yaml
secrets:
  existingSecret: taas-credentials
```

由 Chart 自行管理 Secret 时，依赖密码只在首次生成，后续升级会通过 lookup 复用，因此 `helm upgrade` 与 `helm rollback` 不会轮换正在使用的密码。该 Secret 带 `helm.sh/resource-policy: keep`，`helm uninstall` 后仍保留，便于之后重新安装时继续使用。

## 配置方式

按优先级从高到低有三种：

1. **`taasServer.config` / `taasServer.secretConfig`**（`controller` 下同名）——覆盖镜像内置的 `configs/*.yaml`，渲染为 `CONFIG_*` 环境变量。键与配置文件路径一一对应，叶子节点必须是标量：

   | Chart 路径 | 环境变量 |
   | --- | --- |
   | `taasServer.config.infer.endpointBaseURL` | `CONFIG_INFER_ENDPOINTBASEURL` |
   | `taasServer.config.model.weightsDir` | `CONFIG_MODEL_WEIGHTSDIR` |
   | `taasServer.secretConfig.image.harbor.password` | `CONFIG_IMAGE_HARBOR_PASSWORD`（来自 Secret） |
   | `controller.config.controller.namespace` | `CONFIG_CONTROLLER_NAMESPACE` |
   | `controller.config.controller.weights.storageClass` | `CONFIG_CONTROLLER_WEIGHTS_STORAGECLASS` |
   | `controller.config.runtime.gateway.namespace` | `CONFIG_RUNTIME_GATEWAY_NAMESPACE` |

   在这些键下使用列表或字典会渲染失败，并提示改用 `configOverrides`。

2. **`configOverrides`**——挂载进两个工作负载的原始配置文件，在镜像内置的 `configs/*.yaml` 之后合并（`/etc/taas/configs/zz-go-taas-overrides.yaml`）。用于列表与字典，例如镜像目录种子、`auth.adminRoles`、`optimization.peakHours`。

3. **镜像内置的 `configs/*.yaml` 默认值**。

### 主要 values

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `image.registry` / `image.repository` | `ghcr.io` / `go-taas/go-taas` | 镜像仓库与仓库路径，组件名自动拼接在后 |
| `image.tag` | `""` | 为空时使用 `v<Chart.appVersion>` |
| `dependencies.postgresql.mode` | `internal` | `internal` 或 `external` |
| `dependencies.postgresql.maxOpenConns` / `maxIdleConns` / `connMaxLifetime` / `debug` | `32` / `8` / `30m` / `false` | 连接池参数，两种模式均生效 |
| `dependencies.postgresql.external.*` | — | `host`、`port`、`database`、`username`、`password`、`sslMode` |
| `dependencies.postgresql.internal.*` | — | `image`、`auth`、`persistence`、调度与资源 |
| `dependencies.redis.mode` | `internal` | `internal` 或 `external` |
| `dependencies.redis.database` | `0` | 逻辑库序号 |
| `dependencies.redis.maxIdle` / `maxActive` / `idleTimeout` | `8` / `64` / `5m` | 连接池参数，两种模式均生效 |
| `dependencies.redis.external.*` | — | `host`、`port`、`password` |
| `dependencies.redis.internal.auth.enabled` | `true` | 置备的实例是否要求密码 |
| `dependencies.rabbitmq.mode` | `internal` | `internal` 或 `external` |
| `dependencies.rabbitmq.driver` / `namespace` | `rabbitmq` / `taas` | 消息队列驱动与主题命名空间 |
| `dependencies.rabbitmq.external.url` | — | 完整连接 URL（可内含凭据） |
| `dependencies.rabbitmq.internal.port` | `5672` | AMQP 客户端端口 |
| `dependencies.*.internal.persistence.enabled` / `size` / `storageClass` | `true` / `10Gi`-`8Gi` / `""` | 置备实例的存储配置 |
| `secrets.existingSecret` | `""` | 保存上述凭据的已有 Secret |
| `secrets.webhookSecretEncryptionKey` / `providerSecretEncryptionKey` | `""` | 为空时随机生成 |
| `taasServer.enabled` / `replicaCount` | `true` / `1` | 是否部署控制面服务端及副本数 |
| `taasServer.service.type` | `ClusterIP` | `ClusterIP`、`NodePort` 或 `LoadBalancer` |
| `taasServer.service.gateway.port` | `9091` | REST 网关：控制面 `/api/` 路由与控制台代理的后端 |
| `taasServer.service.grpc.enabled` / `port` | `true` / `9090` | gRPC API |
| `taasServer.service.monitor.enabled` / `port` | `true` / `9092` | Prometheus 指标与 `/healthz` |
| `taasServer.args` | `[]` | 额外容器参数 |
| `taasServer.config` / `secretConfig` | `{}` | `configs/*.yaml` 覆盖项 |
| `taasServer.extraEnv` / `extraVolumes` / `extraVolumeMounts` | `[]` | 逃生舱：共享权重文件系统、`secretKeyRef` 等 |
| `taasServer.batchStore` | `{enabled: true, existingClaim: ""}` | 批量推理的可写 `/data/batch` 卷；默认使用 `emptyDir`，也可以指定已有 PVC 以持久化或共享 |
| `taasServer.livenessProbe` / `readinessProbe` | 启用 | 基于监控端口的 HTTP 探针 |
| `console.enabled` / `replicaCount` | `true` / `1` | 是否部署独立前端（nginx）及副本数 |
| `console.service.type` / `port` | `ClusterIP` / `8080` | 控制台 Service |
| `console.hostname` | `""` | 控制台公网域名；`console.gateway.enabled` 为 true 时必填 |
| `console.gateway.enabled` | `false` | 创建控制面 `taas-console` Gateway、控制台 HTTPRoute 与 EnvoyProxy |
| `console.gateway.name` / `className` / `tlsSecretName` | `taas-console` / `eg` / `taas-console-tls` | Gateway 对象名、GatewayClass 与覆盖控制台域名的 TLS Secret |
| `console.gateway.envoyImage` / `requestTimeout` | `""` / `900s` | 控制面 Envoy 镜像覆盖；控制面路由两条规则（`/api/` 与 `/`）的请求超时 |
| `console.gateway.envoyProxy.apiVersion` | `config.gateway.envoyproxy.io/v1alpha1` | 控制面 EnvoyProxy 的 API 版本（旧版 Envoy Gateway 用 `gateway.envoyproxy.io/v1alpha1`） |
| `console.gateway.envoyService.loadBalancerIP` | `""` | 固定控制面 Envoy Service 地址 |
| `console.proxyPass` | `""` | 控制台 Service 被直接访问时 `/api/` 代理到的网关；默认服务端 Service |
| `controller.enabled` / `replicaCount` | `true` / `2` | 是否部署控制器及副本数；默认 2 副本以支持高可用 |
| `controller.leaderElection.enabled` | `true` | 通过 `coordination.k8s.io` Lease 选举唯一活跃副本；副本数大于 1 时必须开启，否则每个副本都会消费整条期望状态流 |
| `controller.leaderElection.leaseName` / `namespace` | `""` / `""` | Lease 名称与命名空间；留空分别使用控制器名称与 release 命名空间 |
| `controller.leaderElection.leaseDuration` / `renewDeadline` / `retryPeriod` | `15s` / `10s` / `2s` | client-go 选举时序；`renewDeadline` 必须显著小于 `leaseDuration` |
| `controller.podDisruptionBudget.enabled` / `minAvailable` | `true` / `1` | 节点排水时仍保留一个副本在 reconcile（仅当副本数大于 1 时创建） |
| `controller.rbac.create` | `true` | 是否创建 ClusterRole 及其绑定 |
| `controller.rbac.existingClusterRole` | `""` | 改为绑定已有的 ClusterRole |
| `controller.createNamespace` | `true` | 是否创建受管推理命名空间 |
| `controller.config.controller.namespace` | `taas-infer` | 控制器管理的命名空间 |
| `controller.config.controller.sglangRouterImage` | `lmsysorg/sgl-router:latest` | 原生 SGLang PD 使用的独立 Rust Router 镜像；生产环境请固定为已验证版本 |
| `configOverrides.controller.sglangRouterArgs` | `[]` | 传给 `sgl-router` 的额外参数，例如外部 KV Indexer 和 cache-aware 路由 |
| `controller.config.controller.mooncake.enabled` | `false` | 启用外部 Mooncake 服务，供 SGLang HiCache 使用。Go TaaS 不负责部署和管理 Mooncake 基础设施。 |
| `controller.config.controller.mooncake.masterServerAddress` | `""` | 外部 Mooncake Master RPC 地址，包含主机名和端口。启用 Mooncake 时必填。 |
| `controller.config.controller.mooncake.metadataServer` | `""` | 外部 Mooncake HTTP Metadata 服务地址。启用 Mooncake 时必填。 |
| `controller.config.controller.mooncake.protocol` | `rdma` | Mooncake 传输协议，支持 `rdma` 或 `tcp`。 |
| `controller.config.controller.mooncake.deviceName` | `""` | 可选 RDMA 设备名称，例如 `mlx5_0`。仅 RDMA 模式适用。 |
| `controller.config.controller.mooncake.enableDecodeHiCache` | `false` | 显式启用 Decode 端 HiCache 和异步 KV Cache Offload，默认关闭。 |
| `controller.config.controller.weights.*` | `model-weights` / `/data/weights` / `""` | 共享权重 PVC 名称、挂载路径、StorageClass |
| `controller.config.controller.scheduling.schedulerName` | `volcano` | 推理 Pod 使用的调度器；`volcano` 启用 gang 调度（控制器写入 PodGroup）。仅在集群未安装 Volcano 时设为 `""` |
| `controller.config.controller.scheduling.priorityClassHigh` / `Normal` / `Low` | `high-priority` / `normal-priority` / `low-priority` | 服务优先级映射到的 PriorityClass，同时写到 Pod 和 Volcano PodGroup；类必须已存在于集群，留空则 Pod 使用集群默认类 |
| `controller.config.controller.scheduling.queue` | `""` | PodGroup 加入的 Volcano 队列；留空使用 Volcano 默认队列 |
| `storage.defaultBackend` / `storage.backends` | `""` / `{}` | 命名的文件系统/对象存储后端及交付模式；为空时保持旧 weights PVC |
| `transfer.enabled` / `mode` / `namespace` / `concurrency` | `true` / `job` / `taas-jobs` / `4` | 以 Kubernetes Job 执行搬运；`inline` 为旧路径 |
| `transfer.image.name` / `tag` | `taas-transfer` / `""` | 搬运 Job 镜像 |
| `transfer.serviceAccount.create` | `true` | 创建 transfer 命名空间、ServiceAccount 与进度 ConfigMap Role |
| `transfer.job.*` / `resources` / `progressInterval` | `2` / `21600` / `86400` / `{}` / `5s` | Job 生命周期、容器资源、进度采样 |
| `warmup.enabled` | `false` | 开启 KServe 本地缓存与感知调度的亲和；节点组在控制台运行时创建 |
| `warmup.scheduling.mode` / `weight` | `preferred` / `100` | `preferred`、`required` 或 `disabled`；weight 仅 preferred 生效 |
| `warmup.eviction.policy` / `maxModelsPerNode` / `minFreeBytes` | `lru` / `20` / `10737418240` | 缓存保留策略与容量上限 |
| `rdma.enabled` / `deviceClass` | `true` / `taas-rdma` | 推理 Pod 申请 RDMA 设备所用的 DRA `DeviceClass`；`rdma.requireLinkUp` 只接受节点报告为 up 的链路，`rdma.selector` 可覆盖内置 CEL 表达式（用于固定网卡或 PCI 地址） |
| `rdma.additionalDeviceClasses` | `[]` | 额外的 `DeviceClass`，每条 rail 一个；一条 rail 就是一个三层网络，因此只固定同一子网内的端口（通常每台主机一个端口，而不是一张卡的两个端口）；在服务的 `rdma.device_class` 中指定所属 rail 的类，保证同一副本的 Pod 取自同一条 rail |
| `controller.config.controller.rdma.deviceClass` | `taas-rdma` | 服务开启 RDMA 但未指定设备类时继承的类；必须与 `rdma.deviceClass` 一致 |
| `dependencies.keycloak.mode` | `disabled` | `disabled`、`internal`（Chart 置备 Keycloak）或 `external` |
| `dependencies.keycloak.external.*` | — | `issuer`、`clientId`、`clientSecret`、`redirectUri`（seed 进 SSO 提供商记录） |
| `dependencies.keycloak.internal.redirectUri` / `webOrigin` | 本机地址 | `mode: internal` 时控制台的公网地址 |
| `auth.seedSso.adminLocalPassword` | `Pass4admin` | seed 的平台管理员 `admin` 的初始密码 |
| `harbor.hostname` / `project` / `username` | `""` / `taas` / `""` | 内部镜像仓库；`hostname` 为空时镜像导入与上传关闭（`taasServer.harbor.*` 为兼容别名） |
| `harbor.password` / `existingSecret` / `existingSecretKey` | `""` / `""` / `harbor-password` | 推送凭据，可用内联值或已有 Secret |
| `harbor.uploadMaxArchiveBytes` | `0`（8 GiB） | 上传端点接受的镜像包大小上限 |
| `dataPlane.enabled` / `hostname` | `false` / `""` | 通过 Chart 创建的 `taas-inference` Gateway 与 EnvoyProxy 以某个域名发布推理网关 |
| `dataPlane.epp.enabled` | `false` | 自托管模型走 KServe `InferencePool`/endpoint picker；数据面 Gateway 必须运行 Envoy AI Gateway 扩展 |
| `dataPlane.parentRef.name` / `namespace` / `sectionName` | `taas-inference` / 发布命名空间 / `https` | 为推理域名终止 TLS 的 Gateway |
| `gatewayPlugin.enabled` / `failOpen` / `cacheTTL` / `verifyTimeout` | `false` / `false` / `30s` / `500ms` | 校验 API Key 并上报计量的 Wasm 过滤器 |
| `monitoring.prometheusURL` | `""` | Prometheus 地址；为空时回退到控制器自身采集的样本 |
| `monitoring.inferenceNamespace` | `taas-infer` | PromQL 查询限定的命名空间 |
| `monitoring.inferenceServiceMonitor.*` | 启用 | 抓取 KServe 与原生 SGLang Engine Service 的 ServiceMonitor（需要 Prometheus Operator CRD）；会补充 `namespace` / `pod` 目标标签 |
| `monitoring.gpuUtilizationMetric` / `gpuMemory*Metric` | DCGM | GPU 指标名；HAMi vGPU 集群使用 `hami_container_device_utilization_ratio` 与 `hami_vgpu_memory_*_bytes` |
| `configOverrides` | `{}` | 最后合并的原始配置文件 |

设置 `monitoring.prometheusURL` 后，Controller 也会使用该 Prometheus 实例驱动原生 SGLang PD 自动扩缩容。SGLang 提供调度器指标 `sglang:num_running_reqs` 和 `sglang:num_queue_reqs`；ServiceMonitor 会从 Kubernetes 抓取目标补充 `namespace`、`pod` 标签，使 Controller 能准确定位每个 Engine Group 的 rank-0 Pod。为保持兼容，默认仍然只自动伸缩 **Decode**，不会自动调整 Prefill 副本。需要预先安装 Prometheus Operator CRD，并确保 ServiceMonitor 标签符合 Prometheus 实例的选择器。

`values.schema.json` 校验类型、`mode` 与 `service.type` 枚举以及端口范围；无法用 Schema 表达的跨字段规则（external 依赖必须有 host、external 数据库必须提供密码或设置 `secrets.existingSecret`）由模板给出明确报错。

## 镜像仓库（Harbor）

镜像目录的导入与上传流程会把引擎镜像推送到集群自有仓库。运维只需设置两个直观的值：

```yaml
# 规范位置
harbor:
  hostname: hub.example.com        # 为空则关闭导入与上传
  project: taas                    # 导入镜像落在该 Harbor 项目
  username: admin
  existingSecret: taas-harbor-push # 保存密码的 Secret
  existingSecretKey: harbor-password
  # password: ""                   # 内联写法，不建议；优先 existingSecret
  uploadMaxArchiveBytes: 0         # 0 表示默认 8 GiB
```

`taasServer.harbor` 是旧文档写法的兼容别名；两条路径渲染出同样的 `CONFIG_IMAGE_HARBOR_*` 环境变量，
两者同时设置时以顶层 `harbor` 为准。`hostname` 为空时，控制台会禁用导入/上传并说明原因，而不是在传输
途中失败。

### 外部 Mooncake 依赖

Go TaaS 将 Mooncake 视为外部基础设施依赖，不负责创建、升级、扩缩容或删除 Mooncake Master 和 Store 工作负载。
启用 SGLang HiCache 前，需要独立部署和运维 Mooncake，并通过
`controller.config.controller.mooncake` 配置外部 Master RPC 地址和 Metadata 地址。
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

## 存储后端、搬运 Job 与模型预热

Chart 不再假设只有一块共享文件系统。`storage.backends` 声明模型版本可存放的文件系统与对象存储后端，每个后端声明 Pod 的读取方式（`mount`、`download` 或 `cache`）。不配置时仍保持旧的单 PVC 行为：chart 会用 `controller.config.controller.weights.*` 合成一个 `default` 文件系统后端。

```yaml
storage:
  defaultBackend: shared
  backends:
    shared:
      type: filesystem
      filesystem:
        existingClaim: model-weights   # 或 provision.enabled + storageClass
        mountPath: /data/weights
      delivery:
        default: mount
        allowed: [mount, cache]
    archive:
      type: objectstore
      objectStore:
        provider: s3
        endpoint: https://s3.example.com
        bucket: taas-models
        prefix: weights
        forcePathStyle: false
        credentials:
          existingSecret: archive-keys
          accessKeyKey: accessKey
          secretKeyKey: secretKey
      delivery:
        default: cache
        allowed: [cache, download]
```

文件系统后端必须提供 `filesystem.existingClaim` 或 `filesystem.provision.enabled`；`delivery.default` 必须属于 `delivery.allowed`，`cache` 还要求 `warmup.enabled`。搬运 Pod 只能挂载同命名空间的 PVC，因此 `existingClaim` 必须位于 `transfer.namespace`（chart 置备的 PVC 就创建在该命名空间）。当同一 StorageClass 把所有 PVC 解析到同一个 JuiceFS/NFS 导出（参考部署即如此）时，服务端与推理 Pod 通过各自的 claim 看到同一份权重。对象存储凭据不内联：chart 只引用 Secret，由搬运 Job 投射键值。

`transfer` 把所有大流量操作从 API Server 移到 `Job/taas-transfer-<id>`：Server 写意图行并发布消息，Controller 构建 Job，Job 通过 ConfigMap 回报进度、通过消息队列回报终态。Chart 会创建 transfer 命名空间、ServiceAccount 与仅能读写进度 ConfigMap 的 Role。

```yaml
transfer:
  enabled: true
  mode: job                 # inline 为旧行为逃生舱
  namespace: taas-jobs
  concurrency: 4
  image:
    name: taas-transfer
    tag: ""                 # 为空时使用 release 镜像 tag
  serviceAccount:
    create: true
  job:
    backoffLimit: 2
    activeDeadlineSeconds: 21600
    ttlSecondsAfterFinished: 86400
```

`transfer.mode: inline` 保留旧的进程内搬运，仅用于升级过渡；未提供 `taas-transfer` 镜像时也会自动回退。

`warmup` 开启 `LocalModelCache`/`LocalModelNodeGroup` 创建与感知调度的能力。预热节点组**不是 Helm 值**：平台管理员在“运维 > 预热节点组”中创建，模型服务写入 PostgreSQL，Controller 落地 KServe `LocalModelNodeGroup`。Controller 在 `WarmModel` 时创建缓存，并在模型已预热到某些节点时向 `LLMInferenceService` 注入节点亲和：

```yaml
warmup:
  enabled: true
  scheduling:
    mode: preferred          # preferred、required 或 disabled
    weight: 100              # 1-100，仅 preferred 生效
  eviction:
    policy: lru
    maxModelsPerNode: 20
    minFreeBytes: 10737418240
```

每个节点组要求对应节点运行 KServe local-model agent，`nodeSelector` 就是把节点组绑定到该节点池的方式。升级后必须在控制台至少创建一个节点组，才能发起首次预热。`scheduling.mode: required` 会让部署等待已预热节点，适合延迟敏感模型，但节点排空时存在容量风险；默认 `preferred` 可降级到冷节点。

控制台提供“运维 > 存储后端”（含交付方式与节点缓存提示）和“运维 > 预热节点组”，并把模型预热与模型搬运合并到“模型”页的标签中。

## 共享模型权重

推理 Pod 与控制面必须读取同一份模型权重。控制器会在其管理的命名空间内创建 PVC（`controller.config.controller.weights.pvcName`），从 `controller.config.controller.weights.storageClass` 置备——参考部署中是支持 `ReadWriteMany` 的 JuiceFS StorageClass。该值为空时使用集群默认 StorageClass，而默认 StorageClass 很少支持 `ReadWriteMany`：除冒烟测试外都应显式设置，并通过 `taasServer.extraVolumes` / `taasServer.extraVolumeMounts` 将同一文件系统挂载进服务端，同时配合 `taasServer.config.model.weightsDir`。

## 生产环境检查清单

* PostgreSQL、Redis、RabbitMQ 使用 `dependencies.*.mode: external`（或由 Chart 之外的 Operator 管理）；内置实例是单副本且以 `Recreate` 策略重启。
* 设置 `secrets.existingSecret`，并为其提供强随机的 `webhook-secret-encryption-key`、`provider-secret-encryption-key` 与 `payment-secret-encryption-key`——留空会让平台退回到其文档中说明的开发密钥。
* 若启用真实支付渠道（当前为 Stripe Checkout），在支付页添加 `stripe` 渠道并在 Stripe 控制台注册 `<控制台公共地址>/api/v1/billing/payment-callbacks/<渠道 ID>`，订阅 `checkout.session.completed`、`checkout.session.async_payment_succeeded`、`checkout.session.async_payment_failed` 与 `checkout.session.expired`；生产回调端点必须使用 HTTPS。`payment-secret-encryption-key` 必须在升级/重装之间保持稳定，否则既有渠道的凭据无法解密。
* 远程数据库设置 `dependencies.postgresql.external.sslMode` 为 `require` 或 `verify-full`。
* 当 Redis/RabbitMQ 可被集群外部访问时，保持 `dependencies.redis.internal.auth.enabled: true`，或使用 `dependencies.rabbitmq.mode: external`（亦或带认证的内置实例）。
* 将 `controller.config.controller.weights.storageClass` 设置为支持 `ReadWriteMany` 的 StorageClass。
* 为两个组件以及每个内置依赖设置 `resources` 的 requests/limits。
* 控制台需要从集群外访问时，使用 `taasServer.service.type: LoadBalancer`（或 Ingress）并在网关前启用 TLS。

## 卸载

```bash
helm uninstall taas --namespace taas
```

Release 的 Secret（生成的凭据）与推理命名空间（带 `helm.sh/resource-policy: keep`）会保留，因此运行中的推理负载与后续重新安装都不受影响。确认不再需要时可显式删除。
