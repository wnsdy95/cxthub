import { startTransition, useEffect, useState } from 'react';
import { InvitationInbox, invitationInboxQuery } from './CollaborationInvitations';
import { RepositoryTransferInbox, repositoryTransfersQuery } from './NamespaceAdministration';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { saidGone } from '../entryErrors';
import { useMe, useRepositories } from '../hooks';
import { accountPath, replacePath, repositoryCreationPath } from '../route';
import { AppBar } from './AppBar';
import { AvatarSquare } from './Avatar';
import { useLocale, useT } from '../i18n';
import { useNothingHere } from '../store';
import { Breadcrumb } from './Breadcrumb';
import { HeaderActions } from './HeaderActions';
import { AppLink } from './AppLink';
import { Failure } from './Failure';
import { CardsShape, RepositoryCards } from './RepositoryCards';
import { OrganizationProfile } from './OrganizationProfile';
import { SpaceNotFound } from './SpaceParts';
import { Count, HeadShape, Read } from './Skeleton';
import { TokenActivity, useTokenActivity } from './TokenActivity';
import type { PublicProfile, PublicRepository, PublicUser, Repository, User } from '../types';

/**
 * A profile address (/<name>): a person's page or an organization's. It is drawn
 * once the name is answered, without waiting for /me: the header fills in when /me
 * answers. Each read starts as soon as what it needs is known, not after the page
 * is drawn: the name, the person's heatmap, and once /me says the page is the
 * viewer's own, their repositories and invitations.
 */
export function UserProfile({ username, onLogin }: { username: string; onLogin?: () => void }) {
  const t = useT();
  const locale = useLocale();
  const account = useMe();
  const me = account.data;
  const namespace = useQuery({
    queryKey: ['publicNamespace', username],
    queryFn: () => api.publicNamespace(username),
    retry: false,
  });
  // Hooks here, not in the parts drawn later, so that no read is dropped and sent
  // again when the page goes from loading to drawn. The heatmap is asked once the
  // name is known to be a person's: an organization's name would answer it 404.
  useTokenActivity(username, namespace.isPending ? 'pending' : namespace.data?.kind === 'user' ? 'person' : 'other');
  const nothing = !namespace.data && saidGone(namespace.error);
  useNothingHere(nothing);
  const own = Boolean(me && me.username === username);
  useRepositories(own);
  useQuery({ ...invitationInboxQuery, enabled: own });
  useQuery({ ...repositoryTransfersQuery, enabled: own });
  // A renamed organization's old name opens it; the address then shows its
  // name now, as a repository's old address does.
  const answeredSlug = namespace.data ? (namespace.data.kind === 'user' ? namespace.data.user.username : namespace.data.slug) : undefined;
  useEffect(() => {
    if (answeredSlug && answeredSlug !== username) replacePath(`/${encodeURIComponent(answeredSlug)}${location.search}`);
  }, [answeredSlug, username]);

  const data = namespace.data;
  const canonicalSlug = !data ? username : data.kind === 'user' ? data.user.username : data.slug;
  return (
    <div className="app ds" lang={locale} aria-busy={namespace.isPending || undefined}>
      <AppBar home={me ? `/${encodeURIComponent(me.username)}` : '/'} crumb={<Breadcrumb owner={canonicalSlug} />}>
        {account.isPending ? null : me ? <HeaderActions user={me} /> : <button type="button" className="app-bar-btn" onClick={() => onLogin?.()}>{t('common.signIn')}</button>}
      </AppBar>

      {namespace.isPending ? <HeadShape name={username} /> : nothing ? (
        <SpaceNotFound title={t('profile.namespaceNotFound')} detail={username} />
      ) : !data ? (
        <main className="ds-wrap ds-page-main ds-stack ds-wide">
          <h1 className="ds-any">{username}</h1>
          <Failure error={namespace.error} retry={() => void namespace.refetch()} />
        </main>
      ) : data.kind === 'organization' ? (
        <OrganizationProfile data={data} refreshing={namespace.isFetching} />
      ) : (
        <ProfileBody data={data} isSelf={Boolean(me && me.username === data.user.username)} me={me ?? null} accountPending={account.isPending} />
      )}
    </div>
  );
}

function ProfileBody({
  data,
  isSelf,
  me,
  accountPending,
}: {
  data: PublicProfile;
  isSelf: boolean;
  me: User | null;
  /** Until /me answers, whose page this is is not known, nor which list of repositories it shows. */
  accountPending: boolean;
}) {
  const t = useT();
  const u: PublicUser = data.user;
  const displayName = u.nickname || u.name || u.username;
  const joinedRepositories = useRepositories(isSelf);
  const repositories = (isSelf ? joinedRepositories.data : data.repositories) ?? [];
  const repositoriesLoading = accountPending || (isSelf && joinedRepositories.isPending);
  const repositoriesError = isSelf && joinedRepositories.isError;
  // The heatmap's year of days takes longest to draw, and its answer often comes with the
  // name's: it is drawn just after the rest of the page, so the page is not held back by it.
  const [heatmapDrawn, drawHeatmap] = useState(false);
  useEffect(() => startTransition(() => drawHeatmap(true)), []);

  return (
    <div className="ds-wrap acct-cols">
      <aside className="ds-stack">
        <AvatarSquare size="l" user={u} />
        <div className="ds-stack ds-stack-s">
          <h1 className="ds-any">{displayName}</h1>
          <p className="ds-mono ds-soft ds-any">{u.username}</p>
        </div>
        {isSelf && me && <AppLink className="ds-btn" href={accountPath('account')}>{t('settings.editProfile')}</AppLink>}
      </aside>

      <main className="ds-stack ds-stack-l">
        {/* What waits for an answer comes first. */}
        {isSelf && <RepositoryTransferInbox />}
        {isSelf && <InvitationInbox />}
        <section className="ds-stack ds-wide" aria-labelledby="profile-repositories">
          <div className="ds-row ds-row-end">
            <h2 id="profile-repositories">{t('common.repositories')} {!repositoriesError && <Count of={repositoriesLoading ? undefined : repositories.length} />}</h2>
            {isSelf && repositoriesLoading && <span className="ds-btn ds-sk ds-sk-box" aria-hidden="true">{t('profile.newRepository')}</span>}
            {isSelf && repositories.length > 0 && <AppLink className="ds-btn ds-btn-1" href={repositoryCreationPath()}>{t('profile.newRepository')}</AppLink>}
          </div>
          <Read pending={repositoriesLoading} shape={<CardsShape />}>
            {repositoriesError ? <Failure message={t('profile.repositoriesLoadError')} error={joinedRepositories.error} retry={joinedRepositories.isFetching ? undefined : () => void joinedRepositories.refetch()} />
              : repositories.length === 0 ? (isSelf ? <FirstRepository username={u.username} /> : <p className="ds-soft">{t('profile.noRepositoriesPublic')}</p>)
                : <RepositoryCards<Repository | PublicRepository> repositories={repositories} />}
          </Read>
        </section>
        {heatmapDrawn && <TokenActivity username={u.username} isSelf={isSelf} />}
      </main>
    </div>
  );
}

/** A new account's first step: what a repository keeps and how to get the first one going. */
function FirstRepository({ username }: { username: string }) {
  const t = useT();
  return (
    <section className="ds-box ds-wide" aria-labelledby="first-repository-title">
      <h3 id="first-repository-title">{t('profile.noRepositoriesSelf')}</h3>
      <p className="ds-read">{t('profile.firstRepositoryWhat')}</p>
      <ol className="ds-steps">
        <li>{t('profile.firstRepositoryCreate')}</li>
        <li><div className="ds-stack ds-stack-s"><p>{t('profile.firstRepositorySetup')}</p><code className="ds-any">{`cxt setup ${location.origin}/${username}/my-project`}</code></div></li>
        <li>{t('profile.firstRepositoryGitHub')}</li>
      </ol>
      <AppLink className="ds-btn ds-btn-1" href={repositoryCreationPath()}>{t('createMenu.repository')}</AppLink>
    </section>
  );
}
