// Service detail page: state, spec, endpoints with copy + curl snippet,
// failure reason, delete-and-retry for failed services.
// Implements docs/design/model-catalog-deployment.md FR4.2, FR4.3, FR7.

import { useCallback, useEffect, useState } from 'react';
import {
  api,
  ApiError,
  formatTime,
  type AssignedSlice,
  type InferenceServiceAccessSubject,
  type AutoscalingPolicy,
  type AutoscalingStatus,
  type InferenceServiceSummary,
  normalizeTopology,
  type RoleEngineArgs,
  type ServingTopology,
} from '../api';
import { useOrg } from '../org';
import {
  BackLink,
  CopyButton,
  Dialog,
  ErrorBanner,
  RowActionsMenu,
  StateBadge,
  Toast,
  usePolling,
} from '../components';
import { useI18n } from '../i18n';
import { FieldLabel, FormLegend } from '../components/FormField';
import { navigate } from '../router';
import { ChartLineUp, Scroll } from '@phosphor-icons/react';
import ServiceStatusBanner from '../components/ServiceStatusBanner';
import AccessSubjectPicker, { type AccessSubjectSelection } from '../components/AccessSubjectPicker';
import {
  AutoscalingDialog,
  DeleteDialog,
  ScaleDialog,
  StartDialog,
  StopDialog,
} from '../components/ServiceActionDialogs';
import { EnvRow, EnvVarsEditor, envToRows, rowsToEnv } from '../components/EnvVarsEditor';

// MAX_GPUS_PER_POD mirrors the platform bound: a single-node replica shards
// inside one pod, so its parallelism cannot exceed what a machine holds.
const MAX_GPUS_PER_POD = 8;

interface ServiceResponse {
  response: { code: number; message: string };
  service: InferenceServiceSummary & { accelerator?: string; acceleratorType?: string };
  endpoints: string[];
  autoscaling?: AutoscalingPolicy;
  autoscalingStatus?: AutoscalingStatus;
  assignedSlice?: AssignedSlice;
  engineArgs?: Record<string, string>;
  extraArgs?: string[];
  roleEngineArgs?: RoleEngineArgs[];
  env?: Record<string, string>;
  rdma?: { enabled?: boolean; devices?: number; deviceClass?: string };
}

export default function ServiceDetailPage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const id = window.location.pathname.split('/').pop() || '';
  const [data, setData] = useState<ServiceResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  // servedModel is the catalog model name the serving gateway routes on, so
  // the curl snippet is runnable instead of naming the service.
  const [servedModel, setServedModel] = useState('');
  // The topology editor is a dialog: changing the layout restarts the pods.
  const [topologyOpen, setTopologyOpen] = useState(false);
  // The engine-parameters editor is a dialog: changing the startup args
  // restarts the pods (a hot update) or is applied on the next start.
  const [engineArgsOpen, setEngineArgsOpen] = useState(false);
  // The lifecycle actions the list page offers; the detail page runs the same
  // dialogs so an operator who opened one service does not have to go back to
  // the list to scale, stop, restart or delete it.
  const [notice, setNotice] = useState('');
  const [scaleOpen, setScaleOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [stopOpen, setStopOpen] = useState(false);
  const [startOpen, setStartOpen] = useState(false);
  const [autoscalingOpen, setAutoscalingOpen] = useState(false);

  const load = useCallback(async () => {
    setError('');
    try {
      const res = await api.get<ServiceResponse>(
        `/api/v1/admin/inference-services/${id}`,
        orgId,
      );
      setData(res);
      const model = await api
        .get<{ model?: { name?: string } }>(`/api/v1/admin/models/${res.service.modelId}`, orgId)
        .catch(() => ({ model: undefined }));
      setServedModel(model.model?.name || '');
    } catch (e) {
      setError(e instanceof Error ? e.message : t('service.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [id, orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  // FR3.3: poll while the state can still transition (pending/deploying).
  const active = data?.service.state === 'pending' || data?.service.state === 'deploying';
  // Feature #16 AC12: poll while autoscaling is scaling or cold-starting.
  const asState = data?.autoscalingStatus?.state;
  const asActive =
    asState === 'scaling-up' || asState === 'scaling-down' || asState === 'cold-starting';
  usePolling(() => void load(), 3000, active || asActive);

  if (loading) return <div className="loading">{t('common.loading')}</div>;
  if (error)
    return (
      <div>
        <BackLink to="/admin/inference-services" label={t('service.back')} />
        <ErrorBanner message={error} />
      </div>
    );
  if (!data) return null;

  const s = data.service;
  const running = s.state === 'running';

  return (
    <div>
      <BackLink to="/admin/inference-services" label={t('service.back')} />
      <ServiceStatusBanner serviceId={s.serviceId} />
      <div className="page-header">
        <div>
          <h1 data-testid="service-detail-name">{s.name}</h1>
          <div className="subtitle mono">{s.serviceId}</div>
        </div>
        {/* One compact group on the right; several bare actions in the header
            would be spread across the row by its space-between layout. */}
        <div className="toolbar" data-testid="service-detail-actions">
          <StateBadge state={s.state} />
          {/* Logs and metrics are one-click utilities, so they read as a pair
              of icon buttons with tooltips rather than two text links that
              compete with the primary actions. */}
          <div className="icon-group" data-testid="service-detail-links">
            <a
              className="icon-button"
              data-testid="service-logs-link"
              href={`/admin/services/${s.serviceId}/logs`}
              title={t('servicelogs.title')}
              aria-label={t('servicelogs.title')}
              onClick={(e) => {
                e.preventDefault();
                navigate(`/admin/services/${s.serviceId}/logs`);
              }}
            >
              <Scroll size={18} aria-hidden="true" />
            </a>
            <a
              className="icon-button"
              data-testid="service-metrics-link"
              href={`/admin/services/${s.serviceId}/metrics`}
              title={t('servicemetrics.title')}
              aria-label={t('servicemetrics.title')}
              onClick={(e) => {
                e.preventDefault();
                navigate(`/admin/services/${s.serviceId}/metrics`);
              }}
            >
              <ChartLineUp size={18} aria-hidden="true" />
            </a>
          </div>
          <button
            className="secondary"
            data-testid="service-engine-args-edit"
            onClick={() => setEngineArgsOpen(true)}
          >
            {t('service.engineArgsEdit')}
          </button>
          <RowActionsMenu
            label={t('services.detailActions')}
            testId="service-detail-more"
            actions={[
              {
                key: 'service-detail-scale',
                label: t('services.scale'),
                disabled: !!s.sharedGpu,
                title: s.sharedGpu ? t('services.sharedGpuNoAction') : undefined,
                onClick: () => setScaleOpen(true),
              },
              {
                key: 'service-detail-autoscaling',
                label: t('services.autoscaling'),
                disabled: !!s.sharedGpu,
                title: s.sharedGpu ? t('services.sharedGpuNoAction') : undefined,
                onClick: () => setAutoscalingOpen(true),
              },
              ...(s.state === 'stopped' || s.state === 'failed'
                ? [
                    {
                      key: 'service-detail-start',
                      label: s.state === 'failed' ? t('services.retry') : t('services.start'),
                      onClick: () => setStartOpen(true),
                    },
                  ]
                : [{ key: 'service-detail-stop', label: t('services.stop'), onClick: () => setStopOpen(true) }]),
              {
                key: 'service-detail-delete',
                label: t('common.delete'),
                danger: true,
                onClick: () => setDeleteOpen(true),
              },
            ]}
          />
        </div>
      </div>

      <Toast message={notice} onDismiss={() => setNotice('')} testId="service-detail-toast" />

      <div className="panel" style={{ marginBottom: 16 }} data-testid="service-ops-links">
        <h3 style={{ marginTop: 0 }}>{t('service.opsLinks')}</h3>
        <p className="muted">{t('service.opsLinksHint')}</p>
        <div className="toolbar">
          <button
            type="button"
            className="secondary"
            data-testid="service-ops-faults"
            onClick={() =>
              navigate(`/admin/faults?targetType=service&search=${encodeURIComponent(s.name)}`)
            }
          >
            {t('service.opsFaults')}
          </button>
          <button
            type="button"
            className="secondary"
            data-testid="service-ops-load-tests"
            onClick={() => navigate(`/admin/load-tests?search=${encodeURIComponent(s.name)}`)}
          >
            {t('service.opsLoadTests')}
          </button>
          <button
            type="button"
            className="secondary"
            data-testid="service-ops-capacity"
            onClick={() =>
              navigate(
                s.acceleratorType
                  ? `/admin/compatibility?cardType=${encodeURIComponent(s.acceleratorType)}`
                  : '/admin/accelerators',
              )
            }
          >
            {t('service.opsCapacity')}
          </button>
          {s.poolName && (
            <button
              type="button"
              className="secondary"
              data-testid="service-ops-pool"
              onClick={() => navigate(`/admin/vgpu-pools?name=${encodeURIComponent(s.poolName || '')}`)}
            >
              {t('service.opsPool')}
            </button>
          )}
          <button
            type="button"
            className="secondary"
            data-testid="service-ops-routing"
            onClick={() => navigate(`/admin/routing-policies?search=${encodeURIComponent(s.modelId)}`)}
          >
            {t('service.opsRouting')}
          </button>
          <button
            type="button"
            className="secondary"
            data-testid="service-ops-clusters"
            onClick={() => navigate('/admin/clusters')}
          >
            {t('service.opsClusters')}
          </button>
        </div>
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('service.spec')}</h3>
        <div className="detail-grid">
          <div className="detail-item">
            <div className="label">{t('service.model')}</div>
            <div className="value mono">
              {s.modelId.slice(0, 8)}… @ {s.modelVersion}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('service.image')}</div>
            <div className="value mono" data-testid="service-image">
              {s.imageReference || s.imageId}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('service.accelerator')}</div>
            <div className="value">
              {s.accelerator || '—'}
              {s.acceleratorType ? ` (${s.acceleratorType})` : ''}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('service.replicas')}</div>
            <div className="value" data-testid="service-detail-replicas">
              {s.replicas}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('services.colMode')}</div>
            <div className="value" data-testid="service-detail-mode">
              {s.sharedGpu ? t('services.modeVgpu') : t('services.modeWholeCard')}
            </div>
          </div>
          {s.sharedGpu && (
            <div className="detail-item">
              <div className="label">{t('service.slicePool')}</div>
              <div className="value" data-testid="service-detail-pool">
                {s.poolName || s.poolId || data.assignedSlice?.poolName || '—'}
              </div>
            </div>
          )}
          <div className="detail-item">
            <div className="label">{t('service.updated')}</div>
            <div className="value">{formatTime(s.updatedAt)}</div>
          </div>
        </div>
      </div>

      <div className="panel" style={{ marginBottom: 16 }} data-testid="service-env-card">
        <h3 style={{ marginTop: 0 }}>{t('service.envVars')}</h3>
        {Object.keys(data.env || {}).length === 0 ? (
          <div className="muted">{t('service.envVarsEmpty')}</div>
        ) : (
          <table className="table" data-testid="service-env-table">
            <tbody>
              {Object.entries(data.env || {})
                .sort(([a], [b]) => a.localeCompare(b))
                .map(([name, value]) => (
                  <tr key={name}>
                    <td className="mono">{name}</td>
                    <td className="mono" data-testid={`service-env-${name}`}>
                      {value}
                    </td>
                  </tr>
                ))}
            </tbody>
          </table>
        )}
      </div>

      <div className="panel" style={{ marginBottom: 16 }} data-testid="service-topology-card">
        <div className="panel-header">
          <h3 style={{ marginTop: 0 }}>{t('service.topology')}</h3>
          <button
            className="secondary"
            data-testid="service-topology-edit"
            onClick={() => setTopologyOpen(true)}
          >
            {t('service.topologyEdit')}
          </button>
        </div>
        <div className="detail-grid">
          <div className="detail-item">
            <div className="label">{t('service.topologyMode')}</div>
            <div className="value" data-testid="service-topology-mode">
              {t(topologyLabelKey(s.topology))}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('service.parallelism')}</div>
            <div className="value" data-testid="service-parallelism">
              TP {s.tensorParallelSize || 1} · PP {s.pipelineParallelSize || 1}
            </div>
          </div>
          {(s.topology || 'single') === 'pd' && (
            <div className="detail-item">
              <div className="label">{t('service.pdRoles')}</div>
              <div className="value" data-testid="service-pd-roles">
                {t('service.pdRolesValue', {
                  prefill: String(s.prefillReplicas || 1),
                  decode: String(s.decodeReplicas || 1),
                })}
              </div>
            </div>
          )}
          <div className="detail-item">
            <div className="label">{t('service.podShape')}</div>
            <div className="value" data-testid="service-pod-shape">
              {t('service.podShapeValue', {
                gpus: String(s.scheduling?.gpuPerPod || 1),
                cpu: String(s.scheduling?.cpuCores || 0),
                memory: String(Math.round((s.scheduling?.memoryMib || 0) / 1024)),
              })}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('service.priority')}</div>
            <div className="value" data-testid="service-priority">
              {t(`deploy.priority${prioritySuffix(s.scheduling?.priority)}`)}
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('service.rdma')}</div>
            <div className="value" data-testid="service-rdma">
              {s.rdma?.enabled
                ? t('service.rdmaValue', {
                    devices: String(s.rdma.devices || 1),
                    deviceClass: s.rdma.deviceClass || t('service.rdmaDefaultClass'),
                  })
                : t('service.rdmaDisabled')}
            </div>
          </div>
        </div>
      </div>

      {data.assignedSlice && (
        <div className="panel" style={{ marginBottom: 16 }} data-testid="service-slice-card">
          <h3 style={{ marginTop: 0 }}>{t('service.slice')}</h3>
          <div className="detail-grid">
            <div className="detail-item">
              <div className="label">{t('service.slicePool')}</div>
              <div className="value" data-testid="service-slice-pool">
                {data.assignedSlice.poolName || s.poolName || data.assignedSlice.poolId || s.poolId}
              </div>
            </div>
            <div className="detail-item">
              <div className="label">{t('service.sliceTemplate')}</div>
              <div className="value" data-testid="service-slice-template">
                {data.assignedSlice.templateName} — {data.assignedSlice.memoryGib} GiB /{' '}
                {data.assignedSlice.computePct}%
              </div>
            </div>
            {data.assignedSlice.nodeId && (
              <div className="detail-item">
                <div className="label">{t('service.sliceGpu')}</div>
                <div className="value" data-testid="service-slice-gpu">
                  {data.assignedSlice.nodeId} · GPU {data.assignedSlice.gpuIndex}
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      {data.autoscaling && (
        <div className="panel" style={{ marginBottom: 16 }} data-testid="autoscaling-card">
          <h3 style={{ marginTop: 0 }}>{t('service.autoscaling')}</h3>
          <div className="detail-grid">
            <div className="detail-item">
              <div className="label">{t('service.enabled')}</div>
              <div className="value">{data.autoscaling.enabled ? t('common.on') : t('common.off')}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('service.minMax')}</div>
              <div className="value">
                {data.autoscaling.minReplicas} / {data.autoscaling.maxReplicas}
              </div>
            </div>
            <div className="detail-item">
              <div className="label">{t('service.targetConcurrency')}</div>
              <div className="value">{data.autoscaling.targetConcurrency}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('service.scaleToZero')}</div>
              <div className="value">{data.autoscaling.scaleToZero ? t('common.on') : t('common.off')}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('service.cooldown')}</div>
              <div className="value">{data.autoscaling.cooldownSeconds}s</div>
            </div>
          </div>
          {data.autoscalingStatus && (
            <AutoscalingStatusBlock status={data.autoscalingStatus} />
          )}
        </div>
      )}

      {s.state === 'failed' && (
        <div className="error-banner" data-testid="failure-reason">
          {t('service.deployFailed')}
        </div>
      )}

      <div className="panel" style={{ marginBottom: 16 }} data-testid="service-endpoints-card">
        <h3 style={{ marginTop: 0 }}>{t('service.endpoints')}</h3>
        {!running && (
          <p className="muted" data-testid="endpoints-placeholder">
            {s.state === 'pending' || s.state === 'deploying'
              ? t('service.endpointsPending')
              : t('service.endpointsRunningOnly')}
          </p>
        )}
        {running &&
          (data.endpoints.length === 0 ? (
            <p className="muted">{t('service.endpointsEmpty')}</p>
          ) : (
            data.endpoints.map((ep) => (
              <div key={ep} className="endpoint-box" data-testid="endpoint-box">
                <span>{ep}</span>
                <CopyButton text={ep} />
              </div>
            ))
          ))}
        {running && data.endpoints.length > 0 && (
          <>
            <h3>{t('service.tryIt')}</h3>
            <div className="curl-snippet" data-testid="curl-snippet">
              {`curl ${data.endpoints[0]}/chat/completions \\\n  -H "Authorization: Bearer sk-..." \\\n  -H "Content-Type: application/json" \\\n  -d '{"model": "${servedModel || s.name}", "messages": [{"role": "user", "content": "Hello!"}]}'`}
            </div>
            <CopyButton
              text={`curl ${data.endpoints[0]}/chat/completions -H "Authorization: Bearer sk-..." -H "Content-Type: application/json" -d '{"model": "${servedModel || s.name}", "messages": [{"role": "user", "content": "Hello!"}]}'`}
              label={t('service.copyCurl')}
            />
          </>
        )}
      </div>

      <AccessPolicyCard serviceId={s.serviceId} />

      {topologyOpen && data && (
        <TopologyDialog
          service={s}
          orgId={orgId}
          engineArgs={data.engineArgs || {}}
          onClose={() => setTopologyOpen(false)}
          onSaved={() => {
            setTopologyOpen(false);
            void load();
          }}
        />
      )}

      {scaleOpen && (
        <ScaleDialog
          service={s}
          orgId={orgId}
          onClose={() => setScaleOpen(false)}
          onScaled={() => {
            setScaleOpen(false);
            setNotice(t('services.scaleSuccess', { name: s.name }));
            void load();
          }}
        />
      )}

      {autoscalingOpen && (
        <AutoscalingDialog
          service={s}
          orgId={orgId}
          onClose={() => setAutoscalingOpen(false)}
          onSaved={() => {
            setAutoscalingOpen(false);
            setNotice(t('services.autoscalingSuccess', { name: s.name }));
            void load();
          }}
        />
      )}

      {stopOpen && (
        <StopDialog
          service={s}
          orgId={orgId}
          onClose={() => setStopOpen(false)}
          onStopped={() => {
            setStopOpen(false);
            setNotice(t('services.stopSuccess', { name: s.name }));
            void load();
          }}
        />
      )}

      {startOpen && (
        <StartDialog
          service={s}
          orgId={orgId}
          onClose={() => setStartOpen(false)}
          onStarted={() => {
            setStartOpen(false);
            setNotice(t('services.startSuccess', { name: s.name }));
            void load();
          }}
        />
      )}

      {deleteOpen && (
        <DeleteDialog
          service={s}
          orgId={orgId}
          onClose={() => setDeleteOpen(false)}
          onDeleted={() => {
            setDeleteOpen(false);
            navigate('/admin/inference-services');
          }}
        />
      )}

      {engineArgsOpen && data && (
        <EngineArgsDialog
          service={s}
          orgId={orgId}
          engineArgs={data.engineArgs || {}}
          env={data.env || {}}
          extraArgs={data.extraArgs || []}
          roleEngineArgs={data.roleEngineArgs || []}
          onClose={() => setEngineArgsOpen(false)}
          onSaved={() => {
            setEngineArgsOpen(false);
            void load();
          }}
        />
      )}
    </div>
  );
}

// topologyLabelKey maps the wire topology to its message key.
function topologyLabelKey(topology?: string): string {
  switch (normalizeTopology(topology)) {
    case 'multinode':
      return 'deploy.topologyMultiNode';
    case 'pd':
      return 'deploy.topologyPd';
    default:
      return 'deploy.topologySingle';
  }
}

// prioritySuffix maps a stored priority onto the locale key suffix.
function prioritySuffix(priority?: string): string {
  switch (priority) {
    case 'high':
      return 'High';
    case 'low':
      return 'Low';
    default:
      return 'Normal';
  }
}

// TopologyDialog changes the serving layout in place: the service keeps its
// id and endpoints, and the controller re-applies the serving object with the
// new roles. Tensor/pipeline parallelism are not edited here: they are engine
// flags (tensor-parallel-size / pipeline-parallel-size), and the platform's
// TP/PP follow them exactly as in the deploy form.
//
// A vGPU service runs one slice, so the dialog locks the shape the deploy form
// locks too: single node, one replica, one accelerator per pod, no priority
// class, no RDMA.
function TopologyDialog({
  service,
  orgId,
  engineArgs,
  onClose,
  onSaved,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  engineArgs: Record<string, string>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const sharedGpu = Boolean(service.sharedGpu);
  const [topology, setTopology] = useState<ServingTopology>(normalizeTopology(service.topology));
  const [prefill, setPrefill] = useState(String(service.prefillReplicas || 1));
  const [decode, setDecode] = useState(String(service.decodeReplicas || 1));
  const [replicas, setReplicas] = useState(String(service.replicas || 1));
  // The per-pod shape and priority are editable here too: they ride with the
  // layout, and a redeploy is exactly when an operator realizes a pod needs
  // more memory or a higher priority.
  const [gpuPerPod, setGpuPerPod] = useState(String(service.scheduling?.gpuPerPod || 1));
  const [cpuCores, setCpuCores] = useState(String(service.scheduling?.cpuCores ?? 0));
  const [memoryGiB, setMemoryGiB] = useState(
    String(Math.round((service.scheduling?.memoryMib || 0) / 1024)),
  );
  const [priority, setPriority] = useState(service.scheduling?.priority || 'normal');
  // The RDMA request is part of the pod shape too: rolling out a layout is
  // when an operator adds the interconnect a distributed service needs.
  const [rdmaEnabled, setRdmaEnabled] = useState(Boolean(service.rdma?.enabled));
  const [rdmaDevices, setRdmaDevices] = useState(String(service.rdma?.devices || 1));
  const [rdmaDeviceClass, setRdmaDeviceClass] = useState(service.rdma?.deviceClass || '');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  // The engine parameters own the shard width, exactly as in the deploy form:
  // the pod is sized for the world the engine will actually start. Without
  // them, a single-node replica's card count is its shard width; a multi-pod
  // worker shards one device per pod. A vGPU slice is one device, so its world
  // is always one.
  const engineTP = parseInt(engineArgs['tensor-parallel-size'] || '', 10) || 0;
  const enginePP = parseInt(engineArgs['pipeline-parallel-size'] || '', 10) || 0;
  const engineWorld = engineTP * (enginePP || 1);
  const topologyMode: ServingTopology = sharedGpu ? 'single' : topology;
  const podCardsInput = parseInt(gpuPerPod, 10) || 1;
  const effectiveTP = sharedGpu
    ? 1
    : topologyMode === 'single'
      ? engineWorld > 0
        ? Math.min(MAX_GPUS_PER_POD, engineWorld)
        : Math.min(MAX_GPUS_PER_POD, Math.max(1, podCardsInput))
      : engineTP || podCardsInput;
  const effectivePP = sharedGpu || topologyMode === 'single' ? 1 : enginePP || 1;
  const worldSize = effectiveTP * effectivePP;
  const perPod = sharedGpu ? 1 : topologyMode === 'single' ? worldSize : podCardsInput;

  const submit = async () => {
    if (topologyMode === 'multinode' && worldSize < 2) {
      setError(t('deploy.errorMultiNodeParallel'));
      return;
    }
    // A single-node replica is one pod that owns every device it shards
    // across; a machine cannot hold more than the platform's per-pod bound.
    if (topologyMode === 'single' && perPod > MAX_GPUS_PER_POD) {
      setError(t('deploy.errorSingleDevices', { devices: perPod, max: MAX_GPUS_PER_POD }));
      return;
    }
    if (topologyMode !== 'single' && worldSize % perPod !== 0) {
      setError(t('deploy.errorGpuPerPod', { devices: worldSize, perPod }));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.post(
        `/api/v1/admin/inference-services/${service.serviceId}:update-topology`,
        orgId,
        {
          serviceId: service.serviceId,
          topology: topologyMode,
          tensorParallelSize: String(effectiveTP),
          pipelineParallelSize: String(effectivePP),
          prefillReplicas: String(sharedGpu ? 1 : parseInt(prefill, 10) || 1),
          decodeReplicas: String(sharedGpu ? 1 : parseInt(decode, 10) || 1),
          replicas: String(sharedGpu ? 1 : parseInt(replicas, 10) || 0),
          scheduling: {
            gpuPerPod: perPod,
            cpuCores: Number(cpuCores) || 0,
            memoryMib: Math.round((Number(memoryGiB) || 0) * 1024),
            priority: sharedGpu ? 'normal' : priority,
          },
          rdma: sharedGpu
            ? { enabled: false, devices: 1, deviceClass: '' }
            : {
                enabled: rdmaEnabled,
                devices: parseInt(rdmaDevices, 10) || 1,
                deviceClass: rdmaDeviceClass.trim(),
              },
        },
      );
      onSaved();
    } catch (e) {
      setError(e instanceof Error ? e.message : t('service.topologyUpdateFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('service.topologyEdit')} onClose={onClose} testId="topology-dialog">
      <p className="muted">{t('service.topologyEditHint')}</p>
      {sharedGpu && (
        <div className="guide-note" data-testid="topology-shared-gpu-constraints">
          <strong>{t('deploy.sharedGpuConstraintsTitle')}</strong>
          <span>{t('deploy.sharedGpuConstraintsBody')}</span>
        </div>
      )}
      {error && <div className="field-error">{error}</div>}
      <FormLegend testId="topology-legend" />
      <div className="form-grid">
        <div className="form-field full">
          <FieldLabel
            htmlFor="topology-mode"
            text={t('service.topologyMode')}
            requirement="defaulted"
            flag={t('form.reqDefaultValue', { value: topologyMode })}
          />
          <select
            id="topology-mode"
            data-testid="topology-mode-select"
            value={topologyMode}
            disabled={sharedGpu}
            onChange={(e) => setTopology(e.target.value as ServingTopology)}
          >
            <option value="single">{t('deploy.topologySingle')}</option>
            <option value="multinode">{t('deploy.topologyMultiNode')}</option>
            <option value="pd">{t('deploy.topologyPd')}</option>
          </select>
        </div>
        {topologyMode === 'pd' && (
          <>
            <div className="form-field">
              <FieldLabel htmlFor="topology-prefill" text={t('deploy.prefillReplicas')} requirement="defaulted" />
              <input
                id="topology-prefill"
                data-testid="topology-prefill-input"
                type="number"
                min={1}
                max={100}
                value={prefill}
                onChange={(e) => setPrefill(e.target.value)}
              />
            </div>
            <div className="form-field">
              <FieldLabel htmlFor="topology-decode" text={t('deploy.decodeReplicas')} requirement="defaulted" />
              <input
                id="topology-decode"
                data-testid="topology-decode-input"
                type="number"
                min={1}
                max={100}
                value={decode}
                onChange={(e) => setDecode(e.target.value)}
              />
            </div>
          </>
        )}
        <div className="form-field">
          <FieldLabel htmlFor="topology-replicas" text={t('service.replicas')} requirement="defaulted" />
          <input
            id="topology-replicas"
            data-testid="topology-replicas-input"
            type="number"
            min={1}
            max={100}
            value={sharedGpu ? '1' : replicas}
            disabled={sharedGpu}
            onChange={(e) => setReplicas(e.target.value)}
          />
        </div>
        <div className="form-field">
          <FieldLabel htmlFor="topology-gpu-per-pod" text={t('deploy.gpuPerPod')} requirement="defaulted" />
          <input
            id="topology-gpu-per-pod"
            data-testid="topology-gpu-per-pod"
            type="number"
            min={1}
            max={MAX_GPUS_PER_POD}
            value={String(perPod)}
            disabled={sharedGpu || topologyMode === 'single'}
            onChange={(e) => setGpuPerPod(e.target.value)}
          />
        </div>
        <div className="form-field">
          <FieldLabel htmlFor="topology-cpu" text={t('deploy.cpuCores')} requirement="defaulted" />
          <input
            id="topology-cpu"
            data-testid="topology-cpu-cores"
            type="number"
            min={0}
            step="0.5"
            value={cpuCores}
            onChange={(e) => setCpuCores(e.target.value)}
          />
        </div>
        <div className="form-field">
          <FieldLabel htmlFor="topology-memory" text={t('deploy.memoryGiB')} requirement="defaulted" />
          <input
            id="topology-memory"
            data-testid="topology-memory-gib"
            type="number"
            min={0}
            step="1"
            value={memoryGiB}
            onChange={(e) => setMemoryGiB(e.target.value)}
          />
        </div>
        <div className="form-field">
          <FieldLabel htmlFor="topology-priority" text={t('deploy.priority')} requirement="defaulted" />
          <select
            id="topology-priority"
            data-testid="topology-priority-select"
            value={sharedGpu ? 'normal' : priority}
            disabled={sharedGpu}
            onChange={(e) => setPriority(e.target.value)}
          >
            <option value="high">{t('deploy.priorityHigh')}</option>
            <option value="normal">{t('deploy.priorityNormal')}</option>
            <option value="low">{t('deploy.priorityLow')}</option>
          </select>
        </div>
        <div className="form-field">
          <FieldLabel htmlFor="topology-rdma" text={t('deploy.rdma')} requirement="optional" />
          <input
            id="topology-rdma"
            data-testid="topology-rdma-toggle"
            type="checkbox"
            checked={sharedGpu ? false : rdmaEnabled}
            disabled={sharedGpu}
            onChange={(e) => setRdmaEnabled(e.target.checked)}
          />
          <div className="field-hint">{t('deploy.rdmaHint')}</div>
        </div>
        {rdmaEnabled && !sharedGpu && (
          <>
            <div className="form-field">
              <FieldLabel htmlFor="topology-rdma-devices" text={t('deploy.rdmaDevices')} requirement="defaulted" />
              <input
                id="topology-rdma-devices"
                data-testid="topology-rdma-devices"
                type="number"
                min={1}
                max={8}
                value={rdmaDevices}
                onChange={(e) => setRdmaDevices(e.target.value)}
              />
            </div>
            <div className="form-field">
              <FieldLabel htmlFor="topology-rdma-class" text={t('deploy.rdmaDeviceClass')} requirement="optional" />
              <input
                id="topology-rdma-class"
                data-testid="topology-rdma-device-class"
                className="mono"
                value={rdmaDeviceClass}
                placeholder={t('deploy.rdmaDeviceClassPlaceholder')}
                onChange={(e) => setRdmaDeviceClass(e.target.value)}
              />
            </div>
          </>
        )}
        <div className="form-field full">
          <div className="field-hint" data-testid="topology-parallel-derived">
            {t('service.topologyParallelHint', {
              tp: String(effectiveTP),
              pp: String(effectivePP),
            })}
          </div>
        </div>
      </div>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose} data-testid="topology-cancel">
          {t('common.cancel')}
        </button>
        <button onClick={() => void submit()} disabled={submitting} data-testid="topology-save">
          {submitting ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}

// argsToRows turns the stored flag map into editable rows.
function argsToRows(args?: Record<string, string>): Array<{ name: string; value: string }> {
  return Object.entries(args || {}).map(([name, value]) => ({ name, value }));
}

function rowsToArgs(rows: Array<{ name: string; value: string }>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const row of rows) {
    const name = row.name.trim();
    if (!name) continue;
    out[name] = row.value.trim();
  }
  return out;
}

// EngineArgsDialog edits the serving-engine startup parameters. It works
// on a stopped service (the new args are used when it starts again) and
// on a running service (the controller recreates the pods — a hot
// update).
function EngineArgsDialog({
  service,
  orgId,
  engineArgs,
  extraArgs,
  env,
  roleEngineArgs,
  onClose,
  onSaved,
}: {
  service: InferenceServiceSummary;
  orgId: string;
  engineArgs: Record<string, string>;
  extraArgs: string[];
  env: Record<string, string>;
  roleEngineArgs: RoleEngineArgs[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const [rows, setRows] = useState(argsToRows(engineArgs));
  const [extra, setExtra] = useState(extraArgs.join('\n'));
  const [envRows, setEnvRows] = useState<EnvRow[]>(envToRows(env));
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const addRow = () => setRows((prev) => [...prev, { name: '', value: '' }]);
  const removeRow = (i: number) => setRows((prev) => prev.filter((_, idx) => idx !== i));
  const setRow = (i: number, field: 'name' | 'value', v: string) =>
    setRows((prev) => prev.map((r, idx) => (idx === i ? { ...r, [field]: v } : r)));

  const submit = async () => {
    setSubmitting(true);
    setError('');
    try {
      await api.post(`/api/v1/admin/inference-services/${service.serviceId}:update-engine-args`, orgId, {
        engineArgs: rowsToArgs(rows),
        extraArgs: extra.split('\n').map((a) => a.trim()).filter(Boolean),
        env: rowsToEnv(envRows),
        roleEngineArgs: roleEngineArgs,
      });
      onSaved();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('service.engineArgsSaveFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('service.engineArgsTitle', { name: service.name })} onClose={onClose} testId="engine-args-dialog">
      <p className="muted">{t('service.engineArgsHint')}</p>
      {error && <ErrorBanner message={error} />}
      <div className="form-grid">
        <div className="form-field full">
          <FieldLabel text={t('service.engineArgsFlags')} requirement="optional" />
          {rows.map((row, i) => (
            <div key={i} className="kv-row" style={{ display: 'flex', gap: 8, marginBottom: 6 }}>
              <input
                className="mono"
                data-testid={`engine-arg-name-${i}`}
                placeholder="max-model-len"
                value={row.name}
                onChange={(e) => setRow(i, 'name', e.target.value)}
              />
              <input
                className="mono"
                data-testid={`engine-arg-value-${i}`}
                placeholder="4096"
                value={row.value}
                onChange={(e) => setRow(i, 'value', e.target.value)}
              />
              <button className="secondary" onClick={() => removeRow(i)}>
                {t('common.remove')}
              </button>
            </div>
          ))}
          <button className="secondary" data-testid="engine-arg-add" onClick={addRow}>
            {t('service.engineArgsAdd')}
          </button>
        </div>
        <div className="form-field full">
          <FieldLabel text={t('service.engineArgsExtra')} requirement="optional" />
          <textarea
            data-testid="engine-args-extra"
            rows={3}
            value={extra}
            onChange={(e) => setExtra(e.target.value)}
            placeholder="--gpu-memory-utilization 0.9"
          />
          <div className="field-hint">{t('service.engineArgsExtraHint')}</div>
        </div>
        <EnvVarsEditor
          rows={envRows}
          onChange={setEnvRows}
          testIdPrefix="service-env"
          hint={t('service.envVarsHint')}
        />
      </div>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose} data-testid="engine-args-cancel">
          {t('common.cancel')}
        </button>
        <button onClick={() => void submit()} disabled={submitting} data-testid="engine-args-save">
          {submitting ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}

// AccessPolicyCard edits who may use the service. A service belongs to the
// platform, so this is the only access control it has: by default every
// platform user may use it, and an operator can restrict it to listed
// organizations, projects or users.
function AccessPolicyCard({ serviceId }: { serviceId: string }) {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [restricted, setRestricted] = useState(false);
  const [subjects, setSubjects] = useState<InferenceServiceAccessSubject[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await api.get<{ restricted?: boolean; subjects?: InferenceServiceAccessSubject[] }>(
        `/api/v1/admin/inference-services/${serviceId}/access`,
        orgId,
      );
      setRestricted(Boolean(data.restricted));
      setSubjects(data.subjects || []);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('services.accessLoadFailed'));
    } finally {
      setLoading(false);
    }
  }, [serviceId, orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async (nextRestricted: boolean, nextSubjects: InferenceServiceAccessSubject[]) => {
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const data = await api.put<{ restricted?: boolean; subjects?: InferenceServiceAccessSubject[] }>(
        `/api/v1/admin/inference-services/${serviceId}/access`,
        orgId,
        {
          restricted: nextRestricted,
          subjects: nextSubjects.map((subject) => ({
            subjectType: subject.subjectType,
            subjectId: subject.subjectId,
          })),
        },
      );
      setRestricted(Boolean(data.restricted));
      setSubjects(data.subjects || []);
      setNotice(t('services.accessSaved'));
    } catch (e) {
      setError(e instanceof Error ? e.message : t('services.accessSaveFailed'));
    } finally {
      setSaving(false);
    }
  };

  const addSubject = (picked: AccessSubjectSelection) => {
    if (
      subjects.some((s) => s.subjectType === picked.subjectType && s.subjectId === picked.subjectId)
    ) {
      return;
    }
    const next = [
      ...subjects,
      {
        subjectType: picked.subjectType,
        subjectId: picked.subjectId,
        label: picked.label,
      },
    ];
    setSubjects(next);
    setRestricted(true);
    // The policy becomes valid (restricted with one subject) here, so this is
    // where it is saved; switching the mode only staged the choice.
    void save(true, next);
  };

  const typeLabel = (subjectType: string) => {
    if (subjectType === 'org') return t('services.accessTypeOrg');
    if (subjectType === 'project') return t('services.accessTypeProject');
    return t('services.accessTypeUser');
  };

  return (
    <div className="panel" data-testid="access-policy-card">
      <h3 style={{ marginTop: 0 }}>{t('services.accessTitle')}</h3>
      <p className="hint" style={{ marginTop: 0 }}>{t('services.accessBody')}</p>

      {error && <div className="error" data-testid="access-policy-error">{error}</div>}
      {notice && <div className="success-banner" data-testid="access-policy-saved">{notice}</div>}

      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : (
        <>
          <div className="form-row">
            <FieldLabel
              htmlFor="access-mode"
              text={t('services.accessModeLabel')}
              requirement="defaulted"
            />
            <select
              id="access-mode"
              data-testid="access-mode"
              value={restricted ? 'restricted' : 'everyone'}
              onChange={(e) => {
                const next = e.target.value === 'restricted';
                if (!next) {
                  // Leaving "restricted" clears the list: an empty policy is
                  // the open default, and keeping stale subjects would be a
                  // policy the operator cannot see.
                  void save(false, []);
                  return;
                }
                // Entering "restricted" is a local step: the server rejects a
                // restricted policy with no subjects, so it is persisted only
                // once the first subject is added.
                setRestricted(true);
                setError('');
                setNotice('');
              }}
            >
              <option value="everyone">{t('services.accessModeEveryone')}</option>
              <option value="restricted">{t('services.accessModeRestricted')}</option>
            </select>
          </div>

          {restricted && (
            <>
              <div className="form-row">
                <FieldLabel
                  htmlFor="access-subject-search"
                  text={t('services.accessSubjectId')}
                  requirement="required"
                />
                <AccessSubjectPicker orgId={orgId} disabled={saving} onPick={addSubject} />
              </div>

              {subjects.length === 0 ? (
                <p className="muted" data-testid="access-empty">{t('services.accessNeedSubject')}</p>
              ) : (
                <div className="kv-grid" data-testid="access-subjects">
                  {subjects.map((subject) => (
                    <div key={`${subject.subjectType}/${subject.subjectId}`}>
                      <span className="kv-label">{typeLabel(subject.subjectType)}</span>
                      <span>
                        {subject.label || subject.subjectId}
                        <button
                          className="link"
                          style={{ marginLeft: 8 }}
                          data-testid={`access-remove-${subject.subjectId}`}
                          disabled={saving}
                          onClick={() => {
                            const next = subjects.filter(
                              (s) => !(s.subjectType === subject.subjectType && s.subjectId === subject.subjectId),
                            );
                            // Removing the last subject would mean nobody;
                            // fall back to the open default instead.
                            if (next.length === 0) {
                              void save(false, []);
                              return;
                            }
                            void save(true, next);
                          }}
                        >
                          {t('services.accessRemove')}
                        </button>
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
        </>
      )}
    </div>
  );
}

// AutoscalingStatusBlock renders the live autoscaling status (feature
// #16, FR3.2-FR3.4).
function AutoscalingStatusBlock({ status }: { status: AutoscalingStatus }) {
  const { t } = useI18n();
  const state = status.state || 'disabled';
  return (
    <div className="detail-grid" style={{ marginTop: 12 }} data-testid="autoscaling-status-block">
      <div className="detail-item">
        <div className="label">{t('service.state')}</div>
        <div className="value">
          <AutoscalingStateBadge state={state} />
        </div>
      </div>
      <div className="detail-item">
        <div className="label">{t('service.currentDesired')}</div>
        <div className="value">
          {status.currentReplicas} / {status.desiredReplicas}
        </div>
      </div>
      <div className="detail-item">
        <div className="label">{t('service.concurrency')}</div>
        <div className="value">
          {status.currentConcurrency} / {status.targetConcurrency}
        </div>
      </div>
      <div className="detail-item">
        <div className="label">{t('service.lastScalingEvent')}</div>
        <div className="value">{formatTime(status.lastScalingEventAt)}</div>
      </div>
      {status.roleStatus && Object.entries(status.roleStatus).map(([role, roleStatus]) => (
        <div className="detail-item full" key={role} data-testid={`autoscaling-role-${role}`}>
          <div className="label">{role === 'prefill' ? t('service.rolePrefill') : role === 'decode' ? t('service.roleDecode') : role}</div>
          <div className="value">
            {t('service.roleConcurrency')}: {roleStatus.currentConcurrency} / {status.targetConcurrency}
            {' · '}{t('service.roleGroups')}: {roleStatus.readyGroups} / {roleStatus.desiredGroups}
            {' · '}{t('service.rolePods')}: {roleStatus.readyPods} / {roleStatus.desiredPods}
          </div>
        </div>
      ))}
      {state === 'cold-starting' && (
        <div className="detail-item full">
          <div className="value muted" data-testid="cold-starting-hint">
            {t('service.coldStartHint')}
          </div>
        </div>
      )}
      {state === 'error' && status.errorReason && (
        <div className="detail-item full">
          <div className="value error" data-testid="autoscaling-error-reason">
            {status.errorReason}
          </div>
        </div>
      )}
    </div>
  );
}

// normalizeAutoscalingState maps the proto enum name the gateway emits
// (AUTOSCALING_STATE_SCALING_UP) onto the short form the labels use
// (scaling-up). An already-short value passes through.
function normalizeAutoscalingState(state: string): string {
  if (!state.startsWith('AUTOSCALING_STATE_')) return state;
  const short = state.slice('AUTOSCALING_STATE_'.length).toLowerCase();
  return short === 'unspecified' ? 'disabled' : short.replace(/_/g, '-');
}

function AutoscalingStateBadge({ state: rawState }: { state: string }) {
  const { t } = useI18n();
  const state = normalizeAutoscalingState(rawState);
  const labels: Record<string, string> = {
    disabled: t('service.asDisabled'),
    steady: t('service.asSteady'),
    'scaling-up': t('service.asScalingUp'),
    'scaling-down': t('service.asScalingDown'),
    'scaled-to-zero': t('service.asScaledToZero'),
    'cold-starting': t('service.asColdStarting'),
    error: t('service.asError'),
  };
  return (
    <span className={`badge ${state}`} data-testid={`autoscaling-state-${state}`}>
      {labels[state] || state}
    </span>
  );
}
