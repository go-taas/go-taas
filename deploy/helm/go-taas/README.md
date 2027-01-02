# go-taas Helm chart

Deploys the Go TaaS control plane into Kubernetes and makes every
third-party dependency connection a value: the chart either provisions a
single-replica PostgreSQL / Redis / RabbitMQ / Keycloak instance itself, or
connects the control plane to an operator-managed service.

## What the chart deploys

| Resource | Source | Notes |
| --- | --- | --- |
| `Deployment/<release>-server` | always | `taas-server`: gRPC (9090), REST gateway (9091), metrics/health (9092). The server image is API-only; the frontend is not embedded. |
| `Service/<release>-server` | always | ClusterIP by default; the gRPC and monitor ports are published too |
| `Deployment/<release>-console` | `console.enabled` | `taas-console`: the standalone frontend (nginx serving the Vite bundle), proxying `/api/` to the server's gateway |
| `Service/<release>-console` | `console.enabled` | ClusterIP by default; the console's HTTP port |
| `Gateway/taas-console`, `HTTPRoute/taas-console`, `EnvoyProxy/taas-console` | `console.gateway.enabled` | the control-plane entry: TLS for `console.hostname`, routes `/api/` straight to the server gateway and `/` to the console Service, and pins the Envoy Service/Deployment to `taas-console` |
| `Gateway/taas-inference`, `EnvoyProxy/taas-inference` | `dataPlane.enabled` | the data-plane entry: TLS for the inference hostname with its own Envoy Service/Deployment; the server publishes `HTTPRoute/taas-data-plane` on it |
| `Deployment/<release>-model-router` | `modelRouter.enabled` | `taas-model-router`: sends a chat completion for a provider-backed model to the provider and everything else to the inference gateway |
| `Service/<release>-model-router` | `modelRouter.enabled` | ClusterIP; the router's HTTP port, a backend of the data-plane route |
| `ServiceAccount`, `ClusterRole`, `ClusterRoleBinding` | `controller.rbac.create` | the permissions the controller needs to reconcile inference workloads |
| `Deployment/<release>-controller` | always | consumes the desired-state stream and drives Kubernetes |
| `Namespace/<inference namespace>` | `controller.createNamespace` | the namespace the controller manages, taken from `controller.config.controller.namespace` |
| `Secret/<release>-secrets` | unless `secrets.existingSecret` | dependency passwords and the at-rest encryption keys |
| `ConfigMap/<release>-config-overrides` | `configOverrides` | raw configuration file merged after the image defaults |
| PostgreSQL / Redis / RabbitMQ / Keycloak `Deployment` + `Service` + `PersistentVolumeClaim` | per dependency `mode: internal` | single-replica instances for evaluation and small installs |

The chart creates no Ingress. For HTTP(S) exposure it can own both Gateways
(`console.gateway.enabled`, `dataPlane.enabled`), each with its own
`EnvoyProxy`; otherwise use `console.service.type` / `taasServer.service.type`
(`ClusterIP`, `NodePort`, `LoadBalancer`) or add your own Ingress in front of
the Service.


## Native SGLang PD runtime

SGLang services using the `pd` topology are reconciled by the controller's
Kubernetes-native runtime: separate Prefill and Decode StatefulSets, role
headless/discovery Services, and an SGLang Router are created and removed as
one service lifecycle. vLLM continues through the KServe `LLMInferenceService` lifecycle; engines
without a native controller path continue through their existing lifecycle.
The controller-side runtime autoscaler publishes ordinary desired-state events
and uses the same reconciler for replica updates. Decode is autoscaled by
default; Prefill autoscaling is opt-in per service with `prefill_enabled: true`.
When Prometheus is configured, SGLang PD load is collected from fresh queue and
running-request metrics on ready rank-0 Pods. Native PD roles retain at least
one Engine Group and do not support scale-to-zero.

The controller must have the permissions rendered by
`controller.rbac.create: true`. In particular, native PD needs StatefulSet,
Service, ServiceAccount, Role and RoleBinding access in the inference
namespace. If `controller.rbac.existingClusterRole` is used, grant the full
rule set from `templates/rbac-controller.yaml` to that role.

Keep `controller.leaderElection.enabled: true` when running multiple
controller replicas (the chart default). Only the lease holder consumes
desired-state events and runs the autoscaler, preventing competing autoscaler
decisions and concurrent lifecycle operations. A single-replica deployment
may disable leader election if it does not need HA.

## Inference gateway plugin (authentication and metering)

`gatewayPlugin.enabled` adds a Wasm filter to the inference gateway that
verifies API keys and reports token usage, so inference traffic is
authenticated at the data plane instead of being forwarded unverified.
It is **off by default**: enabling it makes the gateway start rejecting
unverified requests, which is a behaviour change an existing install should
choose deliberately.

```yaml
gatewayPlugin:
  enabled: true
  # The chart generates a shared token into the release Secret when this is
  # empty; set it to reuse a token you manage.
  token: ""
  protectedPrefixes: ["/v1/"]
  cacheTTL: 30s          # how long a verdict is reused (per Envoy worker)
  verifyTimeout: 500ms   # exceeding it fails closed
  failOpen: false        # a broken plugin blocks traffic rather than admitting it
  internalHostname: taas-internal.invalid   # route the filter calls; not in DNS
```

What it deploys: a dedicated data-plane `Gateway`, an `EnvoyExtensionPolicy`
targeting the data-plane `HTTPRoute`, and an `HTTPRoute` for the plugin's own
internal calls. The filter artifact is built into the server image and served
from it, so one release produces one plugin version. Changing the artifact
requires a restart of the data-plane Envoy deployment — Envoy caches the Wasm
VM per worker, and a restart is also what re-fetches the code. On a fresh
install this is automatic.

## Provider-backed models on the data plane

`modelRouter.enabled` deploys the model router and points the chat endpoint at
it. Without it, a model the platform sells from a provider answers "model does
not exist" on the OpenAI-compatible endpoint: the serving gateway picks a
backend by the model a request names, and nothing serves a provider model.

```yaml
modelRouter:
  enabled: true
  replicaCount: 2        # stateless; two so a rollout does not interrupt inference
  refreshInterval: 30s   # how soon a newly published provider model becomes callable
  requestTimeout: 600s   # matches the routing rule's timeout
```

The router asks the server which catalog models are provider-backed every
`refreshInterval` and forwards those to the server's provider proxy; every
other model goes to the inference gateway exactly as before. Authentication,
rate limits and model allow-lists stay on the gateway, which runs before this
hop, so turning the router on does not move any enforcement.

It requires `dataPlane.enabled` (the router is a backend of that route) and
`gatewayPlugin.enabled` (the provider proxy is behind the plugin's shared
secret). The plugin authenticates the caller first, then the router decides
the upstream; a request that skips the plugin is not routed here at all.

## One Gateway per plane

The chart can own both north-south Gateways, each with its own `EnvoyProxy`
(and therefore its own Envoy Service and Deployment), so management and
inference traffic never share a proxy or a lifecycle:

| | Control plane | Data plane |
| --- | --- | --- |
| Gateway | `taas-console` (this chart, `console.gateway.enabled`) | `taas-inference` (this chart, `dataPlane.enabled`) |
| Route | `HTTPRoute/taas-console` (this chart) | `HTTPRoute/taas-data-plane` (published by the server) |
| Serves | the console hostname: `/api/` straight to the server gateway, `/` to the console Service | only the inference hostname |
| EnvoyProxy → Envoy Service/Deployment | `taas-console` | `taas-inference` |
| Address | its own LoadBalancer address | its own LoadBalancer address |

Both gateways are **opt-in**: the default render creates no Gateway API or
Envoy Gateway objects. Each needs the Gateway API CRDs and Envoy Gateway
installed, and a TLS Secret in the release namespace covering its hostname.

### Control-plane Gateway (`taas-console`)

```yaml
console:
  hostname: taas.example.com
  gateway:
    enabled: true
    name: taas-console          # Gateway, HTTPRoute and EnvoyProxy name
    className: eg
    tlsSecretName: taas-console-tls
    requestTimeout: 900s        # model/image uploads are long single requests
    envoyService:
      loadBalancerIP: 10.0.0.10 # optional; keeps DNS valid across re-creation
```

The chart creates three objects for the control plane: the `Gateway`, the
`HTTPRoute` that attaches to its `https` listener, and the `EnvoyProxy` that
pins the proxy's Service and Deployment to `taas-console`. The route splits the
console hostname by path:

| Path | Backend | Why |
| --- | --- | --- |
| `/api/` | `<release>-server` Service, port `taasServer.service.gateway.port` (9091) | API traffic goes straight to the server's REST gateway instead of hopping through the console's nginx |
| `/` | `<release>-console` Service, port `console.service.port` (8080) | SPA assets and history fallback (`/`, `/admin/...`) |

The trailing slash on `/api/` is load-bearing: browser-side SPA routes such as
`/api-keys` and `/api-docs` must stay on the console backend. Both rules use
`console.gateway.requestTimeout` (900s), because model and image uploads are
long single requests on `/api/`. The console image still proxies `/api/` itself
for direct Service exposure (port-forward, NodePort, LoadBalancer); on this
Gateway the API never takes that extra hop. The listener pins `console.hostname`
(the hostname is a chart value, unlike the inference hostname), so a mismatch
cannot silently serve another site's certificate.

1. Create the TLS Secret in the release namespace:

   ```bash
   kubectl -n <namespace> create secret tls taas-console-tls \
     --cert=fullchain.pem --key=privkey.pem
   ```

   Override the name with `console.gateway.tlsSecretName`.

2. Find the control-plane Gateway's address and point `console.hostname` at
   it:

   ```bash
   kubectl -n <namespace> get gateway taas-console \
     -o jsonpath='{.status.addresses[0].value}'
   ```

The address differs from the inference Gateway's; pointing the console
hostname at `taas-inference` returns 404 because inference has no console
route. With an internal Keycloak, set `dependencies.keycloak.internal.redirectUri`
and `webOrigin` to the console URL. On an air-gapped cluster set
`console.gateway.envoyImage` (and `dataPlane.gateway.envoyImage` for the
data-plane proxy) to the mirrored Envoy image: Envoy Gateway's default Envoy
image is pulled from its own registry, which an offline node cannot reach.
When `console.gateway.enabled` is false (the default), expose the console
through the platform Gateway or a Service as described under
[Exposing the console](#exposing-the-console).

### Data-plane Gateway (`taas-inference`)

`dataPlane.enabled` creates the data-plane `Gateway` alongside its own
`EnvoyProxy`. It uses the Envoy Gateway GatewayClass
(`dataPlane.gateway.className`, `eg` by default) and does **not** pin the
inference hostname on its listener: the hostname is a console setting the
server applies to the route, so changing it does not need a Helm upgrade.

Two things an operator must provide:

1. **A TLS Secret in the release namespace** covering the inference hostname:

   ```bash
   kubectl -n <namespace> create secret tls taas-inference-tls \
     --cert=fullchain.pem --key=privkey.pem
   ```

   The chart does not manage it because certificates outlive releases and are
   usually rotated by whoever owns DNS. Override the name with
   `dataPlane.gateway.tlsSecretName`.

2. **A DNS record for the inference hostname pointing at the data-plane
   Gateway's address**, which differs from the console's:

   ```bash
   kubectl -n <namespace> get gateway taas-inference \
     -o jsonpath='{.status.addresses[0].value}'
   ```

   Pointing it at the console's gateway returns 404: inference has no route
   there any more.

If `gatewayPlugin.pluginSha256` is set, the policy refuses an artifact whose
digest differs. Leave it empty when the URL points at this release's own
server: Helm applies the policy before the new pods serve the new artifact,
so a pinned digest fails the first reconcile until the rollout finishes.

An install with the plugin **disabled** is unchanged: the gateway forwards
requests, with or without a bearer token, exactly as before.

Project links: [website](https://go-taas.com) ·
[documentation](https://go-taas.com/docs.html) ·
[source](https://github.com/go-taas/go-taas) ·
[support](https://github.com/go-taas/go-taas/discussions).

## SSO and the bundled Keycloak

`dependencies.keycloak.mode` has three values, and only the last two install
anything:

| Mode | What happens |
| --- | --- |
| `disabled` (**default**) | no IdP is deployed or seeded; the platform's own account store is the only sign-in path, and the seeded `admin` account is how you log in |
| `internal` | the chart provisions a single-replica Keycloak; on first start `taas-server` seeds the `go-taas` realm's client (`go-taas-console`) and an `admin`/`admin` user (with the `admin` realm role), and the auth Migrate hook inserts the matching SSO provider row |
| `external` | no Keycloak is deployed; the issuer/client/redirect URI in `dependencies.keycloak.external` are seeded into the provider row so the console can sign in against your IdP |

The seeded **local** account (`admin` + `auth.seedSso.adminLocalPassword`) is
created in every mode, because the platform's own account store must work
without an external IdP. With `internal`, `admin`/`admin` is the *Keycloak*
account and the local password still applies to the local account.

To expose the console behind a gateway or Ingress, set the redirect URI and
web origin to the public URL:

```yaml
dependencies:
  keycloak:
    internal:
      redirectUri: "https://taas.example.com/api/v1/auth/sso/*"
      webOrigin: "https://taas.example.com"
```

The bundled Keycloak runs as uid 1000; the chart sets `fsGroup: 1000` so the
data PVC is writable, and exposes the health endpoints on the management port
(`dependencies.keycloak.internal.managementPort`, default 9000) which the
readiness/liveness probes use.

To use an existing IdP instead of the bundled one, set
`dependencies.keycloak.mode: external` and provide the issuer, client id,
client secret, and redirect URI. The chart then skips the Keycloak
Deployment/Service/PVC and points the SSO seed at the external IdP.

> **Production note**: the credentials created by the seed are for evaluation
> only — the local administrator's `auth.seedSso.adminLocalPassword` and, with
> `mode: internal`, Keycloak's `admin`/`admin`. Change both before exposing the
> console publicly: the local password from the account's profile page (or the
> values file before the first install), the Keycloak one in the Keycloak admin
> console. To run without the IdP entirely, leave `dependencies.keycloak.mode:
> disabled` (the default).

### Seeded local admin account

On first boot the platform seeds an `admin` account **in its own account
store** (no external IdP required): the initial password is Argon2id-hashed
into the `users` table. Set it with the first-class value
`auth.seedSso.adminLocalPassword` (default `Pass4admin`):

```bash
helm upgrade --install taas deploy/helm/go-taas --namespace taas \
  --set auth.seedSso.adminLocalPassword='YourStr0ng!Pass'
```

The password must satisfy the platform policy: at least 8 characters and at
least three of uppercase, lowercase, digit, and special character. The seed is
idempotent — it only fills a missing password, so an operator-changed password
is never overwritten. Platform administrators are exempt from the login email
verification code, so the bootstrap admin can always sign in.

## Resource labels

Every resource the chart creates carries the Kubernetes recommended labels:

| Label | Value |
| --- | --- |
| `helm.sh/chart` | `<chart>-<version>` |
| `app.kubernetes.io/name` | chart name (`go-taas`, overridable with `nameOverride`) |
| `app.kubernetes.io/instance` | release name |
| `app.kubernetes.io/version` | chart `appVersion` |
| `app.kubernetes.io/managed-by` | `Helm` for chart resources, `taas-controller` for resources the controller creates |
| `app.kubernetes.io/part-of` | `go-taas` |
| `app.kubernetes.io/component` | `server`, `controller`, `postgresql`, `redis`, `rabbitmq`, or `keycloak` |

Platform-specific keys use the project's own DNS prefix, `go-taas.com/`, taken
from the official website. Never use a domain the project does not own (the
retired `taas.go-taas.github.io/` and `go-taas.io/` prefixes), because a label
prefix is expected to be resolvable by whoever consumes it.

| Key | Set on | Meaning |
| --- | --- | --- |
| `go-taas.com/service-id` | inference Deployment, Service, pods, ModelClaim | owning inference service |
| `go-taas.com/replica-index` | inference pods | masked replica index |
| `go-taas.com/accelerator`, `go-taas.com/accelerator-type` | nodes (optional) | override the accelerator vendor or card type when the vendor operator publishes no usable label; inference pods schedule on the vendor's own `present`/`product` labels |
| `go-taas.com/driver-version`, `go-taas.com/device-plugin` | nodes | accelerator driver and device-plugin health signals |
| `go-taas.com/model`, `go-taas.com/model-id`, `go-taas.com/origin` | ModelClaim | model name, catalog id, and whether the claim came from a service or a registration |
| `go-taas.com/task-type`, `go-taas.com/task-id` | image warmup Job | warmup task identity |
| `go-taas.com/model-transfer`, `go-taas.com/model-transfer-id` | model transfer Job | transfer identity and owning row |
| `go-taas.com/model-warmup-seed`, `go-taas.com/model-warmup-node`, `go-taas.com/model-cache-id` | warmup seed Job | seed job identity, target node, and cache row |
| `go-taas.com/model-name`, `go-taas.com/model-version`, `go-taas.com/source-uri`, `go-taas.com/backend` | `LocalModelCache` annotations | warmup cache source metadata |
| `go-taas.com/role` | compose cluster resources | static role of a volume, secret, or namespace |
| `go-taas.com/vgpu-pool` | nodes | vGPU pool membership (`vgpu.hami.poolLabelPrefix`, configurable) |

Keys used in selectors are an API surface: changing one rolls the affected
workloads, so it is treated as a migration, not a rename. `taasServer.podLabels`,
`controller.podLabels`, and the dependency `podLabels` values add labels without
overriding the ones above.

## Requirements

* Kubernetes 1.25+ with a default StorageClass
* Helm 3.8+ (the templates use `dig`) or Helm 4.x
* permission to create cluster-scoped objects (the chart installs ClusterRoles
  and a ClusterRoleBinding)

### Third-party components

The chart deploys the platform, not its infrastructure. These are installed
separately, with their own charts and their own documentation:

| Component | Needed for | Chart values that depend on it | Official installation guide |
| --- | --- | --- | --- |
| Gateway API CRDs + Envoy Gateway | the chart-owned control-plane and data-plane Gateways, and the data-plane gateway plugin | `console.gateway.enabled`, `dataPlane.enabled`, `gatewayPlugin.enabled`, `modelRouter.enabled` | [Gateway API](https://gateway-api.sigs.k8s.io/guides/) · [Envoy Gateway](https://gateway.envoyproxy.io/docs/install/install-helm/) |
| Envoy AI Gateway (extension) | serves `InferencePool` backends and injects the endpoint picker; required by `dataPlane.epp.enabled` | `dataPlane.epp.enabled` | [Envoy AI Gateway](https://aigateway.envoyproxy.io/) |
| KServe | inference serving: `LLMInferenceService` (model replicas, canary releases, traffic split) | `dataPlane.backend`, `controller.config.runtime.gateway.*` | [KServe](https://kserve.github.io/docs/) |
| Volcano | gang scheduling and priority preemption; the PriorityClasses the values name | `controller.config.controller.scheduling` | [Volcano](https://volcano.sh/en/docs/installation/) |
| JuiceFS CSI (or any ReadWriteMany class) | one model-weights filesystem shared by the server and the inference pods | `controller.config.controller.weights.storageClass`, `taasServer.extraVolumes` | [JuiceFS CSI](https://juicefs.com/docs/csi/getting_started/) |
| Harbor (optional) | image import / upload into your own registry | `taasServer.harbor` | [Harbor](https://goharbor.io/docs/2.11.0/install-config/) |
| kube-prometheus-stack (optional) | the metrics and latency pages | `monitoring.prometheusURL` | [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack) |
| HAMi (optional) | GPU slicing only (vGPU partitioning); its heterogeneous accelerator management, device plugin and scheduler are not used | `vgpu.hami.*` (config file) | [HAMi](https://project-hami.io/docs/get-started/deploy-with-helm) |
| cert-manager (optional) | issuing the console and inference certificates | — | [cert-manager](https://cert-manager.io/docs/installation/helm/) |

Defaults keep the requirements at zero: `console.gateway.enabled`,
`dataPlane.enabled`, `gatewayPlugin.enabled` and `taasServer.harbor.hostname`
are off/empty, and an empty
`controller.config.controller.scheduling` leaves inference pods on the cluster's
default scheduler. The step-by-step path, including the cluster preparation the
chart cannot do for you, is the
[installation guide](../../../site/docs/getting-started/installation.md).

## Install

```bash
helm install taas deploy/helm/go-taas \
  --namespace taas --create-namespace \
  --set auth.seedSso.adminLocalPassword='<YourStr0ng!Pass>'
```

With no further overrides the release provisions PostgreSQL, Redis and RabbitMQ
in cluster, generates their credentials (and the encryption master keys)
into the chart Secret, and wires the control plane to them. Keycloak is **not**
deployed by default (`dependencies.keycloak.mode: disabled`): the platform seeds
the administrator `admin` in its own account store with the password from
`auth.seedSso.adminLocalPassword`, so the console is usable without an IdP. Set
the password to satisfy the policy (>= 8 characters, at least three of
upper/lower/digit/symbol). The namespace managed by the controller is
`taas-infer`.

Resource names carry the release name and the chart name: release `taas` + chart
`go-taas` gives `taas-go-taas-server`, `taas-go-taas-controller`,
`taas-go-taas-postgresql`, and so on. Discover the server Service when in doubt:

```bash
kubectl --namespace taas get svc -l app.kubernetes.io/component=server
kubectl --namespace taas port-forward svc/taas-go-taas-console 8080:8080
# console: http://127.0.0.1:8080/ · admin console: http://127.0.0.1:8080/admin
# sign in as "admin" with auth.seedSso.adminLocalPassword
```

### Exposing the console

The chart deploys the console as its own `Deployment/<release>-console` and
`Service/<release>-console` (nginx serving the Vite bundle, proxying `/api/` to
the server's gateway). With `console.gateway.enabled` the chart also creates the
control-plane `Gateway/taas-console`, its `HTTPRoute` and its `EnvoyProxy`, and
you only supply the TLS Secret and DNS; the route sends `/api/` directly to the
server gateway and `/` to the console Service (see
[One Gateway per plane](#one-gateway-per-plane)). Otherwise attach the console
to the Gateway that terminates TLS for your hostname. The example below keeps
the same split so API requests do not hop through nginx; routing `/` alone to
the console Service also works because its nginx proxies `/api/` (see
[Gateway API and Envoy Gateway](../../../site/docs/getting-started/installation.md#31-gateway-api-and-envoy-gateway)):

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
          name: <release>-server
          port: 9091
      timeouts:
        request: 900s      # model and image uploads are long single requests
    - matches:
        - path:
            type: PathPrefix
            value: /
      backendRefs:
        - kind: Service
          name: <release>-console
          port: 8080
      timeouts:
        request: 900s
```

The console proxies `/api/` to the server's gateway (`TASS_PROXY_PASS`,
defaulting to the `<release>-server` service) when it is reached directly, so a
single `/` rule to the console also works; the split above avoids that extra
hop on the public host. Alternatively set `console.service.type: NodePort` or
`LoadBalancer` and put your own proxy in front of it; terminate TLS somewhere
before the console.

The server fails fast when a dependency is unreachable and Kubernetes restarts
it, so on a fresh install it may restart once or twice while the in-cluster
PostgreSQL, Redis and RabbitMQ finish starting; the rollout converges without
intervention. The controller has no probes: it speaks no HTTP and its image
carries no shell.

## Connecting to external dependencies

Set a dependency's `mode` to `external` and describe the connection in its
`external` block. Modes are per dependency, so a managed database can sit
next to the in-cluster cache:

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
      password: ""              # prefer secrets.existingSecret
      sslMode: require

  redis:
    mode: external
    database: 1                 # logical database index
    external:
      host: taas-valkey.example.cache.amazonaws.com
      port: 6379
      password: ""

  rabbitmq:
    mode: external
    namespace: taas-prod        # isolates subjects/topics per environment
    external:
      url: amqp://guest:guest@rabbitmq.example.internal:5672/
```

The chart then renders nothing for those dependencies and points the control
plane at the configured endpoints through `CONFIG_*` environment variables
(`CONFIG_DB_MASTER_HOST`, `CONFIG_REDIS_HOST`, `CONFIG_MQ_URL`, ...).

### Credentials from an existing Secret

Set `secrets.existingSecret` to keep credentials out of the values file
(External Secrets, Sealed Secrets, Vault, ...). The chart then creates no
Secret and reads these keys from it:

| Key | Used for |
| --- | --- |
| `postgresql-password` | `CONFIG_DB_MASTER_PASSWORD` |
| `redis-password` | `CONFIG_REDIS_PASSWORD` (`""` when the instance has no auth) |
| `webhook-secret-encryption-key` | `CONFIG_WEBHOOK_SECRETENCRYPTIONKEY` (optional; omit only if you configure the key another way) |
| `provider-secret-encryption-key` | `CONFIG_PROVIDER_SECRETENCRYPTIONKEY` (optional, same rule) |
| `payment-secret-encryption-key` | `CONFIG_BILLING_PAYMENT_SECRETENCRYPTIONKEY` (optional, same rule; protects real payment-channel PSP credentials) |

```yaml
secrets:
  existingSecret: taas-credentials
```

When the chart manages the Secret itself, the dependency passwords are
generated once and looked up on later upgrades, so a `helm upgrade` or
`helm rollback` never rotates a password the running services still use.
The Secret carries `helm.sh/resource-policy: keep`, so `helm uninstall`
leaves it for a later re-install.

## Configuration reference

Three mechanisms, highest precedence first:

1. **`taasServer.config` / `taasServer.secretConfig`** (and the same under
   `controller`) — overrides for the `configs/*.yaml` files baked into the
   image, rendered as `CONFIG_*` environment variables. Keys mirror the
   config-file paths and the leaves must be scalars:

   | Chart path | Environment variable |
   | --- | --- |
   | `taasServer.config.infer.endpointBaseURL` | `CONFIG_INFER_ENDPOINTBASEURL` |
   | `taasServer.config.model.weightsDir` | `CONFIG_MODEL_WEIGHTSDIR` |
   | `taasServer.secretConfig.image.harbor.password` | `CONFIG_IMAGE_HARBOR_PASSWORD` (from the Secret) |
   | `controller.config.controller.namespace` | `CONFIG_CONTROLLER_NAMESPACE` |
   | `controller.config.controller.weights.storageClass` | `CONFIG_CONTROLLER_WEIGHTS_STORAGECLASS` |
   | `controller.config.runtime.gateway.namespace` | `CONFIG_RUNTIME_GATEWAY_NAMESPACE` |

   A list or map under these keys fails the render with a pointer to
   `configOverrides`.

2. **`configOverrides`** — a raw configuration file mounted into both
   workloads and merged after the shipped `configs/*.yaml`
   (`/etc/taas/configs/zz-go-taas-overrides.yaml`). Use it for lists and
   maps, e.g. the image catalog seed, `auth.adminRoles` or
   `optimization.peakHours`.

3. **The `configs/*.yaml` defaults** baked into the image.

### Values

| Key | Default | Description |
| --- | --- | --- |
| `image.registry` / `image.repository` | `ghcr.io` / `go-taas/go-taas` | registry and repository path; the component name is appended |
| `image.tag` | `""` | empty uses `v<Chart.appVersion>` |
| `dependencies.postgresql.mode` | `internal` | `internal` or `external` |
| `dependencies.postgresql.maxOpenConns` / `maxIdleConns` / `connMaxLifetime` / `debug` | `32` / `8` / `30m` / `false` | connection pool tuning, both modes |
| `dependencies.postgresql.external.*` | — | `host`, `port`, `database`, `username`, `password`, `sslMode` |
| `dependencies.postgresql.internal.*` | — | `image`, `auth`, `persistence`, scheduling, resources |
| `dependencies.redis.mode` | `internal` | `internal` or `external` |
| `dependencies.redis.database` | `0` | logical database index |
| `dependencies.redis.maxIdle` / `maxActive` / `idleTimeout` | `8` / `64` / `5m` | connection pool tuning, both modes |
| `dependencies.redis.external.*` | — | `host`, `port`, `password` |
| `dependencies.redis.internal.auth.enabled` | `true` | require a password on the provisioned instance |
| `dependencies.rabbitmq.mode` | `internal` | `internal` or `external` |
| `dependencies.rabbitmq.driver` / `namespace` | `rabbitmq` / `taas` | message-queue driver and subject namespace |
| `dependencies.rabbitmq.external.url` | — | full connection URL (may embed credentials) |
| `dependencies.rabbitmq.internal.port` | `5672` | AMQP client port |
| `dependencies.*.internal.persistence.enabled` / `size` / `storageClass` | `true` / `10Gi`-`8Gi` / `""` | storage of the provisioned instance |
| `secrets.existingSecret` | `""` | pre-existing Secret with the credentials above |
| `secrets.webhookSecretEncryptionKey` / `providerSecretEncryptionKey` | `""` | empty generates a random key |
| `taasServer.enabled` / `replicaCount` | `true` / `1` | deploy the control-plane server |
| `taasServer.service.type` | `ClusterIP` | `ClusterIP`, `NodePort` or `LoadBalancer` |
| `taasServer.service.gateway.port` | `9091` | REST gateway: backend of the control-plane `/api/` route and the console proxy target |
| `taasServer.service.grpc.enabled` / `port` | `true` / `9090` | gRPC API |
| `taasServer.service.monitor.enabled` / `port` | `true` / `9092` | Prometheus metrics and `/healthz` |
| `taasServer.args` | `[]` | extra container arguments |
| `taasServer.config` / `secretConfig` | `{}` | `configs/*.yaml` overrides |
| `taasServer.extraEnv` / `extraVolumes` / `extraVolumeMounts` | `[]` | escape hatches for a shared weights filesystem, a `secretKeyRef`, ... |
| `taasServer.batchStore` | `{enabled: true, existingClaim: ""}` | writable `/data/batch` volume for batch inference; an `emptyDir` by default, or an existing PVC for durable/shared storage |
| `taasServer.livenessProbe` / `readinessProbe` | enabled | HTTP probes on the monitor port |
| `console.enabled` / `replicaCount` | `true` / `1` | deploy the standalone frontend (nginx) |
| `console.service.type` / `port` | `ClusterIP` / `8080` | the console's Service |
| `console.hostname` | `""` | public console hostname; required when `console.gateway.enabled` is true |
| `console.gateway.enabled` | `false` | create the control-plane `taas-console` Gateway, console HTTPRoute and EnvoyProxy |
| `console.gateway.name` / `className` / `tlsSecretName` | `taas-console` / `eg` / `taas-console-tls` | Gateway object name, GatewayClass and the TLS Secret covering `console.hostname` |
| `console.gateway.envoyImage` / `requestTimeout` | `""` / `900s` | Envoy image override for the control-plane proxy; request timeout of both control-plane route rules (`/api/` and `/`) |
| `console.gateway.envoyProxy.apiVersion` | `config.gateway.envoyproxy.io/v1alpha1` | API version of the control-plane EnvoyProxy (`gateway.envoyproxy.io/v1alpha1` on older Envoy Gateway) |
| `console.gateway.envoyService.loadBalancerIP` | `""` | pin the control-plane Envoy Service address |
| `console.proxyPass` | `""` | the gateway `/api/` is proxied to when the console Service is reached directly; defaults to the server service |
| `console.extraEnv` / `extraVolumes` / `extraVolumeMounts` | `[]` | escape hatches for the console pod |
| `controller.enabled` / `replicaCount` | `true` / `2` | deploy the reconciler; two replicas for high availability |
| `controller.leaderElection.enabled` | `true` | elect one active replica through a `coordination.k8s.io` Lease; required whenever `replicaCount` > 1, since without it every replica consumes the whole stream |
| `controller.leaderElection.leaseName` / `namespace` | `""` / `""` | Lease name and namespace; empty uses the controller name and the release namespace |
| `controller.leaderElection.leaseDuration` / `renewDeadline` / `retryPeriod` | `15s` / `10s` / `2s` | client-go election timings; `renewDeadline` must stay well below `leaseDuration` |
| `controller.podDisruptionBudget.enabled` / `minAvailable` | `true` / `1` | keep one replica reconciling while a node drains (only rendered when `replicaCount` > 1) |
| `controller.rbac.create` | `true` | create the ClusterRole and its binding, plus the namespaced Lease Role when leader election is on |
| `controller.rbac.existingClusterRole` | `""` | bind an existing ClusterRole instead |
| `controller.createNamespace` | `true` | create the managed inference namespace |
| `controller.config.controller.namespace` | `taas-infer` | namespace the controller manages |
| `controller.config.controller.sglangRouterImage` | `lmsysorg/sgl-router:latest` | standalone Rust Router image for native SGLang PD; pin a tested tag in production |
| `configOverrides.controller.sglangRouterArgs` | `[]` | extra `sgl-router` arguments, e.g. external KV indexer or cache-aware routing |
| `controller.config.controller.mooncake.enabled` | `false` | Enable consumption of an externally managed Mooncake service for SGLang HiCache. Go TaaS does not provision or manage Mooncake infrastructure. |
| `controller.config.controller.mooncake.masterServerAddress` | `""` | External Mooncake Master RPC endpoint, including host and port. Required when Mooncake is enabled. |
| `controller.config.controller.mooncake.metadataServer` | `""` | External Mooncake HTTP metadata endpoint. Required when Mooncake is enabled. |
| `controller.config.controller.mooncake.protocol` | `rdma` | Mooncake transport protocol: `rdma` or `tcp`. |
| `controller.config.controller.mooncake.deviceName` | `""` | Optional RDMA device name, for example `mlx5_0`. Only applicable when using RDMA. |
| `controller.config.controller.mooncake.enableDecodeHiCache` | `false` | Explicitly enable Decode-side HiCache and asynchronous KV cache offload. Disabled by default. |
| `controller.config.controller.weights.*` | `model-weights` / `/data/weights` / `""` | shared weights PVC name, mount path, StorageClass |
| `controller.config.controller.scheduling.schedulerName` | `volcano` | Scheduler inference pods ask for; `volcano` turns on gang scheduling with the PodGroups the controller writes. Set `""` only on a cluster without Volcano |
| `controller.config.controller.scheduling.priorityClassHigh` / `Normal` / `Low` | `high-priority` / `normal-priority` / `low-priority` | PriorityClasses a service priority maps onto, carried by both the pod and its Volcano PodGroup. They must exist in the cluster; an empty entry leaves the pod with the cluster default class |
| `controller.config.controller.scheduling.queue` | `""` | Volcano queue the PodGroup joins; empty uses Volcano's default queue |
| `storage.defaultBackend` / `storage.backends` | `""` / `{}` | named filesystem/object-store backends and their delivery modes; empty keeps the legacy weights PVC |
| `transfer.enabled` / `mode` / `namespace` / `concurrency` | `true` / `job` / `taas-jobs` / `4` | run transfers as Kubernetes Jobs in a dedicated namespace; `inline` is the legacy path |
| `transfer.image.name` / `tag` | `taas-transfer` / `""` | the transfer Job image |
| `transfer.serviceAccount.create` | `true` | create the transfer namespace, ServiceAccount and progress-ConfigMap Role |
| `transfer.job.*` / `resources` / `progressInterval` | `2` / `21600` / `86400` / `{}` / `5s` | Job lifecycle, container resources, progress sampling |
| `warmup.enabled` | `false` | enable KServe local-model caches and inject warm-aware affinity; node groups are created at runtime in the console |
| `warmup.scheduling.mode` / `weight` | `preferred` / `100` | `preferred`, `required` or `disabled`; weight applies to preferred |
| `warmup.eviction.policy` / `maxModelsPerNode` / `minFreeBytes` | `lru` / `20` / `10737418240` | cache retention policy and capacity bounds |
| `rdma.enabled` / `deviceClass` | `true` / `taas-rdma` | the DRA `DeviceClass` inference pods request RDMA devices from; `rdma.requireLinkUp` accepts only links the node reports up, and `rdma.selector` overrides the built CEL expression (pin cards or PCI addresses) |
| `rdma.additionalDeviceClasses` | `[]` | extra `DeviceClass` objects, one per fabric rail; a rail is one L3 network, so pin the ports that share a subnet (usually one port per host, not both ports of a card); name the rail's class in a service's `rdma.device_class` so a replica's pods allocate from the same rail |
| `controller.config.controller.rdma.deviceClass` | `taas-rdma` | the class a service inherits when it enables RDMA without naming one; must match `rdma.deviceClass` |
| `dependencies.keycloak.mode` | `disabled` | `disabled`, `internal` (chart-provisioned Keycloak) or `external` |
| `dependencies.keycloak.external.*` | — | `issuer`, `clientId`, `clientSecret`, `redirectUri` (seeded into the SSO provider row) |
| `dependencies.keycloak.internal.redirectUri` / `webOrigin` | localhost values | the console's public URL when `mode: internal` |
| `auth.seedSso.adminLocalPassword` | `Pass4admin` | initial password of the seeded platform administrator `admin` |
| `harbor.hostname` / `project` / `username` | `""` / `taas` / `""` | the internal registry: image import and upload are disabled while `hostname` is empty (`taasServer.harbor.*` is an accepted alias) |
| `harbor.password` / `existingSecret` / `existingSecretKey` | `""` / `""` / `harbor-password` | push credential, inline or from an existing Secret |
| `harbor.uploadMaxArchiveBytes` | `0` (8 GiB) | largest image archive the upload endpoint accepts |
| `dataPlane.enabled` / `hostname` | `false` / `""` | publish the inference gateway under a hostname through the chart-owned `taas-inference` Gateway and its EnvoyProxy |
| `dataPlane.epp.enabled` | `false` | route self-hosted models through the KServe `InferencePool`/endpoint picker; the data-plane Gateway must run the Envoy AI Gateway extension |
| `dataPlane.parentRef.name` / `namespace` / `sectionName` | `taas-inference` / release ns / `https` | the Gateway that terminates TLS for the inference host |
| `gatewayPlugin.enabled` / `failOpen` / `cacheTTL` / `verifyTimeout` | `false` / `false` / `30s` / `500ms` | the Wasm filter that verifies API keys and reports metered usage |
| `modelRouter.enabled` / `replicaCount` / `refreshInterval` | `false` / `2` / `30s` | serves provider-backed models on the data plane by choosing between the provider and the inference gateway |
| `monitoring.prometheusURL` | `""` | Prometheus base URL; empty falls back to the controller's own samples |
| `monitoring.inferenceNamespace` | `taas-infer` | Namespace the PromQL queries scope to |
| `monitoring.inferenceServiceMonitor.*` | enabled | ServiceMonitor scraping KServe and native SGLang Engine Services (needs the Prometheus Operator CRDs); adds `namespace` / `pod` target labels |
| `monitoring.gpuUtilizationMetric` / `gpuMemory*Metric` | DCGM | GPU exporter metric names; a HAMi vGPU cluster uses `hami_container_device_utilization_ratio` and `hami_vgpu_memory_*_bytes` |
| `configOverrides` | `{}` | raw configuration file merged last |

When `monitoring.prometheusURL` is set, the Controller also uses that Prometheus endpoint for native SGLang PD autoscaling. SGLang exports the scheduler gauges `sglang:num_running_reqs` and `sglang:num_queue_reqs`; the ServiceMonitor attaches Kubernetes `namespace` and `pod` target labels so the Controller can select the rank-0 Pod of each Engine Group. The default remains **Decode-only** to preserve existing behavior. To enable independent Prefill scaling for a native SGLang PD service, set `prefill_enabled: true` in that service's autoscaling policy (via `UpdateInferenceServiceAutoscaling`). The option is per service; the global default policy does not turn it on. The Prometheus Operator CRDs must be installed, and the ServiceMonitor labels must match the Prometheus instance's selector.

`values.schema.json` validates the types, the `mode` and `service.type`
enumerations and the port ranges; cross-field rules (an external dependency
needs a host, an external database needs a password unless
`secrets.existingSecret` is set) are enforced by the templates with
actionable messages.

## Container registry (Harbor)

The image catalog's import and upload flows push engine images into the cluster's
own registry. Two obvious values are all an operator sets:

```yaml
# canonical location
harbor:
  hostname: hub.example.com        # empty disables import and upload
  project: taas                    # Harbor project imported images land in
  username: admin
  existingSecret: taas-harbor-push # a Secret holding the password
  existingSecretKey: harbor-password
  # password: ""                   # inline, discouraged; prefer existingSecret
  uploadMaxArchiveBytes: 0         # 0 = the 8 GiB default
```

`taasServer.harbor` is accepted as an alias for values files written against
earlier documentation; both paths render the same `CONFIG_IMAGE_HARBOR_*`
environment variables, and the top-level block wins when both are set. While
`hostname` is empty the console disables the import/upload actions and says why,
instead of failing halfway through a transfer.

## Storage backends, transfer Jobs and model warmup

The chart no longer assumes one shared filesystem. `storage.backends`
declares the filesystem and object-store backends a model version may live
on, and each backend declares how pods read it (`mount`, `download` or
`cache`). An install that sets nothing keeps the legacy single-PVC
behaviour: the chart synthesizes a `default` filesystem backend from
`controller.config.controller.weights.*`.

```yaml
storage:
  defaultBackend: shared
  backends:
    shared:
      type: filesystem
      filesystem:
        existingClaim: model-weights   # or provision.enabled + storageClass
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

A filesystem backend must have `filesystem.existingClaim` or
`filesystem.provision.enabled`; `delivery.default` must be one of
`delivery.allowed`, and `cache` requires `warmup.enabled`. A transfer pod
can only mount a claim from its own namespace, so an `existingClaim` must
exist in `transfer.namespace` (the chart creates a provisioned claim
there). When the same StorageClass resolves every claim to the same
JuiceFS/NFS export — the reference deployment — the server and the
inference pods see the same weights under their own claims. Object-store
credentials are never inlined: the chart only names a Secret, and the
transfer Job projects the keys.

`transfer` moves every large byte operation out of the API server and into
`Job/taas-transfer-<id>`. The server writes the intent row and publishes
it; the controller builds the Job; the Job reports progress through a
ConfigMap and its final state through the message queue. The chart creates
the transfer namespace, the service account and a Role limited to progress
ConfigMaps.

```yaml
transfer:
  enabled: true
  mode: job                 # inline is the legacy escape hatch
  namespace: taas-jobs
  concurrency: 4
  image:
    name: taas-transfer
    tag: ""                 # empty uses the release image tag
  serviceAccount:
    create: true
  job:
    backoffLimit: 2
    activeDeadlineSeconds: 21600
    ttlSecondsAfterFinished: 86400
```

`transfer.mode: inline` keeps the old in-process transfer and is intended
only as an upgrade escape hatch; a release without a `taas-transfer` image
falls back to it automatically.

`warmup` turns `LocalModelCache`/`LocalModelNodeGroup` creation and
warm-aware scheduling on. Warmup node groups are **not Helm values**: a
platform administrator creates them in **Operations > Warmup node groups**,
the model service stores them in PostgreSQL, and the controller materializes
the KServe `LocalModelNodeGroup`. The controller also creates a cache on
`WarmModel` and injects a node affinity into `LLMInferenceService` when the
model is already warm on some nodes:

```yaml
warmup:
  enabled: true
  scheduling:
    mode: preferred          # preferred, required or disabled
    weight: 100              # 1-100, preferred mode only
  eviction:
    policy: lru
    maxModelsPerNode: 20
    minFreeBytes: 10737418240
```

Each node group needs the KServe local-model agent on its nodes; its
`nodeSelector` binds the group to a pool that runs that agent. An upgrade
must create at least one group in the console before the first warmup. `scheduling.mode: required` makes a deployment wait for a
warmed node, which is correct for latency-critical models and a capacity
risk during drains; the default `preferred` degrades to a cold node.

The console exposes **Operations > Storage backends** (with delivery/node
cache guidance) and **Operations > Warmup node groups**, and folds model
warmup and transfers into the **Models** page as tabs.

## Shared model weights

Inference pods and the control plane must read the same model weights. The
controller creates the PVC (`controller.config.controller.weights.pvcName`)
inside the namespace it manages, provisioning it from
`controller.config.controller.weights.storageClass` — a `ReadWriteMany`
capable, JuiceFS-backed StorageClass in the reference deployment. When the
value is empty the cluster default StorageClass is used, which is rarely
`ReadWriteMany`: set it explicitly for anything beyond a smoke test, and
mount the same filesystem into the server with
`taasServer.extraVolumes` / `taasServer.extraVolumeMounts` paired with
`taasServer.config.model.weightsDir`.

## External Mooncake dependency

Go TaaS treats Mooncake as an external infrastructure dependency. It does not
create, upgrade, scale, or delete Mooncake Master or Store workloads.

Deploy and operate Mooncake independently before enabling SGLang HiCache.
Configure the external Master RPC endpoint and metadata endpoint through
`controller.config.controller.mooncake`.
Example:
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

## Production checklist

* `dependencies.*.mode: external` (or a chart-external operator) for
  PostgreSQL, Redis and RabbitMQ; the provisioned instances are single-replica
  and restart with `Recreate`.
* `secrets.existingSecret` set, with strong values for
  `webhook-secret-encryption-key`, `provider-secret-encryption-key`, and
  `payment-secret-encryption-key` — leaving them empty makes the platform
  fall back to its documented development key.
* If real payment channels are enabled (currently Stripe Checkout), add a
  `stripe` channel on the Payments page and register
  `<console public origin>/api/v1/billing/payment-callbacks/<channel id>` in
  Stripe, subscribing to `checkout.session.completed`,
  `checkout.session.async_payment_succeeded`,
  `checkout.session.async_payment_failed`, and `checkout.session.expired`.
  The production callback endpoint must use HTTPS. Keep
  `payment-secret-encryption-key` stable across upgrades/reinstalls, or
  existing channel credentials can no longer be decrypted.
* `dependencies.postgresql.external.sslMode` set to `require` or
  `verify-full` for a remote database.
* `dependencies.redis.internal.auth.enabled: true` and
  `dependencies.rabbitmq.mode: external` (or an internal instance with
  authentication) when Redis/RabbitMQ are reachable beyond the cluster.
* `controller.config.controller.weights.storageClass` set to a
  `ReadWriteMany` StorageClass.
* `resources` requests/limits set for both components and for every
  provisioned dependency.
* `taasServer.service.type: LoadBalancer` (or an Ingress) plus TLS in front
  of the gateway when the console is reachable from outside the cluster.

## Uninstall

```bash
helm uninstall taas --namespace taas
```

The release Secret (generated credentials) and the inference namespace
(`helm.sh/resource-policy: keep`) survive, so running inference workloads
and a later re-install keep working. Delete them explicitly when they are no
longer needed.
