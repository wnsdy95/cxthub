// Deleting a repository, an organization or an enterprise: the server offers it (can_delete) only to those who may,
// and asks for the name typed again. Nothing is shown unless it says so.
import { useId, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useOrganizationRepositories } from '../hooks';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { navigate } from '../route';
import type { Enterprise, Organization, Repository } from '../types';
import { ErrorText } from './SpaceParts';

/** How many names a dialog lists before it counts the rest. */
export const DELETE_LISTED = 5;

/** The name typed to confirm a repository: its address. */
export const repositoryDeleteName = (repository: Pick<Repository, 'owner_username' | 'slug'>): string => `${repository.owner_username}/${repository.slug}`;

/** The delete button works only once the whole name is typed, exactly. */
export const deleteReady = (name: string, typed: string): boolean => name !== '' && typed === name;

/** A count and the first few names. */
function Listed({ label, count, names }: { label: string; count: number; names: string[] }) {
  const t = useT();
  return <div className="delete-listed"><p className="hint">{label}</p>
    {count > 0 && <ul>{names.slice(0, DELETE_LISTED).map((name, index) => <li key={`${index}-${name}`}><code>{name}</code></li>)}
      {count > DELETE_LISTED && <li>{t('namespace.deleteMore', { count: count - DELETE_LISTED })}</li>}</ul>}
  </div>;
}

/** What is deleted, the typed name and the button; `remove` sends the request with the typed name. */
export function DeleteForm({ kind, name, remove, children }: { kind: 'repository' | 'organization' | 'enterprise'; name: string; remove: (confirm: string) => Promise<unknown>; children?: ReactNode }) {
  const t = useT(); const qc = useQueryClient(); const confirmId = useId(); const [confirm, setConfirm] = useState('');
  const mutation = useMutation({ mutationFn: () => remove(confirm), ...trackedOutcome('space_deleted', { kind }), onSuccess: async () => {
    // Home first: asking again for the page just deleted would answer 404.
    navigate('/');
    await qc.invalidateQueries();
  } });
  const ready = deleteReady(name, confirm);
  return <div className="danger-zone">
    <span className="warn-red-label">{t(`namespace.deleteTitle_${kind}`)}</span>
    <p className="warn-red">{t(`namespace.deleteLost_${kind}`)}</p>
    {children}
    {kind === 'enterprise' && <p className="warn-red">{t('namespace.deleteKeepOrganization')}</p>}
    <p className="warn-red">{t('namespace.deleteBilling')}</p>
    <p className="hint">{t('namespace.deleteReuse')}</p>
    <label className="danger-confirm-label" htmlFor={confirmId}>{t('namespace.deleteConfirm', { name })}</label>
    <div className="settings-row">
      <input id={confirmId} value={confirm} onChange={(event) => setConfirm(event.target.value)} autoComplete="off" spellCheck={false} />
      <button type="button" className="danger-btn" disabled={!ready || mutation.isPending} onClick={() => mutation.mutate()}>
        {mutation.isPending ? t('namespace.deleting') : t('namespace.deleteButton')}
      </button>
    </div>
    <ErrorText error={mutation.error} />
  </div>;
}

export function DeleteRepository({ repository }: { repository: Repository }) {
  if (repository.can_delete !== true) return null;
  return <DeleteForm key={repository.id} kind="repository" name={repositoryDeleteName(repository)} remove={(confirm) => api.deleteRepository(repository.id, confirm)} />;
}

export function DeleteOrganization({ organization }: { organization: Organization }) {
  if (organization.can_delete !== true) return null;
  return <DeleteOrganizationForm organization={organization} />;
}
function DeleteOrganizationForm({ organization }: { organization: Organization }) {
  const t = useT();
  const repositories = useOrganizationRepositories(organization.id);
  const list = repositories.data ?? [];
  return <DeleteForm key={organization.id} kind="organization" name={organization.slug} remove={(confirm) => api.deleteOrganization(organization.id, confirm)}>
    {repositories.data && <Listed label={t('namespace.deleteRepositories', { count: list.length })} count={list.length} names={list.map((repository) => repository.slug || repository.name)} />}
  </DeleteForm>;
}

export function DeleteEnterprise({ enterprise }: { enterprise: Enterprise }) {
  if (enterprise.can_delete !== true) return null;
  return <DeleteEnterpriseForm enterprise={enterprise} />;
}
function DeleteEnterpriseForm({ enterprise }: { enterprise: Enterprise }) {
  const t = useT();
  const organizations = useQuery({ queryKey: ['enterpriseOrganizations', enterprise.id], queryFn: () => api.listEnterpriseOrganizations(enterprise.id) });
  const usage = useQuery({ queryKey: ['enterpriseOrganizationUsage', enterprise.id], queryFn: () => api.enterpriseOrganizationUsage(enterprise.id) });
  const list = organizations.data ?? [];
  const repositories = (usage.data ?? []).reduce((sum, row) => sum + row.repositories, 0);
  return <DeleteForm key={enterprise.id} kind="enterprise" name={enterprise.slug} remove={(confirm) => api.deleteEnterprise(enterprise.id, confirm)}>
    {organizations.data && <Listed label={t('namespace.deleteOrganizations', { count: list.length })} count={list.length} names={list.map((organization) => organization.slug)} />}
    {usage.data && <p className="hint">{t('namespace.deleteEnterpriseRepositories', { count: repositories })}</p>}
  </DeleteForm>;
}
