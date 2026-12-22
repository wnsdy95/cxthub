// Deleting a repository, an organization or an enterprise: the server offers it (can_delete) only to those who may,
// and asks for the name typed again. Nothing is shown unless it says so.
import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useOrganizationRepositories } from '../hooks';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { navigate } from '../route';
import type { Enterprise, Organization, Repository } from '../types';
import { DangerButtons, DangerRow } from './DangerZone';
import { Field } from './Form';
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
  return <div className="ds-stack ds-stack-s ds-small"><p>{label}</p>
    {count > 0 && <ul className="ds-subs">{names.slice(0, DELETE_LISTED).map((name, index) => <li key={`${index}-${name}`}><code>{name}</code></li>)}
      {count > DELETE_LISTED && <li>{t('namespace.deleteMore', { count: count - DELETE_LISTED })}</li>}</ul>}
  </div>;
}

type DeleteProps = { kind: 'repository' | 'organization' | 'enterprise'; name: string; remove: (confirm: string) => Promise<unknown>; children?: ReactNode };

/** A row of the danger zone that opens the box below. */
export function DeleteForm(props: DeleteProps) {
  const t = useT();
  return <DangerRow name={t(`namespace.deleteTitle_${props.kind}`)} text={t(`namespace.deleteLost_${props.kind}`)} action={t('common.delete')}>{(close) => <DeleteBox {...props} close={close} />}</DangerRow>;
}

/** What else is deleted, the typed name and the button; `remove` sends the request with the typed name. */
export function DeleteBox({ kind, name, remove, children, close }: DeleteProps & { close: () => void }) {
  const t = useT(); const qc = useQueryClient(); const [confirm, setConfirm] = useState('');
  const mutation = useMutation({ mutationFn: () => remove(confirm), ...trackedOutcome('space_deleted', { kind }), onSuccess: async () => {
    // Home first: asking again for the page just deleted would answer 404.
    navigate('/');
    await qc.invalidateQueries();
  } });
  const ready = deleteReady(name, confirm);
  return <>
    <p className="ds-small">{t('deletions.wait')}</p>
    {children}
    {kind === 'enterprise' && <p className="ds-small">{t('namespace.deleteKeepOrganization')}</p>}
    <p className="ds-small">{t('namespace.deleteBilling')} {t('namespace.deleteReuse')}</p>
    <Field label={t('namespace.deleteConfirm', { name })}>{(control) => <input {...control} className="ds-input" value={confirm} onChange={(event) => setConfirm(event.target.value)} autoComplete="off" spellCheck={false} />}</Field>
    <ErrorText error={mutation.error} />
    <DangerButtons action={mutation.isPending ? t('namespace.deleting') : t('namespace.deleteButton')} busy={mutation.isPending} disabled={!ready || mutation.isPending} onDo={() => mutation.mutate()} onClose={close} />
  </>;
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
  return <DeleteForm key={organization.id} kind="organization" name={organization.slug} remove={(confirm) => api.deleteOrganization(organization.id, confirm)}><OrganizationLosses organization={organization} /></DeleteForm>;
}
/** The repositories that go with an organization. */
export function OrganizationLosses({ organization }: { organization: Organization }) {
  const t = useT();
  const repositories = useOrganizationRepositories(organization.id);
  const list = repositories.data ?? [];
  return <>
    {repositories.data && <Listed label={t('namespace.deleteRepositories', { count: list.length })} count={list.length} names={list.map((repository) => repository.slug || repository.name)} />}
  </>;
}

export function DeleteEnterprise({ enterprise }: { enterprise: Enterprise }) {
  if (enterprise.can_delete !== true) return null;
  return <DeleteEnterpriseForm enterprise={enterprise} />;
}
function DeleteEnterpriseForm({ enterprise }: { enterprise: Enterprise }) {
  return <DeleteForm key={enterprise.id} kind="enterprise" name={enterprise.slug} remove={(confirm) => api.deleteEnterprise(enterprise.id, confirm)}><EnterpriseLosses enterprise={enterprise} /></DeleteForm>;
}
/** The organizations that go with an enterprise, and how many repositories they hold. */
export function EnterpriseLosses({ enterprise }: { enterprise: Enterprise }) {
  const t = useT();
  const organizations = useQuery({ queryKey: ['enterpriseOrganizations', enterprise.id], queryFn: () => api.listEnterpriseOrganizations(enterprise.id) });
  const usage = useQuery({ queryKey: ['enterpriseOrganizationUsage', enterprise.id], queryFn: () => api.enterpriseOrganizationUsage(enterprise.id) });
  const list = organizations.data ?? [];
  const repositories = (usage.data ?? []).reduce((sum, row) => sum + row.repositories, 0);
  return <>
    {organizations.data && <Listed label={t('namespace.deleteOrganizations', { count: list.length })} count={list.length} names={list.map((organization) => organization.slug)} />}
    {usage.data && <p className="ds-small">{t('namespace.deleteEnterpriseRepositories', { count: repositories })}</p>}
  </>;
}
