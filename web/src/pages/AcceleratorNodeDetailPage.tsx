// Admin Accelerator Node Detail page (feature #18): per-GPU breakdown,
// health signals, resources, labels/taints, and warmup-task context for
// one node. Implements docs/design/accelerator-inventory.md FR3.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { formatTime } from '../api';
import { BackLink, ErrorBanner } from '../components';
import { useI18n } from '../i18n';

interface AcceleratorGPU {
  index: string;
  model: string;
  allocated: boolean;
  free: boolean;
  note: string;
  memoryMib?: string;
  slotsTotal?: string;
  mode?: string;
  healthy?: boolean;
}

interface AcceleratorResource {
  cardType: string;
  allocatable: string;
  allocated: string;
}

interface WarmupTaskRef {
  taskId: string;
  state: string;
  nodeOutcome: string;
}

interface AcceleratorNode {
  summary: {
    nodeId: string;
    name: string;
    vendor: string;
    cardTypes: string[];
    gpusAllocated: string;
    gpusFree: string;
    driverVersion: string;
    devicePluginState: string;
    readiness: string;
    health: string;
    lastUpdatedAt: string;
    vgpuSlicing?: boolean;
    physicalCards?: string;
    vgpuSlotsTotal?: string;
    vgpuSlotsAllocated?: string;
  };
  gpus: AcceleratorGPU[];
  labels: Record<string, string>;
  taints: string[];
  resources: AcceleratorResource[];
  warmupTasks: WarmupTaskRef[];
}

interface NodeResponse {
  response: { code: number; message: string };
  node: AcceleratorNode;
}

function healthBadgeClass(health: string): string {
  switch (health) {
    case 'healthy':
      return 'badge running';
    case 'degraded':
      return 'badge failed';
    default:
      return 'badge pending';
  }
}

// gpuAllocatedTotal renders allocated/total from the allocated and free
// counts the API reports.
function gpuAllocatedTotal(allocatedRaw: string, freeRaw: string): string {
  const allocated = parseInt(allocatedRaw || '0', 10) || 0;
  const free = parseInt(freeRaw || '0', 10) || 0;
  return `${allocated} / ${allocated + free}`;
}

export default function AcceleratorNodeDetailPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const nodeId = window.location.pathname.split('/').pop() || '';
  const [node, setNode] = useState<AcceleratorNode | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notFound, setNotFound] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    setNotFound(false);
    try {
      const data = await api.get<NodeResponse>(
        `/api/v1/admin/accelerators/nodes/${nodeId}`,
        orgId,
      );
      setNode(data.node);
    } catch (e) {
      const code = (e as { code?: number }).code;
      if (code === 10208) {
        setNotFound(true);
      } else {
        setError(e instanceof Error ? e.message : t('accnode.loadFailed'));
      }
    } finally {
      setLoading(false);
    }
  }, [api, orgId, nodeId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) return <div className="loading">{t('common.loading')}</div>;

  if (notFound) {
    return (
      <div data-testid="accelerator-node-not-found">
        <div data-testid="accelerator-node-back">
          <BackLink to="/admin/accelerators" label={t('accnode.back')} />
        </div>
        <div className="empty-state">{t('accnode.notFound')}</div>
      </div>
    );
  }

  if (error) {
    return (
      <div>
        <div data-testid="accelerator-node-back">
          <BackLink to="/admin/accelerators" label={t('accnode.back')} />
        </div>
        <ErrorBanner message={error} />
      </div>
    );
  }

  if (!node) return null;
  const s = node.summary;

  return (
    <div data-testid="accelerator-node-detail">
      <div data-testid="accelerator-node-back">
        <BackLink to="/admin/accelerators" label={t('accnode.back')} />
      </div>

      <div className="page-header">
        <div>
          <h1>
            {s.name}{' '}
            <span className={healthBadgeClass(s.health)} data-testid="accelerator-node-health">
              {s.health}
            </span>
          </h1>
          <div className="subtitle">{t('accnode.subtitle', { nodeId: s.nodeId })}</div>
        </div>
      </div>

      {s.vgpuSlicing && (
        <div className="info-banner" data-testid="accelerator-node-vgpu-banner">
          <span className="info-banner-dot" aria-hidden="true" />
          {t('accnode.vgpuBanner', { cards: s.physicalCards || '0' })}
        </div>
      )}

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3>{t('accnode.overview')}</h3>
        <div className="detail-grid">
          <div className="detail-item">
            <div className="label">{t('accnode.vendor')}</div>
            <div className="value">{tEnum('state', s.vendor)}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('accnode.readiness')}</div>
            <div className="value">{s.readiness}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('accnode.devicePlugin')}</div>
            <div className="value">{s.devicePluginState}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('accnode.driverVersion')}</div>
            <div className="value mono">{s.driverVersion || '—'}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('accnode.mode')}</div>
            <div className="value" data-testid="accelerator-node-mode">
              <span className={s.vgpuSlicing ? 'badge autoscaled' : 'badge'}>
                {s.vgpuSlicing ? t('accnode.modeVGPU') : t('accnode.modeWholeCard')}
              </span>
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('accnode.gpus')}</div>
            <div className="value">
              {gpuAllocatedTotal(s.gpusAllocated, s.gpusFree)}
            </div>
          </div>
          {s.vgpuSlicing && (
            <div className="detail-item" data-testid="accelerator-node-vgpu-usage">
              <div className="label">{t('accnode.vgpuUsage')}</div>
              <div className="value">
                {parseInt(s.vgpuSlotsAllocated || '0', 10) || 0} /{' '}
                {parseInt(s.vgpuSlotsTotal || '0', 10) || 0}
              </div>
            </div>
          )}
          <div className="detail-item">
            <div className="label">{t('accnode.lastUpdated')}</div>
            <div className="value">{formatTime(s.lastUpdatedAt)}</div>
          </div>
        </div>
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3>{t('accnode.gpuBreakdown')}</h3>
        {node.gpus.length === 0 ? (
          <div className="muted">{t('accnode.gpuEmpty')}</div>
        ) : (
          <table className="data" data-testid="accelerator-node-gpus">
            <thead>
              <tr>
                <th>{t('accnode.colIndex')}</th>
                <th>{t('accnode.colModel')}</th>
                <th>{t('accnode.colMemory')}</th>
                <th>{t('accnode.colSlots')}</th>
                <th>{t('accnode.colSlicingMode')}</th>
                <th>{t('accnode.colCardHealth')}</th>
                <th>{t('accnode.colAllocated')}</th>
                <th>{t('accnode.colFree')}</th>
              </tr>
            </thead>
            <tbody>
              {node.gpus.map((g) => (
                <tr key={g.index} data-testid={`accelerator-node-gpu-${g.index}`}>
                  <td>{g.index}</td>
                  <td>{g.model}</td>
                  <td>{g.memoryMib ? `${parseInt(g.memoryMib, 10)} MiB` : '—'}</td>
                  <td>{g.slotsTotal ? parseInt(g.slotsTotal, 10) : '—'}</td>
                  <td className="mono">{g.mode || '—'}</td>
                  <td>
                    {g.healthy === undefined ? (
                      '—'
                    ) : (
                      <span className={g.healthy ? 'badge running' : 'badge failed'}>
                        {g.healthy ? t('accnode.cardHealthy') : t('accnode.cardUnhealthy')}
                      </span>
                    )}
                  </td>
                  <td>{g.allocated ? t('common.yes') : t('common.no')}</td>
                  <td>{g.free ? t('common.yes') : t('common.no')}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3>{t('accnode.resources')}</h3>
        {node.resources.length === 0 ? (
          <div className="muted">{t('accnode.resourcesEmpty')}</div>
        ) : (
          <table className="data" data-testid="accelerator-node-resources">
            <thead>
              <tr>
                <th>{t('accnode.colCardType')}</th>
                <th>{t('accnode.colAllocatable')}</th>
                <th>{t('accnode.colAllocated')}</th>
                <th>{t('accnode.colFree')}</th>
              </tr>
            </thead>
            <tbody>
              {node.resources.map((r) => {
                const allocatable = parseInt(r.allocatable || '0', 10);
                const allocated = parseInt(r.allocated || '0', 10);
                return (
                  <tr key={r.cardType}>
                    <td>{r.cardType}</td>
                    <td>{r.allocatable}</td>
                    <td>{r.allocated}</td>
                    <td>{allocatable - allocated}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3>{t('accnode.labelsTaints')}</h3>
        <div className="detail-grid">
          <div className="detail-item" data-testid="accelerator-node-labels">
            <div className="label">{t('accnode.labels')}</div>
            <div className="value">
              {Object.keys(node.labels || {}).length === 0
                ? '—'
                : Object.entries(node.labels)
                    .map(([k, v]) => `${k}=${v}`)
                    .join(', ')}
            </div>
          </div>
          <div className="detail-item" data-testid="accelerator-node-taints">
            <div className="label">{t('accnode.taints')}</div>
            <div className="value">
              {node.taints.length === 0 ? '—' : node.taints.join(', ')}
            </div>
          </div>
        </div>
      </div>

      <div className="panel">
        <h3>{t('accnode.warmup')}</h3>
        {node.warmupTasks.length === 0 ? (
          <div className="muted" data-testid="accelerator-node-warmup-empty">
            {t('accnode.warmupEmpty')}
          </div>
        ) : (
          <table className="data" data-testid="accelerator-node-warmup">
            <thead>
              <tr>
                <th>{t('accnode.colTask')}</th>
                <th>{t('accnode.colState')}</th>
                <th>{t('accnode.colNodeOutcome')}</th>
              </tr>
            </thead>
            <tbody>
              {node.warmupTasks.map((task) => (
                <tr key={task.taskId}>
                  <td className="mono">{task.taskId}</td>
                  <td>{tEnum('state', task.state)}</td>
                  <td>{task.nodeOutcome || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}
