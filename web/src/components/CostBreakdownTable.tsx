// CostBreakdownTable renders the cost dimension breakdown (feature #29,
// AD5): the dimension values with cost, tokens, requests, average cost per
// request and a cost-share bar. Derived figures are computed client-side.

import type { CostBreakdownRow } from '../api';
import { useI18n } from '../i18n';
import { formatMicros } from '../display';

function avgCostPerRequest(row: CostBreakdownRow): string {
  const requests = parseInt(row.requestCount || '0', 10);
  if (requests <= 0) return '—';
  const micros = parseInt(row.totalCostMicros || '0', 10);
  return formatMicros(Math.round(micros / requests));
}

export default function CostBreakdownTable({
  rows,
  onSelect,
}: {
  rows: CostBreakdownRow[];
  onSelect?: (value: string) => void;
}) {
  const { t } = useI18n();
  if (rows.length === 0) {
    return <div className="empty-state">{t('cost.empty')}</div>;
  }
  return (
    <div className="table-scroll">
      <table className="table usage-breakdown-table" data-testid="cost-breakdown">
        <colgroup>
          <col style={{ width: '4%' }} />
          <col style={{ width: '26%' }} />
          <col style={{ width: '14%' }} />
          <col style={{ width: '14%' }} />
          <col style={{ width: '12%' }} />
          <col style={{ width: '14%' }} />
          <col style={{ width: '16%' }} />
        </colgroup>
        <thead>
          <tr>
            <th>#</th>
            <th>{t('cost.colDimensionValue')}</th>
            <th className="num">{t('cost.colCost')}</th>
            <th className="num">{t('cost.colTokens')}</th>
            <th className="num">{t('usage.colRequests')}</th>
            <th className="num">{t('usage.colAvgCost')}</th>
            <th>{t('usage.colShare')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => {
            const share = parseInt(r.sharePct || '0', 10);
            const requests = parseInt(r.requestCount || '0', 10);
            return (
              <tr
                key={r.dimensionValue}
                className="row-link"
                data-testid={`cost-breakdown-row-${r.dimensionValue}`}
                onClick={() => onSelect?.(r.dimensionValue)}
              >
                <td className="muted">{i + 1}</td>
                <td>
                  <button
                    className="link cell-main"
                    data-testid={`cost-breakdown-link-${r.dimensionValue}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onSelect?.(r.dimensionValue);
                    }}
                  >
                    {r.dimensionName || r.dimensionValue}
                  </button>
                </td>
                <td className="num mono">{formatMicros(r.totalCostMicros)}</td>
                <td className="num mono">{parseInt(r.totalTokens || '0', 10).toLocaleString()}</td>
                <td className="num mono">{requests.toLocaleString()}</td>
                <td className="num mono">{avgCostPerRequest(r)}</td>
                <td>
                  <div className="usage-share-cell">
                    <span className="usage-share-track" aria-hidden="true">
                      <span
                        className="usage-share-fill"
                        style={{ width: `${Math.max(2, Math.min(100, share))}%` }}
                      />
                    </span>
                    <span className="usage-share-pct">{share}%</span>
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
