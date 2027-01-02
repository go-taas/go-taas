// Typed client for the control-plane REST gateway. All int64 fields arrive
// as JSON strings (grpc-gateway convention), so numeric-looking strings are
// parsed where the UI needs numbers.
//
// Console surface separation (feature-17): the client is realm-scoped. A
// realm is either "user" (end-user console, API prefix /api/v1/*) or
// "admin" (admin console, API prefix /api/v1/admin/*). Each realm keeps its
// own session token and organization keys, and the client refuses a path
// whose prefix does not belong to its realm (a runtime mirror of the
// gateway realm guard).

import { getDisplayTimezone } from './display';

export type Realm = 'user' | 'admin';

export interface ResponseEnvelope {
  code: number;
  message: string;
}

export class ApiError extends Error {
  code: number;
  constructor(code: number, message: string) {
    super(message);
    this.code = code;
  }
}

// errorCode extracts the business code from a failed API call. The gateway
// carries the code in the typed ApiError (`code`) while the human-readable
// `message` is the backend's English text, so callers must branch on the
// code instead of substring-matching the message.
export function errorCode(error: unknown): number {
  if (error && typeof error === 'object' && 'code' in error) {
    const code = (error as { code?: unknown }).code;
    if (typeof code === 'number') return code;
  }
  return 0;
}

// isPermissionDenied reports whether an admin API failure means the caller
// lacks the platform role (or is using the wrong console's session). The
// gateway puts the numeric code in the error message for some pages and in
// the typed error for others, so both forms are checked.
export function isPermissionDenied(error: unknown): boolean {
  if (error && typeof error === 'object' && 'code' in error) {
    const code = (error as { code?: unknown }).code;
    if (code === 10036 || code === 10038) return true;
  }
  const message = error instanceof Error ? error.message : String(error ?? '');
  return /\b(10036|10038)\b/.test(message);
}

// ---- realm-scoped storage keys (feature-17 AD5) ----

export function tokenKey(realm: Realm): string {
  return `go-taas.${realm}.session-token`;
}

export function orgKey(realm: Realm): string {
  return `go-taas.${realm}.org-id`;
}

// Legacy keys from before the surface split (feature-17 AD9). They are
// adopted into the booting realm's keys and then deleted.
const LEGACY_TOKEN_KEY = 'go-taas.session-token';
const LEGACY_ORG_KEY = 'go-taas.org-id';

export function getSessionToken(realm: Realm): string {
  return localStorage.getItem(tokenKey(realm)) || '';
}

// sessionAuthHeader returns the Authorization header value for the realm's
// session, or "" when there is none. It exists so a request that cannot go
// through the api client (a multipart upload, which needs the browser's
// upload progress events) authenticates exactly like every other call.
export function sessionAuthHeader(realm: Realm): string {
  const token = getSessionToken(realm);
  return token ? `Bearer ${token}` : '';
}

export function setSessionToken(realm: Realm, token: string): void {
  if (token) {
    localStorage.setItem(tokenKey(realm), token);
  } else {
    localStorage.removeItem(tokenKey(realm));
  }
}

export function getOrgId(realm: Realm): string {
  return localStorage.getItem(orgKey(realm)) || '';
}

export function setOrgId(realm: Realm, id: string): void {
  if (id) {
    localStorage.setItem(orgKey(realm), id);
  } else {
    localStorage.removeItem(orgKey(realm));
  }
}

// adoptLegacyStorage migrates the pre-split keys into the given realm's
// keys (only when the realm key is absent) and then deletes the legacy
// keys. Idempotent; called once per surface boot (feature-17 AD9).
export function adoptLegacyStorage(realm: Realm): void {
  const map: [string, string][] = [
    [LEGACY_TOKEN_KEY, tokenKey(realm)],
    [LEGACY_ORG_KEY, orgKey(realm)],
  ];
  for (const [legacy, target] of map) {
    const value = localStorage.getItem(legacy);
    if (value && !localStorage.getItem(target)) {
      localStorage.setItem(target, value);
    }
    localStorage.removeItem(legacy);
  }
}

// apiPrefix returns the API prefix of a realm.
export function apiPrefix(realm: Realm): string {
  return realm === 'admin' ? '/api/v1/admin' : '/api/v1';
}

// pathBelongsToRealm reports whether a path's prefix matches the realm.
function pathBelongsToRealm(realm: Realm, path: string): boolean {
  if (realm === 'admin') {
    return path === '/api/v1/admin' || path.startsWith('/api/v1/admin/');
  }
  // User realm: any /api/v1/* path that is not the admin prefix.
  return path.startsWith('/api/v1/') && !path.startsWith('/api/v1/admin');
}

function createRequest<T>(
  realm: Realm,
  method: string,
  path: string,
  orgId: string,
  body?: unknown,
): Promise<T> {
  if (!pathBelongsToRealm(realm, path)) {
    throw new ApiError(10038, `path ${path} does not belong to the ${realm} surface`);
  }
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  const sessionToken = getSessionToken(realm);
  if (sessionToken) {
    // Session present: the session's active org is authoritative (D6).
    headers['Authorization'] = `Bearer ${sessionToken}`;
  } else {
    // No session: transitional header for CLI/transitional access.
    headers['X-Organization-Id'] = orgId;
  }
  return fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  }).then(async (res) => {
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    // Business errors come back as {code, message} with HTTP 500; transport
    // errors use other statuses. Branch on the body code, not the HTTP status.
    const envelope = (data.response ?? data) as ResponseEnvelope | undefined;
    if (envelope && typeof envelope.code === 'number' && envelope.code !== 0) {
      throw new ApiError(envelope.code, envelope.message || 'request failed');
    }
    return data as T;
  });
}

export function createApi(realm: Realm) {
  return {
    get: <T>(path: string, orgId: string) => createRequest<T>(realm, 'GET', path, orgId),
    post: <T>(path: string, orgId: string, body?: unknown) =>
      createRequest<T>(realm, 'POST', path, orgId, body),
    put: <T>(path: string, orgId: string, body?: unknown) =>
      createRequest<T>(realm, 'PUT', path, orgId, body),
    del: <T>(path: string, orgId: string) => createRequest<T>(realm, 'DELETE', path, orgId),
    patch: <T>(path: string, orgId: string, body?: unknown) =>
      createRequest<T>(realm, 'PATCH', path, orgId, body),
  };
}

// Backward-compatible default client for the admin surface (the existing
// admin pages call /api/v1/admin/*). New code should use createApi(realm).
export const api = createApi('admin');

// ---- shared API shapes ----

export interface PageMeta {
  total: string;
  offset: string;
  limit: string;
}

export interface ApiKeySummary {
  keyId: string;
  name: string;
  prefix: string;
  createdAt: string;
  expiresAt: string;
  revoked: boolean;
  revokedAt: string;
  rateLimitRpm?: string;
  rateLimitTpm?: string;
  // models is the key's model allow-list (feature #46): catalog model
  // IDs in stored order; empty/undefined = all org-granted models.
  models?: string[];
  // organizationId is the key's owning organization.
  organizationId?: string;
  // ownerUserId is the key's personal owner; empty means the key is
  // organization-shared.
  ownerUserId?: string;
  ownerDisplayName?: string;
  // projectId is the key's optional project.
  projectId?: string;
  projectDisplayName?: string;
  // shared reports whether the key has no personal owner.
  shared?: boolean;
}

// UserQuota is one user's limits inside an organization. A 0 limit is
// unlimited.
export interface UserQuota {
  organizationId: string;
  userId: string;
  displayName: string;
  role: string;
  maxConcurrentRequests: string;
  maxBatchJobsPerDay: string;
  maxOutputTokensPerRequest: string;
  maxTokensPerMinute: string;
  maxInputTokens: string;
  monthlySpendLimitCents: string;
  updatedAt: string;
  updatedBy: string;
  updatedByDisplayName: string;
  // spentThisCycleCents / remainingCents are this person's settled spend
  // this month and the budget left (0 when the budget is unlimited).
  spentThisCycleCents?: string;
  remainingCents?: string;
}

// EffectiveQuota is the limit the data plane enforces after combining
// the organization, project and personal tiers. 0 = unlimited.
export interface EffectiveQuota {
  maxConcurrentRequests: string;
  maxBatchJobsPerDay: string;
  maxOutputTokensPerRequest: string;
  monthlySpendLimitCents: string;
  /** Rolling-minute token budget shared by the scope; 0 = unlimited. */
  maxTokensPerMinute: string;
  /** Per-request prompt token cap; 0 = unlimited. */
  maxInputTokens: string;
}

export interface ModelSummary {
  modelId: string;
  name: string;
  latestVersion: string;
  weightPath: string;
  createdAt: string;
  // restricted is true iff the model has at least one authorization grant
  // (feature #13): it is then usable only by the granted organizations.
  restricted?: boolean;
  // Feature #48: the external marker. An external model has no version row.
  external?: boolean;
  providerName?: string;
  // providerId and upstreamModelId are admin-only.
  providerId?: string;
  upstreamModelId?: string;
  published?: boolean;
  // hubModelId is the model's globally unique id on a public model hub
  // ("<vendor>/<model>"), empty when the model is not bound to a hub.
  hubModelId?: string;
  // storageBackend is the backend the latest version's weights live in;
  // empty means the platform default backend.
  storageBackend?: string;
}

// EngineParamTemplate is a reusable set of engine parameters plus the
// deployment context it applies to (an empty context field matches any
// value). The deploy form loads the matching template so an operator does not
// retype a dozen flags.
export interface EngineParamTemplate {
  templateId: string;
  name: string;
  description?: string;
  engine: string;
  modelId?: string;
  modelName?: string;
  topology?: string;
  accelerator?: string;
  acceleratorType?: string;
  engineArgs?: Record<string, string>;
  extraArgs?: string[];
  roleEngineArgs?: RoleEngineArgs[];
  env?: Record<string, string>;
  createdAt?: string;
  updatedAt?: string;
  updatedBy?: string;
  // matchScore is how specifically the template matched the list query
  // (read-only; the deploy form shows the best match first).
  matchScore?: number;
}

// RdmaConfig requests RDMA network devices for an inference service's pods.
// The platform allocates them through Kubernetes DRA: the controller writes a
// ResourceClaimTemplate per service and every pod gets its own device.
export interface RdmaConfig {
  enabled?: boolean;
  // How many devices one pod requests (0/undefined reads as 1).
  devices?: number;
  // DeviceClass to allocate from; empty uses the platform default.
  deviceClass?: string;
}

// RoleEngineArgs is one role's engine parameters inside a template or a
// service.
export interface RoleEngineArgs {
  role: string;
  engineArgs?: Record<string, string>;
  extraArgs?: string[];
  env?: Record<string, string>;
}

// ModelDownload is one background hub download job.
export interface ModelDownload {
  downloadId: string;
  source: string;
  hubModelId: string;
  name: string;
  version: string;
  // state is queued, downloading, succeeded or failed.
  state: string;
  message?: string;
  // phase names the stage moving bytes: download (hub -> temp dir) or
  // upload (temp dir -> object store). Empty when unknown.
  phase?: string;
  // bytes is the number of weight bytes already on disk (JSON string for
  // the int64 proto field).
  bytes: string | number;
  // totalBytes is the model's size on the hub; 0 when the hub reported no
  // sizes, in which case progress stays indeterminate.
  totalBytes?: string | number;
  weightPath?: string;
  modelId?: string;
  // storageBackend is the backend the job writes the weights to.
  storageBackend?: string;
  createdAt: string;
  updatedAt: string;
}

// StorageBackend is one model-weights backend the platform can store on.
export interface StorageBackend {
  name: string;
  // type is filesystem or objectstore.
  type: string;
  defaultDelivery: string;
  allowedDeliveries?: string[];
  isDefault?: boolean;
  mountPath?: string;
  provider?: string;
  endpoint?: string;
  bucket?: string;
  warmupEnabled?: boolean;
}

// ModelUploadSession is one resumable, chunked upload of a local model
// archive into the shared weights storage. The client creates the session,
// streams the file in fixed-size parts (partSizeBytes), then completes it so
// the platform extracts and registers the model.
export interface ModelUploadSession {
  uploadId: string;
  name: string;
  hubModelId: string;
  version: string;
  description: string;
  storageBackend: string;
  archiveName: string;
  totalBytes: number;
  partSizeBytes: number;
  // state is creating, uploading, completing, processing, succeeded,
  // failed or cancelled.
  state: string;
  bytesReceived: number;
  modelId?: string;
  message?: string;
  // Unix seconds, formatted by formatTime().
  createdAt: string | number;
  updatedAt: string | number;
}

// ImageImportTask is one asynchronous registry import: the server copies the
// source image into the platform's Harbor project, then registers the catalog
// row. The console polls the task list for the state while it runs.
export interface ImageImportTask {
  taskId: string;
  sourceReference: string;
  destinationReference: string;
  accelerator: string;
  engine: string;
  description: string;
  // state is pending, running, succeeded or failed.
  state: string;
  failureReason: string;
  imageId: string;
  // bytesDone/totalBytes drive the console progress bar while the copy
  // runs. totalBytes is the compressed source layer sum; a zero total
  // means progress is indeterminate.
  bytesDone: string | number;
  totalBytes: string | number;
  // createdAt is the enqueue time in unix seconds (formatTime reads it).
  createdAt: string | number;
  updatedAt: string | number;
}

// ImageUploadTask is one archive upload from the operator's disk. The row is
// created when the transfer starts, so the panel shows live progress the way
// the model upload list does.
export interface ImageUploadTask {
  taskId: string;
  archiveName: string;
  name: string;
  tag: string;
  accelerator: string;
  engine: string;
  // state is uploading, processing, succeeded, failed or cancelled.
  state: string;
  bytesReceived: number;
  totalBytes: number;
  imageId: string;
  reference: string;
  message: string;
  actor: string;
  createdAt: string | number;
  updatedAt: string | number;
}

// ModelTransfer is one asynchronous copy/download/delete job.
export interface ModelTransfer {
  transferId: string;
  operation: string;
  modelId?: string;
  modelName?: string;
  version?: string;
  sourceBackend?: string;
  targetBackend?: string;
  sourceUri?: string;
  targetUri?: string;
  weightPath?: string;
  state: string;
  message?: string;
  // phase names the stage moving bytes: download, upload or unpack.
  phase?: string;
  // int64 fields arrive as JSON strings.
  bytes: string | number;
  totalBytes?: string | number;
  jobName?: string;
  createdAt: string;
  updatedAt: string;
}

// ModelCacheEntry is one model's node-local warmup state.
export interface ModelCacheEntry {
  cacheId: string;
  modelId?: string;
  modelName?: string;
  version?: string;
  backend?: string;
  sourceUri?: string;
  weightPath?: string;
  cacheName?: string;
  nodeGroups?: string[];
  state: string;
  message?: string;
  warmedNodes?: string[];
  totalNodes?: number;
  sizeBytes?: string | number;
  createdAt: string;
  updatedAt: string;
}

// WarmupNodeGroup is one platform-managed warmup node pool. It is created
// and edited in the Operations console, not in Helm.
export interface WarmupNodeGroup {
  name: string;
  nodeSelector?: Record<string, string>;
  storageLimit?: string;
  hostPath?: string;
  storageClass?: string;
  readyNodes?: number;
  totalNodes?: number;
  createdAt?: string;
  updatedAt?: string;
}

// WarmupNodeModel is one model copy a node reports.
export interface WarmupNodeModel {
  cacheName?: string;
  modelName?: string;
  nodeGroup?: string;
  state?: string;
}

// WarmupNode is the last observation of one KServe LocalModelNode.
export interface WarmupNode {
  name: string;
  nodeGroups?: string[];
  models?: WarmupNodeModel[];
  modelCount?: number;
  downloadedCount?: number;
  updatedAt?: number | string;
}

// AvailableModel is the masked user-realm catalog projection (feature-17
// AD8): no weight_path, version list or grant rows.
export interface AvailableModel {
  modelId: string;
  name: string;
  latestVersion: string;
  // Feature #16 read-only autoscaling projection.
  autoscaling?: ModelAutoscaling;
  // Feature #19 masked compatibility summary (e.g. "vLLM · A800, H800").
  compatibility?: string;
  // Feature #48: the masked external marker (external + provider_name only).
  external?: boolean;
  providerName?: string;
  // Feature #49: the virtual (routing-group) marker. A virtual entry has
  // no version row; the platform selects the serving model per request.
  virtual?: boolean;
  // pricing is the model's current rate card; absent when it is unpriced.
  pricing?: AvailableModelPricing;
}

/** AvailableModelPricing is the masked rate card of one model. */
export interface AvailableModelPricing {
  inputPricePerMillion: number;
  outputPricePerMillion: number;
  cachedPricePerMillion: number;
  currency: string;
  /** acceleratorType is the card type the rate applies to; "default" is the model-wide fallback. */
  acceleratorType?: string;
}

export interface InferenceServiceSummary {
  serviceId: string;
  name: string;
  modelId: string;
  modelVersion: string;
  imageId: string;
  replicas: number;
  state: string;
  updatedAt: string;
  // Feature #16 autoscaling summary fields.
  autoscalingEnabled?: boolean;
  prefillEnabled?: boolean;
  prefillAutoscalingSupported?: boolean;
  currentReplicas?: number;
  minReplicas?: number;
  maxReplicas?: number;
  autoscalingState?: string;
  // organizationId is the organization that created the service. A
  // service belongs to the platform, so this is provenance, not an access
  // boundary.
  organizationId?: string;
  // accessRestricted is true when the access policy names specific
  // organizations, projects or users. False means every platform user may
  // use the service.
  accessRestricted?: boolean;
  // accelerator is the hardware platform the service runs on (a registered accelerator
  // vendor). acceleratorType is the concrete card model, when one
  // was named at creation.
  accelerator?: string;
  acceleratorType?: string;
  // Serving topology: single (one pod per replica), distributed (one pod
  // group per replica) or pd (separate prefill/decode roles). The topology
  // decides the roles the serving object asks for.
  topology?: ServingTopology;
  tensorParallelSize?: number;
  pipelineParallelSize?: number;
  prefillReplicas?: number;
  decodeReplicas?: number;
  // Per-pod resource shape and scheduling priority. Every topology accepts
  // them; the platform schedules the pods through Volcano.
  scheduling?: PodScheduling;
  // rdma is the RDMA device request of the service's pods.
  rdma?: RdmaConfig;
  // imageReference is the catalog image as "name:tag". The console shows it
  // instead of the opaque image id.
  imageReference?: string;
  // sharedGpu is true when the service runs on a vGPU slice. The console
  // shows the mode and disables the whole-card actions (scale, autoscaling)
  // because a slice is fixed at one replica.
  sharedGpu?: boolean;
  poolId?: string;
  poolName?: string;
}

// PodScheduling is how much of a node one pod asks for, plus the priority it
// competes with. gpuPerPod 0 reads as 1; cpuCores and memoryMib 0 mean "no
// request".
export interface PodScheduling {
  gpuPerPod?: number;
  cpuCores?: number;
  memoryMib?: number;
  priority?: string;
}

// ServingTopology is the serving layout. "multinode" spreads one replica
// across one pod per worker (each on its own machine); "distributed" is its
// pre-rename spelling and is normalized on read.
export type ServingTopology = 'single' | 'multinode' | 'pd';

/** normalizeTopology maps a stored or legacy layout name to the current set. */
export function normalizeTopology(topology?: string): ServingTopology {
  switch ((topology || '').toLowerCase()) {
    case 'multinode':
    case 'distributed':
      return 'multinode';
    case 'pd':
      return 'pd';
    default:
      return 'single';
  }
}

// ImageRegistryConfig is the internal Harbor registry the image import flow
// pushes to. configured=false means no registry is set and the console
// disables the import action.
export interface ImageRegistryConfig {
  configured: boolean;
  hostname: string;
  project: string;
  exampleReference: string;
}

// InferenceServiceAccessSubject is one grant in a service's access policy.
export interface InferenceServiceAccessSubject {
  subjectType: string; // org | project | user
  subjectId: string;
  label?: string;
}

export interface InferenceServiceAccess {
  restricted: boolean;
  subjects: InferenceServiceAccessSubject[];
}

// ---- inference autoscaling (feature #16) ----

export interface AutoscalingPolicy {
  enabled: boolean;
  minReplicas: number;
  maxReplicas: number;
  targetConcurrency: number;
  scaleToZero: boolean;
  cooldownSeconds: number;
  prefillEnabled?: boolean;
}

export interface AutoscalingRoleStatus {
  currentConcurrency: number;
  desiredGroups: number;
  readyGroups: number;
  desiredPods: number;
  readyPods: number;
  updatedPods: number;
}

export interface AutoscalingStatus {
  state: string;
  currentReplicas: number;
  desiredReplicas: number;
  currentConcurrency: number;
  targetConcurrency: number;
  lastScalingEventAt: string;
  errorReason?: string;
  roleStatus?: Record<string, AutoscalingRoleStatus>;
}

export interface GetAutoscalingPolicyResponse {
  response: { code: number; message: string };
  policy?: AutoscalingPolicy;
}

export interface GetInferenceServiceResponse {
  response: { code: number; message: string };
  service: InferenceServiceSummary;
  endpoints: string[];
  autoscaling?: AutoscalingPolicy;
  autoscalingStatus?: AutoscalingStatus;
}

// ModelAutoscaling is the masked user-realm autoscaling projection
// (feature #16, AD13): no operator fields.
export interface ModelAutoscaling {
  autoscaled: boolean;
  currentReplicas: number;
  minReplicas: number;
  maxReplicas: number;
  scaleToZero: boolean;
  state: string; // steady | scaling | scaled-to-zero | warming-up | fixed
}

export interface GetAvailableModelResponse {
  response: { code: number; message: string };
  model?: AvailableModel;
  autoscaling?: ModelAutoscaling;
}

export interface ImageSummary {
  imageId: string;
  name: string;
  tag: string;
  accelerator: string;
  engine: string;
  description?: string;
  inUseCount: string;
  lastWarmupState?: string;
  lastWarmupAt?: string;
  createdAt: string;
  // state is the row lifecycle: empty for a usable image, "deleting" while
  // the platform removes the Harbor artifact before dropping the row.
  state?: string;
}

export interface InUseService {
  serviceId: string;
  name: string;
  state: string;
}

export interface WarmupNodeResult {
  node: string;
  state: string;
  message?: string;
}

export interface WarmupTaskSummary {
  taskId: string;
  imageId: string;
  state: string;
  nodeSelector?: Record<string, string>;
  nodeResults?: WarmupNodeResult[];
  failureReason?: string;
  createdAt: string;
  updatedAt: string;
}

// ---- metering ----

export interface TokenUsage {
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
}

export interface VoucherSummary {
  voucherId: string;
  requestId: string;
  organizationId: string;
  modelId: string;
  usage?: TokenUsage;
  completedAt: string;
  apiKeyId: string;
  serviceId: string;
  settled: boolean;
  estimatedCostCents?: string;
  priced?: boolean;
}

export interface UsageSummaryRow {
  groupKey: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  requestCount: string;
  settledHours: string;
  pendingHours: string;
}

export interface UsageRecordSummary {
  usageRecordId: string;
  organizationId: string;
  apiKeyId: string;
  periodStart: string;
  periodEnd: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  requestCount: string;
  settledAt: string;
}

// ---- usage dashboard (feature #9) ----

export interface DashboardCard {
  totalCostCents: string;
  // totalCostMicros is the same amount at 1e-6 currency precision.
  totalCostMicros: string;
  currency: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  requestCount: string;
  unpricedRequestCount: string;
  dataThrough: string;
  // lifetimeCostMicros is the scope's all-time charged cost in
  // micro-units: it ignores the requested range but honors the model and
  // API-key filters.
  lifetimeCostMicros: string;
}

export interface DashboardGroup {
  groupKey: string;
  costCents: string;
  // costMicros is the same amount at 1e-6 currency precision.
  costMicros: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  requestCount: string;
  priced: boolean;
}

export interface DailyBucket {
  date: string;
  groups: DashboardGroup[];
}

export interface UsageDashboardResponse {
  response: { code: number; message: string };
  cards?: DashboardCard;
  dailyBuckets?: DailyBucket[];
}

// ---- model observability (feature #24) ----

export interface ObservabilityCard {
  requestCount: string;
  errorCount: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
  p99LatencyMs: string;
  ttftP50Ms: string;
  ttftP95Ms: string;
  outputTokensPerSec: string;
  inputTokensPerSec: string;
  dataThrough: string;
}

export interface ModelObservabilityRow {
  modelId: string;
  modelName: string;
  requestCount: string;
  errorCount: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
  p99LatencyMs: string;
  outputTokensPerSec: string;
  dataThrough: string;
}

export interface ObservabilitySeriesPoint {
  bucket: string;
  requestCount: string;
  errorCount: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
  p99LatencyMs: string;
  outputTokensPerSec: string;
  inputTokensPerSec: string;
}

export interface ObservabilityKeyRow {
  apiKeyId: string;
  apiKeyName: string;
  requestCount: string;
  errorCount: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
  p99LatencyMs: string;
  outputTokensPerSec: string;
}

export interface GetObservabilityOverviewResponse {
  response: ResponseEnvelope;
  cards?: ObservabilityCard;
  models?: ModelObservabilityRow[];
  series?: ObservabilitySeriesPoint[];
}

export interface GetModelObservabilityResponse {
  response: ResponseEnvelope;
  cards?: ObservabilityCard;
  series?: ObservabilitySeriesPoint[];
  keys?: ObservabilityKeyRow[];
}

// ---- API key usage analytics (feature #28) ----
// Admin surface: /api/v1/admin/usage/keys/*. User surface (masked):
// /api/v1/usage/keys/*. int64 fields arrive as strings.

export interface UsageKeysCard {
  requestCount: string;
  errorCount: string;
  totalTokens: string;
  totalCostCents: string;
  totalCostMicros: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
  dataThrough: string;
}

export interface UsageKeyRow {
  apiKeyId: string;
  apiKeyName: string;
  organizationId: string;
  requestCount: string;
  errorCount: string;
  totalTokens: string;
  totalCostCents: string;
  totalCostMicros: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
  dataThrough: string;
}

export interface UsageKeyTopRow {
  apiKeyId: string;
  apiKeyName: string;
  totalCostCents: string;
  totalCostMicros: string;
  requestCount: string;
  totalTokens: string;
  sharePct: string;
}

export interface UsageKeysSeriesPoint {
  bucket: string;
  requestCount: string;
  errorCount: string;
  totalTokens: string;
  totalCostCents: string;
  totalCostMicros: string;
  avgLatencyMs: string;
  p95LatencyMs: string;
}

export interface GetUsageKeysOverviewResponse {
  response: ResponseEnvelope;
  cards?: UsageKeysCard;
  keys?: UsageKeyRow[];
  topKeys?: UsageKeyTopRow[];
  series?: UsageKeysSeriesPoint[];
}

export interface GetUsageKeysResponse {
  response: ResponseEnvelope;
  cards?: UsageKeysCard;
  series?: UsageKeysSeriesPoint[];
}

// ---- error analysis (feature #31) ----
// Admin surface: /api/v1/admin/errors/*. User surface (masked):
// /api/v1/errors/*. int64 fields arrive as strings.

export interface ErrorAnalysisCard {
  errorCount: string;
  requestCount: string;
  topCause: string;
  topCauseSharePct: string;
  dataThrough: string;
}

export interface ErrorCauseRow {
  errorCode: string;
  errorMessage: string;
  errorCount: string;
  errorRate: string;
  sharePct: string;
}

export interface ErrorSeriesPoint {
  bucket: string;
  errorCount: string;
  requestCount: string;
  errorRate: string;
}

export interface GetErrorAnalysisOverviewResponse {
  response: ResponseEnvelope;
  cards?: ErrorAnalysisCard;
  causes?: ErrorCauseRow[];
  series?: ErrorSeriesPoint[];
}

export interface GetErrorAnalysisResponse {
  response: ResponseEnvelope;
  cards?: ErrorAnalysisCard;
  series?: ErrorSeriesPoint[];
}

// ---- cost analytics (feature #29) ----
// Admin surface: /api/v1/admin/cost/*. User surface (masked):
// /api/v1/cost/*. int64 fields arrive as strings.

export interface CostAnalyticsCard {
  totalCostCents: string;
  totalCostMicros: string;
  totalTokens: string;
  requestCount: string;
  topDimensionValue: string;
  topDimensionSharePct: string;
  dataThrough: string;
}

export interface CostBreakdownRow {
  dimensionValue: string;
  dimensionName: string;
  totalCostCents: string;
  totalCostMicros: string;
  totalTokens: string;
  costPerToken: string;
  sharePct: string;
  requestCount: string;
}

export interface UsageOverviewCard {
  totalCostMicros: string;
  totalTokens: string;
  requestCount: string;
  dataThrough: string;
  topDimensionValue?: string;
  topDimensionSharePct?: string;
}

export interface UsageOverviewRow {
  dimensionValue: string;
  dimensionName?: string;
  totalCostMicros: string;
  totalTokens: string;
  requestCount: string;
  sharePct: string;
}

export interface UsageOverviewSeriesPoint {
  bucket: string;
  totalCostMicros: string;
  totalTokens: string;
  requestCount: string;
}

export interface UsageOverviewResponse {
  response: ResponseEnvelope;
  cards?: UsageOverviewCard;
  breakdown?: UsageOverviewRow[];
  series?: UsageOverviewSeriesPoint[];
}

export interface CostSeriesPoint {
  bucket: string;
  totalCostCents: string;
  totalCostMicros: string;
  totalTokens: string;
  costPerToken: string;
  requestCount: string;
}

export interface GetCostAnalyticsOverviewResponse {
  response: ResponseEnvelope;
  cards?: CostAnalyticsCard;
  breakdown?: CostBreakdownRow[];
  series?: CostSeriesPoint[];
}

export interface GetCostAnalyticsResponse {
  response: ResponseEnvelope;
  cards?: CostAnalyticsCard;
  series?: CostSeriesPoint[];
}

// ---- system health & status (feature #30) ----
// Admin surface only: /api/v1/admin/status. int64 fields arrive as
// strings.

export interface SystemDependency {
  dependencyId: string;
  dependencyName: string;
  status: string;
}

export interface SystemComponent {
  componentId: string;
  componentName: string;
  componentType: string;
  status: string;
  uptimeSeconds: string;
  lastCheckedAt: string;
  dependencies?: SystemDependency[];
}

export interface SystemStatusPage {
  overallStatus: string;
  lastCheckedAt: string;
  componentCount: string;
}

export interface GetSystemStatusResponse {
  response: ResponseEnvelope;
  overallStatus?: string;
  components?: SystemComponent[];
  statusPage?: SystemStatusPage;
  lastCheckedAt?: string;
}

// ---- request tracing (feature #27) ----

export interface TraceSummary {
  traceId: string;
  organizationId: string;
  apiKeyId: string;
  apiKeyName: string;
  modelId: string;
  modelName: string;
  serviceId: string;
  status: string;
  error: string;
  totalLatencyMs: string;
  ttftMs: string;
  generationMs: string;
  createdAt: string;
}

export interface TraceSpan {
  spanId: string;
  traceId: string;
  parentSpanId: string;
  name: string;
  kind: string;
  startOffsetMs: string;
  durationMs: string;
  status: string;
  error: string;
  attributes: string;
}

export interface TraceDetail {
  traceId: string;
  organizationId: string;
  apiKeyId: string;
  apiKeyName: string;
  modelId: string;
  modelName: string;
  serviceId: string;
  status: string;
  error: string;
  totalLatencyMs: string;
  ttftMs: string;
  generationMs: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  createdAt: string;
  spans?: TraceSpan[];
}

export interface ListTracesResponse {
  response: ResponseEnvelope;
  traces?: TraceSummary[];
  nextPageToken: string;
}

export interface GetTraceResponse {
  response: ResponseEnvelope;
  trace?: TraceDetail;
}

// ---- per-tenant model authorization (feature #13) ----

export interface ModelAuthorization {
  organizationId: string;
  grantedBy: string;
  // grantedByDisplayName is the grantor's display name (else username).
  grantedByDisplayName?: string;
  createdAt: string;
}

export interface ListModelAuthorizationsResponse {
  response: ResponseEnvelope;
  authorizations?: ModelAuthorization[];
  pageMeta?: PageMeta;
}

// ---- request logs (feature #12) ----

export interface RequestLog {
  requestLogId: string;
  requestId: string;
  organizationId: string;
  apiKeyId: string;
  modelId: string;
  serviceId: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  latencyMs: string;
  status: string; // REQUEST_LOG_STATUS_SUCCESS | _ERROR | _STREAMING
  error: string;
  createdAt: string;
}

export interface ListRequestLogsResponse {
  response: { code: number; message: string };
  requestLogs: RequestLog[];
  pageMeta?: PageMeta;
}

/**
 * requestLogStatusParam maps the console's URL-friendly status value to the
 * proto enum name the gateway accepts in ListRequestLogsRequest.status.
 * The wire field is an enum, so "status=error" is rejected; the selector
 * keeps human-readable values while the request carries the enum identity.
 */
export function requestLogStatusParam(status: string | null | undefined): string {
  switch ((status || '').trim().toLowerCase()) {
    case 'success':
      return 'REQUEST_LOG_STATUS_SUCCESS';
    case 'error':
      return 'REQUEST_LOG_STATUS_ERROR';
    case 'streaming':
      return 'REQUEST_LOG_STATUS_STREAMING';
    default:
      return '';
  }
}

// ---- playground (feature #12) ----

export interface PlaygroundInferResponse {
  response: { code: number; message: string };
  completion: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  latencyMs: string;
  // Feature #49: the real model that served a virtual-name request.
  servedModel?: string;
}

// ---- inference endpoint (feature #21, SDK / Quickstart) ----

export interface InferenceEndpointResponse {
  response: { code: number; message: string };
  baseUrl: string;
}

// ---- billing balance (feature #8, reused by the widget) ----

export interface BalanceResponse {
  response: { code: number; message: string };
  mode: string; // prepaid | postpaid
  balance: number;
  currency: string;
  balanceCents: string;
  monthlyQuotaCents: string;
  usedThisCycleCents: string;
  // cycleStartedAt is the UTC month start the cycle covers.
  cycleStartedAt?: string;
  // spentThisCycleCents is the total spend this cycle in both modes.
  spentThisCycleCents?: string;
  hasAccount?: boolean;
}

// ---- tenancy ----

export interface OrganizationSummary {
  organizationId: string;
  displayName: string;
  description: string;
  state: string;
  projectCount: string;
  memberCount: string;
  createdAt: string;
  updatedAt: string;
}

export interface ProjectSummary {
  projectId: string;
  organizationId: string;
  displayName: string;
  description: string;
  state: string;
  createdAt: string;
  updatedAt: string;
}

// ---- user directory (admin surface) ----

export interface UserSummary {
  userId: string;
  username: string;
  // displayName is the user's preferred display name; empty when unset
  // (the console falls back to the username).
  displayName?: string;
  email: string;
  state: string; // active | disabled
  organizationId: string;
  organizationName: string;
  projectId: string;
  projectName: string;
  // platformAdmin reports whether the account carries the platform
  // administrator role.
  platformAdmin?: boolean;
  createdAt: string;
  updatedAt: string;
}

// ---- org members & invitations (feature #10) ----

export interface OrgMember {
  userId: string;
  // displayName is the resolved user label (display name, else username).
  displayName: string;
  role: string; // owner | admin | member | viewer
  joinedAt: string;
}

export interface ProjectMember {
  userId: string;
  // displayName is the resolved user label (display name, else username).
  displayName: string;
  role: string; // admin | member | viewer
  joinedAt: string;
}

// MemberCandidate is an account a roster may still add: the pick-list the
// console offers instead of a free-text user id. The API decides who is
// eligible (no organization for an org roster, no project for a project
// roster).
export interface MemberCandidate {
  userId: string;
  username: string;
  displayName: string;
  email: string;
}

// ---- user-surface my tenancy (feature #10) ----

export interface MyOrganization {
  organizationId: string;
  displayName: string;
  role: string; // owner | admin | member | viewer
}

export interface MyProject {
  projectId: string;
  organizationId: string;
  organizationDisplayName: string;
  displayName: string;
  role: string; // admin | member | viewer
}

// AdminScope is one management scope the caller may enter (platform /
// organization / project). The console offers one entry per scope so a
// multi-role user chooses which console to open.
export interface AdminScope {
  scopeType: string; // platform | organization | project
  organizationId: string;
  projectId: string;
  displayName: string;
  role: string;
}

export interface GetMyAdminScopesResponse {
  response: { code: number; message: string };
  scopes: AdminScope[];
}

// JoinableOrganization is an organization the caller may apply to join.
export interface JoinableOrganization {
  organizationId: string;
  displayName: string;
}

// JoinableProject is a project the caller may apply to join.
export interface JoinableProject {
  projectId: string;
  organizationId: string;
  displayName: string;
}

export interface Invitation {
  invitationId: string;
  email: string;
  role: string;
  status: string; // pending | accepted | rejected | revoked | expired
  expiresAt: string;
  createdBy: string;
  createdAt: string;
}

export interface ListOrgMembersResponse {
  response: { code: number; message: string };
  members: OrgMember[];
  pageMeta?: PageMeta;
}

export interface ListInvitationsResponse {
  response: { code: number; message: string };
  invitations: Invitation[];
  pageMeta?: PageMeta;
}

export interface CreateInvitationResponse {
  response: { code: number; message: string };
  invitation: Invitation;
  token: string;
}

export interface ResendInvitationResponse {
  response: { code: number; message: string };
  invitation: Invitation;
  token: string;
}

// ---- sso federation (feature #7) ----

export interface SSOProvider {
  providerId: string;
  type: string; // oidc | saml | ldap
  displayName: string;
  issuer?: string;
  clientId?: string;
  clientSecret?: string;
  redirectUri?: string;
  scopes?: string;
  metadataUrl?: string;
  entityId?: string;
  acsUrl?: string;
  host?: string;
  port?: number;
  bindDn?: string;
  baseDn?: string;
  userFilter?: string;
  enabled: boolean;
  defaultOrg?: string;
  allowAutoProvision: boolean;
  attributeMapping?: string;
  createdAt: string;
  updatedAt: string;
}

export interface IdentityBinding {
  bindingId: string;
  providerId: string;
  externalSubject: string;
  userId: string;
  // userDisplayName is the bound user's display name (else username).
  userDisplayName?: string;
  createdAt: string;
}

export interface SessionInfo {
  userId: string;
  username: string;
  roles: string[];
  accessibleOrgs: string[];
  activeOrg: string;
  expiresAt: string;
}

// ---- billing ----

export interface PriceTier {
  upToTokens: string;
  inputPricePerMillion: number;
  outputPricePerMillion: number;
}
export interface PriceEntry {
  priceId: string;
  modelId: string;
  acceleratorType: string;
  inputPricePerMillion: number;
  outputPricePerMillion: number;
  cachedPricePerMillion: number;
  currency: string;
  effectiveFrom: string;
  tiers: PriceTier[];
  updatedAt: string;
}

export interface ChargeRecordSummary {
  chargeId: string;
  organizationId: string;
  apiKeyId: string;
  modelId: string;
  acceleratorType: string;
  periodStart: string;
  periodEnd: string;
  promptTokens: string;
  completionTokens: string;
  cachedTokens: string;
  reasoningTokens: string;
  requestCount: string;
  amount: number;
  currency: string;
  priceId: string;
  tierIndex: number;
  priced: boolean;
  chargedAt: string;
}

export interface BillSummary {
  billId: string;
  organizationId: string;
  amount: number;
  currency: string;
  periodStart: string;
  periodEnd: string;
  chargeCount: string;
  unpricedCount: string;
}

// ---- billing accounts (feature #8) ----
// int64 cents fields serialize as JSON strings.

export interface BillingAccount {
  accountId: string;
  organizationId: string;
  mode: string; // prepaid | postpaid
  balanceCents: string;
  monthlyQuotaCents: string;
  usedThisCycleCents: string;
  cycleStartedAt: string;
  overdrawPolicy: string; // block | warn
  currency: string;
  remainingCents: string;
  quotaUsagePercent: number;
  createdAt: string;
  updatedAt: string;
  monthlySpendLimitCents?: string;
  spentThisCycleCents?: string;
  spendLimitUsagePercent?: number;
  // Auto-recharge rule (prepaid only). Threshold 0 tops up on negative
  // balance; daily cap 0 means unlimited.
  autoRechargeEnabled?: boolean;
  autoRechargeThresholdCents?: string;
  autoRechargeTopupCents?: string;
  autoRechargeDailyCapCents?: string;
  // organizationName/organizationState are populated on the platform fleet
  // view so an account row identifies its tenant without another lookup.
  organizationName?: string;
  organizationState?: string;
}

export interface BillingTransaction {
  transactionId: string;
  accountId: string;
  type: string; // recharge | deduction | refund
  amountCents: string;
  balanceAfterCents: string;
  idempotencyKey: string;
  reference: string;
  createdAt: string;
  // source labels who moved the money: admin_manual, admin_correction,
  // payment, auto_recharge, opening, settlement or system.
  source?: string;
  // actorUserId is the administrator behind an operator-set movement.
  actorUserId?: string;
  actorDisplayName?: string;
}

/** OrganizationBalance is one tenant's money position (platform admin view). */
export interface OrganizationBalance {
  organizationId: string;
  organizationName: string;
  hasAccount: boolean;
  accountId: string;
  mode: string;
  balanceCents: string;
  monthlyQuotaCents: string;
  usedThisCycleCents: string;
  monthlySpendLimitCents: string;
  spentThisCycleCents: string;
  remainingCents: string;
  cycleStartedAt: string;
  currency: string;
  organizationState: string;
}

export interface ListOrganizationBalancesResponse {
  response: ResponseEnvelope;
  balances?: OrganizationBalance[];
  pageMeta?: PageMeta;
  currency?: string;
  // Fleet-wide headline counts; they ignore pagination and table filters.
  fundedCount?: string;
  noAccountCount?: string;
  prepaidCount?: string;
  prepaidTotalCents?: string;
}

export interface RechargeOrganizationResponse {
  response: ResponseEnvelope;
  balance?: OrganizationBalance;
  transaction?: BillingTransaction;
  accountCreated?: boolean;
}

// formatCents renders an int64-cents string as a major-unit amount.
export function formatCents(cents: string | number | undefined): string {
  if (cents === undefined || cents === null || cents === '') return '0.00';
  const n = typeof cents === 'string' ? parseInt(cents, 10) : cents;
  if (!isFinite(n)) return '0.00';
  return (n / 100).toFixed(2);
}

export function formatTime(unixSeconds: string | number | undefined): string {
  if (unixSeconds === undefined || unixSeconds === null || unixSeconds === '0') return '—';
  const n = typeof unixSeconds === 'string' ? parseInt(unixSeconds, 10) : unixSeconds;
  if (!isFinite(n) || n <= 0) return '—';
  // The installation's time zone, when the platform administrator set one.
  // Without one the viewer's own zone applies, which is the browser default.
  const zone = getDisplayTimezone();
  return zone
    ? new Date(n * 1000).toLocaleString(undefined, { timeZone: zone })
    : new Date(n * 1000).toLocaleString();
}

/**
 * formatDay renders a day bucket as a date. The server groups usage into
 * UTC days, so the label is the UTC date of the bucket; formatting it with
 * the viewer's zone would print 08:00 for a UTC-midnight bucket and read
 * like a wrong timestamp.
 */
export function formatDay(unixSeconds: string | number | undefined): string {
  if (unixSeconds === undefined || unixSeconds === null || unixSeconds === '0') return '—';
  const n = typeof unixSeconds === 'string' ? parseInt(unixSeconds, 10) : unixSeconds;
  if (!isFinite(n) || n <= 0) return '—';
  return new Date(n * 1000).toISOString().slice(0, 10);
}

// ---- inference load testing (feature #20) ----
// Admin surface: /api/v1/admin/load-tests/*. User surface (masked):
// /api/v1/models/{model_id}/load-tests. int64 fields arrive as strings.

export interface LoadTestSummary {
  loadTestId: string;
  serviceId: string;
  serviceName: string;
  modelId: string;
  modelName: string;
  concurrency: number;
  durationSeconds: number;
  requestRate: number;
  state: string; // pending | running | completed | failed | stopped
  startedAt: string;
  completedAt: string;
  throughputRps: number;
  latencyP95Ms: number;
  outputTokensPerSec: number;
  errorRate: number;
}

export interface LoadTestProgress {
  requestsSent: string;
  successCount: string;
  failureCount: string;
  elapsedSeconds: string;
}

export interface LoadTestResult {
  totalRequests: string;
  successCount: string;
  failureCount: string;
  errorRate: number;
  throughputRps: number;
  outputTokensPerSec: number;
  inputTokens: string;
  outputTokens: string;
  latencyP50Ms: number;
  latencyP90Ms: number;
  latencyP95Ms: number;
  latencyP99Ms: number;
}

export interface ListLoadTestsResponse {
  response: ResponseEnvelope;
  runs: LoadTestSummary[];
  pageMeta?: PageMeta;
}

export interface GetLoadTestResponse {
  response: ResponseEnvelope;
  summary: LoadTestSummary;
  promptTemplate: string;
  maxTokens: number;
  progress?: LoadTestProgress;
  result?: LoadTestResult;
  failureReason: string;
}

export interface CreateLoadTestResponse {
  response: ResponseEnvelope;
  loadTestId: string;
  state: string;
}

export interface StopLoadTestResponse {
  response: ResponseEnvelope;
  state: string;
}

// ModelLoadTestResult is the masked end-user projection: no service ids
// and no operator internals (feature #20, AD2).
export interface ModelLoadTestResult {
  throughputRps: number;
  latencyP95Ms: number;
  outputTokensPerSec: number;
  errorRate: number;
  concurrency: number;
  durationSeconds: number;
  completedAt: string;
}

export interface GetModelLoadTestsResponse {
  response: ResponseEnvelope;
  results: ModelLoadTestResult[];
}

// ---- billing reports & CSV export (feature-25) ----
// Admin surface: /api/v1/admin/billing/reports/*. User surface (masked,
// tenant-scoped): /api/v1/billing/reports/*. int64 fields arrive as
// strings.

export type ReportDimension = 'organization' | 'api_key' | 'model';
export type ReportGranularity = 'daily' | 'hourly';
export type ReportFrequency = 'daily' | 'weekly' | 'monthly';
export type RelativeRange = 'last_7_days' | 'last_30_days' | 'last_month';

export interface Report {
  reportId: string;
  name: string;
  dimension: string;
  since: string;
  until: string;
  granularity: string;
  timezone: string;
  status: string; // pending | ready | failed
  rowCount: string;
  dataThrough: string;
  createdAt: string;
  scheduleId?: string;
}

export interface ReportSchedule {
  scheduleId: string;
  name: string;
  dimension: string;
  relativeRange: string;
  granularity: string;
  frequency: string;
  timezone: string;
  status: string; // active
  lastRunAt: string;
  createdAt: string;
}

export interface CreateReportResponse {
  response: ResponseEnvelope;
  report: Report;
}

export interface GetReportResponse {
  response: ResponseEnvelope;
  report: Report;
}

export interface ListReportsResponse {
  response: ResponseEnvelope;
  reports: Report[];
  pageMeta?: PageMeta;
}

export interface DownloadReportResponse {
  response: ResponseEnvelope;
  csv: string;
  filename: string;
}

export interface CreateScheduleResponse {
  response: ResponseEnvelope;
  schedule: ReportSchedule;
}

export interface ListSchedulesResponse {
  response: ResponseEnvelope;
  schedules: ReportSchedule[];
  pageMeta?: PageMeta;
}

export interface UpdateScheduleResponse {
  response: ResponseEnvelope;
  schedule: ReportSchedule;
}

export interface ListScheduleRunsResponse {
  response: ResponseEnvelope;
  runs: Report[];
  pageMeta?: PageMeta;
}

// formatPercent renders a 0..1 ratio as a percentage string.
export function formatPercent(ratio: number | undefined): string {
  if (ratio === undefined || ratio === null || !isFinite(ratio)) return '0.0%';
  return `${(ratio * 100).toFixed(1)}%`;
}

// formatRate renders a float metric with fixed decimals and a fallback.
export function formatRate(value: number | undefined, decimals = 1): string {
  if (value === undefined || value === null || !isFinite(value)) return '—';
  return value.toFixed(decimals);
}

// ---- service resource metrics (feature #37) ----

export interface ResourceMetricsCard {
  currentCpuPercent: string;
  currentMemoryBytes: string;
  currentGpuPercent: string;
  replicaCount: string;
  dataThrough: string;
  // gpuAvailable is false when the cluster exposes no GPU utilization for
  // this service. An idle GPU is 0%, which is a value; this flag is the
  // difference between "idle" and "not measurable".
  gpuAvailable?: boolean;
  // Engine and card-memory telemetry (all optional so an older server
  // still renders).
  currentGpuMemoryBytes?: string;
  gpuMemoryTotalBytes?: string;
  ttftP95Ms?: number;
  tpotP95Ms?: number;
  kvCachePercent?: number;
  requestsRunning?: number;
  requestsWaiting?: number;
  tokensPerSecond?: number;
  // engineAvailable is false when the engine's metrics are not scraped, so
  // the page says "not measured" instead of showing a misleading zero.
  engineAvailable?: boolean;
}

export interface ResourceMetricsSeriesPoint {
  bucket: string;
  cpuPercent: string;
  // Engine and card-memory series (optional: absent from an older server).
  gpuMemoryBytes?: string;
  ttftP95Ms?: number;
  tpotP95Ms?: number;
  tokensPerSecond?: number;
  memoryBytes: string;
  gpuPercent: string;
}

export interface ResourceMetricsReplicaRow {
  replicaIndex: string;
  currentCpuPercent: string;
  currentMemoryBytes: string;
  currentGpuPercent: string;
  dataThrough: string;
}

export interface GetServiceResourceMetricsResponse {
  response: ResponseEnvelope;
  cards: ResourceMetricsCard;
  series: ResourceMetricsSeriesPoint[];
  replicas: ResourceMetricsReplicaRow[];
}

// ---- API documentation explorer (feature #38) ----

export interface ApiDocsParameter {
  name: string;
  in: string;
  required: boolean;
  type: string;
  description: string;
}

export interface ApiDocsErrorCode {
  code: string;
  constant: string;
  message: string;
}

export interface ApiDocsEndpoint {
  endpointId: string;
  method: string;
  path: string;
  summary: string;
  description: string;
  parameters: ApiDocsParameter[];
  requestExample: string;
  responseExample: string;
  errorCodes: ApiDocsErrorCode[];
  tryable: boolean;
}

export interface ApiDocsCategory {
  categoryId: string;
  categoryName: string;
  endpoints: ApiDocsEndpoint[];
}

export interface GetApiDocsResponse {
  response: ResponseEnvelope;
  categories: ApiDocsCategory[];
}

// ---- multi-cluster management (feature #40) ----

export interface ClusterSummary {
  clusterId: string;
  name: string;
  region: string;
  state: string;
  health: string;
  nodeCount: string;
  serviceCount: string;
  lastCheckedAt: string;
  // local marks the cluster the platform itself runs in.
  local?: boolean;
  // nodeSelectorLabels are the accelerator label keys on the cluster's
  // nodes, offered as image-warmup selector suggestions.
  nodeSelectorLabels?: string[];
}

export interface ClusterNode {
  nodeId: string;
  name: string;
  status: string;
}

export interface Cluster {
  summary: ClusterSummary;
  nodes: ClusterNode[];
}

export interface ClusterWorkload {
  serviceId: string;
  name: string;
  modelId: string;
  state: string;
  createdAt: string;
}

export interface ListClustersResponse {
  response: ResponseEnvelope;
  clusters: ClusterSummary[];
}

export interface RegisterClusterResponse {
  response: ResponseEnvelope;
  clusterId: string;
  state: string;
}

export interface GetClusterResponse {
  response: ResponseEnvelope;
  cluster: Cluster;
}

export interface GetClusterWorkloadsResponse {
  response: ResponseEnvelope;
  workloads: ClusterWorkload[];
}

// ---- data export & privacy (feature #41) ----

export interface DataExport {
  exportId: string;
  type: string;
  since: string;
  until: string;
  format: string;
  status: string;
  rowCount: string;
  createdAt: string;
}

export interface CreateDataExportResponse {
  response: ResponseEnvelope;
  export: DataExport;
}

export interface ListDataExportsResponse {
  response: ResponseEnvelope;
  exports: DataExport[];
}

export interface GetDataExportResponse {
  response: ResponseEnvelope;
  export: DataExport;
}

export interface DownloadDataExportResponse {
  response: ResponseEnvelope;
  file: string;
  contentType: string;
  filename: string;
}

// ---- intelligent model routing (feature #49, admin surface) ----

export interface RoutingGroup {
  groupId: string;
  name: string;
  description: string;
  strategy: string; // manual | weighted | cost_priority | latency_priority
  enabled: boolean;
  candidateCount: number;
  ruleCount: number;
  requestCount24h: number;
  createdAt: number;
  updatedAt: number;
}

export interface RoutingGroupCandidate {
  candidateId: string;
  modelId: string;
  modelName: string;
  weight: number;
  costTier: number;
  latencyTier: number;
  pinned: boolean;
  position: number;
}

export interface RoutingGroupRule {
  ruleId: string;
  name: string;
  matchType: string; // keyword | regex
  pattern: string;
  targetModelId: string;
  targetModelName: string;
  enabled: boolean;
  position: number;
}

export interface ListRoutingGroupsResponse {
  response: ResponseEnvelope;
  groups: RoutingGroup[];
  pageMeta?: PageMeta;
}

export interface CreateRoutingGroupResponse {
  response: ResponseEnvelope;
  group: RoutingGroup;
}

export interface GetRoutingGroupResponse {
  response: ResponseEnvelope;
  group: RoutingGroup;
  candidates: RoutingGroupCandidate[];
  rules: RoutingGroupRule[];
}

export interface UpdateRoutingGroupResponse {
  response: ResponseEnvelope;
  group: RoutingGroup;
}

export interface ReplaceRoutingGroupCandidatesResponse {
  response: ResponseEnvelope;
  candidates: RoutingGroupCandidate[];
}

export interface ReplaceRoutingGroupRulesResponse {
  response: ResponseEnvelope;
  rules: RoutingGroupRule[];
}

export interface SkippedCandidate {
  modelId: string;
  modelName: string;
  reason: string; // skipped_unavailable | skipped_unauthorized
}

export interface TestRoutingResolutionResponse {
  response: ResponseEnvelope;
  matchedRuleId: string;
  matchedRuleName: string;
  attempts: RoutingGroupCandidate[];
  skipped: SkippedCandidate[];
}

export interface DecisionCandidate {
  modelId: string;
  modelName: string;
  outcome: string; // served | skipped_unavailable | skipped_unauthorized | failed_retryable | not_attempted
  detail: string;
}

export interface RoutingDecision {
  decisionId: string;
  requestId: string;
  groupId: string;
  groupName: string;
  strategy: string;
  matchedRuleId: string;
  matchedRuleName: string;
  selectedModelId: string;
  selectedModelName: string;
  candidatesConsidered: DecisionCandidate[];
  apiKeyId: string;
  organizationId: string;
  createdAt: number;
}

export interface ListRoutingDecisionsResponse {
  response: ResponseEnvelope;
  decisions: RoutingDecision[];
  pageMeta?: PageMeta;
}

export interface GetRoutingDecisionResponse {
  response: ResponseEnvelope;
  decision: RoutingDecision;
}

// ---- Cost optimization recommendations (feature #50) ----

export interface ActingPage {
  route: string;
  label: string;
}

export interface AlternativeModel {
  modelId: string;
  modelName: string;
  estimatedMonthlySaving: string; // decimal string, 2 places
  inputPricePerMillion: string;
  outputPricePerMillion: string;
}

export interface OptimizationRecommendation {
  recommendationId: string;
  rule: string; // r1_substitution | r2_batch | r3_idle_service | r4_cache
  targetType: string; // org_model | project_model | user_model | api_key | service
  targetId: string;
  targetDisplay: string;
  suggestion: string;
  estimatedMonthlySaving: string; // decimal string, 2 places
  currency: string;
  inputsJson: string; // rule-specific inputs object
  arithmetic: string;
  actingPage?: ActingPage;
  status: string; // active | dismissed (derived)
  dismissedReason: string;
  dismissedNote: string;
  dismissedBy: string;
  dismissedAt: string;
  fingerprint: string;
  firstSeenAt: string;
  lastComputedAt: string;
  alternatives: AlternativeModel[]; // R1 only
  assumptions: string[];
  savingsBasis: string;
  beneficiary: string; // customer | platform
}

export interface RuleCount {
  rule: string;
  count: string; // int64 serializes as a decimal string
}

export interface OptimizationOverview {
  totalEstimatedMonthlySaving: string; // decimal string, 2 places
  currency: string;
  activeCount: string; // int64 serializes as a decimal string
  countByRule: RuleCount[];
  dismissedCount: string;
  lastRefreshAt: string; // unix seconds
  topOrganizationId: string; // admin only
  topOrganizationName: string;
  topOrganizationSaving: string;
  customerEstimatedMonthlySaving: string;
  platformEstimatedMonthlySaving: string;
}

export interface GetOptimizationOverviewResponse {
  response: ResponseEnvelope;
  overview: OptimizationOverview;
}

export interface ListOptimizationRecommendationsResponse {
  response: ResponseEnvelope;
  recommendations: OptimizationRecommendation[];
  pageMeta?: PageMeta;
}

export interface GetOptimizationRecommendationResponse {
  response: ResponseEnvelope;
  recommendation: OptimizationRecommendation;
}

export interface DismissRecommendationResponse {
  response: ResponseEnvelope;
  recommendation: OptimizationRecommendation;
}

export interface RefreshOptimizationResponse {
  response: ResponseEnvelope;
  overview: OptimizationOverview;
}

export interface GetMyOptimizationResponse {
  response: ResponseEnvelope;
  overview: OptimizationOverview;
  recommendations: OptimizationRecommendation[];
}

// ---- platform billing settings ----
// The default billing mode a newly created organization's account starts
// in. Platform-admin surface only.

export interface PlatformBillingSettings {
  defaultBillingMode: string; // prepaid | postpaid
  billingCurrency: string;
  updatedBy: string;
  updatedAt: string;
}

export interface GetPlatformBillingSettingsResponse extends PlatformBillingSettings {
  response: ResponseEnvelope;
}

// ---- Service quotas (feature #51) ----

export interface OrganizationQuota {
  organizationId: string;
  organizationName: string;
  maxConcurrentRequests: string; // int64 -> decimal string; 0 = unlimited
  maxBatchJobsPerDay: string;
  maxOutputTokensPerRequest: string;
  maxTokensPerMinute: string;
  maxInputTokens: string;
  updatedAt: string; // unix seconds, 0 = never updated
  updatedBy: string; // "" = never updated
  // updatedByDisplayName is the editor's display name (else username).
  updatedByDisplayName?: string;
}

export interface QuotaUsage {
  concurrentRequests: string; // gateway in-flight snapshot
  inferenceServices: string;
  batchJobsToday: string;
}

export interface QuotaChangeEntry {
  changedAt: string;
  operator: string;
  /** operatorDisplayName is the operator's readable name, when resolvable. */
  operatorDisplayName?: string;
  dimension: string;
  oldValue: string;
  newValue: string;
}

export interface OrganizationQuotaRow {
  quota: OrganizationQuota;
  usage: QuotaUsage;
}

export interface ListOrganizationQuotasResponse {
  response: ResponseEnvelope;
  quotas: OrganizationQuotaRow[];
  pageMeta?: PageMeta;
}

export interface GetOrganizationQuotaResponse {
  response: ResponseEnvelope;
  quota: OrganizationQuota;
  usage: QuotaUsage;
  changes: QuotaChangeEntry[];
  pageMeta?: PageMeta;
}

export interface UpdateOrganizationQuotaResponse {
  response: ResponseEnvelope;
  quota: OrganizationQuota;
  usage: QuotaUsage;
}

export interface GetMyQuotaResponse {
  response: ResponseEnvelope;
  quota: OrganizationQuota;
  usage: QuotaUsage;
  requestIncreaseEmail: string;
  // personalQuota is the caller's own quota; an empty organizationId
  // means no personal row exists (unlimited).
  personalQuota?: UserQuota;
  // effectiveQuota is the minimum of the non-zero organization, project
  // and personal limits.
  effectiveQuota?: EffectiveQuota;
  // projectMemberQuotas is the caller's budget in every project they
  // belong to, with the effective value for that project's keys.
  projectMemberQuotas?: MyProjectQuota[];
  // personalSpentThisCycleCents / personalRemainingCents are the caller's
  // org-wide spend this month and the personal budget minus it.
  personalSpentThisCycleCents?: string;
  personalRemainingCents?: string;
  // currency is the platform billing currency for budget amounts.
  currency?: string;
}

/** MyProjectQuota is one project membership's budget as its member sees it. */
export interface MyProjectQuota {
  projectId: string;
  projectName: string;
  role: string;
  quota: EffectiveQuota;
  effective: EffectiveQuota;
  spentThisCycleCents?: string;
  remainingCents?: string;
}

// ---- vGPU slicing pool (feature #52) ----

export interface SliceTemplate {
  name: string;
  memoryGib: string;
  computePct: string;
  description?: string;
}

export interface TemplateAllocation {
  templateName: string;
  allocated: string;
  free: string;
}

export interface VGPUPool {
  poolId: string;
  name: string;
  labelKey: string;
  labelValue: string;
  placementPolicy: string;
  templates: SliceTemplate[];
  nodeCount: string;
  allocation: TemplateAllocation[];
  utilizationPct: string;
}

export interface SliceAllocation {
  templateName: string;
  serviceId: string;
  memoryGib: string;
  computePct: string;
}

export interface PoolGPU {
  index: string;
  model: string;
  slices: SliceAllocation[];
  full: boolean;
}

export interface PoolNode {
  nodeId: string;
  name: string;
  gpus: PoolGPU[];
  health: string;
}

export interface SliceService {
  serviceId: string;
  name: string;
  templateName: string;
  nodeId: string;
  gpuIndex: string;
  memoryGib: string;
  computePct: string;
  state: string;
}

export interface TenantVGPUPool {
  poolId: string;
  name: string;
  templates: SliceTemplate[];
}

export interface AssignedSlice {
  poolId: string;
  poolName: string;
  templateName: string;
  memoryGib: string;
  computePct: string;
  nodeId: string;
  gpuIndex: string;
}

export interface ListVGPUPoolsResponse {
  response: ResponseEnvelope;
  pools: VGPUPool[];
  pageMeta?: PageMeta;
}

export interface GetVGPUPoolResponse {
  response: ResponseEnvelope;
  pool: VGPUPool;
  nodes: PoolNode[];
  services: SliceService[];
}

export interface ListTenantVGPUPoolsResponse {
  response: ResponseEnvelope;
  pools: TenantVGPUPool[];
}

// ---- Fault diagnosis & auto recovery (feature #53) ----

export interface Incident {
  incidentId: string;
  severity: string;
  status: string;
  rootCause: string;
  targetType: string;
  targetName: string;
  startedAt: string;
  resolvedAt: string;
  autoRecovered: boolean;
  owner?: string;
  acknowledgedAt?: string;
  acknowledgedBy?: string;
  silencedUntil?: string;
  silencedBy?: string;
  silenceReason?: string;
  falsePositive?: boolean;
  falsePositiveBy?: string;
  falsePositiveAt?: string;
  escalationLevel?: number;
  escalatedAt?: string;
  escalatedBy?: string;
  escalationReason?: string;
}

export interface IncidentStep {
  stepType: string;
  actor: string;
  detail: string;
  createdAt: string;
}

export interface RecoveryAction {
  action: string;
  status: string;
  actor: string;
  createdAt: string;
}

export interface AutoRecoveryPolicy {
  autoRestart: Record<string, boolean>;
  autoReschedule: Record<string, boolean>;
  drainAlwaysConfirm: boolean;
}

export interface ServiceIncident {
  incidentId: string;
  severity: string;
  status: string;
  rootCause: string;
  message: string;
}

export interface ServiceStatus {
  response: ResponseEnvelope;
  state: string;
  degraded: boolean;
  incident?: ServiceIncident;
}

export interface ListIncidentsResponse {
  response: ResponseEnvelope;
  incidents: Incident[];
  pageMeta?: PageMeta;
}

export interface GetIncidentResponse {
  response: ResponseEnvelope;
  incident: Incident;
  steps: IncidentStep[];
  actions: RecoveryAction[];
}

export interface GetAutoRecoveryPolicyResponse {
  response: ResponseEnvelope;
  policy: AutoRecoveryPolicy;
}
