# vGPU Fleet Accuracy — Pool Membership, Policy Guidance and the Accelerator Page

| Attribute | Content |
| --- | --- |
| Feature point | Four defects reported against the HAMi vGPU fleet view: a pool created with the HAMi opt-in label (`gpu=on`) reports zero nodes; the pool page does not explain its three placement policies; the accelerator page mixes whole-card and vGPU-slicing capacity; and a vGPU node reports the wrong card count, node count and allocated/total unit |
| Document scope | Root causes, decisions, the corrected unit model (physical cards vs vGPU slots), the redesigned `/admin/accelerators` page, the pool-page policy guide, and numbered acceptance criteria |
| Owning modules | `Controller` (inventory snapshot: all node labels, HAMi card registers, slicing resources), `vgpu` (membership matching), `accelerator` (projection, card-type summary), `pkg/accelerator` (resource classification), `pkg/server` gateway, `web` admin console |
| Related documents | [Accelerator Inventory & Health](./accelerator-inventory.md) — the fleet projection this document corrects · [HAMI-Based vGPU Slicing Pool](./vgpu-slicing-pool.md) — pool membership and placement policies · [Architecture Design](./architecture.md) — §2.3 heterogeneous compute, §2.7 Controller · [Console Surface Separation](./console-surface-separation.md) — the two surfaces |
| Status | Implemented |

---

## 1. Background

A HAMi-managed cluster exposed four defects in one operator session. All four are
projection defects: the platform collected the right Kubernetes facts but dropped,
mis-typed or mis-rendered them.

| # | Symptom (as reported) | Observed data |
| --- | --- | --- |
| 1 | A vGPU pool created with the HAMi opt-in label `gpu=on` always reports **0 nodes**, even though the node carrying the label is healthy and serving slices | The pool row's `node_count` is 0; the same node is listed on the accelerator page |
| 2 | The pool page has no explanation of **binpack / spread / mutex**, so an operator cannot tell them apart when creating a pool | The page only renders the raw enum value |
| 3 | The accelerator page does not distinguish **whole-card nodes** from **vGPU-slicing nodes**, nor card capacity from slice capacity | Card-type strip and node table show one blended number |
| 4 | A vGPU node reports **node count 3** for a single node, and its allocated/total reads like memory (e.g. 96 / 49348) | `card_types` lists the same card three times; totals sum MiB, cores and slots |

### 1.1 Why the Numbers Were Wrong

The Controller publishes an `accelerator.inventory` snapshot: one entry per node with
raw Kubernetes signals (`labels`, `resources`, `gpus`, driver/device-plugin state). The
server projects that snapshot into the accelerator cache and the vGPU membership cache.

- **Pool membership.** The snapshot's `labels` map was filtered by
  `accelerator.SelectableLabel`, which keeps only accelerator facts
  (`nvidia.com/gpu.product`, `go-taas.com/*`, …). A pool selector may be **any** node
  label — the design's own example is HAMi's `gpu=on` — so the selector key was absent
  from the projection and `NodeCount` matched nothing. The pool was correct; the
  projection had dropped its input.
- **Card-type rows.** `accelerator.ClassifyResource` matched accelerator resources by
  **prefix**. `nvidia.com/gpu` therefore also matched HAMi's slicing accounting
  resources `nvidia.com/gpumem` (MiB) and `nvidia.com/gpucores` (percent). One physical
  card produced three "card" rows whose allocatables were 20 slots, 49128 MiB and 200
  cores. The summary summed them into one meaningless total (49348) and counted each
  resource row as a node (3 for one node).
- **Slicing-unit confusion.** On a HAMi node `nvidia.com/gpu` is the **vGPU slot**
  count (10 slots × 2 cards = 20), not the physical card count (2). The physical cards
  only exist in HAMi's registration annotation
  (`hami.io/node-nvidia-register`), which the snapshot already carries as per-card
  `gpus`. The page therefore showed slots as "GPUs" and had no card truth to fall back
  on.
- **Card health as allocation.** The HAMi parser mapped `health: false` to
  `allocated: true`, conflating "card is unhealthy" with "card is in use".

## 2. Goals and Non-goals

**Goals**

- Pool membership matches the operator's selector against **every** node label, so any
  label the operator uses (HAMi's `gpu=on`, a pool label, a hardware label) works.
- The accelerator page states the unit of every number it shows and separates
  whole-card capacity from vGPU slicing capacity, with a node table that says which
  mode a node runs in.
- A vGPU node reports its **physical card count**, its **vGPU slot capacity**, and a
  **distinct node count** — never MiB or core counts.
- The pool page explains binpack / spread / mutex before an operator chooses one.

**Non-goals**

- No change to HAMi scheduler behaviour or to how services request slices.
- No per-card slice attribution: HAMi publishes per-node slot usage, not which card a
  slice landed on, so card-level "allocated" is not derived here.
- No new metering or quota dimension (slices remain capacity telemetry, per the vGPU
  design's D7).

## 3. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | The inventory snapshot gains `node_labels`, carrying **every** node label; the existing `labels` map keeps the accelerator-relevant subset used by the node detail page. Pool membership matches `node_labels`, falling back to `labels` when a snapshot from an older Controller lacks it. | Fixes defect 1 without broadening the detail page's label wall, and keeps a mixed-version rollout working (old Controller → new server still matches the old subset; new Controller → new server matches everything). Node labels are not secrets and the snapshot is an in-cluster MQ subject. |
| D2 | `ClassifyResource` matches **known accelerator resource names**; slicing-accounting resources (`nvidia.com/gpumem`, `nvidia.com/gpucores`, their `-percentage` forms, and vendor equivalents) are recognised by `SlicingResource` and are never counted as cards. | Fixes defect 4's arithmetic: a card cannot be 49128 MiB. The device-plugin's card count is the only card resource. |
| D3 | The snapshot carries the vGPU projection per node: `vgpu_slicing`, `physical_cards`, `vgpu_slots_total`, `vgpu_slots_allocated`, and per-card `memory_mib` / `slots_total` / `mode` parsed from the HAMi registration annotation. `gpus_allocated`/`gpus_free` stay the **schedulable unit** pair: cards on a whole-card node, slots on a vGPU node. | Fixes defect 4's unit confusion with data the cluster already has, and gives the UI an explicit mode so it can label the column instead of guessing. |
| D4 | `CardTypeSummary` groups by `(vendor, card_type, vgpu_slicing)`, counts **distinct nodes**, and reports `total/allocated/free` in the row's schedulable unit (cards or slots) plus `physical_cards`, `slots_total`, `slots_allocated`, `slots_free`. | Fixes defect 4's node count (one node → one) and lets the page render two separate strips without client-side re-aggregation. |
| D5 | The accelerator page renders two capacity strips — **Whole-card** and **vGPU slicing** — and the node table gains a mode column plus unit-aware capacity; the node detail page shows per-card memory/slots and the node's slot usage. | Fixes defects 3 and 4 in one pass: the operator sees which unit a number is in and which rows are shared capacity. |
| D6 | The pool page shows a three-card guide (binpack / spread / mutex) above the table and in the create dialog, using the same `guide-grid` component as the storage-backend page; the policy enum is localised. | Fixes defect 2 with an existing pattern (no new UI dependency) and keeps the closed enum visible to operators. |

## 4. Module Changes

### 4.1 Controller (`internal/controller`)

- `inventoryNode` gains `node_labels`, `vgpu_slicing`, `physical_cards`,
  `vgpu_slots_total`, `vgpu_slots_allocated`; `inventoryGPU` gains `memory_mib`,
  `slots_total`, `mode`, `healthy`.
- `nodeToInventory` publishes every node label; parses the HAMi register annotation as
  the card truth for a slicing node (card count, per-card memory and slots, mode) and
  uses the `nvidia.com/gpu` request sum as the slot allocation, capped at the slot
  total. A card is reported `free` when it is healthy; card-level allocation is not
  derived (D3).
- `hamiGPUs` no longer maps `health` to `allocated`.

### 4.2 Accelerator service (`services/accelerator`, `pkg/accelerator`)

- Domain model and snapshot mapping carry the new node fields and the per-card fields.
- `CardTypeSummary` implements D4, including a stable sort that keeps whole-card rows
  before slicing rows for the same card type.
- The accelerator gRPC projection exposes the new fields (additive proto changes).

### 4.3 vGPU service (`services/vgpu`)

- Membership matching reads `node_labels` (fallback `labels`), so any operator selector
  matches. `TemplateAllocation` reports allocated slices and the free slice capacity
  derived from the pool's slots (previously free was always zero), and `Utilization`
  divides allocated slot-memory by the pool's total slot-memory (previously the total
  was never accumulated and utilisation was always 0).

### 4.4 Console (`web`)

- `/admin/vgpu-pools`: guide grid with the three policies (D6), localised policy labels
  in the filter, table and create dialog, and a selector hint that membership follows
  **any** node label.
- `/admin/accelerators`: two capacity strips, mode column, unit-aware totals, and a
  vGPU notice explaining the slice unit.
- `/admin/accelerators/:nodeId`: per-card memory/slots/mode and node slot usage.
- `locales/{zh,en}.ts` gain the new strings in pairs; unknown enums keep `tEnum`.

### 4.5 Proto and API docs

`proto/taas/accelerator/v1/accelerator.proto` gains only new fields:
`AcceleratorNodeSummary.{vgpu_slicing,physical_cards,vgpu_slots_total,vgpu_slots_allocated}`,
`CardTypeSummary.{vgpu_slicing,physical_cards,slots_total,slots_allocated,slots_free}`,
`AcceleratorGPU.{memory_mib,slots_total,mode,healthy}`. No field is removed or
renumbered; older clients keep working.

## 5. UI Design

### 5.1 `/admin/vgpu-pools` — policy guide

```text
vGPU pools                                        [New pool]
Based on HAMi… shared physical GPUs across small jobs

┌──────────────────┐ ┌──────────────────┐ ┌──────────────────┐
│ binpack          │ │ spread           │ │ mutex            │
│ Fill one card    │ │ Spread slices    │ │ One card, one    │
│ before moving    │ │ across cards and │ │ slice: strongest │
│ to the next      │ │ nodes            │ │ isolation        │
└──────────────────┘ └──────────────────┘ └──────────────────┘
[filter] [search] [policy ▾]
table: name | selector | policy | templates | nodes | allocation | utilisation
```

The guide is informational: identical copy is repeated in the create dialog next to
the policy dropdown so the choice is explained where it is made.

### 5.2 `/admin/accelerators` — two capacity strips

```text
Accelerators                                      [updated 12:00] [Refresh]
Whole-card capacity
  [vendor] card type | allocated/total (cards) | utilisation | nodes
vGPU slicing capacity                                        (only when present)
  [vendor] card type | nodes | physical cards | slices allocated/total | % free
Nodes
  node | vendor | mode (whole card | vGPU slicing) | card types |
  capacity (cards or slices) | driver | device plugin | readiness | health | updated
```

- Whole-card strip: one card per schedulable unit, `allocated / total` in cards.
- vGPU strip: node count distinct, physical cards as context, and `slices
  allocated / total` as the capacity number; a "shared, best-effort isolation" note.
- Node table `capacity` column reads `2 / 20 slices` on a slicing node and `0 / 8
  cards` on a whole-card node, so the two are never compared as the same unit.

### 5.3 `/admin/accelerators/:nodeId`

A mode banner (whole card | vGPU slicing) with the node's slot usage, then the
per-card list: index, model, memory MiB, slots, mode, health. Resource rows only ever
list actual card resources.

## 6. Acceptance Criteria

| # | Criterion | Evidence |
| --- | --- | --- |
| AC1 | A pool whose selector is any node label (e.g. `gpu=on`) reports the nodes carrying it after the next inventory snapshot; a selector matching no node reports 0. | Controller unit test + vGPU FVT |
| AC2 | The inventory snapshot carries every node label in `node_labels`, and the accelerator node detail's `labels` stay the accelerator-relevant subset. | Controller unit test |
| AC3 | HAMi slicing resources (`nvidia.com/gpumem`, `nvidia.com/gpucores`, `*-percentage`) are not classified as accelerators and never appear as card types or in card-type totals. | Unit test (`pkg/accelerator`) |
| AC4 | A node with two 4090 cards carrying HAMi's register annotation reports `card_types` exactly once per card type, `physical_cards = 2`, `vgpu_slots_total = 20`, `vgpu_slots_allocated` = the summed `nvidia.com/gpu` requests, `vgpu_slicing = true`. | Controller unit test |
| AC5 | The card-type summary for that node is a single vGPU row with `node_count = 1`, `total = 20`, `allocated = 2`, `free = 18`, `physical_cards = 2`, `slots_total = 20`, `slots_allocated = 2`. | Accelerator unit test + FVT |
| AC6 | A whole-card node keeps `vgpu_slicing = false` and its card counts untouched; its summary row joins the whole-card group and its node count stays the number of distinct nodes. | Accelerator unit test + FVT |
| AC7 | The vGPU pool page renders the three policy guide cards (binpack, spread, mutex) with localised titles and bodies, and the policy enum is localised in the filter, table and create dialog. | Console build + Nightwatch E2E |
| AC8 | The create dialog hints that membership follows any node label and pre-fills the platform default; the selector field accepts `gpu` / `on`. | Nightwatch E2E |
| AC9 | The accelerator page renders two capacity strips: whole-card rows and vGPU slicing rows never mix in one card, and the hiding of the vGPU strip when the fleet has none is asserted. | Nightwatch E2E |
| AC10 | The node table's capacity column uses the unit of the node's mode (`slices` for a vGPU node, `cards` for a whole-card node), and the mode column identifies the mode. | Nightwatch E2E |
| AC11 | The node detail page shows per-card memory/slots/mode and the node's slot usage for a vGPU node. | Nightwatch E2E |
| AC12 | Both locales carry every new key; no bare enum key is rendered (unknown values fall back through `tEnum`/`tOr`). | `npm run check:locales` + build |

## 7. Test Matrix

| Layer | Tests |
| --- | --- |
| `pkg/accelerator` unit | resource classification (exact names, slicing resources rejected), HAMi annotation parsing helpers |
| `internal/controller` unit | node → snapshot projection with a HAMi node (labels, cards, slots, resources), whole-card node regression |
| `services/accelerator` unit | snapshot → cache mapping, card-type summary grouping/units/distinct node count, whole-card regression |
| `services/vgpu` unit | membership matching on `node_labels`, template allocation and utilisation arithmetic |
| `test/fvt` | accelerator snapshot → API projection for a vGPU node; pool create with `gpu=on` → `node_count = 1`; summary totals in slots; whole-card regression |
| `web` | `npm run build`; locale parity check; Nightwatch `acceleratorInventory.js`, `vgpuSlicingPool.js` |
