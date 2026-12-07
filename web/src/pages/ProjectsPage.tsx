// Projects page: the cross-organization project registry with create,
// edit, disable/enable and an organization filter.
// Implements docs/design/multi-tenancy.md FR2, AC6-AC11.

import { useCallback, useEffect, useState } from 'react';
import {
  api,
  ApiError,
  formatTime,
  type OrganizationSummary,
  type MemberCandidate,
  type PageMeta,
  type ProjectMember,
  type ProjectSummary,
} from '../api';
import { candidateLabel } from '../candidates';
import { useOrg } from '../org';
import { Dialog, ErrorBanner, Pagination, RowActionsMenu, StateBadge, Toast } from '../components';
import { MemberQuotaDialog } from './ProjectMembersPage';
import { useI18n } from '../i18n';
import { FieldLabel, FormLegend, RequiredStatus } from '../components/FormField';
import { useAdminScope } from '../admin-scope';

interface ListResponse {
  response: { code: number; message: string };
  projects: ProjectSummary[];
  pageMeta?: PageMeta;
}

interface OrgListResponse {
  response: { code: number; message: string };
  organizations: OrganizationSummary[];
}

const PAGE_SIZE = 20;

export default function ProjectsPage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const { scope } = useAdminScope();
  // In the organization console the project registry is fixed to that
  // organization, so an org admin cannot browse or act on another's.
  const scopedOrgId = scope?.scopeType === 'organization' ? scope.organizationId : '';
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [orgs, setOrgs] = useState<OrganizationSummary[]>([]);
  const [orgFilter, setOrgFilter] = useState(scopedOrgId || 'all');
  const [stateFilter, setStateFilter] = useState('all');
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [editTarget, setEditTarget] = useState<ProjectSummary | null>(null);
  const [membersTarget, setMembersTarget] = useState<ProjectSummary | null>(null);
  const [quotaTarget, setQuotaTarget] = useState<ProjectSummary | null>(null);
  const [confirmTarget, setConfirmTarget] = useState<{
    project: ProjectSummary;
    action: 'disable' | 'enable';
  } | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ProjectSummary | null>(null);

  const loadOrgs = useCallback(async () => {
    try {
      const data = await api.get<OrgListResponse>(
        '/api/v1/admin/tenancy/organizations?page.limit=100',
        orgId,
      );
      setOrgs(data.organizations || []);
    } catch {
      // The org filter falls back to "all"; a banner is not needed here.
    }
  }, [orgId]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams({
        [`page.offset`]: String(offset),
        [`page.limit`]: String(PAGE_SIZE),
      });
      if (orgFilter !== 'all') params.set('organizationId', orgFilter);
      if (stateFilter !== 'all') params.set('state', stateFilter);
      const data = await api.get<ListResponse>(
        `/api/v1/admin/tenancy/projects?${params.toString()}`,
        orgId,
      );
      setProjects(data.projects || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('projects.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [orgId, offset, orgFilter, stateFilter, t]);

  useEffect(() => {
    void loadOrgs();
  }, [loadOrgs]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <div>
      <div className="page-header">
        <div>
          <h1>{t('projects.title')}</h1>
          <div className="subtitle">{t('projects.subtitle')}</div>
        </div>
        <button data-testid="create-project" onClick={() => setCreateOpen(true)}>
          {t('projects.create')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      <Toast message={notice} onDismiss={() => setNotice('')} testId="projects-toast" />

      <div className="toolbar" style={{ marginBottom: 14 }}>
        {!scopedOrgId && (
          <select
            data-testid="project-org-filter"
            value={orgFilter}
            onChange={(e) => {
              setOrgFilter(e.target.value);
              setOffset(0);
            }}
          >
            <option value="all">{t('common.allOrganizations')}</option>
            {orgs.map((org) => (
              <option
                key={org.organizationId}
                value={org.organizationId}
                data-testid={`project-org-option-${org.organizationId}`}
              >
                {org.displayName || org.organizationId}
              </option>
            ))}
          </select>
        )}
        <select
          data-testid="project-state-filter"
          value={stateFilter}
          onChange={(e) => {
            setStateFilter(e.target.value);
            setOffset(0);
          }}
        >
          <option value="all">{t('common.allStates')}</option>
          <option value="active">active</option>
          <option value="disabled">disabled</option>
        </select>
      </div>

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : projects.length === 0 ? (
          <div className="empty-state" data-testid="projects-empty">
            {t('projects.empty')}
          </div>
        ) : (
          <table className="data" data-testid="projects-table">
            <thead>
              <tr>
                <th>{t('projects.colProject')}</th>
                <th>{t('projects.colOrganization')}</th>
                <th>{t('projects.colState')}</th>
                <th>{t('projects.colCreated')}</th>
                <th className="col-actions">{t('common.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {projects.map((project) => (
                <tr key={project.projectId} data-testid={`project-row-${project.projectId}`}>
                  <td>
                    <strong>{project.displayName || project.projectId}</strong>
                    <div className="muted small mono">{project.projectId}</div>
                  </td>
                  <td className="mono">{project.organizationId}</td>
                  <td>
                    <StateBadge state={project.state} />
                  </td>
                  <td>{formatTime(project.createdAt)}</td>
                  <td>
                    {/* Editing, membership and the budget are three separate
                        concerns; the lifecycle actions go last and the
                        destructive one is marked, so the column stays one icon
                        wide and disable/delete take a deliberate step. */}
                    <RowActionsMenu
                      label={t('common.actionsFor', {
                        name: project.displayName || project.projectId,
                      })}
                      testId={`project-actions-${project.projectId}`}
                      actions={[
                        {
                          key: `project-edit-${project.projectId}`,
                          label: t('common.edit'),
                          group: 'edit',
                          onClick: () => setEditTarget(project),
                        },
                        {
                          key: `project-members-${project.projectId}`,
                          label: t('projects.members'),
                          group: 'members',
                          onClick: () => setMembersTarget(project),
                        },
                        {
                          key: `project-quota-${project.projectId}`,
                          label: t('projects.quota'),
                          group: 'members',
                          onClick: () => setQuotaTarget(project),
                        },
                        project.state === 'active'
                          ? {
                              key: `project-disable-${project.projectId}`,
                              label: t('common.disable'),
                              group: 'lifecycle',
                              danger: true,
                              onClick: () => setConfirmTarget({ project, action: 'disable' }),
                            }
                          : {
                              key: `project-enable-${project.projectId}`,
                              label: t('common.enable'),
                              group: 'lifecycle',
                              onClick: () => setConfirmTarget({ project, action: 'enable' }),
                            },
                        {
                          key: `project-delete-${project.projectId}`,
                          label: t('common.delete'),
                          group: 'lifecycle',
                          danger: true,
                          onClick: () => setDeleteTarget(project),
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
          <Pagination
            offset={offset}
            limit={PAGE_SIZE}
            total={total}
            onPageChange={setOffset}
          />
        )}
      </div>

      {createOpen && (
        <CreateProjectDialog
          orgId={orgId}
          orgs={orgs}
          fixedOrganizationId={scopedOrgId}
          onClose={() => setCreateOpen(false)}
          onDone={(name) => {
            setCreateOpen(false);
            setNotice(t('projects.createSuccess', { name }));
            void load();
          }}
        />
      )}

      {editTarget && (
        <EditProjectDialog
          orgId={orgId}
          project={editTarget}
          onClose={() => setEditTarget(null)}
          onDone={(name) => {
            setEditTarget(null);
            setNotice(t('projects.updateSuccess', { name }));
            void load();
          }}
        />
      )}

      {quotaTarget && (
        <ProjectQuotaDialog
          orgId={orgId}
          project={quotaTarget}
          onClose={() => setQuotaTarget(null)}
          onDone={(name) => {
            setNotice(t('quota.saveSuccess', { name }));
            void load();
          }}
        />
      )}

      {membersTarget && (
        <ProjectMembersDialog
          orgId={orgId}
          project={membersTarget}
          onClose={() => setMembersTarget(null)}
          onNotice={setNotice}
        />
      )}

      {deleteTarget && (
        <DeleteProjectDialog
          orgId={orgId}
          project={deleteTarget}
          onClose={() => setDeleteTarget(null)}
          onDone={() => {
            const name = deleteTarget.displayName || deleteTarget.projectId;
            setDeleteTarget(null);
            setNotice(t('projects.deleteSuccess', { name }));
            void load();
          }}
        />
      )}

      {confirmTarget && (
        <ConfirmStateDialog
          orgId={orgId}
          project={confirmTarget.project}
          action={confirmTarget.action}
          onClose={() => setConfirmTarget(null)}
          onDone={() => {
            const name =
              confirmTarget.project.displayName || confirmTarget.project.projectId;
            setConfirmTarget(null);
            setNotice(
              t(
                confirmTarget.action === 'disable'
                  ? 'projects.disableSuccess'
                  : 'projects.enableSuccess',
                { name },
              ),
            );
            void load();
          }}
        />
      )}
    </div>
  );
}

function CreateProjectDialog({
  orgId,
  orgs,
  fixedOrganizationId = '',
  onClose,
  onDone,
}: {
  orgId: string;
  orgs: OrganizationSummary[];
  /** Set in the organization console: the new project belongs to that
   * organization, so the dialog neither asks for one nor offers another. */
  fixedOrganizationId?: string;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const [organizationId, setOrganizationId] = useState(fixedOrganizationId);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const { t } = useI18n();

  const activeOrgs = orgs.filter((o) => o.state === 'active');
  const fixedOrg = orgs.find((o) => o.organizationId === fixedOrganizationId);
  const fixedOrgLabel = fixedOrg?.displayName
    ? `${fixedOrg.displayName} (${fixedOrganizationId})`
    : fixedOrganizationId;

  const submit = async () => {
    if (!organizationId) {
      setError(t('projects.validationOrg'));
      return;
    }
    if (!name.trim()) {
      setError(t('projects.validationDisplayName'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.post('/api/v1/admin/tenancy/projects', orgId, {
        organizationId,
        displayName: name.trim(),
        description: description.trim(),
      });
      onDone(name.trim());
    } catch (e) {
      // 10016: the project id already exists; 10017: the org is disabled.
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('projects.createFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog title={t('projects.createTitle')} onClose={onClose} testId="create-project-dialog">
      <FormLegend testId="create-project-legend" />
      <div className="form-grid">
        <div className="form-field">
          <FieldLabel
            htmlFor="project-org"
            text={t('projects.fieldOrganization')}
            requirement={fixedOrganizationId ? 'defaulted' : 'required'}
            flag={fixedOrganizationId ? fixedOrgLabel : undefined}
          />
          {fixedOrganizationId ? (
            <div className="muted" data-testid="project-org-fixed">
              {fixedOrgLabel}
            </div>
          ) : (
            <>
              <select
                id="project-org"
                data-testid="project-org-select"
                value={organizationId}
                onChange={(e) => setOrganizationId(e.target.value)}
              >
                <option value="">{t('projects.placeholderSelectOrg')}</option>
                {activeOrgs.map((org) => (
                  <option
                    key={org.organizationId}
                    value={org.organizationId}
                    data-testid={`project-org-select-option-${org.organizationId}`}
                  >
                    {org.displayName || org.organizationId}
                  </option>
                ))}
              </select>
              <div className="muted">{t('projects.mutedInactiveOrg')}</div>
            </>
          )}
        </div>
        <div className="form-field">
          <FieldLabel
            htmlFor="project-name"
            text={t('projects.fieldDisplayName')}
            requirement="required"
          />
          <input
            id="project-name"
            data-testid="project-name-input"
            value={name}
            maxLength={128}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('projects.placeholderDisplayName')}
          />
        </div>
        <div className="form-field full">
          <FieldLabel
            htmlFor="project-desc"
            text={t('common.descriptionOptional')}
            requirement="optional"
          />
          <textarea
            id="project-desc"
            data-testid="project-desc-input"
            value={description}
            maxLength={1024}
            rows={3}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>
      </div>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <RequiredStatus
          missing={[
            !fixedOrganizationId && !organizationId && t('projects.fieldOrganization'),
            !name.trim() && t('projects.fieldDisplayName'),
          ].filter((entry): entry is string => Boolean(entry))}
        />
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button data-testid="project-save" disabled={submitting} onClick={() => void submit()}>
          {submitting ? t('common.creating') : t('common.create')}
        </button>
      </div>
    </Dialog>
  );
}

function EditProjectDialog({
  orgId,
  project,
  onClose,
  onDone,
}: {
  orgId: string;
  project: ProjectSummary;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const [name, setName] = useState(project.displayName);
  const [description, setDescription] = useState(project.description || '');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const { t } = useI18n();

  const submit = async () => {
    if (!name.trim()) {
      setError(t('projects.validationDisplayName'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.patch(
        `/api/v1/admin/tenancy/projects/${project.projectId}`,
        orgId,
        {
          displayName: name.trim(),
          description: description.trim(),
        },
      );
      onDone(name.trim());
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('projects.updateFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog
      title={t('projects.editTitle', { name: project.displayName || project.projectId })}
      onClose={onClose}
      testId="edit-project-dialog"
    >
      <div className="form-grid">
        <div className="form-field full">
          <FieldLabel
            htmlFor="project-edit-name"
            text={t('projects.fieldDisplayName')}
            requirement="required"
          />
          <input
            id="project-edit-name"
            data-testid="project-edit-name-input"
            value={name}
            maxLength={128}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <div className="form-field full">
          <FieldLabel
            htmlFor="project-edit-desc"
            text={t('projects.fieldDescription')}
            requirement="optional"
          />
          <textarea
            id="project-edit-desc"
            data-testid="project-edit-desc-input"
            value={description}
            maxLength={1024}
            rows={3}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>
      </div>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <RequiredStatus missing={name.trim() ? [] : [t('projects.fieldDisplayName')]} />
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button data-testid="project-edit-save" disabled={submitting} onClick={() => void submit()}>
          {submitting ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}

function ConfirmStateDialog({
  orgId,
  project,
  action,
  onClose,
  onDone,
}: {
  orgId: string;
  project: ProjectSummary;
  action: 'disable' | 'enable';
  onClose: () => void;
  onDone: () => void;
}) {
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const { t } = useI18n();

  const submit = async () => {
    setSubmitting(true);
    setError('');
    try {
      await api.post(
        `/api/v1/admin/tenancy/projects/${project.projectId}:${action}`,
        orgId,
      );
      onDone();
    } catch (e) {
      // 10017: enabling a project under a disabled organization.
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('projects.actionFailed', { action }));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog
      title={t(action === 'disable' ? 'projects.disableTitle' : 'projects.enableTitle', {
        name: project.displayName || project.projectId,
      })}
      onClose={onClose}
      testId="project-confirm-dialog"
    >
      {action === 'disable' ? (
        <p>{t('projects.disableBody')}</p>
      ) : (
        <p>{t('projects.enableBody')}</p>
      )}
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          className={action === 'disable' ? 'danger' : ''}
          data-testid="project-confirm-ok"
          disabled={submitting}
          onClick={() => void submit()}
        >
          {submitting ? t('common.working') : t(action === 'disable' ? 'common.disable' : 'common.enable')}
        </button>
      </div>
    </Dialog>
  );
}

// ProjectMembersDialog manages a project's roster: list, add, role
// change and remove.
function ProjectMembersDialog({
  orgId,
  project,
  onClose,
  onNotice,
}: {
  orgId: string;
  project: ProjectSummary;
  onClose: () => void;
  onNotice?: (message: string) => void;
}) {
  const { t, tEnum } = useI18n();
  const [members, setMembers] = useState<ProjectMember[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [addOpen, setAddOpen] = useState(false);
  const [addUserId, setAddUserId] = useState('');
  const [addRole, setAddRole] = useState('member');
  // Candidates are the organization's members who belong to no project:
  // a person belongs to one project, so a free-text id would only invite
  // an error the pick-list can prevent.
  const [candidates, setCandidates] = useState<MemberCandidate[]>([]);
  const [candidatesLoading, setCandidatesLoading] = useState(false);
  // quotaTarget is the member whose budget inside this project is being edited.
  const [quotaTarget, setQuotaTarget] = useState<ProjectMember | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await api.get<{
        response: { code: number; message: string };
        members: ProjectMember[];
      }>(`/api/v1/admin/tenancy/projects/${project.projectId}/members?page.limit=100`, orgId);
      setMembers(data.members || []);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('projects.membersLoadFailed'));
    } finally {
      setLoading(false);
    }
  }, [orgId, project.projectId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!addOpen) return;
    let cancelled = false;
    setCandidatesLoading(true);
    api
      .get<{ candidates?: MemberCandidate[] }>(
        `/api/v1/admin/tenancy/projects/${project.projectId}/member-candidates`,
        orgId,
      )
      .then((data) => {
        if (!cancelled) setCandidates(data.candidates || []);
      })
      .catch(() => {
        if (!cancelled) setCandidates([]);
      })
      .finally(() => {
        if (!cancelled) setCandidatesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [addOpen, api, orgId, project.projectId]);

  const addMember = async () => {
    setError('');
    const candidate = candidates.find((c) => c.userId === addUserId);
    const name = candidate ? candidateLabel(candidate) : addUserId;
    try {
      await api.post(
        `/api/v1/admin/tenancy/projects/${project.projectId}/members`,
        orgId,
        { userId: addUserId, role: addRole },
      );
      setAddOpen(false);
      setAddUserId('');
      setAddRole('member');
      onNotice?.(t('projectMembers.addSuccess', { name }));
      await load();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('projects.membersAddFailed'));
    }
  };

  const changeRole = async (userId: string, role: string) => {
    setError('');
    const name =
      members.find((m) => m.userId === userId)?.displayName || userId;
    try {
      await api.patch(
        `/api/v1/admin/tenancy/projects/${project.projectId}/members/${userId}`,
        orgId,
        { role },
      );
      onNotice?.(
        t('projectMembers.roleSuccess', { name, role: t(`state.${role}`) }),
      );
      await load();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('projects.membersRoleFailed'));
    }
  };

  const removeMember = async (userId: string) => {
    setError('');
    const name =
      members.find((m) => m.userId === userId)?.displayName || userId;
    try {
      await api.del(
        `/api/v1/admin/tenancy/projects/${project.projectId}/members/${userId}`,
        orgId,
      );
      onNotice?.(t('projectMembers.removeSuccess', { name }));
      await load();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('projects.membersRemoveFailed'));
    }
  };

  return (
    <Dialog
      title={t('projects.membersTitle', { name: project.displayName || project.projectId })}
      onClose={onClose}
      testId="project-members-dialog"
    >
      {error && <ErrorBanner message={error} />}
      {!addOpen && (
        <div className="dialog-actions" style={{ justifyContent: 'flex-start', marginBottom: 12 }}>
          <button data-testid="project-member-add-button" onClick={() => setAddOpen(true)}>
            {t('projects.membersAdd')}
          </button>
        </div>
      )}
      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : members.length === 0 ? (
        <div className="empty-state" data-testid="project-members-empty">
          {t('projects.membersEmpty')}
        </div>
      ) : (
        <table className="data" data-testid="project-members-table">
          <thead>
            <tr>
              <th>{t('projects.membersColUser')}</th>
              <th>{t('projects.membersColRole')}</th>
              <th className="col-actions">{t('common.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {members.map((m) => (
              <tr key={m.userId} data-testid={`project-member-row-${m.userId}`}>
                <td>
                  <strong>{m.displayName || m.userId}</strong>
                  <div className="muted small mono">{m.userId}</div>
                </td>
                <td>
                  <select
                    className="member-role-select"
                    data-testid={`project-member-role-${m.userId}`}
                    value={m.role}
                    onChange={(e) => changeRole(m.userId, e.target.value)}
                  >
                    <option value="admin">{tEnum('state', 'admin')}</option>
                    <option value="member">{tEnum('state', 'member')}</option>
                    <option value="viewer">{tEnum('state', 'viewer')}</option>
                  </select>
                </td>
                <td>
                  <RowActionsMenu
                    label={t('common.actionsFor', { name: m.displayName || m.userId })}
                    testId={`project-member-actions-${m.userId}`}
                    actions={[
                      {
                        key: `project-member-quota-${m.userId}`,
                        label: t('memberQuota.quota'),
                        onClick: () => setQuotaTarget(m),
                      },
                      {
                        key: `project-member-remove-${m.userId}`,
                        label: t('common.remove'),
                        danger: true,
                        onClick: () => void removeMember(m.userId),
                      },
                    ]}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {quotaTarget && (
        <MemberQuotaDialog
          projectId={project.projectId}
          member={quotaTarget}
          onClose={() => setQuotaTarget(null)}
          onSaved={(name) => onNotice?.(t('quota.saveSuccess', { name }))}
        />
      )}
      {addOpen && (
        <div className="form" style={{ marginTop: 12 }}>
          <label>
            {t('projects.membersFieldUserId')}
            <select
              data-testid="project-member-add-user-id"
              value={addUserId}
              disabled={candidatesLoading}
              onChange={(e) => setAddUserId(e.target.value)}
            >
              <option value="">
                {candidatesLoading
                  ? t('common.loading')
                  : candidates.length === 0
                    ? t('projectMembers.noCandidates')
                    : t('projectMembers.selectUser')}
              </option>
              {candidates.map((c) => (
                <option key={c.userId} value={c.userId}>
                  {candidateLabel(c)}
                </option>
              ))}
            </select>
            <span className="field-hint">{t('projectMembers.candidatesHint')}</span>
          </label>
          <label>
            {t('projects.membersFieldRole')}
            <select
              data-testid="project-member-add-role"
              value={addRole}
              onChange={(e) => setAddRole(e.target.value)}
            >
              <option value="admin">{tEnum('state', 'admin')}</option>
              <option value="member">{tEnum('state', 'member')}</option>
              <option value="viewer">{tEnum('state', 'viewer')}</option>
            </select>
          </label>
          <button
            data-testid="project-member-add-save"
            disabled={!addUserId.trim() || candidatesLoading}
            onClick={() => void addMember()}
          >
            {t('projects.membersAddConfirm')}
          </button>
        </div>
      )}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
      </div>
    </Dialog>
  );
}

// ProjectQuotaDialog edits a project's quotas (project admin or org
// admin/owner).
function ProjectQuotaDialog({
  orgId,
  project,
  onClose,
  onDone,
}: {
  orgId: string;
  project: ProjectSummary;
  onClose: () => void;
  onDone?: (name: string) => void;
}) {
  const { t } = useI18n();
  const [maxConcurrent, setMaxConcurrent] = useState('');
  const [maxBatch, setMaxBatch] = useState('');
  const [maxTokens, setMaxTokens] = useState('');
  const [maxTpm, setMaxTpm] = useState('');
  const [maxInput, setMaxInput] = useState('');
  const [maxSpend, setMaxSpend] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    api
      .get<{ quota: Record<string, string> }>(
        `/api/v1/admin/tenancy/projects/${project.projectId}/quota`,
        orgId,
      )
      .then((d) => {
        setMaxConcurrent(String(d.quota.maxConcurrentRequests || '0'));
        setMaxBatch(String(d.quota.maxBatchJobsPerDay || '0'));
        setMaxTokens(String(d.quota.maxOutputTokensPerRequest || '0'));
        setMaxTpm(String(d.quota.maxTokensPerMinute || '0'));
        setMaxInput(String(d.quota.maxInputTokens || '0'));
        setMaxSpend(String(d.quota.monthlySpendLimitCents || '0'));
      })
      .catch((e) => setError(e instanceof Error ? e.message : t('projects.quotaLoadFailed')))
      .finally(() => setLoading(false));
  }, [api, orgId, project.projectId, t]);

  const save = async () => {
    setSaving(true);
    setError('');
    try {
      await api.patch(`/api/v1/admin/tenancy/projects/${project.projectId}/quota`, orgId, {
        maxConcurrentRequests: maxConcurrent || '0',
        maxBatchJobsPerDay: maxBatch || '0',
        maxOutputTokensPerRequest: maxTokens || '0',
        maxTokensPerMinute: maxTpm || '0',
        maxInputTokens: maxInput || '0',
        monthlySpendLimitCents: maxSpend || '0',
      });
      onDone?.(project.displayName || project.projectId);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : t('projects.quotaSaveFailed'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog
      title={t('projects.quotaTitle', { name: project.displayName || project.projectId })}
      onClose={onClose}
      testId="project-quota-dialog"
    >
      {error && <ErrorBanner message={error} />}
      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : (
        <div className="form">
          <label>
            {t('projects.quotaConcurrent')}
            <input data-testid="quota-concurrent" value={maxConcurrent}
              onChange={(e) => setMaxConcurrent(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaBatch')}
            <input data-testid="quota-batch" value={maxBatch}
              onChange={(e) => setMaxBatch(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaTokens')}
            <input data-testid="quota-tokens" value={maxTokens}
              onChange={(e) => setMaxTokens(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaTpm')}
            <input data-testid="quota-tpm" value={maxTpm}
              onChange={(e) => setMaxTpm(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaInput')}
            <input data-testid="quota-input" value={maxInput}
              onChange={(e) => setMaxInput(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaSpend')}
            <input data-testid="quota-spend" value={maxSpend}
              onChange={(e) => setMaxSpend(e.target.value)} />
          </label>
        </div>
      )}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>{t('common.cancel')}</button>
        <button data-testid="quota-save" disabled={saving || loading} onClick={() => void save()}>
          {saving ? t('common.working') : t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}

// DeleteProjectDialog removes a project after an explicit confirmation. It
// mirrors the organization delete: the action is destructive, so it names
// the project and states what goes with it.
function DeleteProjectDialog({
  orgId,
  project,
  onClose,
  onDone,
}: {
  orgId: string;
  project: ProjectSummary;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const submit = async () => {
    setSubmitting(true);
    setError('');
    try {
      await api.del(`/api/v1/admin/tenancy/projects/${project.projectId}`, orgId);
      onDone();
    } catch (e) {
      setError(e instanceof ApiError ? `${e.message} (code ${e.code})` : t('projects.deleteFailed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog
      title={t('projects.deleteTitle', { name: project.displayName || project.projectId })}
      onClose={onClose}
      testId="delete-project-dialog"
    >
      <p>{t('projects.deleteBody')}</p>
      {error && <ErrorBanner message={error} />}
      <div className="dialog-actions">
        <button className="secondary" data-testid="delete-project-cancel" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          className="danger"
          data-testid="delete-project-confirm"
          disabled={submitting}
          onClick={() => void submit()}
        >
          {submitting ? t('common.working') : t('common.delete')}
        </button>
      </div>
    </Dialog>
  );
}
