// SummaryCards renders the optimization overview KPI tiles: total estimated
// monthly saving, active recommendations with per-rule workload, dismissed
// count, and the last refresh time.

import { useI18n } from '../../i18n';
import { formatTime } from '../../api';
import type { OptimizationOverview } from '../../api';
import { formatMajor } from '../../display';

export default function SummaryCards({ overview }: { overview: OptimizationOverview | null }) {
  const { t } = useI18n();
  const total = overview?.totalEstimatedMonthlySaving || '0.00';
  const active = overview?.activeCount || '0';
  const dismissed = overview?.dismissedCount || '0';
  const lastRefresh = overview?.lastRefreshAt || '0';
  const byRule = overview?.countByRule || [];

  return (
    <div className="usage-kpi-grid" data-testid="optimization-summary-cards">
      <div className="usage-kpi usage-kpi-accent" data-testid="optimization-total-saving">
        <div className="usage-kpi-label">{t('optimization.totalSaving')}</div>
        <div className="usage-kpi-value">{formatMajor(total)}</div>
        <div className="usage-kpi-note">{t('optimization.perMonth')}</div>
      </div>
      <div className="usage-kpi" data-testid="optimization-active-count">
        <div className="usage-kpi-label">{t('optimization.active')}</div>
        <div className="usage-kpi-value">{active}</div>
        <div className="usage-kpi-note">
          {byRule.length > 0
            ? byRule.map((rc) => `${t(`optimization.rule.${rc.rule}`)} × ${rc.count}`).join(' · ')
            : t('optimization.perMonth')}
        </div>
      </div>
      <div className="usage-kpi" data-testid="optimization-dismissed-count">
        <div className="usage-kpi-label">{t('optimization.dismissed')}</div>
        <div className="usage-kpi-value">{dismissed}</div>
        <div className="usage-kpi-note">{t('optimization.statusDismissed')}</div>
      </div>
      <div className="usage-kpi" data-testid="optimization-last-refresh">
        <div className="usage-kpi-label">{t('optimization.lastRefresh')}</div>
        <div className="usage-kpi-value usage-kpi-value-small">
          {parseInt(lastRefresh, 10) > 0 ? formatTime(lastRefresh) : '—'}
        </div>
        <div className="usage-kpi-note">{t('optimization.refreshHint')}</div>
      </div>
    </div>
  );
}
