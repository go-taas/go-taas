// Inference Services page: list with state badges, scale and delete.
// Implements docs/design/model-catalog-deployment.md FR4, FR5, AC8-AC11.

import { useCallback, useEffect, useState } from 'react';
import { navigate } from '../router';
import {
  api,
  formatTime,
  type InferenceServiceSummary,
  normalizeTopology,
  type PageMeta,
} from '../api';
import { useOrg } from '../org';
import {
  ErrorBanner,
  Pagination,
  RowActionsMenu,
  StateBadge,
  Toast,
  usePolling,
} from '../components';
import { useI18n } from '../i18n';
import ServiceStatusBanner from '../components/ServiceStatusBanner';
import DeployForm from '../components/DeployForm';
import {
  AutoscalingDialog,
  DeleteDialog,
  ScaleDialog,
  StartDialog,
  StopDialog,
} from '../components/ServiceActionDialogs';

interface ListResponse {
  response: { code: number; message: string };
  services: InferenceServiceSummary[];
  pageMeta?: PageMeta;
}

const PAGE_SIZE = 20;

export default function InferenceServicesPage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [services, setServices] = useState<InferenceServiceSummary[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [scaleTarget, setScaleTarget] = useState<InferenceServiceSummary | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<InferenceServiceSummary | null>(null);
  const [stopTarget, setStopTarget] = useState<InferenceServiceSummary | null>(null);
  const [startTarget, setStartTarget] = useState<InferenceServiceSummary | null>(null);
  const [autoscalingTarget, setAutoscalingTarget] = useState<InferenceServiceSummary | null>(null);
  // The create form is an inline panel, not a dialog: it expands above the
  // list and collapses again once the service exists.
  const [createOpen, setCreateOpen] = useState(false);
  const [createModel, setCreateModel] = useState({ id: '', name: '' });

  // A link from the model catalog asks for the form to be open with a model
  // preselected, so deploying starts where the operator clicked.
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    if (params.get('create') !== '1') return;
    setCreateModel({
      id: params.get('modelId') || '',
      name: params.get('name') || '',
    });
    setCreateOpen(true);
    // The query is consumed: a reload should not reopen the form.
    window.history.replaceState({}, '', window.location.pathname);
  }, []);

  const load = useCallback(async () => {
    setError('');
    try {
      const data = await api.get<ListResponse>(
        `/api/v1/admin/inference-services?page.offset=${offset}&page.limit=${PAGE_SIZE}`,
        orgId,
      );
      setServices(data.services || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('services.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [orgId, offset, t]);

  useEffect(() => {
    void load();
  }, [load]);

  // Services transition pending → deploying → running; refresh the list
  // periodically so badges stay current without manual reload.
  usePolling(() => void load(), 5000, !loading);

  return (
    <div>
      <div className="page-header">
        <div>
          <h1>{t('services.title')}</h1>
          <div className="subtitle">
            {t('services.subtitle')}
          </div>
        </div>
        <button
          data-testid="create-service"
          onClick={() => {
            setCreateModel({ id: '', name: '' });
            setCreateOpen(true);
          }}
        >
          {t('services.create')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      <Toast message={notice} onDismiss={() => setNotice('')} testId="inference-services-toast" />

      {createOpen && (
        // The panel sits above the list with the same rhythm the models page
        // gives its transient panels: a 24px gap and a divider, so the form
        // and the list read as two blocks instead of one run-on table.
        <div className="downloads-section">
          <DeployForm
            orgId={orgId}
            modelId={createModel.id}
            modelName={createModel.name}
            onCancel={() => setCreateOpen(false)}
            onDeployed={(serviceId) => {
              // Collapse the form: the list is the page once the service
              // exists.
              const name = createModel.name || createModel.id || serviceId;
              setCreateOpen(false);
              setNotice(t('services.deploySuccess', { name }));
              void load();
            }}
          />
        </div>
      )}

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : services.length === 0 ? (
          <div className="empty-state" data-testid="services-empty">
            {t('services.empty')}
          </div>
        ) : (
          <div className="table-scroll">
            <table className="data service-table" data-testid="services-table">
              {/* Fixed widths keep the header and every row aligned; a column
                  count mismatch used to shift every cell after the mode badge
                  by one column. */}
              <colgroup>
                <col style={{ width: '13%' }} />
                <col style={{ width: '9%' }} />
                <col style={{ width: '16%' }} />
                <col style={{ width: '8%' }} />
                <col style={{ width: '6%' }} />
                <col style={{ width: '18%' }} />
                <col style={{ width: '7%' }} />
                <col style={{ width: '8%' }} />
                <col style={{ width: '11%' }} />
                <col style={{ width: '4%' }} />
              </colgroup>
              <thead>
                <tr>
                  <th>{t('services.colName')}</th>
                  <th>{t('services.colAccess')}</th>
                  <th>{t('services.colModel')}</th>
                  <th>{t('services.colMode')}</th>
                  <th>{t('services.colReplicas')}</th>
                  <th>{t('services.colTopology')}</th>
                  <th>{t('services.colState')}</th>
                  <th>{t('services.colAutoscaling')}</th>
                  <th>{t('services.colUpdated')}</th>
                  <th className="col-actions">{t('common.actions')}</th>
                </tr>
              </thead>
            <tbody>
              {services.map((s) => (
                <tr
                  key={s.serviceId}
                  data-testid={`service-row-${s.name}`}
                  style={{ cursor: 'pointer' }}
                  onClick={() => navigate(`/admin/inference-services/${s.serviceId}`)}
                >
                  <td>
                    <strong>{s.name}</strong>
                    <ServiceStatusBanner serviceId={s.serviceId} />
                  </td>
                  <td data-testid={`service-access-${s.name}`}>
                    {s.accessRestricted ? (
                      <span className="badge">{t('services.accessRestricted')}</span>
                    ) : (
                      <span className="muted">{t('services.accessEveryone')}</span>
                    )}
                  </td>
                  <td className="mono muted">
                    <span
                      className="cell-ellipsis"
                      title={`${s.modelId} @ ${s.modelVersion}`}
                    >
                      {s.modelId.slice(0, 8)}… @ {s.modelVersion}
                    </span>
                  </td>
                  <td>
                    <span
                      className={s.sharedGpu ? 'badge autoscaled' : 'badge'}
                      data-testid={`service-mode-${s.name}`}
                    >
                      {s.sharedGpu ? t('services.modeVgpu') : t('services.modeWholeCard')}
                    </span>
                  </td>
                  <td className="nowrap">{s.replicas}</td>
                  <td data-testid={`service-topology-${s.name}`}>
                    <TopologyCell service={s} />
                  </td>
                  <td>
                    <StateBadge state={s.state} />
                  </td>
                  <td>
                    <AutoscalingBadge service={s} />
                  </td>
                  <td className="nowrap">{formatTime(s.updatedAt)}</td>
                  <td onClick={(e) => e.stopPropagation()}>
                    <RowActionsMenu
                      label={t('common.actionsFor', { name: s.name })}
                      testId={`service-actions-${s.name}`}
                      actions={[
                        {
                          key: `autoscaling-${s.name}`,
                          label: t('services.autoscaling'),
                          disabled: s.sharedGpu,
                          title: s.sharedGpu ? t('services.sharedGpuNoAction') : undefined,
                          onClick: () => setAutoscalingTarget(s),
                        },
                        {
                          key: `scale-${s.name}`,
                          label: t('services.scale'),
                          disabled: s.sharedGpu,
                          title: s.sharedGpu ? t('services.sharedGpuNoAction') : undefined,
                          onClick: () => setScaleTarget(s),
                        },
                        // A failed service is not running: it offers the same
                        // re-apply action as a stopped one, plus stop so the
                        // leftover workload can be torn down without deleting
                        // the service definition.
                        ...(s.state === 'stopped' || s.state === 'failed'
                          ? [
                              {
                                key: `start-${s.name}`,
                                label:
                                  s.state === 'failed'
                                    ? t('services.retry')
                                    : t('services.start'),
                                onClick: () => setStartTarget(s),
                              },
                            ]
                          : [
                              {
                                key: `stop-${s.name}`,
                                label: t('services.stop'),
                                onClick: () => setStopTarget(s),
                              },
                            ]),
                        ...(s.state === 'failed'
                          ? [
                              {
                                key: `stop-${s.name}`,
                                label: t('services.stop'),
                                onClick: () => setStopTarget(s),
                              },
                            ]
                          : []),
                        {
                          key: `delete-${s.name}`,
                          label: t('common.delete'),
                          danger: true,
                          onClick: () => setDeleteTarget(s),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
              </tbody>
            </table>
          </div>
        )}
        {total > PAGE_SIZE && (
          <Pagination
            offset={offset}
            limit={PAGE_SIZE}
            total={total}
            onPageChange={setOffset}
          />
        )}
      </div>

      {scaleTarget && (
        <ScaleDialog
          service={scaleTarget}
          orgId={orgId}
          onClose={() => setScaleTarget(null)}
          onScaled={() => {
            const name = scaleTarget.name;
            setScaleTarget(null);
            setNotice(t('services.scaleSuccess', { name }));
            void load();
          }}
        />
      )}

      {deleteTarget && (
        <DeleteDialog
          service={deleteTarget}
          orgId={orgId}
          onClose={() => setDeleteTarget(null)}
          onDeleted={() => {
            const name = deleteTarget.name;
            setDeleteTarget(null);
            setNotice(t('services.deleteSuccess', { name }));
            void load();
          }}
        />
      )}

      {stopTarget && (
        <StopDialog
          service={stopTarget}
          orgId={orgId}
          onClose={() => setStopTarget(null)}
          onStopped={() => {
            const name = stopTarget.name;
            setStopTarget(null);
            setNotice(t('services.stopSuccess', { name }));
            void load();
          }}
        />
      )}

      {startTarget && (
        <StartDialog
          service={startTarget}
          orgId={orgId}
          onClose={() => setStartTarget(null)}
          onStarted={() => {
            const name = startTarget.name;
            setStartTarget(null);
            setNotice(t('services.startSuccess', { name }));
            void load();
          }}
        />
      )}

      {autoscalingTarget && (
        <AutoscalingDialog
          service={autoscalingTarget}
          orgId={orgId}
          onClose={() => setAutoscalingTarget(null)}
          onSaved={() => {
            const name = autoscalingTarget.name;
            setAutoscalingTarget(null);
            setNotice(t('services.autoscalingSuccess', { name }));
            void load();
          }}
        />
      )}
    </div>
  );
}

// TopologyCell renders the serving layout compactly: the table column is
// narrow, so it shows the short mode name and world size, and the full
// description lives in the cell's tooltip.
function TopologyCell({ service }: { service: InferenceServiceSummary }) {
  const { t } = useI18n();
  const mode = normalizeTopology(service.topology);
  const longLabel =
    mode === 'multinode'
      ? t('deploy.topologyMultiNode')
      : mode === 'pd'
        ? t('deploy.topologyPd')
        : t('deploy.topologySingle');
  const shortLabel =
    mode === 'multinode'
      ? t('services.topologyMultiShort')
      : mode === 'pd'
        ? t('services.topologyPdShort')
        : t('services.topologySingleShort');
  const tp = service.tensorParallelSize || 1;
  const pp = service.pipelineParallelSize || 1;
  const roles =
    mode === 'pd'
      ? t('service.pdRolesShort', {
          prefill: String(service.prefillReplicas || 1),
          decode: String(service.decodeReplicas || 1),
        })
      : '';
  const detail = [
    longLabel,
    mode !== 'single' ? `TP ${tp} / PP ${pp}` : '',
    roles,
  ]
    .filter(Boolean)
    .join(' · ');
  return (
    <span className="muted nowrap" title={detail} data-testid={`service-topology-text-${service.name}`}>
      {shortLabel}
      {mode !== 'single' && ` · TP${tp}×PP${pp}`}
      {roles && ` · ${roles}`}
    </span>
  );
}

// AutoscalingBadge renders the autoscaling column badge (feature #16,
// FR3.1): On/Off with current/min-max.
function AutoscalingBadge({ service }: { service: InferenceServiceSummary }) {
  const { t } = useI18n();
  if (!service.autoscalingEnabled) {
    return <span className="badge fixed" data-testid={`autoscaling-badge-${service.name}`}>{t('common.off')}</span>;
  }
  const state = service.autoscalingState;
  if (state === 'cold-starting') {
    return (
      <span className="badge cold-starting" data-testid={`autoscaling-badge-${service.name}`}>
        {t('service.asColdStarting')}
      </span>
    );
  }
  if (state === 'error') {
    return <span className="badge error" data-testid={`autoscaling-badge-${service.name}`}>{t('service.asError')}</span>;
  }
  return (
    <span className="badge autoscaled" data-testid={`autoscaling-badge-${service.name}`}>
      {t('services.asBadge', {
        cur: service.currentReplicas ?? 0,
        min: service.minReplicas ?? 0,
        max: service.maxReplicas ?? 0,
      })}
    </span>
  );
}
