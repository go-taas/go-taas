# SGLang Native Prefill-Decode Disaggregated Serving

## Overview

Go TaaS supports SGLang native Prefill-Decode (PD) disaggregated serving. In this mode, Prefill and Decode are deployed as separate worker roles. A Prefill worker processes the prompt and produces the KV cache required by generation. A Decode worker consumes the transferred KV cache and generates output tokens.

The integration keeps the SGLang-native PD data path and lets Go TaaS manage the Kubernetes-facing serving lifecycle, role-specific engine configuration, and router integration.

This document describes the serving architecture and the responsibilities of Go TaaS. It also explains the boundary between SGLang PD KV transfer and the optional Mooncake HiCache integration.

## Architecture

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

The diagram shows two logically independent cache paths:

- **PD KV transfer** moves the KV cache associated with an active request from Prefill to Decode so that generation can continue.
- **HiCache** provides an additional cache-storage and reuse path. When configured, SGLang workers act as Mooncake clients and communicate with an independently operated Mooncake service.

Mooncake HiCache is not a replacement for the native PD transfer path.

## Components and responsibilities

### Go TaaS controller

The controller is responsible for reconciling the serving workload and its Kubernetes resources. For native PD serving, its responsibilities include:

- Reconciling the Prefill and Decode worker roles.
- Applying role-specific SGLang engine arguments and environment variables.
- Validating PD-related configuration before workloads are created or updated.
- Configuring the SGLang router for the PD deployment.
- Applying the consumer-side Mooncake HiCache configuration when the external Mooncake integration is enabled.

The controller does not implement the SGLang KV transfer protocol. The SGLang runtime and router are responsible for the runtime PD request flow.

### Prefill workers

Prefill workers process input prompts and compute prompt KV cache. They participate in the configured SGLang PD transfer mechanism and make the resulting KV cache available to the Decode side.

When Mooncake HiCache is enabled, the Prefill workers can also use Mooncake as the HiCache storage backend. This is a separate cache path from the KV transfer required for the active PD request.

### Decode workers

Decode workers consume the KV cache delivered through the PD transfer path and perform autoregressive token generation.

Decode-side HiCache is separately configurable. It is not enabled implicitly merely because Prefill-side HiCache is enabled. Use the Decode HiCache option only when the deployed SGLang version and the operational design require Decode-side cache offload or reuse.

### SGLang router

The router is the request-facing component for the disaggregated deployment. It routes requests to Prefill and Decode workers and coordinates the PD serving flow according to the SGLang router implementation and its configured arguments.

Go TaaS supplies the router configuration and workload integration; it does not replace the router's runtime scheduling logic.

## Kubernetes lifecycle and Engine Group scaling

Native SGLang PD does not create an `LLMInferenceService`. The controller owns the Kubernetes lifecycle for this path: one StatefulSet and headless Service per role; one rank-0 discovery Service per logical Engine Group; and a Router Deployment/Service with a dedicated ServiceAccount, Role and RoleBinding. The stable frontend Service switches to the Router only after the Router and all required leader endpoints are healthy.

A role's configured replicas are its **logical Engine Group count**, not its StatefulSet Pod count:

`statefulset replicas = role Engine Groups × role PodGroupSize`

For example, Prefill groups of eight rank Pods scale from 16 to 24 Pods when the target changes from two to three groups; Decode remains unchanged. Scale-down withdraws the affected group's discovery Service before patching its StatefulSet, so the Router stops sending new requests before Kubernetes removes that group's ranks.

Prefill and Decode targets are independent. Decode autoscaling is the default; Prefill autoscaling requires the service policy's `prefill_enabled: true`. With Prometheus configured, the controller sums fresh `sglang:num_queue_reqs` and `sglang:num_running_reqs` from ready rank-0 Pods by role. A role-less legacy concurrency report continues to target Decode. Pending targets are committed only after the matching reconcile succeeds; newer demand supersedes older pending work, and failed reconciles release the matching pending marker for retry. Native PD keeps at least one Engine Group per role and does not currently scale to zero.

## Native PD KV transfer

The native PD path separates prompt processing from token generation:

1. A request is admitted by the router.
2. The prompt is sent to a Prefill worker.
3. The Prefill worker computes the prompt KV cache.
4. The KV cache is transferred to the selected Decode worker through the configured SGLang PD transfer backend.
5. The Decode worker uses the transferred KV cache to generate tokens.
6. The response is returned through the serving path.

The transfer path is part of the active request lifecycle. Its availability, compatibility, and performance are therefore prerequisites for a functioning PD deployment.

The exact transfer transport and its runtime options are determined by the SGLang version and the deployment's PD configuration. Keep the Prefill and Decode configurations compatible with one another and with the selected transfer backend.

### Prefill and Decode are separate roles

The two roles have different runtime responsibilities and may use different engine arguments and resource profiles. Role-specific configuration must be applied to the corresponding worker only.

Do not assume that an option valid for Prefill is also valid for Decode. In particular, Decode-side HiCache is controlled independently from the default Prefill-side HiCache behavior.

## Mooncake HiCache as an external dependency

### Integration boundary

Mooncake is treated as an external dependency. Go TaaS configures SGLang's Mooncake client; it does not install, provision, or manage Mooncake infrastructure.

The external Mooncake service is expected to be deployed and operated independently. Its Master and Store components, service endpoints, capacity, availability, credentials, and network reachability are outside the lifecycle managed by this Go TaaS integration.

Go TaaS does not create or reconcile Mooncake Master/Store StatefulSets or Services, create Mooncake pools, register tenant quotas, or manage Mooncake infrastructure replicas.

### Consumer-side configuration

When Mooncake integration is enabled, Go TaaS passes the external service settings to the SGLang worker configuration. The consumer configuration includes:

- The external Mooncake Master RPC address.
- The external Mooncake metadata service endpoint.
- The Mooncake transport protocol.
- An optional device name for RDMA deployments.
- Whether Decode-side HiCache is enabled.

The corresponding configuration fields are:

| Field | Purpose |
|---|---|
| `enabled` | Enables consumer-side Mooncake HiCache configuration. |
| `masterServerAddress` | External Mooncake Master RPC endpoint, including host and port. |
| `metadataServer` | External Mooncake metadata HTTP endpoint. |
| `protocol` | Mooncake transport protocol, such as `rdma` or `tcp`. |
| `deviceName` | Optional RDMA device name, used when applicable to the selected transport. |
| `enableDecodeHiCache` | Explicitly opts in to Decode-side HiCache. |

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

The example values are illustrative. Replace the endpoints, protocol, and device name with values supplied by the operator of the external Mooncake service.

When `enabled` is `false`, Go TaaS does not apply the Mooncake consumer configuration. When it is `true`, the external endpoints must be supplied and reachable from the SGLang worker environment. The selected protocol and any device configuration must also be valid for the worker nodes and the external Mooncake deployment.

### HiCache engine configuration

The consumer integration configures SGLang HiCache to use the Mooncake storage backend and supplies the external-service settings through the SGLang HiCache backend's extra configuration.

The effective engine arguments are applied to the relevant SGLang worker role. Existing user-provided engine arguments must be checked for conflicts: Go TaaS must not silently produce an ambiguous or contradictory HiCache configuration.

By default, the integration applies HiCache to the Prefill role. Decode-side HiCache is an explicit opt-in controlled by `enableDecodeHiCache`. This separation avoids enabling additional Decode-side cache behavior without an operator decision.

The exact spelling and accepted values of SGLang engine arguments are version-dependent. Use an SGLang release that supports the configured HiCache Mooncake backend and verify the arguments against that release's documentation.

### Network and operational prerequisites

Before enabling the consumer integration, the operator of the external Mooncake service must provide:

- A reachable Master RPC endpoint.
- A reachable metadata endpoint.
- A compatible Mooncake client/server version combination.
- The required network connectivity between SGLang workers and Mooncake services.
- RDMA device availability and configuration when `protocol` is `rdma`.
- The required permissions, runtime libraries, and device access for the Mooncake client.

A valid Kubernetes Service name alone does not prove that the endpoint is reachable from a worker. Validate DNS, routing, ports, network policy, node-level RDMA configuration, and service health in the target cluster.

Go TaaS configures the client but does not provision or repair the external service. Failures in the external Mooncake deployment must be diagnosed and remediated by its operator.

## PD transfer and HiCache are independent

The two paths solve different problems:

| Aspect | Native PD KV transfer | Mooncake HiCache |
|---|---|---|
| Primary purpose | Transfer KV cache for an active request from Prefill to Decode | Store and reuse cache beyond the immediate PD handoff |
| Runtime role | Required by the selected PD serving design | Optional |
| Main participants | SGLang Prefill and Decode workers and the PD transfer mechanism | SGLang HiCache clients and external Mooncake services |
| Managed by Go TaaS | PD worker and router configuration | Consumer configuration only |
| Mooncake infrastructure lifecycle | Not applicable | External to Go TaaS |

A Prefill worker replacement or failure during an active request is fundamentally a PD transfer and request-recovery concern. The existence of a shared HiCache backend does not, by itself, guarantee that a replacement Prefill worker can resume an in-flight request or that the required KV state has been durably written and is immediately usable. Recovery semantics depend on the SGLang PD implementation, transfer backend, cache consistency, and timing.

Similarly, enabling Mooncake HiCache does not remove the need to configure and validate the native PD transfer path.

## Parallelism and compatibility

Prefill and Decode parallelism must be compatible with the selected SGLang PD implementation and transfer mechanism. Validate tensor-parallel and pipeline-parallel settings, model configuration, and worker topology as a combined deployment rather than treating each role independently.

Where the implementation uses an LCM-based compatibility constraint such as `tp_lcm_size`, follow the controller's validation rules and the SGLang version's requirements. Do not infer compatibility solely from matching replica counts: the relevant parallelism dimensions and runtime constraints must also agree.

The same principle applies to cache layout and transfer compatibility. A successful Kubernetes rollout does not prove that Prefill and Decode can exchange KV cache successfully.

## Deployment and troubleshooting

### Recommended rollout sequence

1. Confirm that the external Mooncake service has been deployed and is healthy, if HiCache is required.
2. Confirm that the Master RPC and metadata endpoints are reachable from the intended SGLang worker nodes.
3. Validate the protocol and, for RDMA, the device and node-level configuration.
4. Configure the SGLang PD Prefill and Decode roles with compatible model and parallelism settings.
5. Configure and validate the native PD transfer path.
6. Enable Mooncake consumer-side HiCache only after the external dependency is ready.
7. Start with Decode-side HiCache disabled unless it is an explicit requirement.
8. Verify request routing, Prefill-to-Decode KV transfer, token generation, and HiCache behavior independently.

### Troubleshooting guide

| Symptom | Areas to inspect |
|---|---|
| Worker fails during startup after Mooncake is enabled | SGLang version support, engine argument syntax, client libraries, environment variables, and endpoint configuration |
| Master connection errors | Master RPC address, DNS, port reachability, network policies, and external service health |
| Metadata lookup errors | Metadata endpoint, HTTP reachability, service routing, and compatibility |
| RDMA initialization errors | Protocol selection, device name, node drivers, device exposure, and runtime permissions |
| PD request cannot proceed from Prefill to Decode | Native PD transfer configuration, role compatibility, router behavior, and worker logs; do not assume this is a HiCache failure |
| Cache is not reused as expected | HiCache configuration, Mooncake client/server compatibility, metadata service, cache key/layout compatibility, and SGLang logs |
| Decode behavior changes after enabling Decode HiCache | Decode-specific engine arguments, resource pressure, and the external Mooncake service |

## Scope and non-goals

This integration provides the Go TaaS side of SGLang native PD serving and optional consumer-side Mooncake HiCache configuration.

It does not:

- Deploy or upgrade Mooncake Master or Store.
- Create or manage Mooncake pools.
- Manage Mooncake tenant registration or quota lifecycle.
- Guarantee recovery of an in-flight request after a Prefill or Decode worker failure.
- Replace SGLang's native PD transfer mechanism.
- Replace the external Mooncake operator's monitoring, capacity planning, security, or availability responsibilities.

## Summary

Go TaaS manages the SGLang PD serving workload, role-specific configuration, and router integration. SGLang's native PD mechanism transfers active-request KV cache from Prefill to Decode. Optionally, SGLang workers can use an independently operated Mooncake deployment as a HiCache backend. The Go TaaS integration is consumer-side only: it configures external endpoints and client behavior, while the Mooncake infrastructure lifecycle remains outside the Go TaaS controller.
