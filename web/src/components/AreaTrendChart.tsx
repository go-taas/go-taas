// AreaTrendChart renders a compact area+line trend for the analytics pages:
// one point per time bucket, a gradient fill, dashed grid lines and a native
// SVG tooltip per point. It has no charting dependency, matching CostChart /
// ForecastChart, and is theme-aware through CSS variables.

import { useMemo } from 'react';

export interface AreaTrendPoint {
  /** Bucket start, unix seconds. */
  bucket: string;
  /** Plotted value. */
  value: number;
  /** Tooltip detail lines, e.g. "¥12.30 · 120 req". */
  detail?: string;
}

export default function AreaTrendChart({
  points,
  color = 'var(--primary)',
  height = 220,
  testId = 'area-trend-chart',
  emptyLabel,
  valueFormatter,
}: {
  points: AreaTrendPoint[];
  color?: string;
  height?: number;
  testId?: string;
  emptyLabel?: string;
  valueFormatter?: (value: number) => string;
}) {
  const { width, path, area, dots, label } = useMemo(() => {
    const W = 760;
    const H = height;
    const padX = 26;
    const padY = 16;
    const n = points.length;
    const max = n > 0 ? Math.max(...points.map((p) => p.value), 1) : 1;
    const x = (i: number) => padX + (n <= 1 ? 0 : (i / (n - 1)) * (W - padX * 2));
    const y = (v: number) => H - padY - (v / max) * (H - padY * 2);
    const dots = points.map((p, i) => ({
      x: x(i),
      y: y(p.value),
      bucket: p.bucket,
      detail: p.detail,
    }));
    const line = dots.map((p, i) => `${i === 0 ? 'M' : 'L'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
    const fill = dots.length > 0
      ? `${line} L${dots[dots.length - 1].x.toFixed(1)},${H - padY} L${dots[0].x.toFixed(1)},${H - padY} Z`
      : '';
    const label = valueFormatter ? valueFormatter(max) : max.toLocaleString();
    return { width: W, path: line, area: fill, dots, label };
  }, [points, height, valueFormatter]);

  if (points.length === 0) {
    return <div className="empty-state">{emptyLabel ?? '—'}</div>;
  }

  return (
    <div className="usage-trend" data-testid={testId}>
      <div className="usage-trend-scale">{label}</div>
      <svg viewBox={`0 0 ${width} ${height}`} width="100%" height={height} role="img" preserveAspectRatio="none">
        <defs>
          <linearGradient id="area-trend-fill" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity="0.26" />
            <stop offset="100%" stopColor={color} stopOpacity="0.02" />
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
        <path d={area} fill="url(#area-trend-fill)" />
        <path d={path} fill="none" stroke={color} strokeWidth="2.2" strokeLinejoin="round" strokeLinecap="round" />
        {dots.map((p) => (
          <g key={p.bucket}>
            <circle cx={p.x} cy={p.y} r="2.6" fill={color} />
            <circle cx={p.x} cy={p.y} r="9" fill="transparent">
              {p.detail && <title>{p.detail}</title>}
            </circle>
          </g>
        ))}
      </svg>
    </div>
  );
}
