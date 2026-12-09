// Admin platform usage dashboard (billing > Usage).
//
// Fleet-wide usage and cost across every tenant, over a reporting window of a
// day up to a year: total cost / tokens / requests / average cost per request,
// a trend with a metric switcher, and the distribution by organization,
// project, user or model. Data is settled charge records (the same source the
// cost analytics page reads), so the numbers reconcile with billing.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { api, formatTime, type UsageOverviewResponse, type UsageOverviewSeriesPoint } from '../api';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { formatMicros } from '../display';
import { ErrorBanner } from '../components';
import { navigate } from '../router';

type Metric = 'cost' | 'tokens' | 'requests';
type Dimension = 'organization' | 'project' | 'user' | 'model';

const RANGE_PRESETS = [
  { id: '1d', labelKey: 'usage.range1d', hours: 24 },
  { id: '1w', labelKey: 'usage.range1w', hours: 7 * 24 },
  { id: '1m', labelKey: 'usage.range1m', hours: 30 * 24 },
  { id: '3m', labelKey: 'usage.range3m', hours: 90 * 24 },
  { id: '6m', labelKey: 'usage.range6m', hours: 180 * 24 },
  { id: '1y', labelKey: 'usage.range1y', hours: 365 * 24 },
  { id: 'custom', labelKey: 'usage.customRange', hours: 0 },
] as const;

const DIMENSIONS: Dimension[] = ['organization', 'project', 'user', 'model'];

const METRICS: Metric[] = ['cost', 'tokens', 'requests'];

// rangeFor resolves the preset (or the custom inputs) to unix seconds.
function rangeFor(preset: string, customSince: string, customUntil: string): { since: number; until: number } {
  const now = Math.floor(Date.now() / 1000);
  if (preset === 'custom') {
    const until = customUntil ? Math.floor(new Date(customUntil).getTime() / 1000) : now;
    const since = customSince
      ? Math.floor(new Date(customSince).getTime() / 1000)
      : until - 24 * 3600;
    return { since, until };
  }
  const hours = RANGE_PRESETS.find((p) => p.id === preset)?.hours || 24;
  return { since: now - hours * 3600, until: now };
}

function tokensOf(p: { totalTokens: string }): number {
  return parseInt(p.totalTokens || '0', 10) || 0;
}

function requestsOf(p: { requestCount: string }): number {
  return parseInt(p.requestCount || '0', 10) || 0;
}

function microsOf(p: { totalCostMicros: string }): number {
  return parseInt(p.totalCostMicros || '0', 10) || 0;
}

// avgCostPerRequest is derived: cost / requests, rendered in micros precision.
function avgCostPerRequest(micros: number, requests: number): number {
  if (requests <= 0) return 0;
  return Math.round(micros / requests);
}

// seriesMetric pulls the plotted value of one bucket.
function seriesMetric(p: UsageOverviewSeriesPoint, metric: Metric): number {
  switch (metric) {
    case 'tokens':
      return tokensOf(p);
    case 'requests':
      return requestsOf(p);
    default:
      return microsOf(p);
  }
}

// bucketLabel renders a bucket start for the axis/tooltip.
function bucketLabel(bucket: string): string {
  const date = new Date(parseInt(bucket, 10) * 1000);
  return `${date.getMonth() + 1}/${date.getDate()}`;
}

// rowLabel never leaks an opaque id: a dimension value with no resolved
// display name reads as "Unknown <dimension>" instead of a uuid.
function rowLabel(
  row: { dimensionValue: string; dimensionName?: string },
  dimension: Dimension,
  t: (key: string, params?: Record<string, string>) => string,
): string {
  const name = (row.dimensionName || '').trim();
  if (name && name !== row.dimensionValue) return name;
  return t('usage.unknownName', { dimension: t(`usage.dimension.${dimension}`) });
}

export default function UsagePage() {
  const apiClient = api;
  const { orgId } = useOrg();
  const { t } = useI18n();

  const [preset, setPreset] = useState<string>('1w');
  const [customSince, setCustomSince] = useState('');
  const [customUntil, setCustomUntil] = useState('');
  const [dimension, setDimension] = useState<Dimension>('organization');
  const [metric, setMetric] = useState<Metric>('cost');
  const [data, setData] = useState<UsageOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);

  const range = useMemo(
    () => rangeFor(preset, customSince, customUntil),
    [preset, customSince, customUntil],
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
        dimension,
      });
      const next = await apiClient.get<UsageOverviewResponse>(
        `/api/v1/admin/usage/overview?${params.toString()}`,
        orgId,
      );
      setData(next);
      setStale(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('usage.overviewLoadFailed'));
      if (data) setStale(true);
    } finally {
      setLoading(false);
    }
  }, [apiClient, orgId, range.since, range.until, dimension, t, data]);

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [apiClient, orgId, range.since, range.until, dimension]);

  const cards = data?.cards;
  const breakdown = data?.breakdown || [];
  const series = data?.series || [];
  const totalMicros = cards ? microsOf(cards) : 0;
  const totalRequests = cards ? requestsOf(cards) : 0;
  const dataThrough = cards?.dataThrough && cards.dataThrough !== '0' ? formatTime(cards.dataThrough) : '—';
  const topRows = breakdown.slice(0, 5);

  return (
    <div data-testid="usage-overview-page">
      <div className="page-header">
        <div>
          <h1>{t('usage.overviewTitle')}</h1>
          <div className="subtitle">{t('usage.overviewSubtitle')}</div>
        </div>
        <button className="secondary" data-testid="usage-refresh" disabled={loading} onClick={() => void load()}>
          {loading ? t('common.refreshing') : t('common.refresh')}
        </button>
      </div>

      <div className="panel usage-filters" data-testid="usage-range-bar">
        <div className="usage-range-pills" role="group" aria-label={t('usage.rangeLabel')}>
          {RANGE_PRESETS.map((p) => (
            <button
              key={p.id}
              type="button"
              className={preset === p.id ? 'usage-range-pill active' : 'usage-range-pill'}
              data-testid={`usage-range-${p.id}`}
              onClick={() => setPreset(p.id)}
            >
              {t(p.labelKey)}
            </button>
          ))}
        </div>
        {preset === 'custom' && (
          <div className="usage-custom-range" data-testid="usage-custom-range">
            <label>
              {t('usage.from')}
              <input
                type="date"
                data-testid="usage-custom-since"
                value={customSince}
                onChange={(e) => setCustomSince(e.target.value)}
              />
            </label>
            <label>
              {t('usage.to')}
              <input
                type="date"
                data-testid="usage-custom-until"
                value={customUntil}
                onChange={(e) => setCustomUntil(e.target.value)}
              />
            </label>
          </div>
        )}
        <div className="usage-range-note" data-testid="usage-data-through">
          {t('common.dataThrough', { time: dataThrough })}
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && data && (
        <div className="warning-banner" data-testid="usage-stale-banner">
          {t('usage.stale')}{' '}
          <button className="link" onClick={() => void load()}>
            {t('common.retry')}
          </button>
        </div>
      )}

      {loading && !data ? (
        <div className="skeleton" data-testid="usage-loading">
          {t('common.loading')}
        </div>
      ) : (
        <>
          <div className="usage-kpi-grid" data-testid="usage-kpi-grid">
            <div className="usage-kpi" data-testid="usage-kpi-cost">
              <div className="usage-kpi-label">{t('usage.kpiCost')}</div>
              <div className="usage-kpi-value">{formatMicros(totalMicros)}</div>
              <div className="usage-kpi-note">{t('usage.kpiCostNote')}</div>
            </div>
            <div className="usage-kpi" data-testid="usage-kpi-tokens">
              <div className="usage-kpi-label">{t('usage.kpiTokens')}</div>
              <div className="usage-kpi-value">
                {(cards ? tokensOf(cards) : 0).toLocaleString()}
              </div>
              <div className="usage-kpi-note">{t('usage.kpiTokensNote')}</div>
            </div>
            <div className="usage-kpi" data-testid="usage-kpi-requests">
              <div className="usage-kpi-label">{t('usage.kpiRequests')}</div>
              <div className="usage-kpi-value">{totalRequests.toLocaleString()}</div>
              <div className="usage-kpi-note">{t('usage.kpiRequestsNote')}</div>
            </div>
            <div className="usage-kpi usage-kpi-accent" data-testid="usage-kpi-avg-cost">
              <div className="usage-kpi-label">{t('usage.kpiAvgCost')}</div>
              <div className="usage-kpi-value">
                {formatMicros(avgCostPerRequest(totalMicros, totalRequests))}
              </div>
              <div className="usage-kpi-note">{t('usage.kpiAvgCostNote')}</div>
            </div>
          </div>

          <div className="usage-main-grid">
            <section className="panel usage-trend-panel" data-testid="usage-trend-panel">
              <div className="usage-panel-head">
                <div>
                  <h3>{t('usage.trendTitle')}</h3>
                  <div className="usage-panel-hint">{t('usage.trendHint')}</div>
                </div>
                <div className="metric-switcher" role="group" aria-label={t('usage.metricLabel')}>
                  {METRICS.map((m) => (
                    <button
                      key={m}
                      type="button"
                      className={metric === m ? 'active' : ''}
                      data-testid={`usage-metric-${m}`}
                      onClick={() => setMetric(m)}
                    >
                      {t(`usage.metric.${m}`)}
                    </button>
                  ))}
                </div>
              </div>
              <UsageTrend series={series} metric={metric} emptyLabel={t('usage.noData')} />
            </section>

            <aside className="panel usage-top-panel" data-testid="usage-top-panel">
              <div className="usage-panel-head">
                <div>
                  <h3>{t('usage.topTitle')}</h3>
                  <div className="usage-panel-hint">
                    {t(`usage.dimension.${dimension}`)} · {t('usage.shareByCost')}
                  </div>
                </div>
              </div>
              {topRows.length === 0 ? (
                <div className="empty-state">{t('usage.noData')}</div>
              ) : (
                <ul className="usage-top-list">
                  {topRows.map((row, i) => (
                    <li key={row.dimensionValue} data-testid={`usage-top-row-${i}`}>
                      <span className="usage-rank">{i + 1}</span>
                      <span className="usage-top-name">{rowLabel(row, dimension, t)}</span>
                      <span className="usage-top-cost">{formatMicros(row.totalCostMicros)}</span>
                      <span className="usage-share-track" aria-hidden="true">
                        <span
                          className="usage-share-fill"
                          style={{ width: `${Math.max(2, Math.min(100, Number(row.sharePct) || 0))}%` }}
                        />
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </aside>
          </div>

          <section className="panel usage-breakdown-panel" data-testid="usage-breakdown-panel">
            <div className="usage-panel-head">
              <div>
                <h3>{t('usage.breakdownTitle')}</h3>
                <div className="usage-panel-hint">{t('usage.breakdownHint')}</div>
              </div>
              <div className="usage-dim-tabs" role="tablist" aria-label={t('usage.dimensionLabel')}>
                {DIMENSIONS.map((d) => (
                  <button
                    key={d}
                    type="button"
                    role="tab"
                    aria-selected={dimension === d}
                    className={dimension === d ? 'usage-dim-tab active' : 'usage-dim-tab'}
                    data-testid={`usage-dimension-${d}`}
                    onClick={() => setDimension(d)}
                  >
                    {t(`usage.dimension.${d}`)}
                  </button>
                ))}
              </div>
            </div>
            {breakdown.length === 0 ? (
              <div className="empty-state" data-testid="usage-breakdown-empty">
                {t('usage.noData')}
              </div>
            ) : (
              <div className="table-scroll">
                <table className="table usage-breakdown-table" data-testid="usage-breakdown-table">
                  <colgroup>
                    <col style={{ width: '4%' }} />
                    <col style={{ width: '28%' }} />
                    <col style={{ width: '14%' }} />
                    <col style={{ width: '14%' }} />
                    <col style={{ width: '12%' }} />
                    <col style={{ width: '14%' }} />
                    <col style={{ width: '14%' }} />
                  </colgroup>
                  <thead>
                    <tr>
                      <th>#</th>
                      <th>{t(`usage.colName.${dimension}`)}</th>
                      <th className="num">{t('usage.colCost')}</th>
                      <th className="num">{t('usage.colTokens')}</th>
                      <th className="num">{t('usage.colRequests')}</th>
                      <th className="num">{t('usage.colAvgCost')}</th>
                      <th>{t('usage.colShare')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {breakdown.map((row, i) => {
                      const requests = requestsOf(row);
                      return (
                        <tr
                          key={row.dimensionValue}
                          className="row-link"
                          data-testid={`usage-breakdown-row-${i}`}
                          onClick={() =>
                            navigate(`/admin/cost/${dimension}/${encodeURIComponent(row.dimensionValue)}`)
                          }
                        >
                          <td className="muted">{i + 1}</td>
                          <td>
                            <div className="cell-main">{rowLabel(row, dimension, t)}</div>
                          </td>
                          <td className="num mono">{formatMicros(row.totalCostMicros)}</td>
                          <td className="num mono">{tokensOf(row).toLocaleString()}</td>
                          <td className="num mono">{requests.toLocaleString()}</td>
                          <td className="num mono">{formatMicros(avgCostPerRequest(microsOf(row), requests))}</td>
                          <td>
                            <div className="usage-share-cell">
                              <span className="usage-share-track" aria-hidden="true">
                                <span
                                  className="usage-share-fill"
                                  style={{ width: `${Math.max(2, Math.min(100, Number(row.sharePct) || 0))}%` }}
                                />
                              </span>
                              <span className="usage-share-pct">{Number(row.sharePct) || 0}%</span>
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
}

// UsageTrend renders the platform trend as an inline-SVG area + line chart with
// a per-bucket tooltip. No charting dependency, matching the other console
// charts; the metric switcher rescales client-side without a refetch.
function UsageTrend({
  series,
  metric,
  emptyLabel,
}: {
  series: UsageOverviewSeriesPoint[];
  metric: Metric;
  emptyLabel: string;
}) {
  const { width, height, path, area, points, label } = useMemo(() => {
    const W = 760;
    const H = 230;
    const padX = 26;
    const padY = 16;
    const values = series.map((p) => seriesMetric(p, metric));
    const max = values.length > 0 ? Math.max(...values, 1) : 1;
    const n = series.length;
    const x = (i: number) => padX + (n <= 1 ? 0 : (i / (n - 1)) * (W - padX * 2));
    const y = (v: number) => H - padY - (v / max) * (H - padY * 2);
    const pts = series.map((p, i) => ({
      x: x(i),
      y: y(values[i]),
      value: values[i],
      bucket: bucketLabel(p.bucket),
      cost: microsOf(p),
      tokens: tokensOf(p),
      requests: requestsOf(p),
    }));
    const line = pts.map((p, i) => `${i === 0 ? 'M' : 'L'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
    const fill = pts.length > 0
      ? `${line} L${pts[pts.length - 1].x.toFixed(1)},${H - padY} L${pts[0].x.toFixed(1)},${H - padY} Z`
      : '';
    const metricLabel =
      metric === 'cost'
        ? formatMicros(max)
        : metric === 'tokens'
          ? max.toLocaleString()
          : max.toLocaleString();
    return { width: W, height: H, path: line, area: fill, points: pts, label: metricLabel };
  }, [series, metric]);

  if (series.length === 0) {
    return <div className="empty-state">{emptyLabel}</div>;
  }

  return (
    <div className="usage-trend" data-testid="usage-trend-chart">
      <div className="usage-trend-scale">{label}</div>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        width="100%"
        height={height}
        role="img"
        aria-label={metric}
        preserveAspectRatio="none"
      >
        <defs>
          <linearGradient id="usage-trend-fill" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#1d5cff" stopOpacity="0.28" />
            <stop offset="100%" stopColor="#1d5cff" stopOpacity="0.02" />
          </linearGradient>
        </defs>
        {[0.25, 0.5, 0.75].map((ratio) => (
          <line
            key={ratio}
            x1={26}
            x2={width - 26}
            y1={height - 16 - ratio * (height - 32)}
            y2={height - 16 - ratio * (height - 32)}
            stroke="currentColor"
            strokeOpacity="0.08"
            strokeDasharray="4 6"
          />
        ))}
        <path d={area} fill="url(#usage-trend-fill)" />
        <path d={path} fill="none" stroke="#1d5cff" strokeWidth="2.2" strokeLinejoin="round" strokeLinecap="round" />
        {points.map((p) => (
          <g key={p.bucket}>
            <circle cx={p.x} cy={p.y} r="3" fill="#1d5cff" />
            <circle cx={p.x} cy={p.y} r="9" fill="transparent">
              <title>
                {`${p.bucket} · ${formatMicros(p.cost)} · ${p.tokens.toLocaleString()} tokens · ${p.requests} req`}
              </title>
            </circle>
          </g>
        ))}
      </svg>
    </div>
  );
}
