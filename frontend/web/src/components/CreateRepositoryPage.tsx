import { useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { addressInUse, api } from '../api';
import { useCreateOrganizationRepository, useCreateRepository, useOrganizations } from '../hooks';
import { Rich, useT } from '../i18n';
import { navigate, repositoryPath } from '../route';
import type { User } from '../types';
import { AppLink } from './AppLink';
import { HeaderActions } from './HeaderActions';
import { AppBar } from './AppBar';
import { Field, Note, Select } from './Form';
import { ErrorText } from './SpaceParts';
import { track } from '../telemetry/events';
import { canCreateInOrganization, newRepositoryVisibility, requestedOwner } from '../accountText';

export function CreateRepositoryPage({ user }: { user: User }) {
  const t = useT();
  const qc = useQueryClient();
  const organizations = useOrganizations();
  const createPersonal = useCreateRepository();
  const createInOrganization = useCreateOrganizationRepository();
  const [chosen, setChosen] = useState<string | null>(null);
  const owner = chosen ?? requestedOwner(location.search, user.username, organizations.data ?? []);
  const organization = (organizations.data ?? []).find((item) => item.slug === owner) ?? null;
  // The server decides with the effective policy: an enterprise can make the organization's stricter.
  const policy = useQuery({
    queryKey: ['organizationEffectivePolicy', organization?.id],
    queryFn: () => api.effectiveOrganizationPolicy(organization!.id),
    enabled: Boolean(organization),
  });
  const [name, setName] = useState('');
  const trimmedName = name.trim();
  const valid = trimmedName.length <= 64 && /^[A-Za-z]([A-Za-z0-9_-]*[A-Za-z0-9])?$/.test(trimmedName);
  const allowed = !organization || canCreateInOrganization(organization.effective_role, policy.data);
  const busy = createPersonal.isPending || createInOrganization.isPending;
  const error = organization ? createInOrganization.error : createPersonal.error;
  const profilePath = `/${encodeURIComponent(organization ? organization.slug : user.username)}`;
  const visibility = organization ? newRepositoryVisibility(policy.data) : 'private';
  // The name is the old address of a repository that moved away: it is given
  // only when the address is taken over, after this warning.
  const oldAddress = addressInUse(error);
  function create(takeOverAddress: boolean) {
    if (!valid || busy || !allowed) return;
    // Read the repository list again first, so the new repository's page finds it there.
    const open = { onSuccess: async (repository: Parameters<typeof repositoryPath>[0] & { visibility?: 'private' | 'public' }) => {
      track('repository_created', { owner_type: organization ? 'organization' : 'personal', visibility: repository.visibility === 'public' ? 'public' : 'private' });
      await qc.invalidateQueries({ queryKey: ['repositories'], refetchType: 'all' });
      navigate(repositoryPath(repository));
    } };
    if (organization) createInOrganization.mutate({ organizationId: organization.id, name: trimmedName, takeOverAddress }, open);
    else createPersonal.mutate({ name: trimmedName, takeOverAddress }, open);
  }
  function submit(event: FormEvent) {
    event.preventDefault();
    create(false);
  }
  function rename(next: string) {
    setName(next);
    createPersonal.reset();
    createInOrganization.reset();
  }
  const creators = organizations.data ?? [];
  return <div className="app ds">
    <AppBar home={`/${encodeURIComponent(user.username)}`}><HeaderActions user={user} /></AppBar>
    <main className="ds-wrap ds-page-main">
      <div className="ds-stack ds-stack-l ds-one-column">
        <h1>{t('createMenu.repository')}</h1>
        <p className="ds-soft">{t('createMenu.repositoryHint')}</p>
        <form className="ds-form" onSubmit={submit} aria-label={t('createMenu.repository')}>
          <Field label={t('createMenu.owner')}>{(control) => creators.length > 0 ? (
            <Select {...control} value={owner} onChange={(event) => { setChosen(event.target.value); createPersonal.reset(); createInOrganization.reset(); }} disabled={busy}>
              <option value={user.username}>{t('createMenu.personalOwner', { username: user.username })}</option>
              {creators.map((item) => <option key={item.id} value={item.slug}>{t('createMenu.organizationOwner', { name: item.name, slug: item.slug })}</option>)}
            </Select>
          ) : <input {...control} className="ds-input" readOnly value={t('createMenu.personalOwner', { username: user.username })} />}</Field>
          {!allowed && policy.data && <Note word={t('common.noAccess')}><p>{t('createMenu.notAllowed', { name: organization!.name })}</p></Note>}
          <Field label={t('dashboard.newWsAria')} hint={!(trimmedName && !valid) && t('dashboard.nameRule')} error={trimmedName && !valid && t('dashboard.nameRule')}>{(control) => (
            <input {...control} className="ds-input" autoFocus required maxLength={64} value={name} onChange={(event) => rename(event.target.value)} placeholder="my-project" spellCheck={false} autoComplete="off" disabled={busy} />
          )}</Field>
          <p className="ds-small ds-read">{t(visibility === 'public' ? 'createMenu.publicByPolicy' : visibility === 'privateOnly' ? 'createMenu.privateOnly' : 'createMenu.privateNote')}</p>
          {oldAddress ? <Note level="warn" word={t('settings.addressWord')} role="alert" className="repository-address-in-use">
            <p><Rich>{t('createMenu.addressInUse', { owner: organization ? organization.slug : user.username, name: trimmedName })}</Rich></p>
            <button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => create(true)}>{t('createMenu.takeOverAddress')}</button>
          </Note> : <ErrorText error={error} />}
          <div className="ds-row">
            <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" disabled={!valid || busy || !allowed} aria-busy={busy || undefined}>{t(busy ? 'common.creating' : 'common.create')}</button>
            <AppLink className="ds-btn ds-btn-l" href={profilePath}>{t('common.cancel')}</AppLink>
          </div>
        </form>
      </div>
    </main>
  </div>;
}
