// Admin Accelerators page (feature #18): the read-only accelerator fleet
// inventory — a card-type summary strip plus a per-node table with
// vendor/health filters, node-name search, pagination, and 30s polling.
// Implements docs/design/accelerator-inventory.md FR1, FR2, FR5.

import { useCallback, useEffect, useState } from 'react';
import { navigate } from '../router';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { formatTime, type PageMeta } from '../api';
import { ErrorBanner, Pagination, Toast, usePolling } from '../components';
import { useI18n } from '../i18n';

// vgpuSlicing marks a HAMi-sliced node: its capacity is measured in vGPU
// slices and the physical cards come from HAMi's card register.
interface AcceleratorNodeSummary {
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
}

interface CardTypeSummary {
  vendor: string;
  cardType: string;
  total: string;
  allocated: string;
  free: string;
  nodeCount: string;
  vgpuSlicing?: boolean;
  physicalCards?: string;
  slotsTotal?: string;
  slotsAllocated?: string;
  slotsFree?: string;
}

interface NodesResponse {
  response: { code: number; message: string };
  nodes: AcceleratorNodeSummary[];
  pageMeta?: PageMeta;
  // cpuNodeCount is how many nodes in the fleet carry no accelerator.
  cpuNodeCount?: string;
}

interface CardTypesResponse {
  response: { code: number; message: string };
  cardTypes: CardTypeSummary[];
}

const PAGE_SIZE = 20;
const POLL_MS = 30_000;
const HEALTHS = ['healthy', 'degraded', 'unknown'];

// vendorBadgeClass maps a vendor to a stable badge style.
// gpuAllocatedTotal renders allocated/total. The API reports allocated and
// free counts, so total is their sum.
function gpuAllocatedTotal(allocatedRaw: string, freeRaw: string): string {
  const allocated = parseInt(allocatedRaw || '0', 10) || 0;
  const free = parseInt(freeRaw || '0', 10) || 0;
  return `${allocated} / ${allocated + free}`;
}

function vendorBadgeClass(vendor: string): string {
  switch (vendor) {
    case 'nvidia':
    case 'amd':
    case 'intel':
      return 'badge active';
    case 'iluvatar':
    case 'huawei':
      return 'badge autoscaled';
    case 'metax':
    case 'cambricon':
    case 'biren':
    case 'enflame':
    case 'hygon':
    case 'kunlunxin':
    case 'mthreads':
      return 'badge steady';
    default:
      return 'badge terminated';
  }
}

// healthBadgeClass maps a composite health to a badge style.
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

export default function AcceleratorsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const [nodes, setNodes] = useState<AcceleratorNodeSummary[]>([]);
  const [cardTypes, setCardTypes] = useState<CardTypeSummary[]>([]);
  const [cpuNodeCount, setCpuNodeCount] = useState(0);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [vendor, setVendor] = useState('');
  const [health, setHealth] = useState('');
  const [search, setSearch] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [stale, setStale] = useState(false);
  const [lastUpdated, setLastUpdated] = useState<number | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  const load = useCallback(
    async (showLoading: boolean) => {
      if (showLoading) setLoading(true);
      setRefreshing(true);
      setError('');
      try {
        const params = new URLSearchParams({
          'page.offset': String(offset),
          'page.limit': String(PAGE_SIZE),
        });
        if (vendor) params.set('vendor', vendor);
        if (health) params.set('health', health);
        if (search) params.set('search', search);
        const [nodesData, cardData] = await Promise.all([
          api.get<NodesResponse>(
            `/api/v1/admin/accelerators/nodes?${params.toString()}`,
            orgId,
          ),
          api.get<CardTypesResponse>('/api/v1/admin/accelerators/card-types', orgId),
        ]);
        setNodes(nodesData.nodes || []);
        setCpuNodeCount(parseInt(nodesData.cpuNodeCount || '0', 10) || 0);
        setTotal(parseInt(nodesData.pageMeta?.total || '0', 10) || 0);
        setCardTypes(cardData.cardTypes || []);
        setLastUpdated(Math.floor(Date.now() / 1000));
        setStale(false);
      } catch (e) {
        setError(e instanceof Error ? e.message : t('accelerators.loadFailed'));
        // A failed poll keeps the last good data (FR5.3).
        if (nodes.length > 0) setStale(true);
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [api, orgId, offset, vendor, health, search, nodes.length, t],
  );

  useEffect(() => {
    void load(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [offset, vendor, health, search]);

  usePolling(() => void load(false), POLL_MS, !loading);

  const refresh = () => void load(false);

  // The vendor filter offers what the fleet actually has.
  //
  // It used to be a hardcoded list with an "vendor X has no nodes" banner for
  // every vendor it contained, so a single-vendor install opened on four
  // notices about hardware it does not own.
  const vendors = Array.from(
    new Set([
      ...cardTypes.map((c) => c.vendor),
      ...nodes.map((n) => n.vendor),
    ]),
  )
    .filter(Boolean)
    .sort();

  // Whole-card and vGPU-slicing capacity are different units, so they are
  // rendered in separate strips and never summed together.
  const wholeCardRows = cardTypes.filter((c) => !c.vgpuSlicing);
  const vgpuRows = cardTypes.filter((c) => c.vgpuSlicing);

  // nodeCapacity renders a node's schedulable capacity in its own unit.
  const nodeCapacity = (n: AcceleratorNodeSummary): string => {
    if (n.vgpuSlicing) {
      const used = parseInt(n.vgpuSlotsAllocated || '0', 10) || 0;
      const total = parseInt(n.vgpuSlotsTotal || '0', 10) || 0;
      return `${used} / ${total} ${t('accelerators.slicesUnit')}`;
    }
    return `${gpuAllocatedTotal(n.gpusAllocated, n.gpusFree)} ${t('accelerators.cardsUnit')}`;
  };

  return (
    <div data-testid="accelerators-page">
      <div className="page-header">
        <div>
          <h1>{t('accelerators.title')}</h1>
          <div className="subtitle">{t('accelerators.subtitle')}</div>
        </div>
        <div className="toolbar">
          <span className="muted" data-testid="accelerators-last-updated">
            {t('common.lastUpdated', {
              time: lastUpdated ? formatTime(lastUpdated) : '—',
            })}
          </span>
          <button
            className="secondary"
            data-testid="accelerators-refresh"
            disabled={refreshing}
            onClick={refresh}
          >
            {refreshing ? t('common.refreshing') : t('common.refresh')}
          </button>
        </div>
      </div>

      {error && (
        <div data-testid="accelerators-error">
          <ErrorBanner message={error} />
        </div>
      )}
      {stale && (
        <div className="warning-banner" data-testid="accelerators-stale-banner">
          {t('common.staleData')}{' '}
          <button className="link" data-testid="accelerators-stale-retry" onClick={refresh}>
            {t('common.retry')}
          </button>
        </div>
      )}

      <Toast message={notice} onDismiss={() => setNotice('')} testId="accelerators-toast" />

      {cpuNodeCount > 0 && (
        <div className="info-banner" data-testid="accelerators-cpu-nodes">
          <span className="info-banner-dot" aria-hidden="true" />
          {t('accelerators.cpuNodes', { count: String(cpuNodeCount) })}
        </div>
      )}

      <h2>{t('accelerators.wholeCardTitle')}</h2>
      <div className="dashboard-cards" data-testid="accelerators-summary-strip">
        {wholeCardRows.map((c) => {
          const free = parseInt(c.free || '0', 10);
          const totalGpus = parseInt(c.total || '0', 10);
          const allocated = totalGpus > free ? totalGpus - free : 0;
          const pct = totalGpus > 0 ? Math.round((free / totalGpus) * 100) : 0;
          const noFree = free === 0;
          return (
            <div
              key={`${c.vendor}-${c.cardType}`}
              className={`dashboard-card${noFree ? ' muted' : ''}`}
              data-testid={`accelerator-card-${c.vendor}-${c.cardType}`}
            >
              <div className="detail-item">
                <span className={vendorBadgeClass(c.vendor)}>{tEnum('state', c.vendor)}</span>
              </div>
              <div className="detail-item">
                <div className="label">{t('accelerators.cardType')}</div>
                <div className="value">{c.cardType}</div>
              </div>
              <div className="detail-item">
                <div className="label">{t('accelerators.allocatedTotal')}</div>
                <div className="value">
                  {allocated} / {totalGpus} {t('accelerators.cardsUnit')}
                </div>
              </div>
              <div className="detail-item">
                <div className="label">{t('accelerators.utilization')}</div>
                <div className="value">{t('accelerators.percentFree', { pct })}</div>
              </div>
              <div className="detail-item">
                <div className="label">{t('accelerators.nodes')}</div>
                <div className="value">{c.nodeCount}</div>
              </div>
              {noFree && (
                <div
                  className="badge failed"
                  data-testid={`accelerator-card-no-free-${c.vendor}-${c.cardType}`}
                >
                  {t('accelerators.noFreeCapacity')}
                </div>
              )}
            </div>
          );
        })}
        {wholeCardRows.length === 0 && !loading && (
          <div className="empty-state" data-testid="accelerators-summary-empty">
            {t('accelerators.emptyCards')}
          </div>
        )}
      </div>

      {vgpuRows.length > 0 && (
        <>
          <h2>{t('accelerators.vgpuTitle')}</h2>
          <div className="guide-note" data-testid="accelerators-vgpu-note">
            <strong>{t('accelerators.vgpuTitle')}</strong>
            <span>{t('accelerators.vgpuNote')}</span>
          </div>
          <div className="dashboard-cards" data-testid="accelerators-vgpu-strip">
            {vgpuRows.map((c) => {
              const slotsTotal = parseInt(c.slotsTotal || '0', 10) || 0;
              const slotsAllocated = parseInt(c.slotsAllocated || '0', 10) || 0;
              const pct = slotsTotal > 0 ? Math.round((slotsAllocated / slotsTotal) * 100) : 0;
              const noFree = slotsTotal > 0 && slotsAllocated >= slotsTotal;
              return (
                <div
                  key={`${c.vendor}-${c.cardType}-vgpu`}
                  className={`dashboard-card${noFree ? ' muted' : ''}`}
                  data-testid={`accelerator-vgpu-card-${c.vendor}-${c.cardType}`}
                >
                  <div className="detail-item">
                    <span className={vendorBadgeClass(c.vendor)}>{tEnum('state', c.vendor)}</span>
                    <span className="badge autoscaled" style={{ marginLeft: 8 }}>
                      {t('accelerators.modeVGPU')}
                    </span>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('accelerators.cardType')}</div>
                    <div className="value">{c.cardType}</div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('accelerators.nodes')}</div>
                    <div className="value">{c.nodeCount}</div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('accelerators.physicalCards')}</div>
                    <div className="value">
                      {parseInt(c.physicalCards || '0', 10) || 0} {t('accelerators.cardsUnit')}
                    </div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('accelerators.slicesAllocated')}</div>
                    <div className="value">
                      {slotsAllocated} / {slotsTotal}
                    </div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('accelerators.utilization')}</div>
                    <div className="value">{t('accelerators.percentUsed', { pct })}</div>
                  </div>
                  {noFree && (
                    <div
                      className="badge failed"
                      data-testid={`accelerator-vgpu-card-no-free-${c.vendor}-${c.cardType}`}
                    >
                      {t('accelerators.noFreeCapacity')}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </>
      )}

      <div className="toolbar" style={{ marginBottom: 14 }} data-testid="accelerators-filters">
        <select
          data-testid="accelerators-vendor-filter"
          value={vendor}
          onChange={(e) => {
            setVendor(e.target.value);
            setOffset(0);
          }}
        >
          <option value="">{t('common.allVendors')}</option>
          {vendors.map((v) => (
            <option key={v} value={v}>
              {tEnum('state', v)}
            </option>
          ))}
        </select>
        <select
          data-testid="accelerators-health-filter"
          value={health}
          onChange={(e) => {
            setHealth(e.target.value);
            setOffset(0);
          }}
        >
          <option value="">{t('common.allHealth')}</option>
          {HEALTHS.map((h) => (
            <option key={h} value={h}>
              {tEnum('state', h)}
            </option>
          ))}
        </select>
        <input
          data-testid="accelerators-search"
          placeholder={t('common.searchByName')}
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setOffset(0);
          }}
        />
      </div>

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : nodes.length === 0 ? (
          <div className="empty-state" data-testid="accelerators-empty">
            {t('accelerators.empty')}
          </div>
        ) : (
          <table className="data" data-testid="accelerators-table">
            <thead>
              <tr>
                <th>{t('accelerators.colNode')}</th>
                <th>{t('accelerators.colVendor')}</th>
                <th>{t('accelerators.colMode')}</th>
                <th>{t('accelerators.colCardTypes')}</th>
                <th>{t('accelerators.colCapacity')}</th>
                <th>{t('accelerators.colDriver')}</th>
                <th>{t('accelerators.colDevicePlugin')}</th>
                <th>{t('accelerators.colReadiness')}</th>
                <th>{t('accelerators.colHealth')}</th>
                <th>{t('accelerators.colLastUpdated')}</th>
              </tr>
            </thead>
            <tbody>
              {nodes.map((n) => (
                <tr key={n.nodeId} data-testid={`accelerator-node-${n.nodeId}`}>
                  <td>
                    <a
                      href={`/admin/accelerators/${n.nodeId}`}
                      onClick={(e) => {
                        e.preventDefault();
                        navigate(`/admin/accelerators/${n.nodeId}`);
                      }}
                    >
                      {n.name}
                    </a>
                  </td>
                  <td>
                    <span className={vendorBadgeClass(n.vendor)}>{tEnum('state', n.vendor)}</span>
                  </td>
                  <td>
                    <span
                      className={n.vgpuSlicing ? 'badge autoscaled' : 'badge'}
                      data-testid={`accelerator-node-mode-${n.nodeId}`}
                    >
                      {n.vgpuSlicing
                        ? t('accelerators.modeVGPU')
                        : t('accelerators.modeWholeCard')}
                    </span>
                  </td>
                  <td>{(n.cardTypes || []).join(', ')}</td>
                  <td data-testid={`accelerator-node-capacity-${n.nodeId}`}>
                    {nodeCapacity(n)}
                    {n.vgpuSlicing && (
                      <span className="muted">
                        {' '}
                        · {parseInt(n.physicalCards || '0', 10) || 0}{' '}
                        {t('accelerators.cardsUnit')}
                      </span>
                    )}
                  </td>
                  <td className="mono">{n.driverVersion || '—'}</td>
                  <td>
                    <span className={healthBadgeClass(n.devicePluginState)}>
                      {n.devicePluginState}
                    </span>
                  </td>
                  <td>
                    <span className={healthBadgeClass(n.readiness)}>{n.readiness}</span>
                  </td>
                  <td>
                    <span className={healthBadgeClass(n.health)}>{n.health}</span>
                  </td>
                  <td className="muted">{formatTime(n.lastUpdatedAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {!loading && nodes.length > 0 && (
          <Pagination
            offset={offset}
            limit={PAGE_SIZE}
            total={total}
            onPageChange={setOffset}
          />
        )}
      </div>
    </div>
  );
}
