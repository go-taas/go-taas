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

The patch integrates SGLang's HiCache client with external L3 backends and supports PD transfer independently. It does not deploy or manage Mooncake master/metadata services, Store nodes, HF3FS, NIXL storage targets, capacity shards, eviction, persistence, per-tenant quotas or data lifecycle. Those are separate infrastructure components and need a dedicated KV Pool API/CRD/Controller if Go TaaS is expected to provision and operate them.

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
