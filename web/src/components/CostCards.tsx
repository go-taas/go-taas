// CostCards renders the cost analytics KPI tiles: total cost, total tokens,
// average cost per request and the top dimension's share. The wire carries
// integer cents/tokens; cost-per-request and share are derived client-side.

import type { CostAnalyticsCard } from '../api';
import { formatTime } from '../api';
import { formatMicros, formatMoney } from '../display';
import { useI18n } from '../i18n';

function avgCostPerRequest(card: CostAnalyticsCard): string {
  const requests = parseInt(card.requestCount || '0', 10);
  if (requests <= 0) return '—';
  const micros = parseInt(card.totalCostMicros || '0', 10);
  return formatMicros(Math.round(micros / requests));
}

export default function CostCards({
  cards,
  topSharePct,
  topDimensionName,
}: {
  cards: CostAnalyticsCard;
  /** Share of total cost held by the top dimension, derived from the breakdown. */
  topSharePct?: number;
  /** Readable name of the top dimension value (the wire carries its id). */
  topDimensionName?: string;
}) {
  const { t } = useI18n();
  const dataThrough = cards.dataThrough ? formatTime(cards.dataThrough) : '—';
  const requests = parseInt(cards.requestCount || '0', 10);
  const share = topSharePct ?? parseInt(cards.topDimensionSharePct || '0', 10);
  return (
    <div className="usage-kpi-grid" data-testid="cost-cards">
      <div className="usage-kpi" data-testid="cost-card-total-cost">
        <div className="usage-kpi-label">{t('costCards.totalCost')}</div>
        <div className="usage-kpi-value">{formatMoney(cards.totalCostCents)}</div>
        <div className="usage-kpi-note">{t('common.dataThrough', { time: dataThrough })}</div>
      </div>
      <div className="usage-kpi" data-testid="cost-card-tokens">
        <div className="usage-kpi-label">{t('costCards.totalTokens')}</div>
        <div className="usage-kpi-value">{parseInt(cards.totalTokens || '0', 10).toLocaleString()}</div>
        <div className="usage-kpi-note">
          {requests.toLocaleString()} {t('cost.requestsSuffix')}
        </div>
      </div>
      <div className="usage-kpi usage-kpi-accent" data-testid="cost-card-per-token">
        <div className="usage-kpi-label">{t('costCards.avgCostPerRequest')}</div>
        <div className="usage-kpi-value">{avgCostPerRequest(cards)}</div>
        <div className="usage-kpi-note">{t('costCards.avgCostPerRequestNote')}</div>
      </div>
      <div className="usage-kpi" data-testid="cost-card-top-dimension">
        <div className="usage-kpi-label">{t('costCards.topDimension')}</div>
        <div className="usage-kpi-value usage-kpi-value-small">
          {(topDimensionName || cards.topDimensionValue || '—').length > 22
            ? `${(topDimensionName || cards.topDimensionValue).slice(0, 22)}…`
            : topDimensionName || cards.topDimensionValue || '—'}
        </div>
        <div className="usage-kpi-note">
          {share > 0 ? t('costCards.share', { pct: share }) : t('common.dataThrough', { time: dataThrough })}
        </div>
      </div>
    </div>
  );
}
