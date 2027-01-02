# LLMInferenceService Serving Topology — Architecture and Detailed Design

| Attribute | Content |
| --- | --- |
| Feature point | KServe-supported engines such as vLLM use `LLMInferenceService`; SGLang PD uses native StatefulSets + SGLang Router, with role-local TP/PP and multiple Engine Groups |
| Document scope | Architecture and detailed design: the serving-topology data model, the create/update API, the controller's desired state, the pod overlay, routing, autoscaling, teardown and the verification that was actually run |
| Owning modules | `services/infer` (topology validation, create/update, change event) · `internal/controller` (`serving.go`, `routing.go`, `reconciler.go`, `podgroup.go`) · `services/image` (`GetImageRegistryConfig`) · `web` admin console (`DeployForm`, `ServiceDetailPage`, `InferenceServicesPage`, `ImagesPage`) and user console (`OrgIdentity`) · `pkg/errors` (10319) |
| Related documents | [Serving Runtime](../guides/serving-runtime.md) (what gets created and how a request reaches a pod) · [Model Catalog & One-Click Deployment](./model-catalog-deployment.md) (the deploy form and service pages) · [Inference Autoscaling](./inference-autoscaling.md) (the scaling policy on a service) · [Image Management](./image-management.md) (the catalog and import flow) · [Native SGLang PD Serving](./sglang-native-pd-serving.md) (multi-PD/TP/PP, Router and HiCache) |
| Status | vLLM KServe path and native SGLang PD controller path implemented; GPU E2E acceptance remains environment-dependent |

---

## 1. Overview

A service used to be one `apps/v1 Deployment` plus a ClusterIP `Service` per inference service, and a `HorizontalPodAutoscaler` when autoscaling was on. A Deployment can only express "N identical pods": it cannot place the shards of one replica on their own machines, cannot run two different roles (prefill and decode) under one service, and an HPA cannot target anything that is not a built-in workload.

For vLLM, the platform reconciles a KServe **`LLMInferenceService`**. The object carries the engine pod template; KServe materializes the workload, Services and (for multi-node) leader-worker topology, while Go TaaS owns the desired replica target. **Native SGLang PD is a separate controller-managed runtime path**: it does not use the KServe vLLM PD preset or sidecar. The controller creates Prefill/Decode StatefulSets, role headless Services, one rank-0 discovery Service per logical Engine Group, and a standalone `sgl-router` Deployment. See [Native SGLang PD Serving](./sglang-native-pd-serving.md).

| Topology | What the object declares | Pods per replica |
| --- | --- | --- |
| `single` | `spec.replicas`, one `main` template; the pod owns `TP × PP` devices | 1 |
| `multinode` | the same template plus `spec.worker` and `spec.parallelism.data = TP × PP / gpu_per_pod` | TP × PP / gpu_per_pod |
| `pd` (KServe-supported engines) | `spec.prefill{replicas,template}` plus the decode template in `spec.template` | Prefill pods + Decode pods |
| `pd` (native SGLang) | Separate Prefill and Decode StatefulSets; role-local TP/PP and Engine Group counts | Role-specific Engine Groups × rank Pods per group |

## 2. Decisions

**AD1 — One desired service, engine-specific resources.** For vLLM, `spec.template` is the platform's engine pod overlay and KServe owns the materialized workload and pod identity. Native SGLang PD is deliberately outside that object model: the controller directly owns the Prefill/Decode StatefulSets, headless and per-group discovery Services, Router Deployment and their teardown.

**AD2 — The container is an overlay, not a second container.** The preset templates the model server as `main` and KServe merges an overlay into a container **by name**. The platform's engine container is therefore renamed to `main`; named anything else it would be added next to the preset's server and the pod would run two model servers.

**AD3 — The overlay does not declare the model-server port.** The preset owns the port (and a disaggregated decode also runs KServe's routing sidecar on the preset's port), so a port on the overlay would either duplicate it or make the pod spec invalid. The engine keeps its own `--port`, and for a decode that port is `8001` because the routing sidecar already holds `8000`.

**AD4 — The weights are mounted, not fetched.** The platform mounts the shared weights claim and points `spec.model.uri` at the claim plus the model's directory. `spec.storageInitializer.enabled` is `false`: the initializer would copy the whole model a second time and make the pod wait for it.

**AD5 — A parallel replica gets its own shared memory.** `TP × PP > 1` mounts a 2 GiB memory-backed `emptyDir` at `/dev/shm`, because Kubernetes' 64 MiB default kills the engine ("Insufficient space in /dev/shm").

**AD6 — A multi-pod replica keeps the engine's own rendezvous.** The rank is the pod's ordinal, the master is ordinal 0 of the same group, and both are resolved at container start through `sh -c`; a shared pod template cannot carry per-pod flags. Engine arguments are passed as positional parameters so a JSON value such as `kv-transfer-config` is never re-parsed by the shell.

**AD7 — The object asks for a route only when the endpoint picker is enabled.** By default the platform owns the data-plane route: one catch-all route hands every request to the model router, which forwards a model's request to the workload `Service` KServe created. The object then carries no `spec.router`, because that block makes the runtime write a per-model route whose backend is an `InferencePool`, and a Gateway without the Gateway API Inference Extension refuses that backend, leaving the object not ready while the model serves. With `dataPlane.epp.enabled` the platform asks for exactly that block: the AI Gateway extension accepts the pool, and the router hands a self-hosted request to the route on the Gateway's internal listener, where the endpoint picker chooses the pod. The workload `Service` is written either way.

**AD8 — The router resolves the model, the route names the service.** The endpoint the console publishes is `<host>/<service>/v1`, so the caller has a stable URL per service, and the model is named in the body. The router resolves the model to a service. With the endpoint picker enabled it forwards to `/<inference-namespace>/<service>/v1/...` on the Gateway's internal listener (the KServe route) and the pool's endpoint picker chooses the pod; without it the router addresses the service's workload, which answers the bare OpenAI path. A model it does not know keeps the internal listener as its fallback. No per-model route exists unless the endpoint picker is enabled.

**AD9 — The Controller owns scaling decisions; the normal reconciler owns workload changes.** The runtime autoscaler computes a logical replica target from observed load and publishes a normal desired-state event. For vLLM the reconciler updates `LLMInferenceService.spec.replicas`; for native SGLang PD it updates each role's StatefulSet to `EngineGroups × PodGroupSize` and synchronizes rank-0 discovery Services. No KServe autoscaler or HPA competes for the replica count.

**AD10 — Teams come from labels, gang scheduling from the scheduler.** A PodGroup and its Volcano annotation are written for a multi-pod replica only when Volcano gang scheduling is on and the replica is not a HAMi slice, because a HAMi slice is placed by HAMi's scheduler, not Volcano.

## 3. Data model

`inference_services.topology` stores `single` / `multinode` / `pd` next to `tensor_parallel_size`, `pipeline_parallel_size`, `prefill_replicas` and `decode_replicas`. Reads normalize an empty value to `single`, which is what a row written before the column existed means, and the wire contract uses the same lowercase names.

| Column | Type | Meaning |
| --- | --- | --- |
| `topology` | `text` default `single` | serving layout |
| `tensor_parallel_size` / `pipeline_parallel_size` | `int` default `1` | parallelism of one replica |
| `gpu_per_pod` | `int` default `1` | devices one pod owns; 0 reads as 1 |
| `prefill_replicas` / `decode_replicas` | `int` default `0` | PD role counts |

## 4. API

`CreateInferenceServiceRequest` carries `topology`, `tensor_parallel_size`, `pipeline_parallel_size`, `prefill_replicas`, `decode_replicas`; `InferenceServiceSummary` returns the same fields so list and detail render the layout.

```proto
rpc UpdateInferenceServiceTopology(UpdateInferenceServiceTopologyRequest)
    returns (UpdateInferenceServiceTopologyResponse) {
  option (google.api.http) = {
    post: "/api/v1/admin/inference-services/{service_id}:update-topology"
    body: "*"
  };
}
```

Validation order for the update: service exists (10301) → not terminated (10303) → image readable → layout valid (10319) → replicas in range (10305). The change event carries the layout, so the controller needs no database read.

`ImageService.GetImageRegistryConfig` (`GET /api/v1/admin/image-registry-config`) projects the configured Harbor registry: `configured`, `hostname`, `project`, `example_reference`. Credentials are never exposed; an unconfigured install reports `configured=false` and the console disables the import action.

## 5. Controller mapping

`buildLLMInferenceService` composes one object:

- metadata: name = service name, namespace = the inference namespace, the shared resource labels, the routing labels and annotations, and an empty annotations map;
- `spec.replicas` = the role's replica count (`clampReplicas(evt.Replicas)`);
- `spec.model{name, uri}` — `name` is the served model name, `uri` is `pvc://<pvc>/<weight path>`;
- `spec.storageInitializer.enabled: false` (AD4);
- `spec.router` is written only when `dataPlane.epp.enabled` is set: it asks KServe for the per-model route and InferencePool, and the router forwards to that route on the internal listener (AD7); otherwise the block is absent;
- `spec.template` = the engine pod overlay; `spec.worker` and `spec.parallelism.data` when a replica spans more than one pod (AD6);
- `spec.prefill{replicas,template}` when the topology is `pd`;
- `spec.scaling{minReplicas, maxReplicas}` when the service autoscales (min `0` when it may scale to zero) — see §7.

`applyLLMInferenceService` creates or updates with a bounded conflict retry (the KServe controller writes status and defaults concurrently, so a stale resource version would fail every apply after the first). `deleteLLMInferenceService` ignores not-found, and `pinLLMInferenceReplicas` merge-patches `spec.replicas` when autoscaling is off.

## 6. Routing

The endpoint the platform publishes is `/<service>/v1`: `endpointFor(name)` returns `<endpoint base>/<name>/v1`, and the host is the data-plane hostname. The model router drops that first segment and forwards the request to the workload `Service` the serving stack created for the service (`<service>-kserve-workload-svc.<inference namespace>.svc:8000`), which answers the bare OpenAI path. Consequences worth stating because they are what keeps the data plane small:

- no per-model `HTTPRoute` and no `ReferenceGrant` for a model's route: the platform writes one catch-all route (`/` → the model router's Service) and the router resolves the model to a service and addresses that service's workload;
- the model-to-service table is what makes that possible: the control plane publishes the model each service answers, so a caller may name the model only in the body;
- a model the platform does not report has no known workload, so it keeps the internal listener as its fallback instead of a route the serving stack never wrote.

## 7. Autoscaling

The controller-side `runtimeAutoscaler` consumes concurrency observations, evaluates the service policy and publishes a normal change event. It does not create a KServe scaling block or an HPA. The reconciler applies the resulting logical target to `LLMInferenceService.spec.replicas` for vLLM, or to the Prefill/Decode StatefulSets for native SGLang PD. For multi-node workloads, one logical replica remains a complete rank group. For native SGLang PD, Decode is autoscaled by default and Prefill is opt-in (`prefill_enabled`); each role's target is expressed in Engine Groups, while the StatefulSet count is the physical rank-Pod count. Native SGLang PD does not currently support scale-to-zero and keeps at least one group per role.

## 8. Errors

| Code | Name | When |
| --- | --- | --- |
| 10319 | `INFER_TOPOLOGY_INVALID` | unknown layout, parallelism out of bounds, `multinode` with one pod, PD on an engine that cannot split, role count out of bounds |
| 10318 | `INFER_ENGINE_ARGS_INVALID` | an unknown role name, a role given twice, or an invalid flag/value in a role override |
| 10305 | `INFER_REPLICAS_INVALID` | `replicas` outside `1..100` on update |
| 10303 | `INFER_SERVICE_STATE_INVALID` | update of a terminated service |
| 10301 | `INFER_SERVICE_NOT_FOUND` | update of an unknown service |

## 9. Verification

What was run: `go build ./...`, `go vet ./...`, `go test ./...` (the controller package's unit tests cover the desired object: model name, URI and disabled storage initializer, one replica per single-node service, no `spec.router`, no leader-worker set for a single-node replica, the container overlay merged into `main` with no declared port, and create-then-update of the same object) and `helm template` / `helm lint` of `deploy/helm/go-taas` with the data plane, the gateway plugin and the model router enabled.

Also observed on a live cluster, with a real model and its own image: the object comes up `Ready=True`, the workload `Deployment` and its `Service` exist, one engine pod runs (no router-scheduler pod is started), and a completion through the public hostname returns generated text. The replica count reported on the service is the number of ready engine pods, so a pod that is still loading is not counted as served.
