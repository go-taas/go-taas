# Native SGLang PD implementation notes

This patch adds a native SGLang PD serving path to Go TaaS. It intentionally does not reuse the KServe vLLM PD preset or `NixlConnector` sidecar path.

## Implemented in this patch

- Dedicated Prefill and Decode StatefulSets with stable headless Services. StatefulSets use `OnDelete`; a changed pod-template hash causes all ranks in each stale logical Engine Group to be deleted together, avoiding mixed TP/PP revisions during collective startup.
- Independent role-local `tp-size` / `pp-size`, replica-group counts and PodGroupSize calculation.
- Per-logical-group leader Services selecting only StatefulSet rank 0. SGLang Router discovers these Services through Kubernetes EndpointSlices; TP/PP ranks are not exposed as separate model workers.
- Role-specific distributed rendezvous generation (`--nnodes`, `--node-rank`, `--dist-init-addr`) using each group's StatefulSet ordinal range.
- Native SGLang Router Deployment, an internal Router Service (`<service>-sgl-router-svc`) and a stable TaaS frontend Service (`<service>-svc`). The stable frontend is switched to Router pods only after all Engine Groups and Router readiness pass. The Router uses the standalone `lmsysorg/sgl-router` image, not the SGLang Python engine image.
- Namespace-scoped RBAC for Pods, Services, Endpoints and EndpointSlices.
- Controller waits for every configured P/D group leader endpoint and Router `/readyz` before publishing the running endpoint.
- Scale-down cleanup for obsolete per-group discovery Services; cleanup/reclaim of StatefulSets, Router Deployment/Service and RBAC on engine/topology changes and teardown.
- Control-plane and controller validation for role TP/PP, transfer backend compatibility, reserved rendezvous flags, HiCache configuration and Router arguments.
- HiCache L3 client configuration through existing EngineArgs / RoleEngineArgs. `--enable-hierarchical-cache` is added when a role sets `hicache-storage-backend`.
- Router image and process arguments configurable through `controller.config.controller.sglangRouterImage` and `controller.config.controller.sglangRouterArgs`.
- Unit tests for topology calculation, validation, StatefulSet/Service/Router/RBAC generation, leader endpoint readiness and scale-down cleanup.

## Configuration

The global topology TP/PP values are defaults. For SGLang PD, set role-specific values through `RoleEngineArgs`:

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

With `GPUPerPod=2`, Prefill needs 8 Pods per logical Engine Group and Decode needs 2. `PrefillReplicas` / `DecodeReplicas` count logical groups, not individual rank Pods.

Current SGLang PD constraints enforced by the code:

- Decode PP must be 1.
- Prefill PP greater than 1 requires the Mooncake PD transfer backend.
- Prefill and Decode must use the same PD transfer backend. The controller defaults this to NIXL if omitted.
- Role-local TP×PP must be divisible by the common `GPUPerPod` and produce no more than 100 Pods per logical group.

For full HiCache on Decode, configure the same `hicache-storage-backend` on Prefill and Decode and set `disaggregation-decode-enable-offload-kvcache=flag:true` on Decode. Prefill-only HiCache does not require that flag. Decode HiCache is rejected when the unsupported `prefill_start` / `prefill_complete` decode allocation policies are selected.

Topology and HiCache flags must be supplied through `engine_args`, not `extra_args`, so the controller can validate and calculate the actual topology.

## Router configuration

The Router image is independent of the Engine image and has its own release cadence. Default:

```yaml
controller:
  config:
    controller:
      sglangRouterImage: lmsysorg/sgl-router:latest
      sglangRouterArgs: []
```

Pin a tested Router tag in production. Default routing uses `power_of_two` and `--no-tokenizer`. To use the Router-local prefix tree, set `--policy cache_aware`. To use an external KV indexer, configure `--policy cache_aware`, `--cache-prefix-provider indexer` and `--kv-indexer-endpoint`. `--kv-peer-selector` is optional and should only be used when a warm sibling exists; it is not automatically enabled on cold start.

## KV Cache Pool / Store scope

The initial native-PD implementation only configured SGLang's HiCache client and external L3 backends. Stage 2 below adds a controller-managed, namespace-scoped Mooncake Master + Store pool. The pool remains separate from the PD transfer backend: NIXL/Mooncake PD transfer moves KV between Prefill and Decode, while HiCache Mooncake stores/reuses KV across requests and instances.

The Router's external KV indexer is also a separate component from the HiCache L3 Store. `--cache-prefix-provider indexer` controls Router prefix matching; `hicache-storage-backend` controls engine KV storage.

## Validation status

- `gofmt` completed for all modified Go files.
- YAML parsing passed for `configs/controller.yaml` and `deploy/helm/go-taas/values.yaml`.
- JSON examples in the new SGLang architecture docs parsed successfully.
- Go tests could not be executed in the generation environment: the repository requires Go 1.26.0, while the available local toolchain is Go 1.23.2. No claim of test pass is made.
- No GPU/RDMA cluster was available. NIXL/UCX, Mooncake transfer, actual KV movement, multi-node collectives, router failover, HiCache L3, load tests and rolling upgrades remain mandatory E2E acceptance items.
- Engine-group rollout is rank-atomic, but all stale groups of a role are restarted concurrently. This avoids partial collectives; it is not a zero-downtime blue/green rollout. A production zero-downtime upgrade path still needs versioned parallel Engine Groups and a Router traffic-shift workflow.

Run in a Go 1.26.0 environment:

```bash
go test ./internal/controller ./services/infer
go test ./...
```

## Stage 2: managed namespace-scoped Mooncake Store pool

The controller can optionally provision one shared Mooncake pool in its
managed namespace. The pool is shared by SGLang PD services; stopping one
inference service does not delete shared cache infrastructure.

Enable it in `configs/controller.yaml` (or the Helm `controller.config.controller`
block):

```yaml
controller:
  mooncakePool:
    enabled: true
    # Supply an image that contains both `mooncake_master` and
    # `python -m mooncake.mooncake_store_service`.
    image: registry.example.com/ai/mooncake-store:<pinned-version>
    imagePullPolicy: IfNotPresent
    storeReplicas: 3
    globalSegmentSize: "64gb" # per store pod
    protocol: rdma            # rdma or tcp
    deviceName: "mlx5_0"      # empty lets Mooncake auto-discover
    evictionHighWatermarkRatio: "0.95"
    storeMemoryRequest: "72Gi"
    storeCPURequest: "4"
    masterMemoryRequest: "2Gi"
    masterCPURequest: "1"
    enableDecodeHiCache: false
    # Optional strict tenant isolation. Requires Mooncake built with
    # STORE_USE_ETCD=ON and a reachable etcd cluster.
    enableMultiTenants: true
    tenantQuotaConnectorType: etcd
    tenantQuotaConnectorURI: "etcd-0.etcd.svc:2379;etcd-1.etcd.svc:2379;etcd-2.etcd.svc:2379"
    tenantQuotaBytes: 68719476736 # per organization, 64 GiB
```

On the first native SGLang PD reconcile, the controller creates:

- `taas-mooncake-master` headless Service and single-replica StatefulSet. The
  Master embeds the HTTP Transfer Engine metadata endpoint on port 8080 and
  exposes the Store RPC endpoint on port 50051.
- `taas-mooncake-store` headless Service and a parallel StatefulSet of
  `mooncake_store_service` clients. Each client contributes
  `globalSegmentSize` bytes to the shared pool and uses local buffer size 0.
  Store pods are spread across nodes with a soft hostname topology constraint.
- Engine-side Prefill HiCache configuration. The controller sets
  `hicache-storage-backend=mooncake`, supplies the Master/metadata endpoints,
  sets `global_segment_size=0` because Store services contribute the memory,
  and injects `MOONCAKE_LOCAL_HOSTNAME` from the Kubernetes node's host IP.
  When `enableMultiTenants=true`, the organization ID is registered with the
  Master quota API and used as Mooncake `tenant_id` (falling back to service
  ID if absent). When strict multi-tenancy is disabled, Mooncake ignores
  tenant IDs and all objects use its default namespace. `tenant_id` is a cache
  namespace/quota identifier, not an authentication credential.

The controller waits for the Master and all configured Store pods to become
Ready before creating the SGLang engine groups. The pool is intentionally
not garbage-collected when a model stops because it is shared namespace
infrastructure. Disablement does not implicitly delete a pool with live
consumers; operators should migrate consumers first and then remove the
StatefulSets/Services deliberately.

`enableDecodeHiCache` is an opt-in. When true, the controller configures
Decode with the same Mooncake HiCache namespace and enables
`disaggregation-decode-enable-offload-kvcache`. Keep it false unless the
pinned SGLang version and model architecture have passed the PD + Decode
async-offload integration tests.

### Stage 2 limitations

- This implementation currently deploys a single Mooncake Master replica
  with embedded HTTP metadata. It is a single point of failure; it is not the
  etcd-backed Mooncake Master HA topology.
- The Mooncake image is operator-supplied and must contain both required
  executables/modules. No upstream image tag is assumed by the chart.
- The controller does not create etcd. Strict tenant isolation is opt-in and
  requires an external etcd cluster plus a Mooncake image built with
  `STORE_USE_ETCD=ON`; the controller registers each organization with the
  Master quota API using the configured fixed per-tenant quota. Per-project
  variable quotas and quota lifecycle APIs remain future work.
  The configured quota is applied uniformly to every organization; operators
  must size it against expected tenant count and aggregate Store capacity. The
  controller does not yet enforce an aggregate quota budget across tenants.
- Tenant IDs are not credentials. Protect the Master/metadata endpoints with
  network policy and trusted workload boundaries; do not expose them publicly.
- The controller does not yet configure HA Master election or provision
  SSD/HF3FS tiers.
- Store pods request CPU/memory but RDMA device allocation remains an
  infrastructure responsibility. Ensure the pod network, RDMA device plugin
  or DRA integration, NIC permissions, and `deviceName` agree with the cluster.
- `globalSegmentSize` is per Store pod; aggregate advertised capacity is
  approximately `storeReplicas × globalSegmentSize`, before allocator overhead.
- This is a namespace-scoped shared pool, not yet a user-facing KV Pool CRD/API.
  Pool CRUD, per-project quota, usage accounting, and lifecycle policy remain
  the next implementation increment.
