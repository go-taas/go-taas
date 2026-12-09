// ForecastChart renders the usage & cost forecast as an inline-SVG chart
// (feature #36, AD7): a historical line, a forecast line, and a shaded
// confidence band, with a metric switcher (Tokens / Cost). No charting
// dependency — a small, testable SVG component.

import { useMemo } from 'react';
import { useI18n } from '../i18n';

export type ForecastMetric = 'tokens' | 'cost';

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

function metricValue(tokens: string, cost: string, metric: ForecastMetric): number {
  return metric === 'tokens' ? parseInt(tokens || '0', 10) : parseInt(cost || '0', 10) / 100;
}

export default function ForecastChart({
  history,
  forecast,
  metric,
}: {
  history: ForecastBucket[];
  forecast: ForecastPoint[];
  metric: ForecastMetric;
}) {
  const { t } = useI18n();
  const { width, height, histPoints, forePoints, band } = useMemo(() => {
    const W = 720;
    const H = 220;
    const pad = 16;

    const histVals = history.map((h) => metricValue(h.totalTokens, h.totalCostCents, metric));
    const foreVals = forecast.map((f) => metricValue(f.totalTokens, f.totalCostCents, metric));
    const lowerVals = forecast.map((f) =>
      metric === 'tokens' ? parseInt(f.lowerTokens || '0', 10) : parseInt(f.lowerCostCents || '0', 10) / 100,
    );
    const upperVals = forecast.map((f) =>
      metric === 'tokens' ? parseInt(f.upperTokens || '0', 10) : parseInt(f.upperCostCents || '0', 10) / 100,
    );

    let maxValue = 0;
    for (const v of [...histVals, ...upperVals]) {
      if (v > maxValue) maxValue = v;
    }
    if (maxValue === 0) maxValue = 1;

    const allBuckets = [...history.map((h) => parseInt(h.bucket, 10)), ...forecast.map((f) => parseInt(f.bucket, 10))];
    const minB = allBuckets.length > 0 ? Math.min(...allBuckets) : 0;
    const maxB = allBuckets.length > 0 ? Math.max(...allBuckets) : 1;
    const span = maxB - minB || 1;

    const xFor = (b: number) => pad + ((b - minB) / span) * (W - pad * 2);
    const yFor = (v: number) => H - pad - (v / maxValue) * (H - pad * 2);

    const histPoints = history.map((h, i) => ({
      x: xFor(parseInt(h.bucket, 10)),
      y: yFor(histVals[i]),
    }));
    const forePoints = forecast.map((f, i) => ({
      x: xFor(parseInt(f.bucket, 10)),
      y: yFor(foreVals[i]),
    }));
    const band = forecast.map((f, i) => ({
      x: xFor(parseInt(f.bucket, 10)),
      yUpper: yFor(upperVals[i]),
      yLower: yFor(lowerVals[i]),
    }));

    return { width: W, height: H, histPoints, forePoints, band };
  }, [history, forecast, metric]);

  if (history.length === 0) {
    return <div className="empty-state">{t('forecast.empty')}</div>;
  }

  const histLine = histPoints.map((p, i) => `${i === 0 ? 'M' : 'L'}${p.x},${p.y}`).join(' ');
  const foreLine = forePoints.map((p, i) => `${i === 0 ? 'M' : 'L'}${p.x},${p.y}`).join(' ');
  const bandPath =
    band.length > 0
      ? `M${band[0].x},${band[0].yUpper} ` +
        band.map((p, i) => (i === 0 ? '' : `L${p.x},${p.yUpper}`)).join(' ') +
        ' ' +
        band
          .slice()
          .reverse()
          .map((p) => `L${p.x},${p.yLower}`)
          .join(' ') +
        ' Z'
      : '';

  return (
    <div className="forecast-chart" data-testid="forecast-chart">
      <div className="forecast-legend">
        <span className="forecast-legend-item history">
          <span className="forecast-legend-swatch" /> {t('forecast.history')}
        </span>
        <span className="forecast-legend-item projection">
          <span className="forecast-legend-swatch" /> {t('forecast.projection')}
        </span>
        <span className="forecast-legend-item band">
          <span className="forecast-legend-swatch" /> {t('forecast.band')}
        </span>
      </div>
      <svg
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        aria-label={t('forecast.chartAria')}
      >
        <defs>
          <linearGradient id="forecast-band-fill" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--primary)" stopOpacity="0.18" />
            <stop offset="100%" stopColor="var(--primary)" stopOpacity="0.04" />
          </linearGradient>
        </defs>
        {[0.25, 0.5, 0.75].map((ratio) => (
          <line
            key={ratio}
            x1={8}
            x2={width - 8}
            y1={height - 16 - ratio * (height - 32)}
            y2={height - 16 - ratio * (height - 32)}
            stroke="currentColor"
            strokeOpacity="0.08"
            strokeDasharray="4 6"
          />
        ))}
        {bandPath && <path d={bandPath} fill="url(#forecast-band-fill)" data-testid="forecast-band" />}
        {histLine && (
          <path
            d={histLine}
            fill="none"
            stroke="var(--primary)"
            strokeWidth="2.2"
            strokeLinejoin="round"
            strokeLinecap="round"
            data-testid="forecast-history-line"
          />
        )}
        {foreLine && (
          <path
            d={foreLine}
            fill="none"
            stroke="var(--warn)"
            strokeWidth="2.2"
            strokeDasharray="5 4"
            strokeLinejoin="round"
            strokeLinecap="round"
            data-testid="forecast-line"
          />
        )}
        {histPoints.map((p, i) => (
          <circle key={`h-${i}`} cx={p.x} cy={p.y} r="2.4" fill="var(--primary)">
            <title>{history[i]?.bucket ? new Date(parseInt(history[i].bucket, 10) * 1000).toLocaleDateString() : ''}</title>
          </circle>
        ))}
        {forePoints.map((p, i) => (
          <circle key={`f-${i}`} cx={p.x} cy={p.y} r="2.4" fill="var(--warn)">
            <title>{forecast[i]?.bucket ? new Date(parseInt(forecast[i].bucket, 10) * 1000).toLocaleDateString() : ''}</title>
          </circle>
        ))}
      </svg>
    </div>
  );
}