// Engine parameter templates: named sets of inference-engine parameters plus
// the deployment context they apply to (engine, model, topology, accelerator).
// An operator saves a tuned combination once and the deploy form loads it
// instead of retyping a dozen flags.
//
// The whole fleet's engines are a platform concern, so this page is
// platform-admin only, and templates can be exported/imported as a JSON
// document to move a tuning between installations.

import { useCallback, useEffect, useState } from 'react';
import {
  api,
  ApiError,
  formatTime,
  type EngineParamTemplate,
  type ModelSummary,
  type PageMeta,
} from '../api';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { FieldLabel, FormLegend, FormSection, RequiredStatus } from '../components/FormField';
import { Dialog, ErrorBanner, Pagination, RowActionsMenu, Toast } from '../components';
import { engineParams } from '../components/engineParams';
import { EnvRow, EnvVarsEditor, envToRows, rowsToEnv } from '../components/EnvVarsEditor';
import { CPU_ACCELERATOR, useFleetAccelerators } from '../hooks/useFleetAccelerators';

interface ListResponse {
  response: { code: number; message: string };
  templates?: EngineParamTemplate[];
  pageMeta?: PageMeta;
}

const ENGINES = ['vllm', 'sglang'];
const TOPOLOGIES = ['', 'single', 'multinode', 'pd'];
const PAGE_SIZE = 20;

// argsToRows turns the stored flag map into editable rows. A valueless switch
// is stored as "flag:true"; it round-trips as the same string, so an operator
// never loses the distinction between "flag" and "flag=value".
function argsToRows(args?: Record<string, string>): Array<{ name: string; value: string }> {
  return Object.entries(args || {}).map(([name, value]) => ({ name, value }));
}

function rowsToArgs(rows: Array<{ name: string; value: string }>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const row of rows) {
    const name = row.name.trim();
    if (!name) continue;
    out[name] = row.value.trim();
  }
  return out;
}

export default function EngineTemplatesPage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [templates, setTemplates] = useState<EngineParamTemplate[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [models, setModels] = useState<ModelSummary[]>([]);
  const [search, setSearch] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [editTarget, setEditTarget] = useState<EngineParamTemplate | 'new' | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<EngineParamTemplate | null>(null);
  const [ioOpen, setIoOpen] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const params = new URLSearchParams({
        'page.offset': String(offset),
        'page.limit': String(PAGE_SIZE),
      });
      if (search.trim()) params.set('search', search.trim());
      const data = await api.get<ListResponse>(
        `/api/v1/admin/engine-param-templates?${params.toString()}`,
        orgId,
      );
      setTemplates(data.templates || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
      setError('');
    } catch (e) {
      setError(e instanceof Error ? e.message : t('engineTemplates.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [orgId, offset, search, t]);

  useEffect(() => {
    void load();
  }, [load]);

  // A new search is a new result set: start at its first page.
  useEffect(() => {
    setOffset(0);
  }, [search]);

  useEffect(() => {
    api
      .get<{ models?: ModelSummary[] }>('/api/v1/admin/models?page.limit=200', orgId)
      .then((data) => setModels((data.models || []).filter((m) => !m.external)))
      .catch(() => setModels([]));
  }, [orgId]);

  const remove = async () => {
    if (!deleteTarget) return;
    setNotice('');
    try {
      const name = deleteTarget.name;
      await api.del(`/api/v1/admin/engine-param-templates/${deleteTarget.templateId}`, orgId);
      setDeleteTarget(null);
      setNotice(t('engineTemplates.deleteSuccess', { name }));
      await load();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('engineTemplates.deleteFailed'));
    }
  };

  return (
    <div className="page" data-testid="engine-templates-page">
      <div className="page-header">
        <div>
          <h1>{t('engineTemplates.title')}</h1>
          <div className="subtitle">{t('engineTemplates.subtitle')}</div>
        </div>
        <div className="toolbar">
          <button className="secondary" data-testid="engine-template-io" onClick={() => setIoOpen(true)}>
            {t('engineTemplates.importExport')}
          </button>
          <button
            className={editTarget === 'new' ? 'secondary' : undefined}
            data-testid="engine-template-create"
            onClick={() => setEditTarget(editTarget === 'new' ? null : 'new')}
          >
            {editTarget === 'new' ? t('common.cancel') : t('engineTemplates.create')}
          </button>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      <Toast message={notice} onDismiss={() => setNotice('')} testId="engine-templates-toast" />

      <div className="toolbar" style={{ marginBottom: 14 }}>
        <input
          type="text"
          data-testid="engine-template-search"
          placeholder={t('common.searchByName')}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
      </div>

      {editTarget && (
        <TemplateFormPanel
          orgId={orgId}
          template={editTarget === 'new' ? null : editTarget}
          models={models}
          onClose={() => setEditTarget(null)}
          onSaved={(message) => {
            setEditTarget(null);
            setNotice(message);
            void load();
          }}
        />
      )}

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : templates.length === 0 ? (
          <div className="empty-state" data-testid="engine-templates-empty">
            {t('engineTemplates.empty')}
          </div>
        ) : (
          <table className="data" data-testid="engine-templates-table">
            <thead>
              <tr>
                <th>{t('engineTemplates.colName')}</th>
                <th>{t('engineTemplates.colContext')}</th>
                <th>{t('engineTemplates.colParams')}</th>
                <th>{t('engineTemplates.colUpdated')}</th>
                <th className="col-actions">{t('common.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {templates.map((tpl) => (
                <tr key={tpl.templateId} data-testid={`engine-template-row-${tpl.name}`}>
                  <td>
                    <strong>{tpl.name}</strong>
                    {tpl.description && <div className="muted small">{tpl.description}</div>}
                  </td>
                  <td className="small">
                    <div>{tpl.engine}</div>
                    <div className="muted">
                      {[
                        tpl.modelName || tpl.modelId || t('engineTemplates.anyModel'),
                        tpl.topology ? t(`deploy.topology${topologySuffix(tpl.topology)}`) : t('engineTemplates.anyTopology'),
                        tpl.acceleratorType || tpl.accelerator || t('engineTemplates.anyAccelerator'),
                      ].join(' · ')}
                    </div>
                  </td>
                  <td className="small muted">
                    {Object.keys(tpl.engineArgs || {}).length +
                      (tpl.extraArgs || []).length +
                      Object.keys(tpl.env || {}).length}
                    {t('engineTemplates.paramCount')}
                    {(tpl.roleEngineArgs || []).length > 0 && (
                      <div>{t('engineTemplates.withRoles')}</div>
                    )}
                  </td>
                  <td>{formatTime(tpl.updatedAt)}</td>
                  <td>
                    <RowActionsMenu
                      label={t('common.actionsFor', { name: tpl.name })}
                      testId={`engine-template-actions-${tpl.name}`}
                      actions={[
                        {
                          key: `engine-template-edit-${tpl.name}`,
                          label: t('common.edit'),
                          onClick: () => setEditTarget(tpl),
                        },
                        {
                          key: `engine-template-delete-${tpl.name}`,
                          label: t('common.delete'),
                          danger: true,
                          onClick: () => setDeleteTarget(tpl),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {total > PAGE_SIZE && (
          <Pagination offset={offset} limit={PAGE_SIZE} total={total} onPageChange={setOffset} />
        )}
      </div>

      {deleteTarget && (
        <Dialog title={t('engineTemplates.deleteTitle')} onClose={() => setDeleteTarget(null)} testId="engine-template-delete-dialog">
          <p>{t('engineTemplates.deleteBody', { name: deleteTarget.name })}</p>
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setDeleteTarget(null)}>{t('common.cancel')}</button>
            <button className="danger" data-testid="engine-template-delete-confirm" onClick={() => void remove()}>
              {t('common.delete')}
            </button>
          </div>
        </Dialog>
      )}

      {ioOpen && (
        <TemplateIODialog
          orgId={orgId}
          onClose={() => setIoOpen(false)}
          onImported={(message) => {
            setIoOpen(false);
            setNotice(message);
            void load();
          }}
        />
      )}
    </div>
  );
}

// topologySuffix maps a stored topology to the i18n key suffix the deploy form
// uses (deploy.topologySingle / MultiNode / Pd).
function topologySuffix(topology: string): string {
  switch (topology) {
    case 'multinode':
    case 'distributed':
      return 'MultiNode';
    case 'pd':
      return 'Pd';
    default:
      return 'Single';
  }
}

// TemplateFormPanel creates or edits one template. It expands in place above
// the list, the same inline-panel pattern the storage and image pages use for
// their create forms: no modal overlay, the operator keeps the table as
// context, and closing it leaves the page exactly as it was.
//
// The parameter rows are the engine catalog's common flags plus whatever the
// operator adds by hand, so a template can hold exactly what the deploy form
// would have accepted.
function TemplateFormPanel({
  orgId,
  template,
  models,
  onClose,
  onSaved,
}: {
  orgId: string;
  template: EngineParamTemplate | null;
  models: ModelSummary[];
  onClose: () => void;
  onSaved: (message: string) => void;
}) {
  const { t } = useI18n();
  const fleet = useFleetAccelerators(orgId);
  const [name, setName] = useState(template?.name || '');
  const [description, setDescription] = useState(template?.description || '');
  const [engine, setEngine] = useState(template?.engine || 'vllm');
  const [modelId, setModelId] = useState(template?.modelId || '');
  const [topology, setTopology] = useState(template?.topology || '');
  const [accelerator, setAccelerator] = useState(template?.accelerator || '');
  const [acceleratorType, setAcceleratorType] = useState(template?.acceleratorType || '');
  const [rows, setRows] = useState(argsToRows(template?.engineArgs));
  const [extraArgs, setExtraArgs] = useState((template?.extraArgs || []).join('\n'));
  const [envRows, setEnvRows] = useState<EnvRow[]>(envToRows(template?.env));
  const [roleRows, setRoleRows] = useState(
    (template?.roleEngineArgs || []).map((r) => ({
      role: r.role,
      rows: argsToRows(r.engineArgs),
      extra: (r.extraArgs || []).join('\n'),
      env: envToRows(r.env),
    })),
  );
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const params = engineParams(engine);

  // Card types come from the cluster inventory, not from free text: the
  // operator may only scope a template to hardware the fleet actually has.
  // Without a vendor scope every reported card type is offered, deduplicated
  // by name; the CPU marker has no card types.
  const cardTypeOptions = (() => {
    const scoped = accelerator ? fleet.cardTypesFor(accelerator) : fleet.cardTypes;
    const seen = new Set<string>();
    return scoped.filter((card) => {
      if (seen.has(card.cardType)) return false;
      seen.add(card.cardType);
      return true;
    });
  })();
  // A saved template may name a card type the fleet no longer reports (or an
  // imported one). Keep it selectable rather than silently dropping it.
  const cardTypeKnown = cardTypeOptions.some((card) => card.cardType === acceleratorType);
  const changeVendor = (next: string) => {
    setAccelerator(next);
    // A card type belongs to one vendor family; switching vendors must not
    // leave a scope that can never match.
    if (acceleratorType && !fleet.cardTypesFor(next).some((card) => card.cardType === acceleratorType)) {
      setAcceleratorType('');
    }
  };

  const addRow = (paramName: string, value: string) => {
    setRows((prev) => {
      if (prev.some((r) => r.name === paramName)) {
        return prev.map((r) => (r.name === paramName ? { name: r.name, value } : r));
      }
      return [...prev, { name: paramName, value }];
    });
  };

  const submit = async () => {
    if (!name.trim()) {
      setError(t('engineTemplates.nameRequired'));
      return;
    }
    setSubmitting(true);
    setError('');
    const payload = {
      name: name.trim(),
      description: description.trim(),
      engine,
      modelId,
      topology,
      accelerator,
      acceleratorType: acceleratorType.trim(),
      engineArgs: rowsToArgs(rows),
      extraArgs: extraArgs.split('\n').map((a) => a.trim()).filter(Boolean),
      env: rowsToEnv(envRows),
      roleEngineArgs: roleRows
        .map((r) => ({
          role: r.role,
          engineArgs: rowsToArgs(r.rows),
          extraArgs: r.extra.split('\n').map((a) => a.trim()).filter(Boolean),
          env: rowsToEnv(r.env || []),
        }))
        .filter(
          (r) =>
            Object.keys(r.engineArgs).length > 0 ||
            r.extraArgs.length > 0 ||
            Object.keys(r.env).length > 0,
        ),
    };
    try {
      if (template) {
        await api.patch(`/api/v1/admin/engine-param-templates/${template.templateId}`, orgId, payload);
        onSaved(t('engineTemplates.updateSuccess', { name: payload.name }));
      } else {
        await api.post('/api/v1/admin/engine-param-templates', orgId, payload);
        onSaved(t('engineTemplates.createSuccess', { name: payload.name }));
      }
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('engineTemplates.saveFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="panel" style={{ marginBottom: 16 }} data-testid="engine-template-panel">
      <h2>{template ? t('engineTemplates.editTitle') : t('engineTemplates.createTitle')}</h2>
      <p className="muted">{t('engineTemplates.formHint')}</p>
      <FormLegend testId="tpl-legend" />
      <FormSection
        step={1}
        title={t('engineTemplates.sectionScope')}
        hint={t('engineTemplates.sectionScopeHint')}
        requirement="required"
        testId="tpl-section-scope"
      >
      <div className="form-grid">
        <div className="form-field">
          <FieldLabel
            htmlFor="tpl-name"
            text={t('engineTemplates.fieldName')}
            requirement="required"
          />
          <input id="tpl-name" data-testid="tpl-name" value={name} maxLength={128} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="tpl-engine"
            text={t('engineTemplates.fieldEngine')}
            requirement="defaulted"
            flag={t('form.reqDefaultValue', { value: engine })}
          />
          <select id="tpl-engine" data-testid="tpl-engine" value={engine} onChange={(e) => setEngine(e.target.value)}>
            {ENGINES.map((e) => (
              <option key={e} value={e}>{e}</option>
            ))}
          </select>
        </div>
        <div className="form-field full">
          <FieldLabel
            htmlFor="tpl-description"
            text={t('common.descriptionOptional')}
            requirement="optional"
          />
          <input id="tpl-description" data-testid="tpl-description" value={description} maxLength={1024} onChange={(e) => setDescription(e.target.value)} />
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="tpl-model"
            text={t('engineTemplates.fieldModel')}
            requirement="optional"
          />
          <select id="tpl-model" data-testid="tpl-model" value={modelId} onChange={(e) => setModelId(e.target.value)}>
            <option value="">{t('engineTemplates.anyModel')}</option>
            {models.map((m) => (
              <option key={m.modelId} value={m.modelId}>{m.name}</option>
            ))}
          </select>
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="tpl-topology"
            text={t('engineTemplates.fieldTopology')}
            requirement="optional"
          />
          <select id="tpl-topology" data-testid="tpl-topology" value={topology} onChange={(e) => setTopology(e.target.value)}>
            {TOPOLOGIES.map((value) => (
              <option key={value || 'any'} value={value}>
                {value ? t(`deploy.topology${topologySuffix(value)}`) : t('engineTemplates.anyTopology')}
              </option>
            ))}
          </select>
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="tpl-accelerator"
            text={t('engineTemplates.fieldAccelerator')}
            requirement="optional"
          />
          <select id="tpl-accelerator" data-testid="tpl-accelerator" value={accelerator} onChange={(e) => changeVendor(e.target.value)}>
            <option value="">{t('engineTemplates.anyAccelerator')}</option>
            {[...fleet.vendors, CPU_ACCELERATOR].map((a) => (
              <option key={a} value={a}>{a === CPU_ACCELERATOR ? t('deploy.acceleratorCpu') : a}</option>
            ))}
          </select>
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="tpl-card"
            text={t('engineTemplates.fieldCardType')}
            requirement="optional"
          />
          <select
            id="tpl-card"
            data-testid="tpl-card"
            value={acceleratorType}
            disabled={accelerator === CPU_ACCELERATOR}
            onChange={(e) => setAcceleratorType(e.target.value)}
          >
            <option value="">{t('deploy.cardTypeAny')}</option>
            {cardTypeOptions.map((card) => (
              <option key={card.cardType} value={card.cardType}>
                {`${accelerator ? card.cardType : `${card.vendor} · ${card.cardType}`} (${t(
                  'deploy.cardTypeFree',
                  { free: String(card.free), total: String(card.total) },
                )})`}
              </option>
            ))}
            {acceleratorType && !cardTypeKnown && (
              <option value={acceleratorType}>{acceleratorType}</option>
            )}
          </select>
          <div className="field-hint">
            {accelerator === CPU_ACCELERATOR
              ? t('deploy.cardTypeCpu')
              : cardTypeOptions.length > 0
                ? t('deploy.cardTypeHintFleet')
                : t('deploy.cardTypeHintEmpty')}
          </div>
        </div>
      </div>
      </FormSection>

      <FormSection
        step={2}
        title={t('engineTemplates.paramsTitle')}
        hint={t('engineTemplates.sectionParamsHint')}
        requirement="optional"
        testId="tpl-section-params"
      >
      <div className="form-grid" data-testid="tpl-param-grid">
        {params.map((p) => {
          const row = rows.find((r) => r.name === p.name);
          const inputId = `tpl-param-${p.name}`;
          return (
            <div className="form-field" key={p.name}>
              <FieldLabel
                htmlFor={inputId}
                text={t(p.labelKey)}
                requirement="optional"
                flag={p.defaultValue ? t('form.reqDefaultValue', { value: p.defaultValue }) : undefined}
              />
              {p.kind === 'select' ? (
                <select
                  id={inputId}
                  data-testid={inputId}
                  value={row?.value ?? ''}
                  onChange={(e) => (e.target.value ? addRow(p.name, e.target.value) : setRows((prev) => prev.filter((r) => r.name !== p.name)))}
                >
                  <option value="">{t('deploy.engineArgDefault')}</option>
                  {(p.options || []).map((o) => (
                    <option key={o} value={o}>{o}</option>
                  ))}
                </select>
              ) : p.kind === 'switch' ? (
                <input
                  id={inputId}
                  data-testid={inputId}
                  type="checkbox"
                  checked={row?.value === 'flag:true'}
                  onChange={(e) =>
                    e.target.checked
                      ? addRow(p.name, 'flag:true')
                      : setRows((prev) => prev.filter((r) => r.name !== p.name))
                  }
                />
              ) : (
                <input
                  id={inputId}
                  data-testid={inputId}
                  type={p.kind === 'number' ? 'number' : 'text'}
                  value={row?.value ?? ''}
                  placeholder={p.defaultValue}
                  onChange={(e) => (e.target.value ? addRow(p.name, e.target.value) : setRows((prev) => prev.filter((r) => r.name !== p.name)))}
                />
              )}
            </div>
          );
        })}
      </div>
      </FormSection>

      <FormSection
        step={3}
        title={t('engineTemplates.extraArgsTitle')}
        hint={t('engineTemplates.sectionExtraHint')}
        requirement="optional"
        testId="tpl-section-extra"
      >
      <div className="form-grid">
        <div className="form-field full">
          <textarea
            data-testid="tpl-extra-args"
            rows={3}
            value={extraArgs}
            onChange={(e) => setExtraArgs(e.target.value)}
            placeholder="--enable-chunked-prefill"
          />
          <div className="field-hint">{t('engineTemplates.extraArgsHint')}</div>
        </div>
        <EnvVarsEditor rows={envRows} onChange={setEnvRows} testIdPrefix="tpl-env" />
      </div>
      </FormSection>

      <FormSection
        step={4}
        title={t('engineTemplates.roleTitle')}
        hint={t('engineTemplates.sectionRoleHint')}
        requirement="optional"
        testId="tpl-section-role"
      >
      <div className="form-grid" data-testid="tpl-role-grid">
        {['worker', 'prefill', 'decode'].map((role) => {
          const existing = roleRows.find((r) => r.role === role);
          return (
            <div className="form-field full" key={role}>
              <label>
                <input
                  type="checkbox"
                  data-testid={`tpl-role-toggle-${role}`}
                  checked={!!existing}
                  onChange={(e) =>
                    setRoleRows((prev) =>
                      e.target.checked
                        ? [...prev, { role, rows: [], extra: '', env: [] }]
                        : prev.filter((r) => r.role !== role),
                    )
                  }
                />{' '}
                {t('deploy.engineParamsRole', { engine, role: t(`deploy.role.${role}`) })}
              </label>
              {existing && (
                <>
                  <textarea
                    data-testid={`tpl-role-extra-${role}`}
                    rows={2}
                    value={existing.extra}
                    placeholder="--gpu-memory-utilization 0.5"
                    onChange={(e) =>
                      setRoleRows((prev) =>
                        prev.map((r) => (r.role === role ? { ...r, extra: e.target.value } : r)),
                      )
                    }
                  />
                  <EnvVarsEditor
                    rows={existing.env || []}
                    onChange={(next) =>
                      setRoleRows((prev) =>
                        prev.map((r) => (r.role === role ? { ...r, env: next } : r)),
                      )
                    }
                    testIdPrefix={`tpl-role-env-${role}`}
                    hint={t('deploy.envVarsRoleHint')}
                  />
                </>
              )}
            </div>
          );
        })}
        <div className="form-field full">
          <div className="field-hint">{t('engineTemplates.roleHint')}</div>
        </div>
      </div>
      </FormSection>

      {error && <ErrorBanner message={error} />}
      <div className="deploy-actions">
        <RequiredStatus missing={name.trim() ? [] : [t('engineTemplates.fieldName')]} />
        <button className="secondary" onClick={onClose}>{t('common.cancel')}</button>
        <button data-testid="tpl-save" disabled={submitting} onClick={() => void submit()}>
          {submitting ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </div>
  );
}

// TemplateIODialog exports the templates as a document and imports one back.
function TemplateIODialog({
  orgId,
  onClose,
  onImported,
}: {
  orgId: string;
  onClose: () => void;
  onImported: (message: string) => void;
}) {
  const { t } = useI18n();
  const [payload, setPayload] = useState('');
  const [strategy, setStrategy] = useState('skip');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const exportAll = async () => {
    setBusy(true);
    setError('');
    try {
      const data = await api.get<{ payload?: string }>('/api/v1/admin/engine-param-templates:export', orgId);
      setPayload(data.payload || '');
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('engineTemplates.exportFailed'));
    } finally {
      setBusy(false);
    }
  };

  const importAll = async () => {
    if (!payload.trim()) {
      setError(t('engineTemplates.payloadRequired'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const res = await api.post<{ created: number; overwritten: number; skipped: number }>(
        '/api/v1/admin/engine-param-templates:import',
        orgId,
        { payload, strategy },
      );
      onImported(
        t('engineTemplates.imported', {
          created: String(res.created ?? 0),
          overwritten: String(res.overwritten ?? 0),
          skipped: String(res.skipped ?? 0),
        }),
      );
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('engineTemplates.importFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog title={t('engineTemplates.importExport')} onClose={onClose} testId="engine-template-io-dialog">
      <p className="muted">{t('engineTemplates.ioHint')}</p>
      <div className="toolbar" style={{ marginBottom: 14 }}>
        <button className="secondary" data-testid="tpl-export" disabled={busy} onClick={() => void exportAll()}>
          {t('engineTemplates.export')}
        </button>
      </div>
      <div className="form-grid">
        <div className="form-field full">
          <label htmlFor="tpl-payload">{t('engineTemplates.payload')}</label>
          <textarea
            id="tpl-payload"
            data-testid="tpl-payload"
            className="mono"
            rows={12}
            value={payload}
            onChange={(e) => setPayload(e.target.value)}
            placeholder={t('engineTemplates.payloadPlaceholder')}
          />
        </div>
        <div className="form-field">
          <label htmlFor="tpl-strategy">{t('engineTemplates.strategy')}</label>
          <select id="tpl-strategy" data-testid="tpl-strategy" value={strategy} onChange={(e) => setStrategy(e.target.value)}>
            <option value="skip">{t('engineTemplates.strategySkip')}</option>
            <option value="overwrite">{t('engineTemplates.strategyOverwrite')}</option>
          </select>
        </div>
      </div>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>{t('common.cancel')}</button>
        <button data-testid="tpl-import" disabled={busy} onClick={() => void importAll()}>
          {busy ? t('common.saving') : t('engineTemplates.importAction')}
        </button>
      </div>
    </Dialog>
  );
}
