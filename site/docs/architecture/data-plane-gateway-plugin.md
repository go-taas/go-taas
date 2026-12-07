# Data-Plane Gateway Plugin — Architecture and Detailed Design

| Attribute | Content |
| --- | --- |
| Feature point | The Wasm filter that authenticates and meters inference traffic at the inference gateway (architecture §3.2 pipeline steps 01 Auth and 04 Meter) |
| Document scope | Architecture and detailed design for the data-plane gateway plugin: the Wasm filter, its two internal API endpoints, the token-based isolation between them, the error mapping to OpenAI-compatible responses, the per-worker caches, the artifact packaging and the `EnvoyExtensionPolicy` that loads it |
| Owning modules | `wasm/gateway` (the filter, a separate Go module built with TinyGo), `pkg/server` (the internal gateway API on the monitor mux), `services/auth` (verification, delegated to `VerifyAPIKey`), `services/metering` (event publication), `deploy/helm/go-taas` (the policy, the internal route, the shared token) |
| Related documents | [Architecture Design](../design/architecture.md) §3.2 (the pipeline), §3.2.1 (the ordered steps), §3.3 (the authentication chain), §3.4 (metering discipline) · [Token Metering Vouchers](./metering.md) (the ledger the events feed) · [API Key Management](./api-key-management.md) (the key format and verification) · [Service Resource Metrics](./service-resource-metrics.md) (the monitoring panels that read the same Prometheus) |
| Status | Implemented and verified against a live cluster |

---

## 1. Overview and Goals

The architecture places authentication and metering on the inference data plane, inside the gateway, so that inference traffic never passes through a business process (§3.2). The design doc names the carrier honestly: a Wasm filter is the target, an `ext_proc` plugin is a fallback, and either way the contract is fixed — verify the caller's API key, report token usage, and never become a forwarding bottleneck.

For a long time only the *contract* existed. `auth.VerifyAPIKey` was implemented (Redis-cached, with its comment already saying it "is called per request by the gateway's Wasm plugin"), `auth.KeyDigest` documented itself as "the contract shared with the data-plane Wasm plugin", and `metering` had an idempotent event consumer. **The caller was never built**, and the consequence was observable: the inference gateway accepted any bearer token — absent, garbage and valid all returned 200 — and no metering event had ever been produced by real traffic.

This feature builds the missing component.

**Goals**:

- A Wasm filter on the inference gateway that verifies the API key of every protected request, rejecting invalid, revoked, expired and out-of-scope keys before the request reaches an inference pod.
- Token metering from the engine's own `usage`, published to the queue and settled by the existing ledger.
- The two limits whose contracts already promise gateway enforcement: per-key request rate (`rate_limit_rpm`) and the per-request output cap (`max_output_tokens_per_request`).
- Fail closed on authentication, fail open on metering.
- One artifact per release, shipped with the server image.

**Non-goals** (deferred, §8): cross-worker concurrency leases, token-per-minute limits, trace injection, result caching, degrade buffering, and replacing KServe's routing.

### 1.1 Reading order of this document

Section 2 records the architecture decisions (AD1–AD9). Section 3 is the placement in the request path. Section 4 is the internal API contract. Sections 5–6 are the data model (there is none — nothing is stored) and the error map. Section 7 is the request and response flows. Sections 8–11 are deferred work, configuration, security and rollout. Section 12 is the verification record, and section 13 the function-level design.

---

## 2. Architecture Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| AD1 | **The filter is a proxy-wasm HTTP filter built with TinyGo from a nested Go module (`wasm/gateway`)** | The repository is Go; a separate module keeps TinyGo's Go ceiling out of the main module (which tracks a newer release) and makes `go test ./...` and `golangci-lint run` at the root skip it automatically, since nested modules are not walked. Rust would add a second toolchain for one component |
| AD2 | **The plugin decides nothing; it calls the platform.** Two cluster-internal endpoints on the monitor mux delegate to `VerifyAPIKey` and to the metering publisher **in-process** | Architecture §3.3 and §3.2.1 forbid the plugin from touching the database and forbid duplicating business rules. Reusing the RPCs in-process means one implementation of verification and one of ingestion, so the gateway cannot drift from the control plane — and drift here would be a security bug, not a cosmetic one. Wasm cannot speak to RabbitMQ, so metering needs a carrier in any case |
| AD3 | **The internal API is isolated by a shared token, compared in constant time (12910)** | An unauthenticated verification endpoint would let anyone probe keys. Constant-time comparison keeps the token unguessable by timing |
| AD4 | **Fail closed on authentication, fail open on metering** | A verdict derived from a timeout is a guess, and guessing "allow" is an open door. Metering is the opposite: §3.2.1 states that a metering failure must never block inference, because refusing service when billing is down widens the blast radius from "the bill is off" to "everything is down". A dropped event is counted and logged so it is never silent |
| AD5 | **Verification happens at the request-body phase, for `/v1/` paths only** | The model allow-list is part of the `VerifyAPIKey` contract, and the model name exists only in the body. Non-`/v1/` paths (health, discovery) stay open so Kubernetes probes work. The trade-off — the outer Envoy buffers request bodies — costs nothing because inference requests are not streamed upwards |
| AD6 | **The plugin always observes the response tail and asks the engine for usage on a stream** | §3.4 makes the engine authoritative: a gateway tokenizer drifts under chat templates, tool-call framing and multimodal input. Reading the engine's `usage` is the only accurate count, and an OpenAI-compatible engine omits it from a stream unless the caller sets `stream_options.include_usage`. Only a bounded tail is retained, so a long generation costs a fixed amount of memory |
| AD7 | **The verdict cache and the token bucket live in per-worker memory with a 5 s TTL** | Envoy gives a Wasm filter no state shared across worker threads. The cache is therefore per worker: with N workers the platform sees up to N verifications per TTL, which its own Redis cache makes cheap. This is an approximation and is documented as one rather than presented as a guarantee |
| AD8 | **The artifact is built in the server's Docker image and served by the server, then loaded over HTTP** | One release produces exactly one plugin version, with no second image and no registry credentials for Envoy. The coupling is real — if the server is down when an Envoy pod starts, the filter cannot load — but it is the same availability the filter already has, since every cache miss calls the server. The digest pin is opt-in, because Helm applies the policy before the new pods serve the new artifact |
| AD9 | **The policy attaches to the data-plane Gateway's `https` listener, not to one HTTPRoute** | It is the only Envoy in the chain that go-taas owns; a policy in `kserve-system` belongs to another release and would be overwritten. The listener is stable while the routes on it are written by KServe and the AI Gateway at runtime, so a route-scoped policy would miss them. `sectionName: https` keeps the policy off the internal listener, so the plugin's own callback is never authenticated by the plugin |

---

## 3. Placement in the request path

### 3.1 Two gateways, not one

The two planes do not share a proxy:

| | Control plane | Data plane |
| --- | --- | --- |
| Gateway | the platform's (`envoy-gateway` in the platform namespace) | `taas-inference`, created by this chart |
| Serves | `taas.<domain>` (console + management API) and the platform's other vhosts | only the inference hostname |
| Envoy | shared with the platform's sites | its own deployment, its own addresses |
| HTTP filters | none | the Wasm plugin |
| Failure domain | console/API | inference |

They were one proxy at first: inference entered through the platform's gateway and was forwarded to the KServe gateway, so an inference traffic spike added load to the console's proxy and a reload or a bad config there broke inference too. The data plane now has its own Gateway — same `taas-inference` class, so it inherits the inference-oriented Envoy tuning rather than the platform's, and its own lifecycle.

```mermaid
flowchart TD
    C["Client (SDK / agent)"] --> GW["Gateway taas/taas-inference<br/>class taas-inference, own address<br/>TLS terminate"]
    GW --> DP{"HTTPRoute taas/data-plane<br/>server-owned<br/>hostname = console setting"}
    DP --> WASM["Wasm filter<br/>auth + rate + clamp + meter"]
    WASM --> AIB["taas-inference Envoy<br/>(model routing)"]
    AIB --> EXT["ext_proc: gateway-plugin"]
    EXT --> POD["inference pod"]
    WASM -.->|POST /internal/gateway/verify| API["taas-server monitor :9092"]
    WASM -.->|POST /internal/gateway/usage| API
    API --> AUTH["auth.VerifyAPIKey"]
    API --> MQ["metering.events"]

    CON["Console / management API"] --> PGW["platform Gateway"]
```

The policy attaches to `taas/data-plane` because:

- it is the only Envoy in the chain go-taas owns (AD9), and now the only one in the inference path at all;
- it sees each request before KServe buffers it, so the earliest possible rejection is the cheapest one;
- the listener name is stable while the hostname is an operator setting, so the policy is Helm-owned without competing for a route's `spec.hostnames` — the conflict that previously made a Helm upgrade and a console save disagree.

Two listener details matter:

- **The HTTPS listener declares no hostname.** The hostname is a console setting and the route carries it; pinning it in the Gateway would make every console change need a Helm upgrade, and a mismatch would stop serving silently.
- **A second listener exists only for the plugin's own callout.** Envoy needs a configured cluster for a Wasm HTTP call and creates one cluster per route rule, so `taas-go-taas-internal-api` attaches to a listener pinned to a hostname that is in no DNS zone and no certificate. The filter reaches the server by cluster name; the listener cannot serve anything else, because a request with any other `Host` is rejected on it.

### 3.2 What an operator must provide

| Item | Why |
| --- | --- |
| A TLS Secret in the release namespace covering the inference hostname | The listener terminates TLS. The chart does not own it: certificates outlive releases and are usually rotated by whoever owns DNS. A wildcard is the usual choice, and the secret name is `dataPlane.gateway.tlsSecretName` |
| A DNS record for the inference hostname pointing at the data-plane Gateway's address | It is a different address from the console's. Pointing it at the old one returns 404, because inference no longer has a route there |

---

## 4. Internal API contract

All three endpoints are on the monitor mux (cluster-internal, never on the public gateway port). The two JSON endpoints require `X-Gateway-Token`; the artifact does not, because Envoy's Wasm code source cannot send a header and the artifact is the filter binary, not a secret.

### 4.1 `POST /internal/gateway/verify`

```json
{"key_digest": "<64 lowercase hex>", "model": "qwen2.5-0.5b", "source_ip": "10.0.0.9"}
```

The digest is the contract: the plaintext key never leaves the gateway (`auth.KeyDigest`). Response:

```json
{"allowed": true, "organization_id": "org-1", "key_id": "key-1", "role": "agent",
 "rate_limit_rpm": 60, "rate_limit_tpm": 0,
 "max_concurrent_requests": 200, "max_output_tokens_per_request": 16384}
```

A rejected key is a **200 with `allowed: false`** plus the business code and message. Only "the platform could not answer" is a non-200, so the plugin can distinguish *the key is bad* (reject) from *the platform is unavailable* (fail closed) — the two need different reactions.

Verification also answers the **model-access** question: after the key is verified, the control plane checks the serving service's access policy against the caller the key belongs to (owner user, organization, project). A caller the policy does not list gets a verdict with `allowed: false`, business code `10036` and the restriction message, which the plugin renders as the OpenAI-shaped 403 `permission_error/model_not_allowed` — the engine is never reached. The policy is read on every verification (not cached with the key verdict), so a restriction set in the console applies immediately; a policy read failure is a 503, so the plugin fails closed rather than admitting an unverified caller.

### 4.2 `POST /internal/gateway/usage`

```json
{"request_id": "…", "organization_id": "org-1", "api_key_id": "key-1",
 "model": "qwen2.5-0.5b",
 "usage": {"prompt_tokens": 34, "completion_tokens": 3, "cached_tokens": 0, "reasoning_tokens": 0},
 "completed_at": 1792946186, "latency_ms": 206, "ttft_ms": 0, "generation_ms": 0,
 "status": "success", "error": ""}
```

`model` is the **served name**, not a UUID: the plugin only knows what the caller typed. The server resolves it to the catalog id (and to the inference service that serves it), so identity resolution stays server-side and the plugin stays replaceable. A publish failure is logged and dropped; the plugin never retries and never fails the response, because the request has already been served and the gap is attributable by `request_id`.

### 4.3 `GET /internal/gateway/plugin.wasm`

The artifact, served with `Content-Type: application/wasm`. A build without it answers 404 with a clear message so the rest of the platform keeps working.

---

## 5. Data model

None. The plugin stores nothing: verdicts live in per-worker memory for 5 s (AD7), and usage becomes a metering event on the queue, which the existing ledger persists. This is the point of the design — the data plane keeps no state that would need replicating, backing up or reconciling.

The filter exports no metrics of its own. What it does is counted where the work is counted: the platform counts verifications and usage because every verify and usage call lands there, and Envoy's own per-route stats show this route's request count, response classes and upstream resets.

A usage count that stays flat on the platform while inference traffic flows is the signal that the filter stopped reporting; the filter's own silence shows up as Envoy logging the failure and, with `failOpen: false`, as 403s that the console's error rate can see.

---

## 6. Error mapping

The caller is an OpenAI SDK or an agent, so the status code has to be what its retry logic reads and the body has to be what its error handling shows:

| Business code | Meaning | HTTP | `type` | `code` |
| --- | --- | --- | --- | --- |
| 10007 | `API_KEY_NOT_FOUND` | 401 | `invalid_request_error` | `invalid_api_key` |
| 10008 | `API_KEY_INVALID` | 401 | `invalid_request_error` | `invalid_api_key` |
| 10009 | `API_KEY_REVOKED` | 401 | `invalid_request_error` | `api_key_revoked` |
| 10010 | `API_KEY_EXPIRED` | 401 | `invalid_request_error` | `api_key_expired` |
| 10036 / 10039 / 10101 / 10105 | forbidden, key scope, unknown or ungranted model | 403 | `permission_error` | `model_not_allowed` |
| 10037 | `RATE_LIMIT_EXCEEDED` | 429 | `rate_limit_error` | `rate_limit_exceeded` |
| 13304 | `QUOTA_OUTPUT_TOKENS_EXCEEDED` | 400 | `invalid_request_error` | `max_tokens_exceeded` |
| anything else | platform-side | 503 | `server_error` | `service_unavailable` |

Only caller-attributable codes become a verdict; everything else becomes an error so the plugin fails closed. `10036` deserves a note: on this path it means the platform could not resolve the caller's organization state, which is a platform fault the gateway must not report as a bad key.

---

## 7. Flows

### 7.1 An authenticated request

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant W as Wasm filter
    participant S as taas-server
    participant E as Inference engine

    C->>W: POST /v1/chat/completions (Bearer sk-…)
    W->>W: strip Content-Length, drop the key to its digest
    C->>W: request body
    W->>W: pause, read the body once
    W->>S: POST /internal/gateway/verify {digest, model}
    S->>S: auth.VerifyAPIKey (Redis cache → DB)
    S-->>W: {allowed, org, key_id, rate_limit_rpm, max_output_tokens…}
    W->>W: token bucket, clamp max_tokens, add stream_options
    W->>E: resume with the (possibly rewritten) request
    E-->>W: response (streamed or whole)
    W->>W: keep a bounded tail
    W->>S: POST /internal/gateway/usage {usage from the engine}
    S->>S: publish metering.events
    W-->>C: response, unchanged
```

### 7.2 A rejected request

The plugin answers locally, so the request never reaches KServe or a model pod: no upstream connection, no container CPU, and the rejection costs one digest hash — or, when the credential is not even shaped like a key, nothing at all.

### 7.3 Why the pause is where it is

Two placements are wrong, and both were observed:

- **Pausing at the headers and again at the body** leaves the request stopped: Envoy resumes only the phase it last stopped in, so the caller times out with no response at all.
- **Pausing only at the headers** never buffers the body, so the body cannot be read and the request also never completes.

The working arrangement is: continue at the headers (removing `Content-Length`, so a longer rewritten body is not truncated), then pause once at the body and read it in a single call. Reading per frame duplicates the earlier frames, because a paused stream's host buffer already holds every byte received so far — the duplication parses as garbage, the rewrites silently stop applying, and a "rewritten" body reaches the engine malformed.

---

## 8. Deferred work

| Item | Why it is deferred |
| --- | --- |
| Concurrency lease (`max_concurrent_requests`) | Needs state shared across Envoy workers, i.e. Redis |
| Token-per-minute limits (`rate_limit_tpm`) | Same: a counter shared across workers |
| `traceparent` injection, latency phase marks | Orthogonal to auth and metering |
| Result cache, prefix affinity | Changes billing semantics; needs its own decision |
| Degrade + compensating replay | Today a dropped event is counted and logged; a replay queue is the follow-up |
| Immediate revocation | A revocation is effective within the cache TTL (5 s). A control channel into Envoy is not worth it for that window |

---

## 9. Configuration

`gatewayPlugin` (server side, `pkg/config`):

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | Serve the internal API. Off by default: enabling it makes the gateway start rejecting unverified traffic, a behaviour change an install must opt into |
| `token` | `""` | Shared secret; empty disables the endpoints even when enabled |
| `cacheTTL` | `5s` | Verdict lifetime (per worker) |
| `verifyTimeout` | `500ms` | Budget for one filter → server call |
| `protectedPrefixes` | `["/v1/"]` | Paths that require a key |
| `failOpen` | `false` | Passed to the policy |
| `pluginPath` | `gateway-plugin.wasm` next to the binary | Artifact location |

Chart (`values.yaml` → `gatewayPlugin`): the same values plus `internalHostname` (the internal route's hostname), `maxBodyBytes`, and an optional `pluginSha256`.

---

## 9.1 Enforcement boundary (what the gateway actually enforces)

The verdict the platform returns is only useful where the gateway can act on
it. The exact boundary:

| Control | Enforcement | Boundary |
| --- | --- | --- |
| API-key validity | yes | every protected path (`verify` callout, fail closed) |
| Per-key model scope | yes | requires the request's top-level `model`; a body larger than `max_body_bytes` is now **rejected with 413** instead of being authorized without it |
| Per-organization model authorization | yes | same; resolved from the same `model` field |
| Max output tokens per request | yes (clamped) | `max_tokens` is rewritten down; an unrewritable body is rejected rather than passed through |
| RPM | yes, approximate | per-worker token bucket (Envoy gives the filter no cross-worker state), so N workers may allow up to N×, plus one bucket per replica |
| TPM | yes | Redis rolling-minute reservation per organization / project / user scope plus the key's own TPM; the reservation is sized from the prompt estimate + `max_tokens` and reconciled to the engine's actual usage by the usage event. A denial is 429 |
| Max concurrent requests | yes | Redis lease per organization / project / user scope, acquired during verification and released by the usage event (TTL 900 s when the event is lost). A denial is 429 `concurrency_limit_exceeded` |
| Max input tokens | yes | the gateway sends a conservative prompt estimate (content bytes / 3) in the verify call; the control plane compares it to the effective limit. A denial is 400 `input_tokens_exceeded` |
| Streaming usage | yes | `stream_options.include_usage` is completed to `true` when absent; a body that sets it `false` is rejected with 400 `invalid_stream_options` rather than served unmetered, so a client cannot opt out of billing. If the stream ends before the engine's final usage chunk (client disconnect or upstream abort) the request is logged as unmetered; there is no gateway tokenizer fallback |

Values shown in the console that are not in this table's "yes" rows are
configuration, not an enforcement promise.

### 9.2 Admission control (quota leases in Redis)

The cross-request limits are enforced by the auth service during the gateway's
`verify` call, after the key, model and funds checks:

- **Scopes.** Organization, project, user (the key owner) and, for tokens per
  minute, the API key itself. Each tier keeps its own counter with its own
  limit, and a request must fit every configured tier, so the effective limit
  is the strictest tier without weakening any other.
- **Concurrency.** A Redis sorted set per scope holds the in-flight request ids
  scored by lease expiry. Admission is one Lua script: prune expired leases,
  check every scope, then write the lease and the token reservations; a denial
  writes nothing. The usage event releases the lease (the `request_id` the
  gateway already propagates); a lost event frees the slot when the 900 s TTL
  expires.
- **TPM.** A fixed 60 s window counter per scope. Admission reserves
  `prompt estimate + max_tokens`; the usage event replaces the reservation with
  the engine's actual `prompt + completion` tokens, giving back the unused
  part. Two instances can straddle a window boundary and briefly overshoot by
  one request's reservation — the documented approximation of a fixed window.
- **Input tokens.** `max_input_tokens` is compared with the gateway's
  conservative byte-based estimate (`content bytes / 3`). The estimate never
  under-counts ordinary BPE prompts; the engine's own context limit remains the
  authoritative check.
- **Failure semantics.** If Redis cannot answer while any of these limits is
  configured, the verify call returns an error and the gateway fails closed
  (503). Unlike the funds gate (AD4, fail open on billing unavailability), a
  quota cap that silently read "unlimited" during an outage is not a cap.
- **Cache safety.** A reserved admission is per-request, so the verdict tells
  the plugin not to serve a later request from its local verdict cache. The
  control-plane verdict cache stores the resolved limits for at most one cache
  TTL, which bounds how long a quota edit takes to propagate.

## 10. Security considerations

- **The plaintext key never leaves the gateway.** Only its SHA-256 is sent, and it is never logged. A test asserts the digest is forwarded, the plaintext is not, and no log line contains it.
- **The internal API is not reachable from the internet**: it is on the monitor mux, and its route's hostname is in no DNS zone and no certificate.
- **The token is generated once** into the release Secret and reaches both sides from the same helper; the server reads it from the environment so it never appears in the rendered ConfigMap.
- **A missing or wrong token leaks nothing**: the response does not echo the digest and the verifier is never consulted, so a token failure cannot be used to probe keys.
- **A filter that cannot configure itself does not start** (`OnPluginStartStatusFailed`), and a request on a protected path with no configuration is refused rather than admitted — the fail-open bug this feature's own tests caught.
- **Body inspection is bounded** by `maxBodyBytes`; a larger body is still authenticated, but the model scope and the token cap cannot apply. That degradation is a warning, not a silent pass.
- **Model access is enforced at verification, not only displayed in the console.** The check runs after the key is verified, uses the key's owner (user/organization/project) as the caller identity, and fails closed when the policy cannot be read.

---

## 11. Rollout

1. `gatewayPlugin.enabled=false` (default): nothing changes; the internal endpoints are not registered.
2. Enable with a token: the policy and the internal route are created. The artifact is fetched from the server's own image; the policy is accepted once the serving pod is up, so a fresh rollout may need one reconcile.
3. Restarting the Envoy deployment is what makes a changed artifact take effect: Envoy caches the Wasm VM per worker. On a fresh install this is automatic.
4. The rollout is safe in either order: while the filter is not loaded the gateway behaves as before (no verification), and once it loads the platform either answers (allow/reject) or is unavailable (fail closed).

---

## 12. Verification record

Against a live cluster with one engine replica behind the gateway:

| Check | Result |
| --- | --- |
| No `Authorization` header | **401** `invalid_api_key`, OpenAI-shaped body (was 200) |
| Garbage key | **401**, `API key not found` |
| Valid key, non-streaming | **200**, real completion |
| Valid key, streaming | **200**, SSE flushes incrementally |
| Metering, non-streaming | one voucher per request (5 requests → 5 vouchers) |
| Metering, streaming | one voucher with the engine's counts (`prompt_tokens` 32, `completion_tokens` 15) |
| Rate limit `rate_limit_rpm=2` | 200, 200, **429**, 429 |
| Revocation | **401** `api_key_revoked` within the cache window |
| Platform unavailable + cache expired | **503** `service_unavailable` (fail closed, not fail open) |
| Unprotected paths (`/healthz`) | pass through |

Two platform defects were found and fixed by this verification, and both predated it:

- **Model authorization compared a served name to a UUID column**, a SQL type error that turned every verified request into a 503. The shipped gateway never verified tokens, so the path had never run.
- **`metering` and `billing` shared one queue** for `metering.events`, so the broker split the stream: about half of all usage events produced a voucher and the other half only a billing line. The same applied to `accelerator.inventory`.

---

## 13. Function-level design

| File | Responsibility |
| --- | --- |
| `wasm/gateway/plugin.go` | The HTTP filter: request headers (digest, `Content-Length` removal, local rejection of a non-key), body (single read, model extraction), callout handling, `applyVerdict`, the response tail, usage emission, rate limiting |
| `wasm/gateway/auth.go` | Bearer parsing, digest, key shape, the code → status table, `errorBody`, verdict parsing |
| `wasm/gateway/usage.go` | Usage extraction from JSON and from an SSE tail, `requestIdentity`, `clampMaxTokens`, `ensureStreamUsage`, `usageBody` |
| `wasm/gateway/ratelimit.go` | Token bucket and its serialization |
| `wasm/gateway/verdict_cache.go` | Verdict encoding for per-worker memory |
| `wasm/gateway/config.go` | Policy config parsing with safe defaults |
| `wasm/gateway/jsonlite.go` | A minimal JSON reader: `encoding/json` costs hundreds of kilobytes in a filter that runs per request |
| `wasm/gateway/time.go` | The coarse clock, driven by Envoy's tick; shared-data writes with a CAS token |
| `wasm/gateway/verify-wasm.sh` | Post-build ABI check: a build can succeed and still drop the host functions |
| `pkg/server/gateway_api.go` | The internal endpoints, the token guard, the verifier/sink seams, the counters |
| `services/auth/gateway_verifier.go` | `VerifyGatewayKey` delegating to `VerifyAPIKey`, and the verdict-code boundary |
| `services/metering/gateway_sink.go` | `RecordGatewayUsage`: served-name resolution and publication |
| `deploy/helm/go-taas/templates/envoyextensionpolicy-dataplane.yaml` | The policy and the internal route |
