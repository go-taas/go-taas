# Native SGLang PD serving

Go TaaS uses a native SGLang deployment path for Prefill/Decode (PD), separate from the KServe vLLM PD preset. The controller manages P/D Engine Groups and Kubernetes resources; SGLang Router discovers workers and coordinates request routing/bootstrap; SGLang Engines execute the model and transfer KV.

> Implementation status: control-plane resource generation, role-local TP/PP calculation, validation, StatefulSets, per-group discovery Services and Router deployment are implemented. NIXL/RDMA, multi-node collectives, real KV transfer, failure injection and performance tests still require a GPU cluster.

## Architecture

```text
Client / Model Router
        |
        v
SGLang Router Service
        |
        +-- Router replicas
        +-- Kubernetes EndpointSlice discovery
                |
                +-- one Prefill leader Service per logical Engine Group
                +-- one Decode leader Service per logical Engine Group

Prefill Engine ===== NIXL / Mooncake PD transfer =====> Decode Engine
      |
      +-- HiCache L1/L2 (engine-local GPU/Host cache)
      +-- HiCache L3 (external storage backend / KV pool)
```

Each role has a StatefulSet and a headless Service. Each logical Engine Group has a separate discovery Service selecting only rank 0. This prevents Router from treating every TP/PP rank as an independent model worker. Remaining ranks rendezvous through stable StatefulSet DNS. The Router has an internal Service (`<service>-sgl-router-svc`) and the model has a stable frontend Service (`<service>-svc`); the frontend is switched to Router Pods only after all Engine Group endpoints and Router `/readyz` are ready.

For each role:

```text
role_pod_count = role_replica_groups × (TP × PP / GPUPerPod)
```

P and D may use different TP, PP and node counts. Role-local overrides are supplied through the existing `RoleEngineArgs` fields `tp-size` and `pp-size`.

## Current SGLang PD constraints

- Decode `pp-size` must be 1.
- Prefill `pp-size > 1` is currently accepted only with Mooncake PD transfer.
- Prefill and Decode must use the same `disaggregation-transfer-backend`.
- NIXL is the controller default. The selected Engine image must contain a working NIXL backend and compatible UCX/NIXL dependencies.
- One service currently uses one `GPUPerPod` value, while role TP/PP and replica counts are independent.

These are conservative checks against the current SGLang PD runtime, not permanent platform limits. Relax them only after validating a new SGLang release with GPU E2E tests.

## PD transfer and networking

The default transfer backend is NIXL. Prefill receives `--disaggregation-mode prefill`, `--disaggregation-transfer-backend nixl`, and `--disaggregation-bootstrap-port 8998`; Decode receives `--disaggregation-mode decode` and the same transfer backend. The bootstrap port is advertised through the Pod annotation `sglang.ai/bootstrap-port`.

NIXL data movement relies on UCX network configuration. Validate `UCX_TLS`, `UCX_NET_DEVICES`, RDMA device allocation, NIC/PCIe topology and NetworkPolicy rules. `NCCL_SOCKET_IFNAME` is not a substitute for UCX/NIXL configuration. Allow the required rendezvous, bootstrap and NIXL/UCX traffic between Engine Pods.

## KV Cache Pool / Store

There are two independent paths:

1. **PD KV transfer** moves request KV from Prefill to Decode through `disaggregation-transfer-backend`.
2. **HiCache L3 Store** stores reusable KV for cache hierarchy/prefix reuse through `hicache-storage-backend`.

The controller passes HiCache configuration through existing `EngineArgs` / `RoleEngineArgs`. When `hicache-storage-backend` is set, it automatically adds `--enable-hierarchical-cache`. SGLang PD supports two modes:

- **Prefill-only HiCache**: configure the L3 backend on Prefill only, useful for shared system prompts/prefixes.
- **Full HiCache with Decode async offload**: configure the same L3 backend on Prefill and Decode, and set `disaggregation-decode-enable-offload-kvcache=flag:true` on Decode. The controller validates that both roles use the same backend.

Prefill-only Mooncake example (existing `role_engine_args` structure):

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

For full HiCache, set the same storage backend and Mooncake environment on Decode and add:

```json
{ "disaggregation-decode-enable-offload-kvcache": "flag:true" }
```

For cross-TP deployments sharing one HiCache store, SGLang supports `tp_lcm_size` in `hicache-storage-backend-extra-config`. For example, TP sizes 4 and 8 have an LCM of 8. Whether this is needed depends on model architecture and backend layout (for example MHA + Mooncake + `page_head`). Do not share a namespace across incompatible models or KV layouts.

The controller can provision a namespace-scoped shared Mooncake pool through `controller.mooncakePool`: one `mooncake_master` StatefulSet with its embedded HTTP metadata endpoint, plus a Store StatefulSet whose `mooncake_store_service` pods each contribute `globalSegmentSize`. The controller waits for the Master and all Store pods to become Ready before starting SGLang engines. Engine-side HiCache clients use `global_segment_size=0` because Store pods contribute the memory, and `MOONCAKE_LOCAL_HOSTNAME=status.hostIP` advertises a routable node address. Prefill HiCache is enabled by default when the pool is enabled; Decode async offload is opt-in through `enableDecodeHiCache`. When `enableMultiTenants=true`, the controller registers each OrganizationID (falling back to ServiceID) through the Master tenant-quota API and passes it as `tenant_id`; the fixed `tenantQuotaBytes` value is the quota for each organization. This requires an external etcd cluster and a Mooncake image built with `STORE_USE_ETCD=ON`. When strict multi-tenancy is disabled, Mooncake ignores tenant IDs and all objects use the default namespace. `tenant_id` is a namespace/quota identifier, not an authentication credential. Protect Master and metadata endpoints with network policy and trusted workload boundaries.
The same fixed quota is assigned to every organization; size it against expected tenant count and aggregate Store capacity. The controller does not yet enforce a total quota budget across tenants.

This is a namespace-scoped shared pool, not yet a user-facing KV Pool CRD/API. The Master is currently a single replica; etcd-backed Master HA, automatic RDMA/DRA allocation for Store nodes, per-project variable quotas, quota lifecycle APIs, SSD/HF3FS persistence and tenant usage metering remain future work. Operators must provide an image containing both `mooncake_master` and `python -m mooncake.mooncake_store_service`.
## Router configuration

The Router uses a standalone Rust image, not the SGLang Python Engine image:

```yaml
controller:
  config:
    controller:
      sglangRouterImage: lmsysorg/sgl-router:latest
      sglangRouterArgs: []
```

Pin a tested image tag in production. `sglangRouterArgs` is controller-wide and applies to every native SGLang PD service; there is not yet a per-model Router-argument API. The default policy is `power_of_two` without loading a tokenizer. To use the Router-local KV prefix tree, configure `--policy cache_aware`. Router replicas keep independent local trees; peer bootstrap is not enabled automatically because a simultaneous cold start would leave every replica waiting for a warm peer. During a controlled rolling upgrade with a known warm peer, you may configure `--kv-peer-selector kubernetes.io/service-name={{router_service}}`; the controller replaces `{{router_service}}` with the internal model Router Service (`<service>-sgl-router-svc`). The stable TaaS frontend Service (`<service>-svc`) is switched to Router Pods only after Router readiness. For an external KV indexer, configure `--policy cache_aware`, `--cache-prefix-provider indexer`, and `--kv-indexer-endpoint`. External-indexer mode does not use peer KV-tree bootstrap. Multi-replica `session_aware` requires sticky routing at the load balancer.

## Acceptance

Start with 1P1D, TP=1, PP=1 on a GPU node. Verify discovery, bootstrap and real KV transfer. Then add multiple P/D groups, increase role-local TP, test Prefill PP with Mooncake, and finally integrate HiCache L3. Validate worker registration, TTFT/TPOT, KV transfer latency, cache hit rate, Store capacity, fault recovery and rolling upgrades. Unit tests do not replace GPU/RDMA E2E tests.
