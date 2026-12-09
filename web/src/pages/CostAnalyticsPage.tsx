// Admin Cost Analytics page (feature #29): the fleet-wide cost attribution by
// dimension — KPI tiles, a cost trend with a metric switcher, a Top-5
// distribution and the full breakdown table. Admin surface: route /admin/cost,
// API /api/v1/admin/cost.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { ErrorBanner, Pagination } from '../components';
import CostCards from '../components/CostCards';
import CostBreakdownTable from '../components/CostBreakdownTable';
import AreaTrendChart, { type AreaTrendPoint } from '../components/AreaTrendChart';
import { formatMicros } from '../display';
import { type GetCostAnalyticsOverviewResponse } from '../api';

const PAGE_SIZE = 20;
type CostMetric = 'cost' | 'tokens' | 'costPerToken';
const RANGE_PRESETS = [
  { id: '24h', labelKey: 'cost.range24h', hours: 24 },
  { id: '7d', labelKey: 'cost.range7d', hours: 7 * 24 },
  { id: '30d', labelKey: 'cost.range30d', hours: 30 * 24 },
  { id: '90d', labelKey: 'cost.range90d', hours: 90 * 24 },
  { id: 'custom', labelKey: 'cost.customRange', hours: 0 },
];
const DIMENSIONS = ['organization', 'project', 'user', 'model', 'api_key'];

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

export default function CostAnalyticsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [preset, setPreset] = useState('24h');
  const [customSince, setCustomSince] = useState('');
  const [customUntil, setCustomUntil] = useState('');
  const [dimension, setDimension] = useState('organization');
  const [metric, setMetric] = useState<CostMetric>('cost');
  const [data, setData] = useState<GetCostAnalyticsOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);
  const [offset, setOffset] = useState(0);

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
      const next = await api.get<GetCostAnalyticsOverviewResponse>(
        `/api/v1/admin/cost?${params.toString()}`,
        orgId,
      );
      setData(next);
      setStale(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('cost.loadFailed'));
      setStale(true);
    } finally {
      setLoading(false);
    }
  }, [api, orgId, range.since, range.until, dimension, t]);

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, orgId, range.since, range.until, dimension]);

  const cards = data?.cards || null;
  const series = data?.series || [];
  const breakdown = data?.breakdown || [];

  const points: AreaTrendPoint[] = useMemo(
    () =>
      series.map((p) => {
        const tokens = parseInt(p.totalTokens || '0', 10);
        const micros = parseInt(p.totalCostMicros || '0', 10);
        const requests = parseInt(p.requestCount || '0', 10);
        let value = micros;
        if (metric === 'tokens') value = tokens;
        else if (metric === 'costPerToken') value = tokens > 0 ? (micros / tokens) * 1000 : 0;
        return {
          bucket: p.bucket,
          value,
          detail: `${formatMicros(micros)} · ${tokens.toLocaleString()} ${t('cost.tokensSuffix')} · ${requests} ${t('cost.requestsSuffix')}`,
        };
      }),
    [series, metric, t],
  );

  const metricFormatter = (value: number) => {
    if (metric === 'tokens') return value.toLocaleString();
    if (metric === 'costPerToken') return formatMicros(Math.round(value));
    return formatMicros(Math.round(value));
  };

  const pageRows = breakdown.slice(offset, offset + PAGE_SIZE);
  const topRows = breakdown.slice(0, 5);
  const dataThrough = cards ? parseInt(cards.dataThrough || '0', 10) : 0;

  return (
    <div data-testid="cost-page">
      <div className="page-header">
        <div>
          <h1>{t('cost.title')}</h1>
          <div className="subtitle">{t('cost.subtitle')}</div>
        </div>
        <button className="secondary" data-testid="cost-refresh" disabled={loading} onClick={() => void load()}>
          {t('cost.refresh')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && data && (
        <div className="warning-banner" data-testid="cost-stale-banner">
          {t('cost.staleData')}
        </div>
      )}

      <div className="panel usage-filters" data-testid="cost-filter-range">
        <div className="usage-range-pills" role="group" aria-label={t('usage.rangeLabel')}>
          {RANGE_PRESETS.map((p) => (
            <button
              key={p.id}
              type="button"
              className={preset === p.id ? 'usage-range-pill active' : 'usage-range-pill'}
              data-testid={`cost-range-${p.id}`}
              onClick={() => setPreset(p.id)}
            >
              {t(p.labelKey)}
            </button>
          ))}
        </div>
        {preset === 'custom' && (
          <div className="usage-custom-range">
            <input
              type="datetime-local"
              data-testid="cost-custom-since"
              value={customSince}
              onChange={(e) => setCustomSince(e.target.value)}
            />
            <input
              type="datetime-local"
              data-testid="cost-custom-until"
              value={customUntil}
              onChange={(e) => setCustomUntil(e.target.value)}
            />
          </div>
        )}
        <div className="usage-range-note">
          {dataThrough > 0
            ? t('common.dataThrough', { time: new Date(dataThrough * 1000).toLocaleString() })
            : t('cost.pending')}
        </div>
        <label className="usage-dim-select">
          {t('cost.dimensionFilter')}
          <select
            id="cost-dimension-filter"
            data-testid="cost-filter-dimension"
            value={dimension}
            onChange={(e) => {
              setDimension(e.target.value);
              setOffset(0);
            }}
          >
            {DIMENSIONS.map((d) => (
              <option key={d} value={d}>
                {t(`cost.dimension.${d}`)}
              </option>
            ))}
          </select>
        </label>
      </div>

      {cards && (
        <CostCards
          cards={cards}
          topDimensionName={breakdown.length > 0 ? breakdown[0].dimensionName || undefined : undefined}
          topSharePct={
            breakdown.length > 0 && cards.totalCostMicros !== '0'
              ? Math.round(
                  (parseInt(breakdown[0].totalCostMicros || '0', 10) /
                    Math.max(parseInt(cards.totalCostMicros || '0', 10), 1)) *
                    100,
                )
              : undefined
          }
        />
      )}

      <div className="usage-main-grid">
        <section className="panel usage-trend-panel">
          <div className="usage-panel-head">
            <div>
              <h3>{t('cost.chartTitle')}</h3>
              <div className="usage-panel-hint">{t('usage.trendHint')}</div>
            </div>
            <div className="metric-switcher" data-testid="cost-metric-toggle">
              {(['cost', 'tokens', 'costPerToken'] as CostMetric[]).map((m) => (
                <button
                  key={m}
                  type="button"
                  className={metric === m ? '' : ''}
                  data-testid={`cost-metric-${m}`}
                  disabled={loading}
                  onClick={() => setMetric(m)}
                >
                  {t(`cost.metric.${m}`)}
                </button>
              ))}
            </div>
          </div>
          <AreaTrendChart
            points={points}
            testId="cost-chart"
            emptyLabel={t('cost.empty')}
            valueFormatter={metricFormatter}
          />
        </section>

        <aside className="panel usage-top-panel" data-testid="cost-top-panel">
          <div className="usage-panel-head">
            <div>
              <h3>{t('usage.topTitle')}</h3>
              <div className="usage-panel-hint">
                {t(`cost.dimension.${dimension}`)} · {t('usage.shareByCost')}
              </div>
            </div>
          </div>
          {topRows.length === 0 ? (
            <div className="empty-state">{t('cost.empty')}</div>
          ) : (
            <ul className="usage-top-list">
              {topRows.map((row, i) => (
                <li
                  key={row.dimensionValue}
                  className="usage-top-row-link"
                  data-testid={`cost-top-row-${i}`}
                  onClick={() => navigate(`/admin/cost/${dimension}/${encodeURIComponent(row.dimensionValue)}`)}
                >
                  <span className="usage-rank">{i + 1}</span>
                  <span className="usage-top-name">{row.dimensionName || row.dimensionValue}</span>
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

      <section className="panel usage-breakdown-panel">
        <div className="usage-panel-head">
          <div>
            <h3>{t('cost.breakdownTitle')}</h3>
            <div className="usage-panel-hint">{t('usage.breakdownHint')}</div>
          </div>
        </div>
        {breakdown.length === 0 ? (
          <p className="muted" data-testid="cost-empty">
            {t('cost.empty')}
          </p>
        ) : (
          <>
            <CostBreakdownTable
              rows={pageRows}
              onSelect={(value) => navigate(`/admin/cost/${dimension}/${value}`)}
            />
            <Pagination
              offset={offset}
              limit={PAGE_SIZE}
              total={breakdown.length}
              onPageChange={setOffset}
            />
          </>
        )}
      </section>
    </div>
  );
}
