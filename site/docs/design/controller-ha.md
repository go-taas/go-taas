# Controller High Availability — Requirement Analysis and Design

| Attribute | Content |
| --- | --- |
| Feature point | Controller high availability — the reconciler runs as a multi-replica Deployment and elects one active replica through a `coordination.k8s.io` Lease, so a node or pod failure is absorbed within one lease instead of stopping reconciliation |
| Document scope | Requirement analysis and the election design (Lease-based leader election with client-go's elector, the lease timings and their safety margins, what each replica does while it is not the leader, the failover replay contract), the controller configuration (`controller.leaderElection`), the Helm chart changes (replica count, the namespaced lease Role, the PodDisruptionBudget, the topology spread), the failure modes, and numbered acceptance criteria |
| Owning modules | `pkg/k8s` (the Lease-based election wrapper), `apps/controller` (runs the reconcilers only while leading), `pkg/config` (election settings), `deploy/helm/go-taas` (replica count, env wiring, lease RBAC, PDB, spread) |
| Related documents | [Architecture Design](./architecture.md) — §2.7 Controller, §3.1 Control Gateway · [Model Catalog & One-Click Deployment](./model-catalog-deployment.md) — the desired-state events the controller consumes · [Model Storage, Transfer & Warmup](./model-storage-transfer-warmup.md) — the Job and LocalModel reconcilers that run on the leader · [Deployment History & Audit](./deployment-history-audit.md) — the reconcile trail an operator reads after a failover |
| Status | Implemented |

---

## 1. Background

### 1.1 Why a Single Controller Was Fine Until It Was Not

The controller is the only component that writes the serving objects: it consumes `infer.services.changes`, `image.warmups`, `model.transfers` and `model.warmups`, and it runs the collectors that publish inventory, runtime health, cluster health, resource samples and pod-failure notices. It shipped as a one-replica Deployment, which meant:

- **A node drain or a rollout stopped reconciliation outright.** Desired-state events kept queueing while no controller existed to apply them; a service update stayed pending until the pod came back.
- **A pod restart lost in-flight work.** The queue's at-least-once delivery was already the recovery mechanism (unacknowledged messages are requeued), but nothing else consumed them until the replacement pod was scheduled.
- **Horizontal scaling was impossible.** A second replica would have consumed the same stream and reconciled the same resources concurrently — two writers for one object.

### 1.2 What "High Availability" Means Here

This is not a stateless web tier: exactly one replica may own the cluster writes. High availability therefore means *fast, automatic handover of ownership*, not parallel serving:

1. At least two replicas exist, scheduled on different nodes when the cluster allows.
2. They contend for a Lease; exactly one holds it at a time.
3. The holder does all reconciling; the others are warm standbys that use no queue consumer and no reconcile loop.
4. When the holder dies, a standby acquires the lease after the lease expires (bounded by `leaseDuration`), subscribes, and replays both what the dead replica had not acknowledged and what was published while no consumer was attached (the desired-state queues are durable).

---

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **Leader election uses a `coordination.k8s.io/v1` Lease** to a production hardening of the reconciler before any parallelism work. | A Lease is the primitive Kubernetes itself uses for control-plane leadership: small, namespaced, cheap to renew, and readable by any operator (`kubectl get lease`). Using Kubernetes instead of the message queue keeps one source of truth for "who is active" that survives broker restarts. |
| D2 | **Only the leader runs the reconcilers, consumers and collectors.** Followers start the process, pass a lease preflight, and wait. | Two replicas consuming the same subjects would be competing consumers: each message handled by whichever replica grabbed it, with no ordering and two writers for the same object. The lease is the mutual exclusion, and running nothing else while waiting is what makes a follower free. |
| D3 | **The leader stops promptly when it cannot renew, and the process exits.** A replica that lost the lease terminates with a non-zero exit so its container restarts as a fresh follower. | A lease holder that keeps reconciling after the lease moved is the split-brain case: two controllers write the same objects. Stopping at `renewDeadline` (before the lease expires) keeps the old leader quiet before anyone else can acquire. The wrapper therefore turns off client-go's release-on-cancel: that release runs inside `renew()` *before* `Run` returns, and the leader's work is only cancelled by `Run`'s deferred cancel — so the work would keep running while the release attempt blocks (up to `renewDeadline`), and a standby could acquire the expired lease in that window. With the release off, renewals giving up cancels the work immediately. Exiting afterwards is the clean way to drop the queue consumer; its unacked messages return to the queue for the new leader. |
| D4 | **Failover replays from the queue, not from a database resync.** RabbitMQ is configured with manual acknowledgement and `prefetch=1`, so a message is acknowledged only after its handler returns; a leader that dies mid-handle leaves the message unacked, and the broker redelivers it to the next leader. | The event stream already carries the full desired state (the change event is the spec), so replay is exactly the recovery a database sweep would reconstruct — without a second, divergent code path. Reconcilers are idempotent (apply desired state), which makes duplicate delivery harmless. |
| D9 | **The controller's desired-state consumers use durable queues** (`taas.durable.<subject>`, durable and not auto-delete, with a 7-day `x-expires` bound). The other components keep the existing auto-delete queue. | The plain queue is auto-delete: it disappears when its last consumer disconnects, so events published between the death of one leader and the acquisition of the next would be dropped — the one gap the lease alone cannot cover. A durable queue holds them until the next leader subscribes. The distinct name avoids re-declaring an existing non-durable queue with conflicting arguments (the broker refuses that), and the expiry bounds what an uninstalled component leaves behind. |
| D5 | **Graceful shutdown hands the lease over explicitly**: the wrapper clears the holder (only if it still holds it) and *then* stops the work, so a rolling update hands over in one poll interval instead of waiting for the lease to expire. | The common case for a controller restart is a rollout, not a crash. Releasing on SIGTERM bounds the write gap to the ~seconds of a pod termination instead of `leaseDuration`. Doing it outside client-go's cancel path is what keeps the ordering "release, then stop" instead of "release attempt, meanwhile keep reconciling". |
| D6 | **Election is configuration, not a compile-time mode**: `controller.leaderElection.enabled`, with lease name, namespace, identity and timings; identity and namespace default from the downward API (`POD_NAME`, `POD_NAMESPACE`). | A single-replica installation (compose, a small test cluster) must be able to run without a lease. Deriving identity from the pod removes a second configuration source that could disagree with the object it names. |
| D7 | **The chart defaults to two replicas, a PodDisruptionBudget and a topology spread.** The spread is `ScheduleAnyway`, so a single-node cluster still schedules both pods. | HA must be the default outcome of `helm install`, otherwise it is a feature only careful operators get. `ScheduleAnyway` keeps the chart usable on the single-node development clusters the project itself runs. |
| D8 | **The lease Role is namespaced**, not another rule on the existing ClusterRole. | The lease lives in the release namespace; a cluster-wide lease grant would let the controller contend for leases it never touches. Least privilege also keeps the RBAC review of the ClusterRole unchanged. |

---

## 3. Behavior

### 3.1 Startup

1. The process loads configuration and builds its clients exactly as before (the reconcilers are wired but not started).
2. With election enabled, it validates the timing margins (`renewDeadline < leaseDuration`, `retryPeriod < renewDeadline`) and preflights `get` on the lease. A missing RBAC rule fails startup with a message naming `coordination.k8s.io/leases` instead of leaving a silent follower.
3. It starts the elector. A follower polls every `retryPeriod` and logs `attempting to acquire leader lease ...`.

### 3.2 Leading

On acquisition the elector runs the controller on a context that ends with leadership: subscriptions, the transfer Job reconciler, the warmup reconciler, the inventory/runtime/cluster collectors, the resource sampler and the pod-failure detector. The leader renews the lease every `retryPeriod`.

### 3.3 Handover

| Event | Detection | Result |
| --- | --- | --- |
| Graceful shutdown (SIGTERM) | the process cancels its context | the lease is released immediately; a standby acquires on its next poll (≈ `retryPeriod`) |
| Leader pod dies / node lost | the holder stops renewing | a standby acquires once `leaseDuration` passes without renewal (default 15s) |
| Leader cannot reach the API server | renewals fail | the leader stops working at `renewDeadline` (default 10s) and exits — the work context is cancelled the moment renewals give up, so it cannot overlap with the standby that acquires at `leaseDuration` (15s); it cannot re-acquire while the API server is unreachable |
| Lease stolen / conflict (should not happen with the margins) | the renew update is rejected | the old leader stops at `renewDeadline` and exits non-zero |

### 3.4 The takeover counter (`leaseTransitions`)

`kubectl get lease` shows a `spec.leaseTransitions` counter. It is client-go's
**takeover counter**, not a heartbeat:

- a normal renewal rewrites `renewTime` and leaves the counter alone;
- a replica that acquires a lease whose last state belonged to someone else
  increments it (that is the handover the operator wants to count);
- a **graceful release rewrites the record** (holder cleared, so a standby can
  take over at once) and must carry the counter forward. Releasing is not a
  takeover, so writing the record's zero value would make every rolling
  restart look like the first takeover. This implementation preserves it the
  way client-go's own release does;
- it therefore stays monotonic across graceful handovers and is a usable
  runtime signal (alert on a rising rate to catch a flapping leader).

It is still not an audit ledger: it counts takeovers rather than releases,
deleting the Lease (a reinstall, a namespace recreation) resets it, and it
records nothing about who released or why. The audit log is the ledger; the
counter answers "is the leader stable right now?".

### 3.5 What a follower does not do

No subscription (no queue consumer, so the queue keeps messages for the leader), no reconcile loop, no collector, no resource sampling. Its only work is one lease read every `retryPeriod`, which is why two replicas cost a few requests per second rather than a second reconcile load.

---

## 4. Configuration

| Key | Default | Meaning |
| --- | --- | --- |
| `controller.leaderElection.enabled` | `false` in `configs/controller.yaml`, `true` in the chart | turn election on; required when more than one replica runs |
| `controller.leaderElection.leaseName` | `taas-controller` (chart: the controller's name) | Lease object name |
| `controller.leaderElection.namespace` | `POD_NAMESPACE`, chart: the release namespace | namespace of the Lease |
| `controller.leaderElection.identity` | `POD_NAME`, then the hostname | value recorded as the holder identity |
| `controller.leaderElection.leaseDuration` | `15s` | how long the holder may go without renewing |
| `controller.leaderElection.renewDeadline` | `10s` | how long the holder retries before it gives up |
| `controller.leaderElection.retryPeriod` | `2s` | interval between acquire/renew attempts |

Helm adds: `replicaCount: 2`, a PodDisruptionBudget (`minAvailable: 1`, only when replicas > 1), a preferred topology spread across nodes (`ScheduleAnyway`), the `POD_NAME`/`POD_NAMESPACE` downward-API env, and a namespaced Role/RoleBinding granting `get/list/watch/create/update/patch` on leases in the release namespace.

---

## 5. Failure Modes

| Failure | Symptom | Behavior |
| --- | --- | --- |
| Missing lease RBAC | the pod exits at startup with a message naming `coordination.k8s.io/leases` | fail fast; the deployment is misconfigured, not the cluster |
| Lease API unavailable (API server down) | the leader cannot renew | it stops reconciling at `renewDeadline`; no writes are issued against a stale lease |
| Both replicas on one node | node loss takes both | the topology spread keeps them apart when the cluster has room; a single-node cluster accepts the shared fate |
| Long reconcile outlives leadership | in-flight reconcile cancelled | the handler returns an error, the message is nacked and redelivered to the new leader |
| Repeated failovers | leader flapping | the lease's `leaderTransitions` counter (preserved across graceful releases, see §3.4) and the controller log lines (`started leading`, `leadership lost`) make it visible; the PVC/queue are unaffected |

---

## 6. Acceptance Criteria

| # | Criterion | Test |
| --- | --- | --- |
| AC1 | Two replicas run; exactly one holds the Lease and reconciles; the follower logs lease acquisition attempts and runs no reconcile loop | FVT + live check (`kubectl get lease`) |
| AC2 | Deleting the leader pod moves the lease to the follower and reconciliation resumes without operator action | Live failover check |
| AC3 | A rolling restart hands the lease over without waiting for expiry (graceful release) | Live `helm upgrade` / `kubectl rollout restart` check |
| AC4 | A leader that cannot renew stops reconciling within `renewDeadline` and exits non-zero | Unit (`ErrLeadershipLost`) |
| AC5 | A follower that never wins the election consumes no queue messages | Unit + broker inspection |
| AC9 | Desired-state queues are durable (`taas.durable.<subject>`, not auto-delete), so an event published between leaders is delivered to the next one | Unit (`QueueDeclare` arguments) |
| AC6 | `renewDeadline >= leaseDuration` or `retryPeriod >= renewDeadline` is rejected at startup | Unit |
| AC7 | The lease lives in the release namespace and the RBAC is namespaced | `helm template` |
| AC8 | The PodDisruptionBudget is only rendered when `replicaCount > 1` | `helm template` |
