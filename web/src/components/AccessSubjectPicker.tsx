// AccessSubjectPicker picks a subject for a service access policy: an
// organization, a project or a user, by name rather than by id.
//
// The three kinds are not independent: a project belongs to an organization,
// so choosing "project" first asks for the organization and only then offers
// that organization's projects (the two-level cascade an operator expects).
// Users are listed from the platform directory; the list is filtered client
// side by display name, username or email.

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  api,
  type OrganizationSummary,
  type ProjectSummary,
  type UserSummary,
} from '../api';
import { useI18n } from '../i18n';

export interface AccessSubjectSelection {
  subjectType: 'org' | 'project' | 'user';
  subjectId: string;
  label: string;
}

export default function AccessSubjectPicker({
  orgId,
  disabled,
  onPick,
}: {
  orgId: string;
  disabled?: boolean;
  onPick: (subject: AccessSubjectSelection) => void;
}) {
  const { t } = useI18n();
  const [type, setType] = useState<AccessSubjectSelection['subjectType']>('org');
  const [organizations, setOrganizations] = useState<OrganizationSummary[]>([]);
  const [users, setUsers] = useState<UserSummary[]>([]);
  // The organization the project cascade starts from.
  const [cascadeOrg, setCascadeOrg] = useState('');
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const boxRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const load = async () => {
      setLoading(true);
      try {
        const [orgs, people] = await Promise.all([
          api.get<{ organizations?: OrganizationSummary[] }>(
            '/api/v1/admin/tenancy/organizations?page.limit=100',
            orgId,
          ),
          api.get<{ users?: UserSummary[] }>('/api/v1/admin/auth/users?page.limit=100', orgId),
        ]);
        setOrganizations(orgs.organizations || []);
        setUsers(people.users || []);
      } catch {
        // The picker degrades to empty lists; the card's own error banner
        // already reports a failing directory read.
      } finally {
        setLoading(false);
      }
    };
    void load();
  }, [orgId]);

  // Projects are loaded for the chosen organization only: that is the
  // cascade, and it also keeps the list short.
  useEffect(() => {
    if (type !== 'project' || !cascadeOrg) {
      setProjects([]);
      return;
    }
    let cancelled = false;
    const load = async () => {
      setLoading(true);
      try {
        const data = await api.get<{ projects?: ProjectSummary[] }>(
          `/api/v1/admin/tenancy/projects?organization_id=${encodeURIComponent(cascadeOrg)}&page.limit=100`,
          orgId,
        );
        if (!cancelled) setProjects(data.projects || []);
      } catch {
        if (!cancelled) setProjects([]);
      } finally {
        if (!cancelled) setLoading(false);
      }
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [api, cascadeOrg, orgId, type]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      if (boxRef.current && !boxRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  const orgName = useCallback(
    (id: string) => organizations.find((o) => o.organizationId === id)?.displayName || '',
    [organizations],
  );

  const options = useMemo(() => {
    const needle = query.trim().toLowerCase();
    const matches = (haystack: string[]) =>
      !needle || haystack.some((value) => value.toLowerCase().includes(needle));
    if (type === 'org') {
      return organizations
        .filter((o) => matches([o.displayName, o.organizationId]))
        .map((o) => ({
          id: o.organizationId,
          primary: o.displayName,
          secondary: `${t('services.accessTypeOrg')} · ${o.organizationId}`,
        }));
    }
    if (type === 'project') {
      return projects
        .filter((p) => matches([p.displayName, p.projectId, orgName(p.organizationId)]))
        .map((p) => ({
          id: p.projectId,
          primary: p.displayName,
          secondary: `${orgName(p.organizationId) || p.organizationId} · ${p.projectId}`,
        }));
    }
    return users
      .filter((u) =>
        matches([u.displayName || '', u.username, u.email, u.organizationName || '', u.organizationId]),
      )
      .map((u) => ({
        id: u.userId,
        primary: u.displayName || u.username,
        secondary: [u.username, u.email].filter(Boolean).join(' · '),
      }));
  }, [organizations, orgName, projects, query, t, type, users]);

  const pick = (id: string, label: string) => {
    onPick({ subjectType: type, subjectId: id, label });
    setQuery('');
    setOpen(false);
  };

  const placeholder =
    type === 'project'
      ? t('services.accessPickProject')
      : type === 'org'
        ? t('services.accessPickOrg')
        : t('services.accessPickUser');

  return (
    <div className="subject-picker" data-testid="access-subject-picker">
      <select
        data-testid="access-subject-type"
        value={type}
        disabled={disabled}
        onChange={(e) => {
          setType(e.target.value as AccessSubjectSelection['subjectType']);
          setQuery('');
          setOpen(false);
        }}
      >
        <option value="org">{t('services.accessTypeOrg')}</option>
        <option value="project">{t('services.accessTypeProject')}</option>
        <option value="user">{t('services.accessTypeUser')}</option>
      </select>
      {type === 'project' && (
        <select
          data-testid="access-project-org"
          value={cascadeOrg}
          disabled={disabled}
          onChange={(e) => {
            setCascadeOrg(e.target.value);
            setQuery('');
            setOpen(false);
          }}
        >
          <option value="">{t('services.accessPickOrgFirst')}</option>
          {organizations.map((o) => (
            <option key={o.organizationId} value={o.organizationId}>
              {o.displayName}
            </option>
          ))}
        </select>
      )}
      <div className="subject-combobox" ref={boxRef}>
        <input
          type="text"
          data-testid="access-subject-search"
          value={query}
          disabled={disabled || (type === 'project' && !cascadeOrg)}
          placeholder={type === 'project' && !cascadeOrg ? t('services.accessPickOrgFirst') : placeholder}
          onFocus={() => setOpen(true)}
          onClick={() => setOpen(true)}
          onChange={(e) => {
            setQuery(e.target.value);
            setOpen(true);
          }}
        />
        {open && (
          <ul className="subject-options" role="listbox" data-testid="access-subject-options">
            {loading ? (
              <li className="subject-option muted">{t('common.loading')}</li>
            ) : options.length === 0 ? (
              <li className="subject-option muted">{t('services.accessNoMatches')}</li>
            ) : (
              options.slice(0, 50).map((option) => (
                <li key={option.id} role="none">
                  <button
                    type="button"
                    role="option"
                    className="subject-option"
                    data-testid={`access-option-${option.id}`}
                    onClick={() => pick(option.id, option.primary)}
                  >
                    <span className="subject-option-name">{option.primary}</span>
                    <span className="subject-option-meta">{option.secondary}</span>
                  </button>
                </li>
              ))
            )}
          </ul>
        )}
      </div>
    </div>
  );
}
