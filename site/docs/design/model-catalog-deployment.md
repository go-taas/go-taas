# Model Catalog & One-Click Deployment — Requirement Analysis and UI/UX Design

| Attribute | Content |
| --- | --- |
| Feature point | Model catalog & one-click deployment (console + API) |
| Document scope | Requirement analysis and UI/UX design for the model catalog and one-click inference-service deployment capability: console pages, user flows, API surface, and acceptance criteria |
| Owning modules | `model` (catalog and weight assets), `infer` (inference-service lifecycle), with `image` (engine image selection) |
| Related documents | [Architecture Design](./architecture.md) — Section 2.2 `model`, Section 2.4 `infer`, Section 2.3 `image`, and Section 4.2 the one-click model deployment flow |
| Status | Implemented |

---

## 1. Background and Competitive Research

### 1.1 Why the Catalog and One-Click Deployment Come Now

go-taas is a Token-as-a-Service platform: the value it sells is inference tokens, and tokens can only be produced by running inference services. The catalog is where the supply side starts — an administrator registers open-source LLMs (Qwen, DeepSeek, LLaMA, …) with their weight paths in object storage — and one-click deployment is how a registered model becomes a serving endpoint that Agents can call through the Inference Gateway. The architecture already fixes the mechanics (Section 4.2): the console calls the control plane, the change is published to the message queue, and the Controller turns it into LLMInferenceServices and Services. This feature point defines what the user sees and does.

### 1.2 How Comparable Products Implement Catalogs and Deployment

| Product | Catalog UX | Deployment form | Deployment feedback | Notable pitfalls |
| --- | --- | --- | --- | --- |
| **OpenAI Platform** | No self-hosted catalog — models are platform-hosted and selected by model name in the API call | Not applicable (no customer-visible deployment) | Not applicable | The "no deployment" model only works because OpenAI owns the entire fleet; a private TaaS platform must expose deployment |
| **Anthropic Console** | Same as above — hosted models only | Not applicable | Not applicable | Same as above |
| **Together AI** | Model catalog of open models with model cards (context length, pricing per M tokens) | Dedicated endpoints: pick a model, GPU type, and replica count; standard deployments are serverless | Endpoint page shows running state and API base URL | Serverless and dedicated tiers confuse users about which one they are calling |
| **SiliconFlow** | Model square (模型广场) with 100+ pre-integrated models, tags for fast filtering, pricing and rate limits on each card | One-click custom model deployment from 30+ preset templates; visual configuration advertised as "within 3 minutes"; reserved instances for exclusive compute | Deployment progress visible in console | The template list can overwhelm; heterogeneous chip support (domestic GPUs) must be surfaced clearly |
| **Azure AI Foundry** | 1,900+ models organized in provider collections; model cards with quick facts, capabilities (token limits, tool calling), benchmarks, and existing deployments; filters by collection, capability, deployment option, and inference task | Two paths: standard (serverless, pay-per-token) and managed compute (deploy model weights to dedicated VMs, billed by core hours) | Model card has an "Existing deployments" tab; deployment wizard walks through compute, and the endpoint appears on completion | Two deployment models double the decision surface; region and quota constraints surface late in the wizard |
| **Aliyun Bailian (Model Studio)** | Model square with cards for open models; each card links to deployment and fine-tuning | Deploy open models as dedicated inference services: choose model, compute instance type (GPU spec), and replicas | Service list shows deployment status and the invocation endpoint | Deployment and fine-tuning are separate flows that share the model card, which confuses first-time users |
| **Volcengine Ark** | Model garden (模型广场) with model cards; inference endpoints (推理接入点) created per model | Create an endpoint: pick model version, GPU card type, and replicas; serverless option for flagship models | Endpoint list shows status and QPS metrics | Endpoint naming and model version coupling is confusing when the same model is deployed twice |

### 1.3 Distilled Patterns and Decisions

Common industry patterns worth adopting:

1. **Model cards in a flat, filterable list** — every surveyed product shows models as cards or table rows with name, version, and a short description; Azure adds capability facts and benchmark tabs. The card is the anchor for "deploy this".
2. **Deployment is a short guided form, not YAML** — Together, SiliconFlow, Aliyun Bailian, and Volcengine Ark all reduce deployment to: model + version, compute (card type), image/engine, replicas. Nobody asks the user to write Kubernetes manifests.
3. **The deployment result is an endpoint with a copyable base URL** — the user's end goal is an OpenAI-compatible endpoint to point Agents at; the console must surface it immediately on the service detail page.
4. **Async state with visible progress** — deployment takes minutes (image pull, weight mount, pod scheduling); every product shows a state (pending / queued / starting / running / failed) instead of blocking the HTTP call.
5. **Scale is a first-class operation** — changing replica count is common and safe; Together and Volcengine Ark expose it directly on the service row.

Pitfalls to avoid:

- **Two deployment mental models** (Azure's serverless vs managed compute) — go-taas has exactly one deployment model (dedicated inference services on the platform cluster), so the UI must not invent tier jargon.
- **Late quota/compute errors** — invalid accelerator/card-type combinations must be rejected at form time, not after the message hits the Controller.
- **Silent state changes** — a deployment that flips to `failed` must be visible (status column + detail), with the failure reason surfaced, or users will keep waiting forever.
- **Version ambiguity** — deploying "Qwen" without pinning a version makes later upgrades invisible; the form must always pin model + version.

**Decisions for go-taas** (recorded rationale, per the autonomous-decision rule):

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | The catalog is the list of models registered through `RegisterModel` (name, hub model id, weight path, description). The console manages one entry per model: a different model version is a different entry with its own id, so neither the list nor the detail page shows a version selector | Matches the `model` module's metadata role (architecture Section 2.2); no marketplace or external registry sync in this feature point |
| D2 | One-click deployment is a single guided form with exactly: **Service name**, **Model + version** (picked from the catalog), **Accelerator** (the vendors the fleet reports, plus `cpu`), **Card type** (`accelerator_type`), **Image** (filtered to the chosen accelerator), **Replicas** (1–100) | Mirrors `CreateInferenceService` fields one-to-one; no YAML, no Kubernetes concepts exposed |
| D3 | Deployment is asynchronous: the create call returns immediately with `state=pending`; the observed states are `pending → queued → starting → running`, with `failed` on a reconcile error and `terminated` after deletion (`deploying` is the legacy phase written by spec-change RPCs); the console polls the service list/detail | Matches architecture Section 4.2 (MQ + Controller reconciliation); blocking on pod readiness would time out the HTTP call |
| D4 | The image dropdown is filtered by the selected accelerator; images incompatible with the chosen card type are hidden, not merely disabled | The `image` module owns the adaptation matrix (architecture Section 2.3); wrong combinations must be impossible to submit |
| D5 | Scaling (replica count change) is an in-place operation on the service row; any other change (model, version, image, card type) requires delete + recreate | Matches `ScaleInferenceService` (replicas only); avoids half-updatable state |
| D6 | The service detail page shows the OpenAI-compatible endpoint(s) with a copy button and a "try it" curl snippet | The endpoint is the user's actual deliverable; Agents call it through the Inference Gateway with an API Key |
| D7 | Deletion requires a confirmation dialog naming the service and warning that Agents calling its endpoints will immediately receive errors; deleted services keep `state=terminated` in the list until filtered out | Prevents accidental destruction of serving endpoints while keeping the list actionable |
| D8 | Model registration (catalog entry creation) is an administrator action with a form symmetric to the API: name, hub model id, weight path, description. The hub model id is required and unique platform-wide; the version is an internal detail defaulted by the server, not an operator field | Keeps console and API parity; the weight path must already exist in object storage (validated syntactically, existence is the Controller's job at deploy time) |

### 1.4 Scope Boundary

**In scope**: model registration and catalog browsing (flat list and detail, no version management), one-click deployment of a registered model as an inference service (create, list, detail with endpoints, scale, delete), deployment state visibility, and image selection constrained by accelerator.

**Out of scope** (tracked by other feature points; most are now implemented): image registration, versioning, and the full image×card adaptation matrix UI (#3), image pre-pull/warmup orchestration (#3), per-model pricing display (#5), tenant-level model authorization (#6), autoscaling policies (#16/#47), canary upgrades, and fine-tuning flows.

---

## 2. User Roles

| Role | Description | Interaction with the catalog and deployment |
| --- | --- | --- |
| **Platform administrator** | The operator who runs the go-taas cluster and curates which models the platform serves | Registers models into the catalog, deploys inference services, scales and deletes them, and reads deployment state |
| **Organization administrator (future)** | A tenant-side administrator consuming the platform | Out of scope for this feature point; inference services are platform assets, so the management surface stays with the platform administrator. Tenant consumption happens through model access policy and the data-plane API |
| **Agent / SDK** | The programmatic consumer that calls `/v1/chat/completions` | Never touches the catalog or deployment APIs; consumes the endpoints that deployment produces, through the Inference Gateway with an API Key |

> Terminology: the consumer-side caller is called an **Agent** (English) / 「智能体」(Chinese), consistent with the repo convention.

---

## 3. User Stories

| # | As a… | I want to… | So that… |
| --- | --- | --- | --- |
| US1 | Platform administrator | register a model with its name, hub model id, weight path, and description | the model appears in the catalog and becomes deployable |
| US2 | Platform administrator | browse the catalog with search and see each model's hub id and weight path | I can find the right model quickly without leaving the console |
| US3 | Platform administrator | open a model and see its metadata and deploy it | I can confirm what is registered and start a deployment |
| US4 | Platform administrator | deploy a model with one guided form (model, image, accelerator, card type, replicas) | I get a serving endpoint without writing any Kubernetes YAML |
| US5 | Platform administrator | watch the deployment go through pending / queued / starting / running and see the reason if it fails | I know when the service is actually usable and what to fix if it is not |
| US6 | Platform administrator | copy the endpoint URL and a ready-made curl snippet from the service detail page | I can hand the endpoint to Agents immediately |
| US7 | Platform administrator | scale replicas up or down from the service list | I can react to load without redeploying |
| US8 | Platform administrator | delete a service with a clear warning about breaking Agents | I can retire services safely |
| US9 | Agent / SDK | call a deployed model through its endpoint with my API Key | I get OpenAI-compatible completions without knowing anything about the deployment |

---

## 4. Functional Requirements

### FR1 — Register Model (catalog entry)

- **FR1.1** The console provides a "Register Model" action on the Models page, opening a form with: **Name** (required, 1–128 chars), **Hub model ID** (required, `<vendor>/<model>`, unique platform-wide), **Weight path** (required, object-storage path, e.g. `models/qwen2.5-32b/`), **Description** (optional, ≤ 1024 chars). The form has no version field.
- **FR1.2** The hub model id is required (`<vendor>/<model>`) and unique platform-wide: registering an id already bound to another catalog entry returns a clear conflict error. The console does not ask for a version; the server stores an internal one so deployments and pods keep a stable version string.
- **FR1.3** The weight path is validated syntactically (non-empty, no `..` segments); actual existence in MinIO/JuiceFS is checked at deployment time by the Controller, and a missing weight path surfaces as a `failed` deployment with that reason.
- **FR1.4** Deleting a model requires confirmation and is blocked with an actionable error while any non-terminated inference service still references it.

### FR2 — Catalog browsing

- **FR2.1** The Models page lists registered models as table rows: **Name**, **Hub model ID**, **Weight path**, **Created**, and a "Deploy" action.
- **FR2.2** The list is paginated (`offset`/`limit`, default 20, max 100) and searchable by name (client-side filter over the current page plus server-side query when the API supports it).
- **FR2.3** The model detail page shows the model's metadata (hub model id, weight path, description) and a deploy action; there is no version list.

### FR3 — One-click deployment (create inference service)

- **FR3.1** The "Deploy" action (from a model row) opens a deployment form pre-filled with the chosen model and its internal version: **Service name** (required, DNS-safe, 1–63 chars), **Model + version** (pre-filled, changeable), **Accelerator** (fleet-reported vendors plus `cpu`), **Card type** (select of the cards that vendor actually carries, e.g. `A800`, `H800`, `BI-V150`), **Image** (dropdown from `ListImages`, filtered by the chosen accelerator), **Replicas** (integer, 1–100, default 1).
- **FR3.2** Changing the accelerator re-filters the image dropdown; incompatible images are hidden. If no image matches the accelerator, the form shows "No image available for this accelerator — register one in Image Management" and disables submit.
- **FR3.3** Submit calls `CreateInferenceService`; the response returns `service_id` with `state=pending` immediately; the console navigates to the service detail page, which polls until the state reaches `running`, `failed` or `terminated`.
- **FR3.4** Validation errors (bad name, replicas out of range, unknown model/image) are shown inline in the form and never reach the message queue.
- **FR3.5** The form states what it needs instead of leaving an operator to discover it by trial. Every field carries one of three tiers, rendered as a badge next to its label and explained once in a legend at the top of the panel: **Required** (the request is rejected without it — service name, model, version, image; the last three are pre-filled, so in the common case only the name is typed), **Default** (a working value is already there: the platform default, the fleet's own numbers, or a value derived from another field, e.g. cards per pod for the single-node layout), and **Optional** (empty is a valid answer: the feature stays off or the engine keeps its own default). The badges state the concrete default where there is one (`Default · 4`). The panel is split into six numbered blocks — Basics, Replicas and layout, Per-pod resources, Engine parameters, Shared GPU, Autoscaling — each with a one-line summary of what it decides and a hairline rule separating it from the previous one. The submit row shows what is still missing (`Still empty: Service name`) and turns green once every required field is filled, so a missing value is visible before the round trip rather than after it.

### FR4 — Deployment state visibility

- **FR4.1** The inference-services list shows each service's **State** as a colored badge for the full closed set: `pending` (grey), `queued` (grey-blue), `starting` (amber), `deploying` (blue, legacy), `running` (green), `failed` (red), `terminated` (grey strikethrough).
- **FR4.2** The service detail page shows the state, the full spec (model, version, image, accelerator, card type, replicas), and — when `running` — the endpoint list with copy buttons and a curl snippet.
- **FR4.3** A `failed` service shows the failure reason returned by the Controller path; the detail page offers "Delete and retry" (delete + pre-filled create form).
- **FR4.4** The list refreshes on a 10-second poll while any service is not yet `running`, `failed` or `terminated`, and on manual refresh otherwise.

### FR5 — Scale

- **FR5.1** Each non-terminated service row offers "Scale", opening a small dialog with the current replica count and a new count (1–100).
- **FR5.2** Scaling calls `ScaleInferenceService` and returns immediately; the state stays `running` (or returns to `deploying` while replicas converge); the row shows the new desired count.

### FR6 — Delete

- **FR6.1** Each non-terminated service row offers "Delete", opening a confirmation dialog naming the service and warning: "Agents calling this service's endpoints will immediately receive errors."
- **FR6.2** Deletion is idempotent; the service moves to `terminated` and disappears from the default list view (a "show terminated" toggle reveals it).
- **FR6.3** Deleting a model referenced only by terminated services succeeds.

### FR7 — Endpoint consumption contract

- **FR7.1** Endpoints returned by `GetInferenceService` are OpenAI-compatible base URLs on the Inference Gateway; the console's curl snippet uses `/v1/chat/completions` with a `Bearer` API Key placeholder.
- **FR7.2** The console never fabricates endpoint URLs; it displays exactly what the API returns.

### FR8 — Service access policy

- **FR8.1** The service detail page's access-policy card toggles between "every platform user" (the default, no rows) and a restricted policy that lists specific organizations, projects and users.
- **FR8.2** Subjects are chosen **by name**, never typed as an id: a searchable combobox lists organizations, users (display name / username / email) and — after picking the project's organization — that organization's projects (a two-level cascade). The saved list shows the resolved display name next to the subject type.
- **FR8.3** The policy is staged, not persisted, until it is valid: choosing "restricted" with no subject opens the picker without sending a request, and the first added subject saves the policy. Removing the last subject (or choosing "every platform user") clears the rows and returns the service to the open default.
- **FR8.4** The policy is enforced on LLM calls, not only read back by the console: the data-plane gateway's key verification resolves the caller from the API key (owner user, organization, project) and the control plane rejects a caller who is not in a restricted service's subject list. The rejection is the OpenAI-shaped 403 `permission_error/model_not_allowed`; a failure to read the policy fails closed.

---

## 5. Page and Flow Design

### 5.1 Page Map

| Page / component | Purpose |
| --- | --- |
| **Models page** (`/models`) | Catalog: registered models with search, pagination, register action, per-card deploy action |
| **Register Model dialog** | Name, hub model ID, weight path, description |
| **Model detail page** (`/models/{model_id}`) | Metadata and deploy action |
| **Inference Services page** (`/inference-services`) | Service list with state badges, a mode column (whole card / vGPU slice), and scale/autoscaling/start-stop/delete actions. A vGPU service's scale and autoscaling entries are disabled with a reason: a slice is a fixed single replica. |
| **Deploy form** | The one-click deployment form (FR3): six numbered, rule-separated blocks whose fields are badged Required / Default / Optional (FR3.5) |
| **Service detail page** (`/inference-services/{service_id}`) | State, spec (the catalog image by `name:tag`, the mode, and for a vGPU service the pool's display name), endpoints with copy + curl snippet, failure reason, the access-policy card, and the same lifecycle actions the list offers (scale, autoscaling, start/stop, delete) in one compact header group. The header's logs and metrics links are grouped icon buttons with tooltips, and every panel pair keeps the same 16px rhythm |

### 5.2 Register Model Flow

```mermaid
flowchart TD
    A["Administrator opens Models page"] --> B["Click Register Model"]
    B --> C["Form: name, hub model id, weight path, description"]
    C --> D{Submit}
    D -->|Validation error| C
    D -->|OK| E["POST /api/v1/models"]
    E --> F{Hub model id already bound?}
    F -->|Yes| G["Inline conflict error"]
    G --> C
    F -->|No| H["Model appears in catalog"]
```

### 5.3 One-Click Deployment Flow

```mermaid
flowchart TD
    A["Administrator clicks Deploy on a model row"] --> B["Deploy dialog pre-filled with model"]
    B --> C["Choose accelerator (fleet-reported vendors + cpu)"]
    C --> D["Image dropdown filtered by accelerator"]
    D --> E["Enter service name, card type, replicas"]
    E --> F{Submit}
    F -->|Validation error| E
    F -->|OK| G["POST /api/v1/admin/inference-services"]
    G --> H["Response: service_id, state=pending"]
    H --> I["Navigate to service detail page, poll state"]
    I --> J{State}
    J -->|queued / starting / deploying| I
    J -->|running| K["Show endpoints + copy + curl snippet"]
    J -->|failed| L["Show failure reason, offer Delete and retry"]
```

### 5.4 Deployment Sequence (control plane and Controller)

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Platform administrator
    participant Console as Console
    participant CGW as Control Gateway
    participant Infer as infer module
    participant MQ as Message Queue
    participant CTRL as Controller
    participant K8s as Kubernetes

    Admin->>Console: Fill deploy form (model, image, accelerator, replicas)
    Console->>CGW: POST /api/v1/admin/inference-services
    CGW->>Infer: CreateInferenceService
    Infer->>Infer: Validate model, image, replicas, write desired state
    Infer->>MQ: Publish deploy message
    Infer-->>CGW: service_id, state=pending
    CGW-->>Console: 201 with service_id
    Console-->>Admin: Detail page polls state
    MQ->>CTRL: Consume deploy message
    CTRL->>K8s: Create LLMInferenceService and Service (mount shared weights)
    K8s-->>CTRL: Pods ready
    CTRL->>Infer: Report result, register endpoints
    Note over Console,Infer: Console polls GET /api/v1/admin/inference-services/{service_id}
    Infer-->>CGW: state=running, endpoints
    CGW-->>Console: Poll response with endpoints
    Console-->>Admin: Endpoints with copy + curl snippet
```

### 5.5 Scale and Delete Flow

```mermaid
flowchart TD
    A["Inference Services page"] --> B{"Administrator action"}
    B -->|Scale| C["Dialog: current replicas, new count 1-100"]
    C --> D["POST /api/v1/admin/inference-services/{service_id}:scale"]
    D --> E["Row shows new desired count"]
    B -->|Delete| F["Confirmation: Agents will get errors immediately"]
    F --> G{"Confirm"}
    G -->|Cancel| A
    G -->|Confirm| H["DELETE /api/v1/admin/inference-services/{service_id}"]
    H --> I["State becomes terminated, hidden from default view"]
```

---

## 6. API Surface Implications

The design spans three proto services, all served as HTTP via the Control Gateway (`grpc-gateway`). The current protos already define the needed surface; this design confirms and constrains it:

| RPC | HTTP | Purpose | Notes |
| --- | --- | --- | --- |
| `RegisterModel` (`taas.model.v1`) | `POST /api/v1/admin/models` | Register a catalog model | `name` required; `hub_model_id` required and unique; `weight_path` required |
| `ListModels` (`taas.model.v1`) | `GET /api/v1/admin/models` | Paginated catalog list | Returns `ModelSummary` (model_id, name, latest_version, weight_path) |
| `GetModel` (`taas.model.v1`) | `GET /api/v1/admin/models/{model_id}` | Model detail; the internal version fields remain for compatibility | Drives the detail page |
| `DeleteModel` (`taas.model.v1`) | `DELETE /api/v1/admin/models/{model_id}` | Remove a catalog entry | Blocked while referenced by live services |
| `CreateInferenceService` (`taas.infer.v1`) | `POST /api/v1/admin/inference-services` | One-click deploy | Returns `service_id`, `state=pending`; async via MQ |
| `ListInferenceServices` (`taas.infer.v1`) | `GET /api/v1/admin/inference-services` | Service list with states | Drives the list page and polling |
| `GetInferenceService` (`taas.infer.v1`) | `GET /api/v1/admin/inference-services/{service_id}` | Detail with endpoints | Endpoints only meaningful when `state=running` |
| `ScaleInferenceService` (`taas.infer.v1`) | `POST /api/v1/admin/inference-services/{service_id}:scale` | Change replicas only | In-place, no recreate |
| `DeleteInferenceService` (`taas.infer.v1`) | `DELETE /api/v1/admin/inference-services/{service_id}` | Retire a service | Idempotent, ends in `terminated` |
| `ListImages` (`taas.image.v1`) | `GET /api/v1/admin/images` | Image dropdown source | Filtered server-side by `accelerator` (and `engine`) |

Constraints on the contract:

1. `CreateInferenceService` must validate `model_id`/`model_version` existence and `replicas` range (1–100) synchronously, before publishing to the message queue — invalid requests must never reach the Controller.
2. `InferenceServiceSummary.state` is a string enum with the values `pending`, `queued`, `starting`, `deploying`, `running`, `failed`, `terminated`; the console relies on this closed set for badge rendering.
3. `GetInferenceServiceResponse.endpoints` must be empty unless `state=running`; the console displays endpoints only from the API, never constructing URLs itself.
4. `ScaleInferenceService` accepts only `replicas`; all other spec changes go through delete + create (D5).
5. `ListImages` responses must carry `accelerator` (and `engine`) so the console can filter the deploy form's image dropdown without extra calls (D4).

---

## 7. Acceptance Criteria

| # | Criterion | Verification |
| --- | --- | --- |
| AC1 | `RegisterModel` with a new name and hub model id succeeds and the model appears in `ListModels`; registering the same name again (default internal version) or an already-bound hub model id returns a conflict error | FVT |
| AC2 | `GetModel` returns the model's metadata; the response still carries the legacy version fields for compatibility, but the console does not render them | FVT |
| AC3 | `DeleteModel` on a model referenced by a non-terminated inference service returns an error naming the blocking service; after that service is deleted, the same call succeeds | FVT |
| AC4 | `CreateInferenceService` with a valid model, image, accelerator, and replicas returns immediately (no blocking on pods) with a `service_id` and `state=pending` | FVT (latency bound: < 2 s) |
| AC5 | `CreateInferenceService` with an unknown `model_id`, an out-of-range `replicas` (0 or 101), or an image whose `accelerator` differs from the request's accelerator returns a validation error and publishes nothing to the message queue | Unit test + FVT |
| AC6 | A deployment transitions `pending → queued → starting → running` and `GetInferenceService` then returns a non-empty `endpoints` list; the console shows the endpoints with a copy button and a curl snippet | FVT + E2E |
| AC7 | A deployment that cannot converge (e.g. missing weight path) reaches `failed` with a human-readable reason shown on the detail page | FVT (fault injection) |
| AC8 | `ScaleInferenceService` changes the desired replica count and returns success; the service stays `running` (or briefly `deploying` while replicas converge) and never resets other spec fields | FVT |
| AC9 | `DeleteInferenceService` is idempotent (second delete succeeds), moves the service to `terminated`, and the default list view hides terminated services | FVT |
| AC10 | The deploy form's image dropdown only offers images matching the selected accelerator; with zero matching images, submit is disabled and a hint points to Image Management | E2E |
| AC11 | The console's state badges cover the seven states `pending`, `queued`, `starting`, `deploying`, `running`, `failed`, `terminated` with distinct colors | Manual / E2E |
| AC12 | The service list polls at 10-second intervals while any service is not yet `running`, `failed` or `terminated` and stops polling when all are settled | Manual / E2E |
| AC13 | A version that names a storage backend the deployment no longer configures is rejected at deploy/start with `10326 INFER_STORAGE_BACKEND_UNAVAILABLE` instead of publishing a plan-less event: the serving pod must never silently mount the legacy weights claim (an empty volume produced a "Repo id must be in the form …" error deep inside vLLM) | Unit test + FVT |
| AC14 | A retry is judged by the rollout it just started: while the previous ReplicaSet's pod is still crash-looping, the controller keeps waiting for the new ReplicaSet instead of reporting the old pod's failure, and a service marked `failed` returns to `running` on its own once its pods are Ready again (the scanner publishes the recovery transition, deduplicated) | Unit test |
| AC15 | Choosing "restricted" access with no subjects neither persists nor errors: the subject picker appears and the policy is saved only when the first subject is added; removing the last subject (or choosing "everyone") returns the service to the open default without the server's "restricted policy needs at least one subject" rejection. The endpoint and access-policy panels keep the sibling 16px spacing. | Nightwatch E2E |
| AC16 | Subjects are picked by name from searchable comboboxes (organizations and users; projects after their organization, a two-level cascade); no id input exists, and saved subjects display their resolved name. | Nightwatch E2E |
| AC17 | A restricted policy is enforced on the LLM call path: a valid API key whose owner (user/organization/project) is not listed gets 403 `permission_error/model_not_allowed` before the engine is reached, an allowed subject gets a normal completion, and a policy read failure fails closed. | Unit test + manual curl |

---

## 8. Open Items Deferred

| Item | Deferred to |
| --- | --- |
| Image registration UI, versioning, and the full image × card-type adaptation matrix | Implemented (feature #3) |
| Image pre-pull / warmup orchestration and cold-start optimization | Implemented (feature #3) |
| Per-model and per-card pricing display in the catalog and deploy form | Implemented (pricing feature) |
| Tenant-level model authorization (which tenants may deploy which models) | Implemented (model-authorization feature) |
| Autoscaling policies | Implemented with the KServe `autoscaling` (features #16/#47) |
| Canary upgrades and blue-green deployment | Future feature point |
| Fine-tuning flows and custom model onboarding beyond weight-path registration | Future feature point |

## Service states and engine parameters

### State machine

A service reports the phase the cluster is actually in, not a timer:

| state | meaning | who sets it |
| --- | --- | --- |
| `pending` | created, the change is still queued in the broker | the create RPC |
| `queued` | the controller accepted the change; nothing is scheduled yet | controller |
| `starting` | the scheduler placed a pod on a node; the engine is loading weights | controller |
| `running` | the engine itself answers its health endpoint (`/health`, SGLang also `/health_generate`) | controller |
| `failed` | scheduling, image pull, container start or health check failed | controller |
| `terminated` | deleted | the delete RPC |

A pod that is merely `Running` does not mean the service serves traffic: the
engine process is up before it has loaded the weights. `starting` exists so
the console shows that gap. Unschedulable pods, `ImagePullBackOff`,
`CreateContainerError` and `OOMKilled` fail immediately with the cluster's
own reason instead of waiting for the 20-minute timeout. `deploying` remains
reportable for compatibility with an older controller.

### Engine parameters

`CreateInferenceService` accepts `engine_args` (flag name without the leading
dashes → value; a value prefixed `flag:` is a valueless switch, `flag:false`
emits nothing) and `extra_args` (free-form arguments appended verbatim). The
controller turns them into the container command line, so operators can tune
the engine without a server change. The console renders a per-engine catalog
(vLLM, SGLang) as typed fields and offers extra rows for everything the
catalog does not know. Flag names are validated (lowercase, digits, hyphens,
underscores) and bounded, so a parameter cannot inject another command; a bad
name answers 10318 `INFER_ENGINE_ARGS_INVALID`.

## Fleet-driven catalogs and the Harbor import

### Accelerator vendors and card types come from the cluster

The register, import and deploy forms read the accelerator inventory
(`ListCardTypeSummary`) instead of a constant: the vendor list is whatever the
nodes report, and the card type is a select of the cards that vendor actually
carries, with free/total counts. Offering hardware the fleet does not have only
produces an unschedulable pod; a fleet that grows a vendor needs no console
change. `cpu` is always offered: a CPU-only image (an embedding server, a small
classifier, a tokenizer sidecar) runs on any node, and the reconciler then
requests no accelerator resource at all.
