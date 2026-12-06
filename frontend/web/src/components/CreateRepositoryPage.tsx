import { useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { addressInUse, api } from '../api';
import { useCreateOrganizationRepository, useCreateRepository, useOrganizations } from '../hooks';
import { Rich, useT } from '../i18n';
import { navigate, repositoryPath } from '../route';
import type { User } from '../types';
import { AppLink } from './AppLink';
import { HeaderActions } from './HeaderActions';
import { Logo } from './Logo';
import { ErrorText } from './SpaceParts';
import { canCreateInOrganization, newRepositoryVisibility, requestedOwner } from '../accountText';
import { isPostHogEnabled, posthog, posthogLog } from '../posthog';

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
    const open = { onSuccess: async (repository: Parameters<typeof repositoryPath>[0]) => {
      const repositoryAttributes = {
        owner_type: organization ? 'organization' : 'personal',
        visibility,
        took_over_address: takeOverAddress,
      };
      if (isPostHogEnabled) posthog.capture('repository_created', repositoryAttributes);
      posthogLog.info('repository created', repositoryAttributes);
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
  return <div className="app">
    <header className="topbar">
      <AppLink href={`/${encodeURIComponent(user.username)}`} className="linkish-logo" aria-label={t('common.home')}><div className="brand sm"><Logo /></div></AppLink>
      <div className="who"><HeaderActions user={user} /></div>
    </header>
    <main className="repository-create-page">
      <h1>{t('createMenu.repository')}</h1>
      <p className="repository-create-intro">{t('createMenu.repositoryHint')}</p>
      <form className="form account-create-form" onSubmit={submit}>
        {(organizations.data ?? []).length > 0 ? <label>{t('createMenu.owner')}
          <select className="settings-select" value={owner} onChange={(event) => { setChosen(event.target.value); createPersonal.reset(); createInOrganization.reset(); }} disabled={busy}>
            <option value={user.username}>{t('createMenu.personalOwner', { username: user.username })}</option>
            {(organizations.data ?? []).map((item) => <option key={item.id} value={item.slug}>{t('createMenu.organizationOwner', { name: item.name, slug: item.slug })}</option>)}
          </select>
        </label> : <div className="repository-create-owner"><span>{t('createMenu.personalAccount')}</span><strong>@{user.username}</strong></div>}
        {!allowed && policy.data && <p className="warn-red">{t('createMenu.notAllowed', { name: organization!.name })}</p>}
        <label>{t('dashboard.newWsAria')}
          <input autoFocus required maxLength={64} value={name} onChange={(event) => rename(event.target.value)} placeholder="my-project" spellCheck={false} autoComplete="off" disabled={busy} aria-describedby="repository-name-rule" aria-invalid={Boolean(trimmedName && !valid)} />
        </label>
        <p className={`hint${trimmedName && !valid ? ' err' : ''}`} id="repository-name-rule">{t('dashboard.nameRule')}</p>
        <p className="hint">{t(visibility === 'public' ? 'createMenu.publicByPolicy' : visibility === 'privateOnly' ? 'createMenu.privateOnly' : 'createMenu.privateNote')}</p>
        {oldAddress ? <div className="warn-red repository-address-in-use" role="alert">
          <p><Rich>{t('createMenu.addressInUse', { owner: organization ? organization.slug : user.username, name: trimmedName })}</Rich></p>
          <button type="button" className="danger-btn" disabled={busy} onClick={() => create(true)}>{t('createMenu.takeOverAddress')}</button>
        </div> : <ErrorText error={error} />}
        <div className="account-form-actions">
          <AppLink href={profilePath}>{t('common.cancel')}</AppLink>
          <button type="submit" disabled={!valid || busy || !allowed}>{t(busy ? 'common.creating' : 'common.create')}</button>
        </div>
      </form>
    </main>
  </div>;
}
