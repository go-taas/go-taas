// Admin Forecast page (feature #36): the fleet-wide usage & cost forecast —
// historical series, projected series and confidence band, with a metric
// switcher, a history range, a horizon and a dimension/value filter that
// follows the organization → project → user hierarchy. Admin surface:
// route /admin/forecast, API /api/v1/admin/forecast.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { ErrorBanner } from '../components';
import { formatMoney, formatMicros } from '../display';
import ForecastChart, { type ForecastMetric } from '../components/ForecastChart';

interface ForecastBucket {
  bucket: string;
  totalTokens: string;
  totalCostCents: string;
}

interface ForecastPoint {
  bucket: string;
  totalTokens: string;
  totalCostCents: string;
  lowerTokens: string;
  upperTokens: string;
  lowerCostCents: string;
  upperCostCents: string;
}

interface GetForecastResponse {
  response: { code: number; message: string };
  method: string;
  horizonDays: string;
  dataThrough: string;
  history: ForecastBucket[];
  forecast: ForecastPoint[];
  summary: { totalTokens: string; totalCostCents: string };
}

const RANGE_PRESETS = [
  { id: '24h', labelKey: 'forecast.range24h', hours: 24 },
  { id: '7d', labelKey: 'forecast.range7d', hours: 7 * 24 },
  { id: '30d', labelKey: 'forecast.range30d', hours: 30 * 24 },
  { id: '90d', labelKey: 'forecast.range90d', hours: 90 * 24 },
];
const DIMENSIONS = ['organization', 'project', 'user', 'model', 'api_key'];
const HORIZONS = [7, 30, 90];

interface NamedOption {
  id: string;
  label: string;
}

function rangeFor(preset: string): { since: number; until: number } {
  const now = Math.floor(Date.now() / 1000);
  const hours = RANGE_PRESETS.find((p) => p.id === preset)?.hours || 30 * 24;
  return { since: now - hours * 3600, until: now };
}

export default function ForecastPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [preset, setPreset] = useState('30d');
  const [dimension, setDimension] = useState('organization');
  const [dimensionValue, setDimensionValue] = useState('');
  const [options, setOptions] = useState<NamedOption[]>([]);
  const [horizon, setHorizon] = useState(30);
  const [metric, setMetric] = useState<ForecastMetric>('cost');
  const [data, setData] = useState<GetForecastResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);

  const range = useMemo(() => rangeFor(preset), [preset]);

  // Load the dimension's value choices with readable names (never ids).
  useEffect(() => {
    let active = true;
    setDimensionValue('');
    setOptions([]);
    const request = async (): Promise<NamedOption[]> => {
      switch (dimension) {
        case 'organization': {
          const d = await api.get<{ organizations?: Array<Record<string, unknown>> }>(
            '/api/v1/admin/tenancy/organizations?page.limit=100',
            orgId,
          );
          return (d.organizations || []).map((o) => ({
            id: String(o.organizationId || ''),
            label: String(o.displayName || o.name || o.organizationId || ''),
          }));
        }
        case 'project': {
          const d = await api.get<{ projects?: Array<Record<string, unknown>> }>(
            '/api/v1/admin/tenancy/projects?page.limit=100',
            orgId,
          );
          return (d.projects || []).map((p) => ({
            id: String(p.projectId || ''),
            label: String(p.displayName || p.projectId || ''),
          }));
        }
        case 'user': {
          const d = await api.get<{ users?: Array<Record<string, unknown>> }>(
            '/api/v1/admin/auth/users?page.limit=100',
            orgId,
          );
          return (d.users || []).map((u) => ({
            id: String(u.userId || u.id || ''),
            label: String(u.displayName || u.username || u.email || u.userId || ''),
          }));
        }
        case 'model': {
          const d = await api.get<{ models?: Array<Record<string, unknown>> }>(
            '/api/v1/admin/models?page.limit=200',
            orgId,
          );
          return (d.models || []).map((m) => ({
            id: String(m.modelId || ''),
            label: String(m.name || m.modelId || ''),
          }));
        }
        default: {
          const d = await api.get<{ keys?: Array<Record<string, unknown>> }>(
            '/api/v1/admin/auth/api-keys?page.limit=100',
            orgId,
          );
          return (d.keys || []).map((k) => ({
            id: String(k.keyId || ''),
            label: String(k.name || k.keyId || ''),
          }));
        }
      }
    };
    request()
      .then((next) => {
        if (active) setOptions(next.filter((o) => o.id !== ''));
      })
      .catch(() => {
        if (active) setOptions([]);
      });
    return () => {
      active = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dimension, orgId]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
        dimension,
        horizon_days: String(horizon),
      });
      if (dimensionValue) params.set('dimension_value', dimensionValue);
      const next = await api.get<GetForecastResponse>(
        `/api/v1/admin/forecast?${params.toString()}`,
        orgId,
      );
      setData(next);
      setStale(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('forecast.loadFailed'));
      setStale(true);
    } finally {
      setLoading(false);
    }
  }, [api, orgId, range.since, range.until, dimension, dimensionValue, horizon, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const history = data?.history || [];
  const forecast = data?.forecast || [];
  const summary = data?.summary;
  const dataThrough = data ? parseInt(data.dataThrough || '0', 10) : 0;
  const horizonDays = data ? parseInt(data.horizonDays || String(horizon), 10) : horizon;
  const projectedCostCents = summary ? parseInt(summary.totalCostCents || '0', 10) : 0;
  const projectedTokens = summary ? parseInt(summary.totalTokens || '0', 10) : 0;
  const avgDailyCost = horizonDays > 0 ? Math.round(projectedCostCents / horizonDays) : 0;
  const last = forecast.length > 0 ? forecast[forecast.length - 1] : null;
  const confidenceCents = last
    ? Math.round((parseInt(last.upperCostCents || '0', 10) - parseInt(last.lowerCostCents || '0', 10)) / 2)
    : 0;

  return (
    <div data-testid="forecast-page">
      <div className="page-header">
        <div>
          <h1 data-testid="forecast-title">{t('forecast.title')}</h1>
          <div className="subtitle">{t('forecast.subtitle')}</div>
        </div>
        <button className="secondary" data-testid="forecast-refresh" disabled={loading} onClick={() => void load()}>
          {t('forecast.refresh')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && data && (
        <div className="warning-banner" data-testid="forecast-stale-banner">
          {t('forecast.staleData')}
        </div>
      )}

      <div className="panel usage-filters" data-testid="forecast-filter-bar">
        <label className="usage-dim-select">
          {t('forecast.timeRange')}
          <select
            data-testid="forecast-range-select"
            value={preset}
            onChange={(e) => setPreset(e.target.value)}
          >
            {RANGE_PRESETS.map((p) => (
              <option key={p.id} value={p.id}>
                {t(p.labelKey)}
              </option>
            ))}
          </select>
        </label>
        <label className="usage-dim-select">
          {t('forecast.dimension')}
          <select
            data-testid="forecast-dimension-select"
            value={dimension}
            onChange={(e) => setDimension(e.target.value)}
          >
            {DIMENSIONS.map((d) => (
              <option key={d} value={d}>
                {t(`forecast.dim${d[0].toUpperCase()}${d.slice(1)}`)}
              </option>
            ))}
          </select>
        </label>
        <label className="usage-dim-select">
          {t('forecast.object')}
          <select
            data-testid="forecast-value-select"
            value={dimensionValue}
            onChange={(e) => setDimensionValue(e.target.value)}
          >
            <option value="">{t('forecast.allObjects')}</option>
            {options.map((o) => (
              <option key={o.id} value={o.id}>
                {o.label}
              </option>
            ))}
          </select>
        </label>
        <label className="usage-dim-select">
          {t('forecast.horizon')}
          <select
            data-testid="forecast-horizon-select"
            value={horizon}
            onChange={(e) => setHorizon(Number(e.target.value))}
          >
            {HORIZONS.map((h) => (
              <option key={h} value={h}>
                {h} {t('forecast.days')}
              </option>
            ))}
          </select>
        </label>
        <div className="usage-range-note">
          {dataThrough > 0
            ? t('common.dataThrough', { time: new Date(dataThrough * 1000).toLocaleString() })
            : '—'}
        </div>
      </div>

      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : history.length === 0 ? (
        <div className="empty-state" data-testid="forecast-empty">
          {t('forecast.empty')}
          <div className="muted">{t('forecast.emptyHint')}</div>
        </div>
      ) : (
        <>
          <div className="usage-kpi-grid" data-testid="forecast-cards">
            <div className="usage-kpi" data-testid="forecast-cost">
              <div className="usage-kpi-label">{t('forecast.forecastCost')}</div>
              <div className="usage-kpi-value">{formatMoney(projectedCostCents)}</div>
              <div className="usage-kpi-note">{t('forecast.nextDays', { days: horizonDays })}</div>
            </div>
            <div className="usage-kpi" data-testid="forecast-tokens">
              <div className="usage-kpi-label">{t('forecast.forecastTokens')}</div>
              <div className="usage-kpi-value">{projectedTokens.toLocaleString()}</div>
              <div className="usage-kpi-note">{t('forecast.nextDays', { days: horizonDays })}</div>
            </div>
            <div className="usage-kpi usage-kpi-accent" data-testid="forecast-avg-daily">
              <div className="usage-kpi-label">{t('forecast.avgDailyCost')}</div>
              <div className="usage-kpi-value">{formatMicros(avgDailyCost * 10000)}</div>
              <div className="usage-kpi-note">{t('forecast.avgDailyCostNote')}</div>
            </div>
            <div className="usage-kpi" data-testid="forecast-confidence">
              <div className="usage-kpi-label">{t('forecast.confidence')}</div>
              <div className="usage-kpi-value">± {formatMoney(confidenceCents)}</div>
              <div className="usage-kpi-note">{t('forecast.confidenceNote')}</div>
            </div>
          </div>

          <section className="panel usage-trend-panel">
            <div className="usage-panel-head">
              <div>
                <h3>{t('forecast.chartTitle')}</h3>
                <div className="usage-panel-hint">{t('forecast.chartHint')}</div>
              </div>
              <div className="metric-switcher">
                <button
                  type="button"
                  className={metric === 'tokens' ? '' : ''}
                  data-testid="forecast-metric-tokens"
                  onClick={() => setMetric('tokens')}
                >
                  {t('forecast.tokens')}
                </button>
                <button
                  type="button"
                  className={metric === 'cost' ? '' : ''}
                  data-testid="forecast-metric-cost"
                  onClick={() => setMetric('cost')}
                >
                  {t('forecast.cost')}
                </button>
              </div>
            </div>
            <ForecastChart history={history} forecast={forecast} metric={metric} />
          </section>
        </>
      )}
    </div>
  );
}
