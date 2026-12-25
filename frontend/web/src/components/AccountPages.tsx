import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { billing } from '../billingPart';
import { useCreateOrganization, useOrganizations } from '../hooks';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { accountPath, accountCreationPath, enterprisePath, navigate, type AccountSection } from '../route';
import type { User } from '../types';
import { spaceRoleLabel } from '../accountText';
import { ACCOUNT_PAGES, AccountShell } from './AccountShell';
import { AppLink } from './AppLink';
import { AvatarSpace } from './Avatar';
import { BillingWaiting } from './BillingWaiting';
import { Deletions } from './Deletions';
import { Failure } from './Failure';
import { Field, useFocusRefused } from './Form';
import { GitHubConnections } from './GitHubConnections';
import { onDemand } from './OnDemand';
import { AccountSettings } from './Settings';
import { LeftOrganizations, useLeaveFromAddress, useLeaveOrganization } from './LeaveOrganization';
import { Read, Said } from './Skeleton';
import { ErrorText } from './SpaceParts';

const BillingSettings = onDemand(billing, (file) => file.BillingSettings, BillingWaiting);

/** A page of the account area. The connections with GitHub have an address of their own, and are a page of it as well. */
export function AccountPage({ user, section, create = false }: { user: User; section: AccountSection | 'github'; create?: boolean }) {
  return <AccountShell user={user} page={section}>
    {section === 'github' ? <GitHubConnections /> : <AccountSectionPage key={`${user.id}:${section}:${create}`} user={user} section={section} create={create} />}
  </AccountShell>;
}

function AccountSectionPage({ user, section, create }: { user: User; section: AccountSection; create: boolean }) {
  const t = useT();
  const title = t(create && section === 'organizations' ? 'organization.createTitle' : create && section === 'enterprises' ? 'enterprise.create' : ACCOUNT_PAGES[section]);
  const directory = !create && (section === 'organizations' || section === 'enterprises');
  return <main className="account-main">
    <header className="acct-head">
      <div className="ds-row ds-row-end"><h1>{title}</h1>
        {directory && <AppLink className="ds-btn ds-btn-1" href={accountCreationPath(section)}>{t(section === 'organizations' ? 'organization.createTitle' : 'enterprise.create')}</AppLink>}</div>
      {section === 'account' && <p className="ds-soft">{t('accountUI.intro')}</p>}
      {section === 'billing' && <p className="ds-soft">{t('billing.intro')}</p>}
      {section === 'deletions' && <p className="ds-soft">{t('deletions.lead')}</p>}
    </header>
    {section === 'account' ? <AccountSettings user={user} /> : section === 'billing' ? <BillingSettings /> : section === 'deletions' ? <Deletions /> : create ? <CreateSpace section={section} /> : section === 'organizations' ? <OrganizationDirectory /> : <EnterpriseDirectory />}
  </main>;
}

/** The cards while they are only shapes: one row of them. */
const UNREAD: Space[] = ['Acme Labs', 'Harbor Tools', 'Field Notes'].map((name) => ({ id: name, name, slug: name.toLowerCase().replace(' ', '-'), effective_role: 'member' }));

type Space = { id: string; name: string; slug: string; logo?: string; effective_role?: string };

function SpaceDirectory({ section, spaces, loading, error, retry }: {
  section: Exclude<AccountSection, 'account' | 'billing' | 'deletions'>;
  spaces: Space[];
  loading: boolean;
  error: Error | null;
  retry: () => void;
}) {
  const t = useT();
  if (loading) return <Read pending shape={list(UNREAD)} />;
  if (error) return <Failure error={error} retry={retry} />;
  if (spaces.length === 0) return <p className="ds-soft ds-read">{t(section === 'organizations' ? 'accountNav.noOrganizations' : 'enterprise.empty')}</p>;
  return <div className="ds-stack ds-wide">{list(spaces)}</div>;

  function list(spaces: Space[]) { return <>
    <p className="ds-meta"><Said>{t(section === 'organizations' ? 'accountNav.organizationCount' : 'accountNav.enterpriseCount', { count: spaces.length })}</Said></p>
    <ul className="ds-cards">{spaces.map((space) => {
      const href = section === 'organizations' ? `/${encodeURIComponent(space.slug)}` : enterprisePath(space.slug);
      return <li key={space.id} className="ds-stack ds-wide"><AppLink className="ds-card" href={href}>
        <span className="ds-row"><AvatarSpace size="m" name={space.name} logo={space.logo} /><span className="ds-name ds-row-text"><Said>{space.name}</Said></span></span>
        <span className="ds-mono ds-soft ds-any"><Said>{href}</Said></span>
        {space.effective_role && <span className="ds-meta"><Said>{spaceRoleLabel(t, space.effective_role)}</Said></span>}
      </AppLink></li>;
    })}</ul>
  </>; }
}

function OrganizationDirectory() {
  const query = useOrganizations();
  const { leave, parts } = useLeaveOrganization();
  const nothingToLeave = useLeaveFromAddress(query.data, leave);
  return <div className="ds-stack ds-stack-l ds-wide">
    {nothingToLeave}{parts}
    <SpaceDirectory section="organizations" spaces={query.data ?? []} loading={query.isPending} error={query.error} retry={() => void query.refetch()} />
    <LeftOrganizations />
  </div>;
}

function EnterpriseDirectory() {
  const query = useQuery({ queryKey: ['enterprises'], queryFn: api.listEnterprises });
  return <SpaceDirectory section="enterprises" spaces={query.data ?? []} loading={query.isPending} error={query.error} retry={() => void query.refetch()} />;
}

function SpaceForm({ section, onSubmit, busy, error }: { section: Exclude<AccountSection, 'account' | 'billing' | 'deletions'>; onSubmit: (name: string, slug: string) => void; busy: boolean; error: Error | null }) {
  const t = useT();
  const [name, setName] = useState('');
  const [slug, setSlug] = useState('');
  function submit(event: FormEvent) {
    event.preventDefault();
    if (name.trim() && !busy) onSubmit(name.trim(), slug.trim());
  }
  // The address is refused at its field: 409 is the server's word for a name someone holds.
  const taken = error instanceof ApiError && error.status === 409;
  const form = useFocusRefused(taken);
  return <form ref={form} className="ds-form" onSubmit={submit}>
    <Field label={t(section === 'organizations' ? 'organization.displayName' : 'enterprise.name')}>{(control) => (
      <input {...control} className="ds-input" autoFocus required maxLength={128} value={name} onChange={(event) => setName(event.target.value)} disabled={busy} />
    )}</Field>
    <Field label={t(section === 'organizations' ? 'organization.namespace' : 'enterprise.slug')} hint={t(section === 'organizations' ? 'organization.createHint' : 'accountNav.enterpriseSlugHint')} error={taken && t('accountNav.addressTaken')}>{(control) => (
      <input {...control} className="ds-input" maxLength={64} value={slug} onChange={(event) => setSlug(event.target.value.toLowerCase())} spellCheck={false} disabled={busy} />
    )}</Field>
    {!taken && <ErrorText error={error} />}
    <div className="ds-row"><button className="ds-btn ds-btn-1 ds-btn-l" disabled={busy || !name.trim()} aria-busy={busy || undefined}>{busy ? t('common.creating') : t('common.create')}</button><AppLink className="ds-btn ds-btn-l" href={accountPath(section)}>{t('common.cancel')}</AppLink></div>
  </form>;
}

function CreateSpace({ section }: { section: Exclude<AccountSection, 'account' | 'billing' | 'deletions'> }) {
  return section === 'organizations' ? <CreateOrganization /> : <CreateEnterprise />;
}

function CreateOrganization() {
  const create = useCreateOrganization();
  return <SpaceForm section="organizations" busy={create.isPending} error={create.error} onSubmit={(name, slug) => create.mutate({ name, slug }, { onSuccess: (organization) => navigate(`/${encodeURIComponent(organization.slug)}`) })} />;
}

function CreateEnterprise() {
  const client = useQueryClient();
  const create = useMutation({ mutationFn: ({ name, slug }: { name: string; slug: string }) => api.createEnterprise(name, slug), ...trackedOutcome('space_created', { kind: 'enterprise' }), onSuccess: async (enterprise) => {
    await client.invalidateQueries({ queryKey: ['enterprises'] });
    navigate(enterprisePath(enterprise.slug));
  } });
  return <SpaceForm section="enterprises" busy={create.isPending} error={create.error} onSubmit={(name, slug) => create.mutate({ name, slug })} />;
}
