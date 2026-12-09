// Admin Provider Detail page (feature #48): one provider's configuration,
// the five-state connectivity panel with the on-demand test, and the
// upstream-model table with add/edit/remove and publish/unpublish.
// Admin-surface only — it calls ONLY /api/v1/admin/providers/*. Implements
// docs/design/external-model-providers.md §5.4.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useI18n } from '../i18n';
import { useOrg } from '../org';
import { formatTime } from '../api';
import { BackLink, Dialog, ErrorBanner, Pagination, RowActionsMenu, Toast, usePolling } from '../components';
import { useParams } from '../router';
import {
  isNonHTTPS,
  probeBadgeClass,
  probeLabelKey,
  type ProbeResult,
  type Provider,
} from './ProvidersPage';

interface ResponseEnvelope {
  code: number;
  message: string;
}

interface ProviderModel {
  modelId: string;
  upstreamModelId: string;
  displayName: string;
  contextWindow: string;
  enabled: boolean;
  published: boolean;
  catalogModelId: string;
  catalogModelName: string;
  createdAt: string;
  updatedAt: string;
  inputPricePerMillion: number;
  outputPricePerMillion: number;
  cachedPricePerMillion: number;
  currency: string;
}

interface GetProviderResponse {
  response: ResponseEnvelope;
  provider?: Provider;
}

interface ModelListResponse {
  response: ResponseEnvelope;
  models?: ProviderModel[];
  pageMeta?: { total: string };
}

const PAGE_SIZE = 20;
const POLL_MS = 30_000;

const emptyModelForm = {
  upstreamModelId: '',
  displayName: '',
  contextWindow: '0',
  enabled: true,
  inputPrice: '0',
  outputPrice: '0',
  cachedPrice: '0',
  currency: '',
};

export default function ProviderDetailPage() {
  const { t } = useI18n();
  const api = useApi();
  const { orgId } = useOrg();
  const params = useParams();
  const providerId = params.providerId || '';

  const [provider, setProvider] = useState<Provider | null>(null);
  const [models, setModels] = useState<ProviderModel[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [search, setSearch] = useState('');
  const [enabledFilter, setEnabledFilter] = useState('');
  const [publishedFilter, setPublishedFilter] = useState('');

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notFound, setNotFound] = useState(false);
  const [stale, setStale] = useState(false);
  const [permissionDenied, setPermissionDenied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [toast, setToast] = useState('');
  const [actionError, setActionError] = useState('');

  // Add/edit model dialog.
  const [modelDialogOpen, setModelDialogOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<ProviderModel | null>(null);
  const [modelForm, setModelForm] = useState({ ...emptyModelForm });
  const [modelFormError, setModelFormError] = useState('');

  // Publish dialog.
  const [publishTarget, setPublishTarget] = useState<ProviderModel | null>(null);
  const [publishName, setPublishName] = useState('');
  const [publishError, setPublishError] = useState('');

  // Unpublish confirmation.
  const [unpublishTarget, setUnpublishTarget] = useState<ProviderModel | null>(null);

  const load = useCallback(
    async (showLoading: boolean) => {
      if (!providerId) return;
      if (showLoading) setLoading(true);
      setError('');
      try {
        const data = await api.get<GetProviderResponse>(
          `/api/v1/admin/providers/${encodeURIComponent(providerId)}`,
          orgId,
        );
        setProvider(data.provider || null);
        setNotFound(false);
      } catch (e) {
        const code = (e as { code?: number } | undefined)?.code;
        if (code === 13001) {
          setNotFound(true);
          setLoading(false);
          return;
        }
        if (code === 10036) {
          setPermissionDenied(true);
          setLoading(false);
          return;
        }
        setError(e instanceof Error ? e.message : t('providerdetail.loadFailed'));
        if (provider) setStale(true);
      } finally {
        setLoading(false);
      }
    },
    [api, orgId, providerId, provider],
  );

  const loadModels = useCallback(async () => {
    if (!providerId) return;
    try {
      const query = new URLSearchParams({
        'page.offset': String(offset),
        'page.limit': String(PAGE_SIZE),
      });
      if (search) query.set('upstreamModelId', search);
      if (enabledFilter) query.set('enabled', enabledFilter);
      if (publishedFilter) query.set('published', publishedFilter);
      const data = await api.get<ModelListResponse>(
        `/api/v1/admin/providers/${encodeURIComponent(providerId)}/models?${query.toString()}`,
        orgId,
      );
      setModels(data.models || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t('providerdetail.loadModelsFailed'));
    }
  }, [api, orgId, providerId, offset, search, enabledFilter, publishedFilter]);

  useEffect(() => {
    void load(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [providerId]);

  useEffect(() => {
    void loadModels();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [providerId, offset, search, enabledFilter, publishedFilter]);

  usePolling(() => void load(false), POLL_MS, !loading);

  const runTest = async () => {
    if (!provider) return;
    setBusy(true);
    setActionError('');
    try {
      const data = await api.post<{ probe?: ProbeResult }>(
        `/api/v1/admin/providers/${encodeURIComponent(provider.providerId)}:test`,
        orgId,
        {},
      );
      setProvider({ ...provider, lastProbe: data.probe });
      setToast(t('providerdetail.testOk'));
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t('providerdetail.testFailed'));
    } finally {
      setBusy(false);
    }
  };

  const openAddModel = () => {
    setEditingModel(null);
    setModelForm({ ...emptyModelForm });
    setModelFormError('');
    setModelDialogOpen(true);
  };

  const openEditModel = (m: ProviderModel) => {
    setEditingModel(m);
    setModelForm({
      upstreamModelId: m.upstreamModelId,
      displayName: m.displayName,
      contextWindow: m.contextWindow || '0',
      enabled: m.enabled,
      inputPrice: m.inputPricePerMillion ? String(m.inputPricePerMillion) : '0',
      outputPrice: m.outputPricePerMillion ? String(m.outputPricePerMillion) : '0',
      cachedPrice: m.cachedPricePerMillion ? String(m.cachedPricePerMillion) : '0',
      currency: m.currency || '',
    });
    setModelFormError('');
    setModelDialogOpen(true);
  };

  const submitModel = async () => {
    const upstream = modelForm.upstreamModelId.trim();
    if (!editingModel && (upstream === '' || upstream.length > 128)) {
      setModelFormError(t('providerdetail.errUpstreamId'));
      return;
    }
    const window = Number(modelForm.contextWindow);
    if (!Number.isInteger(window) || window < 0 || window > 10_000_000) {
      setModelFormError(t('providerdetail.errContextWindow'));
      return;
    }
    const priceFields = [
      { key: 'inputPrice', value: modelForm.inputPrice, label: t('providers.priceInput') },
      { key: 'outputPrice', value: modelForm.outputPrice, label: t('providers.priceOutput') },
      { key: 'cachedPrice', value: modelForm.cachedPrice, label: t('providers.priceCached') },
    ];
    const prices: Record<string, number> = {};
    for (const field of priceFields) {
      const parsed = Number(field.value === '' ? 0 : field.value);
      if (!Number.isFinite(parsed) || parsed < 0) {
        setModelFormError(t('providers.errPrice', { field: field.label }));
        return;
      }
      prices[field.key] = parsed;
    }
    const currency = modelForm.currency.trim();
    if (currency.length > 8) {
      setModelFormError(t('providers.errCurrency'));
      return;
    }
    const priceBody = {
      inputPricePerMillion: prices.inputPrice,
      outputPricePerMillion: prices.outputPrice,
      cachedPricePerMillion: prices.cachedPrice,
      currency,
    };
    try {
      if (editingModel) {
        await api.patch(
          `/api/v1/admin/providers/${encodeURIComponent(providerId)}/models/${encodeURIComponent(editingModel.modelId)}`,
          orgId,
          { displayName: modelForm.displayName.trim(), contextWindow: window, enabled: modelForm.enabled, ...priceBody },
        );
        setToast(t('providerdetail.modelUpdated'));
      } else {
        await api.post(`/api/v1/admin/providers/${encodeURIComponent(providerId)}/models`, orgId, {
          upstreamModelId: upstream,
          displayName: modelForm.displayName.trim(),
          contextWindow: window,
          enabled: modelForm.enabled,
          ...priceBody,
        });
        setToast(t('providerdetail.modelAdded'));
      }
      setModelDialogOpen(false);
      setActionError('');
      await loadModels();
    } catch (e) {
      const code = (e as { code?: number } | undefined)?.code;
      if (code === 13009) setModelFormError(t('providerdetail.errAlreadyCurated'));
      else if (code === 13010) setModelFormError(t('providerdetail.errUpstreamIdInvalid'));
      else setModelFormError(e instanceof Error ? e.message : t('providerdetail.saveModelFailed'));
    }
  };

  const removeModel = async (m: ProviderModel) => {
    try {
      await api.del(
        `/api/v1/admin/providers/${encodeURIComponent(providerId)}/models/${encodeURIComponent(m.modelId)}`,
        orgId,
      );
      setToast(t('providerdetail.modelRemoved'));
      setActionError('');
      await loadModels();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t('providerdetail.removeModelFailed'));
    }
  };

  const openPublish = (m: ProviderModel) => {
    setPublishTarget(m);
    setPublishName(m.displayName || m.upstreamModelId);
    setPublishError('');
  };

  const submitPublish = async () => {
    if (!publishTarget) return;
    try {
      await api.post(
        `/api/v1/admin/providers/${encodeURIComponent(providerId)}/models/${encodeURIComponent(publishTarget.modelId)}:publish`,
        orgId,
        { tenantFacingName: publishName.trim() },
      );
      setToast(t('providerdetail.publishedToast'));
      setActionError('');
      setPublishTarget(null);
      await loadModels();
      await load(false);
    } catch (e) {
      const code = (e as { code?: number } | undefined)?.code;
      if (code === 13014) setPublishError(`A model with this name already exists. Try "${publishName.trim()}-provider".`);
      else if (code === 13010) setPublishError(t('providerdetail.errTenantName'));
      else setPublishError(e instanceof Error ? e.message : t('providerdetail.publishFailed'));
    }
  };

  const submitUnpublish = async () => {
    if (!unpublishTarget) return;
    try {
      await api.post(
        `/api/v1/admin/providers/${encodeURIComponent(providerId)}/models/${encodeURIComponent(unpublishTarget.modelId)}:unpublish`,
        orgId,
        {},
      );
      setToast(t('providerdetail.unpublishedToast'));
      setActionError('');
      setUnpublishTarget(null);
      await loadModels();
      await load(false);
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t('providerdetail.unpublishFailed'));
      setUnpublishTarget(null);
    }
  };

  if (permissionDenied) {
    return (
      <div data-testid="provider-permission-denied">
        <ErrorBanner message={t('providers.forbidden')} />
        <a href="/admin" className="link" data-testid="provider-back-admin">
          Back to admin
        </a>
      </div>
    );
  }
  if (notFound) {
    return <ErrorBanner message={t('providerdetail.notFound')} />;
  }

  const status = provider?.lastProbe?.status || 'unknown';

  return (
    <div data-testid="provider-detail">
      <BackLink to="/admin/providers" label={t('providers.backToProviders')} />
      <div className="page-header">
        <div>
          <h1 data-testid="provider-detail-name">{provider?.name || '…'}</h1>
          <div className="subtitle">
            {provider && <span className="badge steady">{provider.type}</span>}{' '}
            {provider && (
              <span className={provider.enabled ? 'badge running' : 'badge terminated'}>
                {provider.enabled ? t('common.enabled') : t('common.disabled')}
              </span>
            )}
          </div>
        </div>
        <div className="toolbar">
          <button className="primary" data-testid="provider-test-now" disabled={busy} onClick={() => void runTest()}>
            {t('providers.testConnection')}
          </button>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      {actionError && (
        <div data-testid="provider-action-error">
          <ErrorBanner message={actionError} />
        </div>
      )}
      <Toast message={toast} onDismiss={() => setToast('')} testId="provider-toast" />
      {stale && <div className="warning-banner" data-testid="provider-stale-banner">{t('providers.stale')}</div>}

      {loading ? (
        <div className="skeleton" data-testid="provider-detail-loading">
          Loading…
        </div>
      ) : (
        provider && (
          <>
            <div className="provider-summary-row">
              <section className="panel provider-card" data-testid="provider-detail-overview">
                <div className="provider-card-head">
                  <h3>{t('providerdetail.connection')}</h3>
                  {isNonHTTPS(provider.baseUrl) && (
                    <span className="badge failed" data-testid="provider-detail-nonhttps-chip">
                      {t('providers.nonHttps')}
                    </span>
                  )}
                </div>
                <div className="detail-grid">
                  <div className="detail-item provider-url-item">
                    <div className="label">{t('providers.colBaseUrl')}</div>
                    <div className="value mono provider-url-value" data-testid="provider-detail-base-url">
                      {provider.baseUrl}
                    </div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('providers.fieldTimeoutShort')}</div>
                    <div className="value">{provider.requestTimeoutSeconds} s</div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('providers.fieldApiKey')}</div>
                    <div className="value mono" data-testid="provider-detail-key-hint">
                      {provider.apiKeyHint}
                    </div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('providers.fieldHeaders')}</div>
                    <div className="value" data-testid="provider-detail-headers">
                      {(provider.extraHeaderNames || []).join(', ') || '—'}
                    </div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('common.created')}</div>
                    <div className="value">{formatTime(provider.createdAt)}</div>
                  </div>
                  <div className="detail-item">
                    <div className="label">{t('common.updated')}</div>
                    <div className="value">{formatTime(provider.updatedAt)}</div>
                  </div>
                </div>
              </section>

              <section
                className={`panel provider-card provider-status-card status-${status}`}
                data-testid="provider-test-panel"
              >
                <div className="provider-card-head">
                  <h3>{t('providers.colStatus')}</h3>
                  <span className={probeBadgeClass(status)} data-testid="provider-test-status">
                    {t(probeLabelKey(status))}
                  </span>
                </div>
                <div className="provider-status-metrics">
                  <div className="provider-metric">
                    <div className="label">{t('providers.latency')}</div>
                    <div className="value">{provider.lastProbe?.latencyMs ?? '—'} ms</div>
                  </div>
                  <div className="provider-metric">
                    <div className="label">{t('providers.httpStatus')}</div>
                    <div className="value">
                      {provider.lastProbe?.httpStatus ? provider.lastProbe.httpStatus : '—'}
                    </div>
                  </div>
                  <div className="provider-metric">
                    <div className="label">{t('providers.checkedAt')}</div>
                    <div className="value">
                      {provider.lastProbe?.checkedAt ? formatTime(provider.lastProbe.checkedAt) : '—'}
                    </div>
                  </div>
                </div>
                <div className="provider-status-message" data-testid="provider-test-message">
                  {provider.lastProbe?.message || '—'}
                </div>
                <div className="muted small">{t('providers.autoChecked')}</div>
                {status === 'unauthorized' && (
                  <div className="warning-banner" data-testid="provider-test-unauthorized-notice">
                    The endpoint is reachable but the credentials were rejected. Fix or rotate the API key, then test
                    again.
                  </div>
                )}
                {status === 'unreachable' && (
                  <div className="warning-banner" data-testid="provider-test-unreachable-notice">
                    The endpoint could not be reached (network or DNS failure).
                  </div>
                )}
              </section>
            </div>

            <div className="panel provider-models-panel" data-testid="provider-model-table">
              <div className="page-header">
                <div className="subtitle">{t('providers.upstreamModels')}</div>
                <button className="primary" data-testid="provider-model-add" onClick={openAddModel}>
                  Add model
                </button>
              </div>
              <div className="toolbar">
                <input
                  aria-label={t('providers.searchUpstreamAria')}
                  value={search}
                  placeholder={t('providers.searchUpstream')}
                  onChange={(e) => {
                    setOffset(0);
                    setSearch(e.target.value);
                  }}
                />
                <select
                  aria-label={t('providers.enabledFilterAria')}
                  value={enabledFilter}
                  onChange={(e) => {
                    setOffset(0);
                    setEnabledFilter(e.target.value);
                  }}
                >
                  <option value="">{t('common.all')}</option>
                  <option value="true">{t('common.enabled')}</option>
                  <option value="false">{t('common.disabled')}</option>
                </select>
                <select
                  aria-label={t('providers.publishedFilterAria')}
                  value={publishedFilter}
                  onChange={(e) => {
                    setOffset(0);
                    setPublishedFilter(e.target.value);
                  }}
                >
                  <option value="">{t('common.all')}</option>
                  <option value="true">{t('providers.published')}</option>
                  <option value="false">{t('providers.unpublished')}</option>
                </select>
              </div>
              {models.length === 0 ? (
                <div className="empty" data-testid="provider-model-empty">
                  No upstream models curated yet. Add the model ids this provider exposes.
                </div>
              ) : (
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t('providers.colUpstreamId')}</th>
                      <th>{t('providers.colDisplayName')}</th>
                      <th>{t('providers.colContextWindow')}</th>
                      <th>{t('providers.colPrice')}</th>
                      <th>{t('providers.colEnabled')}</th>
                      <th>{t('providers.colPublished')}</th>
                      <th>{t('common.updated')}</th>
                      <th className="col-actions">{t('common.actions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {models.map((m) => (
                      <tr key={m.modelId} data-testid={`provider-model-row-${m.modelId}`}>
                        <td className="mono">{m.upstreamModelId}</td>
                        <td>{m.displayName || '—'}</td>
                        <td>{m.contextWindow && m.contextWindow !== '0' ? m.contextWindow : '—'}</td>
                        <td className="mono" data-testid={`provider-model-price-${m.modelId}`}>
                          {m.inputPricePerMillion > 0 || m.outputPricePerMillion > 0 ? (
                            <span title={t('providers.priceTooltip')}>
                              {m.inputPricePerMillion} / {m.outputPricePerMillion} {m.currency || ''}
                              {m.cachedPricePerMillion > 0 ? ` · cache ${m.cachedPricePerMillion}` : ''}
                            </span>
                          ) : (
                            <span className="muted">{t('providers.unpriced')}</span>
                          )}
                        </td>
                        <td>
                          <span className={m.enabled ? 'badge running' : 'badge terminated'}>
                            {m.enabled ? t('common.enabled') : t('common.disabled')}
                          </span>
                        </td>
                        <td>
                          {m.published ? (
                            <a
                              className="link"
                              href={`/admin/models/${m.catalogModelId}`}
                              data-testid={`provider-model-catalog-${m.modelId}`}
                            >
                              {m.catalogModelName || m.catalogModelId}
                            </a>
                          ) : (
                            <span className="badge terminated">{t('providers.unpublished')}</span>
                          )}
                        </td>
                        <td>{formatTime(m.updatedAt)}</td>
                        <td className="actions">
                          <RowActionsMenu
                            label={t('common.actionsFor', { name: m.displayName || m.modelId })}
                            testId={`provider-model-actions-${m.modelId}`}
                            actions={[
                              {
                                key: `provider-model-edit-${m.modelId}`,
                                label: t('common.edit'),
                                onClick: () => openEditModel(m),
                              },
                              m.published
                                ? {
                                    key: `provider-model-unpublish-${m.modelId}`,
                                    label: t('providers.unpublish'),
                                    group: 'publish',
                                    onClick: () => setUnpublishTarget(m),
                                  }
                                : {
                                    key: `provider-model-publish-${m.modelId}`,
                                    label: t('providers.publish'),
                                    group: 'publish',
                                    disabled: !m.enabled,
                                    title: !m.enabled ? t('providers.enableBeforePublish') : undefined,
                                    onClick: () => openPublish(m),
                                  },
                              {
                                key: `provider-model-remove-${m.modelId}`,
                                label: t('common.remove'),
                                group: 'lifecycle',
                                danger: true,
                                disabled: m.published,
                                title: m.published ? t('providers.unpublishBeforeRemove') : undefined,
                                onClick: () => void removeModel(m),
                              },
                            ]}
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              <Pagination offset={offset} limit={PAGE_SIZE} total={total} onPageChange={setOffset} />
            </div>
          </>
        )
      )}

      {modelDialogOpen && (
        <Dialog
          title={editingModel ? t('providerdetail.editTitle') : t('providerdetail.addTitle')}
          onClose={() => setModelDialogOpen(false)}
          testId="provider-model-dialog"
        >
          {modelFormError && <ErrorBanner message={modelFormError} />}
          <label className="field">
            <span>{t('providers.upstreamModelId')}</span>
            <input
              data-testid="provider-model-form-upstream"
              value={modelForm.upstreamModelId}
              disabled={!!editingModel}
              onChange={(e) => setModelForm({ ...modelForm, upstreamModelId: e.target.value })}
            />
          </label>
          <label className="field">
            <span>{t('providers.displayName')}</span>
            <input
              data-testid="provider-model-form-display"
              value={modelForm.displayName}
              onChange={(e) => setModelForm({ ...modelForm, displayName: e.target.value })}
            />
          </label>
          <label className="field">
            <span>{t('providers.contextWindow')}</span>
            <input
              data-testid="provider-model-form-window"
              value={modelForm.contextWindow}
              onChange={(e) => setModelForm({ ...modelForm, contextWindow: e.target.value })}
            />
          </label>
          <div className="form-grid">
            <label className="field">
              <span>{t('providers.priceInput')}</span>
              <input
                type="number"
                min="0"
                step="0.001"
                data-testid="provider-model-form-input-price"
                value={modelForm.inputPrice}
                onChange={(e) => setModelForm({ ...modelForm, inputPrice: e.target.value })}
              />
            </label>
            <label className="field">
              <span>{t('providers.priceOutput')}</span>
              <input
                type="number"
                min="0"
                step="0.001"
                data-testid="provider-model-form-output-price"
                value={modelForm.outputPrice}
                onChange={(e) => setModelForm({ ...modelForm, outputPrice: e.target.value })}
              />
            </label>
            <label className="field">
              <span>{t('providers.priceCached')}</span>
              <input
                type="number"
                min="0"
                step="0.001"
                data-testid="provider-model-form-cached-price"
                value={modelForm.cachedPrice}
                onChange={(e) => setModelForm({ ...modelForm, cachedPrice: e.target.value })}
              />
            </label>
            <label className="field">
              <span>{t('providers.priceCurrency')}</span>
              <input
                data-testid="provider-model-form-currency"
                placeholder={t('providers.priceCurrencyPlaceholder')}
                value={modelForm.currency}
                onChange={(e) => setModelForm({ ...modelForm, currency: e.target.value })}
              />
            </label>
          </div>
          <p className="muted small">{t('providerdetail.priceHint')}</p>
          <label className="field">
            <span>{t('providers.fieldEnabled')}</span>
            <input
              type="checkbox"
              data-testid="provider-model-form-enabled"
              checked={modelForm.enabled}
              onChange={(e) => setModelForm({ ...modelForm, enabled: e.target.checked })}
            />
          </label>
          <div className="dialog-actions">
            <button className="secondary" data-testid="provider-model-form-cancel" onClick={() => setModelDialogOpen(false)}>
              {t('common.cancel')}
            </button>
            <button className="primary" data-testid="provider-model-form-submit" onClick={() => void submitModel()}>
              {t('providers.saveModel')}
            </button>
          </div>
        </Dialog>
      )}

      {publishTarget && (
        <Dialog title={t('providers.publishTitle')} onClose={() => setPublishTarget(null)} testId="provider-publish-dialog">
          {publishError && <ErrorBanner message={publishError} />}
          <p className="subtitle">
            {t('providers.publishBody')}
          </p>
          <label className="field">
            <span>{t('providers.tenantName')}</span>
            <input
              data-testid="provider-publish-name"
              value={publishName}
              onChange={(e) => setPublishName(e.target.value)}
            />
          </label>
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setPublishTarget(null)}>
              {t('common.cancel')}
            </button>
            <button className="primary" data-testid="provider-publish-confirm" onClick={() => void submitPublish()}>
              {t('providers.publish')}
            </button>
          </div>
        </Dialog>
      )}

      {unpublishTarget && (
        <Dialog title={t('providers.unpublishTitle')} onClose={() => setUnpublishTarget(null)} testId="provider-unpublish-dialog">
          <p>
            {t('providers.unpublishBodyA')} <strong>{unpublishTarget.displayName || unpublishTarget.upstreamModelId}</strong>{t('providers.unpublishBodyB')}
          </p>
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setUnpublishTarget(null)}>
              {t('common.cancel')}
            </button>
            <button className="danger" data-testid="provider-unpublish-confirm" onClick={() => void submitUnpublish()}>
              {t('providers.unpublish')}
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
