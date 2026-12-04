# Deploy Form Simplification — Versionless Model, Fixed Shared-GPU Shape, Engine-Owned Parallelism

| Attribute | Content |
| --- | --- |
| Feature point | Four console/deploy fixes: the create-service form no longer asks for a model version, the vGPU (shared-GPU) option moves to the second block and fixes the service shape when enabled, tensor/pipeline parallelism leaves the replicas & topology block, and the create panel uses the models page's spacing above the service list |
| Document scope | Why each field is gone or derived, the shape a shared-GPU service is allowed to take, the server-side half of that rule (10325), the layout change, and numbered acceptance criteria |
| Owning modules | `infer` (deploy validation, version resolution), `web` (deploy form, inference services page, models page, locales), `vgpu` (slice validation reused by the deploy), `pkg/server` gateway |
| Related documents | [Model Catalog & Deployment](./model-catalog-deployment.md) — the deploy lifecycle this form feeds · [HAMI-Based vGPU Slicing Pool](./vgpu-slicing-pool.md) — pool/template selection · [Pod Resources & Gang Scheduling](../architecture/pod-resources-and-gang-scheduling.md) — `gpu_per_pod` and the world size · [Console Form Guidelines](./console-form-guidelines.md) — block/legend pattern the form implements |
| Status | Implemented |

---

## 1. Background

The model catalog had already moved to **one item per model** (its registration form and
console stopped asking for a version; `model_versions` stayed an internal row), but the
deploy form still asked for one. Two more fields duplicated engine parameters that
already exist (`tensor-parallel-size` / `pipeline-parallel-size` are engine flags), and
the shared-GPU block — added later — sat last while it actually constrains every block
before it. Finally the create panel ran straight into the service list with no gap,
while the models page puts a 24 px divider between its transient panel and the table.

| # | Symptom | Root cause |
| --- | --- | --- |
| 1 | Deploying asks for a model version that the catalog no longer manages | The deploy request still required a version and the form rendered an input |
| 2 | The shared-GPU choice is the last block, yet enabling it invalidates replicas, topology, priority, RDMA and autoscaling chosen above it | Section ordering followed feature history, not the constraint graph |
| 3 | Tensor/pipeline parallelism appears both in "replicas & topology" and in the engine parameters | The platform's TP/PP and the engine's flags were two copies of the same shard width |
| 4 | The create panel and the list touch each other | No spacing wrapper around the inline panel |

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **The deploy request's `model_version` is optional.** An empty value resolves to the model's latest version on the server; an explicit value still pins that version (script compatibility and the version-update RPC keep working). | The catalog manages one item per model, so the version is an internal storage detail. Resolving it server-side keeps every existing client working and removes the field from the human flow. |
| D2 | **The shared-GPU block is block 2**, right after basics: replicas, topology, priority, RDMA and autoscaling are decided *after* the mode that fixes them. | The constraint graph must be visible: an operator should choose the mode before the fields it collapses. |
| D3 | **Enabling shared GPU fixes the service shape**: exactly one replica, single-node topology, one accelerator per pod, no autoscaling, no priority class, no RDMA device, and no tensor/pipeline parallelism. The form disables those controls (with a short reason) and resets them when the toggle turns on. | A vGPU slice is one device in one pod on one node. Any other value is a contradiction, not a preference, and silently ignoring it would produce a service whose spec disagrees with its slice. |
| D4 | **The server enforces the same shape (10325)**, including on the scale and topology-update paths, and a shared-GPU create must carry an **explicitly disabled** autoscaling policy. | Business rules live in the service layer (architecture §4.3); a direct API call must not create a shape the slice cannot satisfy. An omitted policy inherits the global default, which may be enabled — that inheritance is a hole, so the request must state "off". |
| D5 | **The engine parameters own the shard width.** The form derives the platform's TP/PP from `tensor-parallel-size` / `pipeline-parallel-size`; a single-node pod whose world the engine parameters fix shows that number read-only, otherwise the operator's cards-per-pod value is the world (the previous single-node multi-GPU behaviour, unchanged for a form that leaves the engine flags at their defaults). | One source of truth. The controller already injects the platform TP/PP as engine flags only when the operator did not set them, so derivation keeps pod sizing and the engine's actual world equal instead of allowing two contradictory numbers. |
| D6 | **The inline create panel reuses the models page's transient-panel rhythm** (`.downloads-section`: 24 px gap + divider). | The same product surface should not have two different rhythms for "panel above table". |

## 3. Interaction Design

### 3.1 Block order

```text
1 Basics          model · accelerator · card type · image · name
2 Shared GPU      toggle → pool + slice template + fixed-shape note
3 Replicas & topo replicas · topology [· prefill/decode] · footprint line
4 Pod shape       cards per pod · cpu · memory · priority · rdma
5 Engine          template · engine parameters (per role)
6 Autoscaling     enable · min/max · target · scale-to-zero · cooldown
```

### 3.2 Shared GPU on

The toggle reveals the pool/template dropdowns and a fixed-shape note. Replicas shows
`1` (disabled, "a shared-GPU service runs exactly one replica"), topology shows
single-node (disabled), cards per pod shows `1` (disabled), priority shows normal
(disabled), the RDMA checkbox is disabled and unchecked, and the autoscaling enable
checkbox is disabled ("a shared-GPU service cannot autoscale"). The tensor/pipeline
engine flags are hidden and stripped from the payload.

### 3.3 Parallelism derivation

```text
engineTP = tensor-parallel-size (engine params, 0 when unset)
enginePP = pipeline-parallel-size (engine params, 0 when unset)
shared    → world = 1
single    → world = engineTP×enginePP (when set) else cards-per-pod input
multi/PD  → world = engineTP×enginePP (when set) else cards-per-pod input,
            cards-per-pod is the per-worker device count
```

The server keeps its existing topology rules (single ≤ 8 devices, multi-node needs a
world above 1, the per-pod count must divide the world) — the form checks them before
sending, now against the derived world.

### 3.4 Spacing

The create panel is wrapped in the models page's `.downloads-section` container, so the
gap and divider between the form and the service list match the models page exactly.

## 4. Changes by Module

### 4.1 `infer`

- `CreateInferenceService`: an empty `model_version` resolves the model's latest
  version (10303-style not-found when the model has none); the resolved version still
  pins `model_versions` and the change event's weight path.
- `validateSharedGpuCreate`: with a slice requested, reject replicas ≠ 1, a topology
  other than single, TP/PP > 1, `gpuPerPod` > 1, a non-normal priority, RDMA, an
  enabled policy and an omitted policy (10325).
- `validateSharedGpuScale` / `validateSharedGpuTopology` / `validateSharedGpuPodShape`:
  the same invariant on the later mutations, including a layout change from the service
  detail page (`:update-topology`): replicas ≠ 1, a topology other than single, TP/PP > 1,
  `gpuPerPod` > 1, a non-normal priority and RDMA are all rejected with 10325.
- `pkg/errors`: `10325 INFER_SHARED_GPU_CONSTRAINT`.

### 4.2 `web`

- `DeployForm`: no version field/prop/state; shared-GPU block moved to step 2 with the
  fixed-shape note, reset-on-enable and disabled controls; TP/PP inputs removed and the
  world derived from engine parameters; the tensor/pipeline engine params hidden and
  stripped in shared mode; pod/priority/RDMA/autoscaling controls disabled with reasons.
- `InferenceServicesPage`: no version in the create state or the `?create=1` link, and
  the panel wrapped in `.downloads-section`.
- `ServiceDetailPage` (adjust-spec dialog): the TP/PP inputs are gone; the dialog derives
  the world from the stored engine parameters exactly as the deploy form does and states
  the derived TP/PP in a hint. For a vGPU service the dialog locks the fixed shape
  (single node, one replica, one accelerator per pod, normal priority, RDMA off) and
  shows the same fixed-shape note as the deploy form.
- `ModelsPage`: the deploy link no longer carries a version.
- `locales/{zh,en}.ts`: new hints and constraint copy in pairs; unused deploy keys
  removed.

### 4.3 Proto and API

No wire change: `model_version` was already a string field, and the shared-GPU shape is
a validation rule. The error code is additive.

## 5. Acceptance Criteria

| # | Criterion | Evidence |
| --- | --- | --- |
| AC1 | The create form has no model-version field; submitting resolves the model's latest version (server default) and the created service stores it. | Unit test + FVT + Nightwatch E2E |
| AC2 | An explicit `model_version` still pinned an earlier version and keeps working. | Unit test |
| AC3 | The shared-GPU block is the second numbered block; the scale/pod/engine/autoscaling blocks follow it. | Nightwatch E2E |
| AC4 | With shared GPU on, replicas, topology, cards per pod, priority, RDMA and autoscaling are disabled and reset to 1 / single / 1 / normal / off / off, and the fixed-shape note is visible. | Nightwatch E2E |
| AC5 | A shared-GPU create with replicas ≠ 1, another topology, TP/PP > 1, cards per pod > 1, a priority class, RDMA, enabled autoscaling or an omitted autoscaling policy returns **10325**; the valid shape succeeds. | Unit test + FVT |
| AC6 | Scaling a shared-GPU service past one replica, or changing its topology away from single-node, returns **10325**. | Unit test |
| AC7 | Tensor and pipeline parallelism no longer appear in "replicas & topology"; the world size is derived from the engine parameters (or the cards-per-pod input) and the payload's TP/PP match it. | Unit test (`NormalizeTopology` unchanged) + Nightwatch E2E |
| AC8 | The gap between the create panel and the service list uses the models page's rhythm (`.downloads-section`, 24 px + divider). | Nightwatch E2E |
| AC8b | The service detail page's adjust-spec dialog has no TP/PP inputs and derives the world from the engine parameters; on a vGPU service it locks topology/replicas/cards-per-pod/priority/RDMA and shows the fixed-shape note, and a direct `:update-topology` call that breaks the shape returns **10325**. | Unit test + FVT + Nightwatch E2E |
| AC9 | Both locales carry every new key; the removed fields' keys are gone; no bare enum key renders. | `npm run check:locales` + build |
| AC10 | `make lint ut fvt` pass and the changed packages keep their coverage floor. | CI commands |

## 6. Test Matrix

| Layer | Tests |
| --- | --- |
| `services/infer` unit | version default and explicit pin; shared-GPU shape table (each violation → 10325); scale/topology guards |
| `test/fvt` | shared-GPU create violations over the gateway (10325); create without a version succeeds |
| `web` | `npm run build`, `npm run check:locales`, Nightwatch `modelCatalogDeployment.js` (block order, required flags) and `vgpuSlicingPool.js` (shared-GPU locks) |
