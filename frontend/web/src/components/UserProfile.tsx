import { startTransition, useEffect, useState } from 'react';
import { InvitationInbox, invitationInboxQuery } from './CollaborationInvitations';
import { RepositoryTransferInbox, repositoryTransfersQuery } from './NamespaceAdministration';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { useMe, useRepositories } from '../hooks';
import { accountPath, navigate, replacePath, repositoryCreationPath, repositoryPath } from '../route';
import { Logo } from './Logo';
import { avatarColor } from './Avatar';
import { useLocale, useT } from '../i18n';
import { LockIcon } from './Breadcrumb';
import { HeaderActions } from './HeaderActions';
import { AppLink } from './AppLink';
import { safeAvatarUrl } from '../urls';
import { OrganizationProfile } from './OrganizationProfile';
import { SpaceNotFound } from './SpaceParts';
import { TokenActivity, useTokenActivity } from './TokenActivity';
import type { PublicProfile, PublicUser, User } from '../types';

/**
 * A profile address (/<name>): a person's page or an organization's. It is drawn
 * once the name is answered, without waiting for /me: the header fills in when /me
 * answers. Each read starts as soon as what it needs is known, not after the page
 * is drawn: the name, the person's heatmap, and once /me says the page is the
 * viewer's own, their repositories and invitations.
 */
export function UserProfile({ username, onLogin }: { username: string; onLogin?: () => void }) {
  const t = useT();
  const [locale] = useLocale();
  const account = useMe();
  const me = account.data;
  const namespace = useQuery({
    queryKey: ['publicNamespace', username],
    queryFn: () => api.publicNamespace(username),
    retry: false,
  });
  // Hooks here, not in the parts drawn later, so that no read is dropped and sent
  // again when the page goes from loading to drawn. The heatmap is asked while the
  // name may still be a person's, and not again once it is known to be no person's.
  useTokenActivity(username, namespace.isPending ? 'pending' : namespace.data?.kind === 'user' ? 'person' : 'other');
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

  if (namespace.isPending) return <div className="loading" role="status">{t('common.loadingLabel')}</div>;

  const data = namespace.data;
  const canonicalSlug = !data ? username : data.kind === 'user' ? data.user.username : data.slug;
  return (
    <div className="app" lang={locale}>
      <header className="topbar">
        <div className="topbar-left">
          <button className="linkish-logo" onClick={() => navigate(me ? `/${encodeURIComponent(me.username)}` : '/')} aria-label={t('common.home')}>
            <div className="brand sm">
              <Logo />
            </div>
          </button>
          <nav className="topbar-crumb" aria-label={t('common.currentLocation')}>
            <button
              type="button"
              className="crumb-user"
              onClick={() => navigate(`/${canonicalSlug}`)}
              title={canonicalSlug}
            >
              {canonicalSlug}
            </button>
          </nav>
        </div>
        <div className="who">
          {account.isPending ? null : me ? (
            <HeaderActions user={me} />
          ) : (
            <button className="ghost" onClick={() => onLogin?.()}>
              {t('common.signIn')}
            </button>
          )}
        </div>
      </header>

      {!data ? (
        <SpaceNotFound title={t('profile.namespaceNotFound')} detail={username} />
      ) : data.kind === 'organization' ? (
        <OrganizationProfile data={data} />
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
  const initial = (displayName || u.username || '?').trim().charAt(0).toUpperCase();
  const joinedRepositories = useRepositories(isSelf);
  const repositories = (isSelf ? joinedRepositories.data : data.repositories) ?? [];
  const repositoriesLoading = accountPending || (isSelf && joinedRepositories.isPending);
  const repositoriesError = isSelf && joinedRepositories.isError;
  const avatar = safeAvatarUrl(u.avatar);
  // The heatmap's year of days takes longest to draw, and its answer often comes with the
  // name's: it is drawn just after the rest of the page, so the page is not held back by it.
  const [heatmapDrawn, drawHeatmap] = useState(false);
  useEffect(() => startTransition(() => drawHeatmap(true)), []);

  return (
    <div className="profile">
      <div className="profile-grid">
      <aside className="profile-side">
        {avatar ? (
          <img className="avatar-lg avatar-img" src={avatar} alt={displayName} />
        ) : (
          <div className="avatar-lg" style={{ background: avatarColor(u.username) }} aria-hidden="true">
            {initial}
          </div>
        )}
        <div className="profile-id">
          <h1 className="profile-name">{displayName}</h1>
          <div className="profile-handle">{u.username}</div>
        </div>
        {isSelf && me && <AppLink className="edit-profile-btn" href={accountPath('account')}>{t('settings.editProfile')}</AppLink>}
      </aside>

      <main className="profile-main">
        <div className="profile-section-head">
          <h2 className="profile-section">{t('common.repositories')}</h2>
          {!repositoriesLoading && !repositoriesError && <span className="count-badge">{repositories.length}</span>}
          {isSelf && repositories.length > 0 && <AppLink className="profile-new-link" href={repositoryCreationPath()}>{t('profile.newRepository')}</AppLink>}
        </div>
        {repositoriesLoading ? (
          <p className="hint" role="status">{t('common.loadingLabel')}</p>
        ) : repositoriesError ? (
          <div className="empty-box">
            <p className="err" role="alert">{t('profile.repositoriesLoadError')}</p>
            <button className="ghost" disabled={joinedRepositories.isFetching} onClick={() => void joinedRepositories.refetch()}>
              {t('profile.retryRepositories')}
            </button>
          </div>
        ) : repositories.length === 0 ? (
          isSelf ? <FirstRepository username={u.username} /> : <div className="empty-box">{t('profile.noRepositoriesPublic')}</div>
        ) : (
          <div className="repository-cards">
            {repositories.map((repository) => (
              <button key={repository.id} className="repository-card" onClick={() => navigate(repositoryPath(repository))}>
                <span className="repository-card-top">
                  <span className="repository-card-name" title={`${repository.owner_username}/${repository.name}`}>
                    {repository.owner_username}/{repository.name}
                  </span>
                  <span className="repository-card-vis">
                    {repository.visibility === 'public' ? (
                      t('common.public')
                    ) : (
                      <>
                        <LockIcon /> {t('common.private')}
                      </>
                    )}
                  </span>
                </span>
                {repository.slug !== repository.name && (
                  <span className="repository-card-path">
                    {repository.owner_username}/{repository.slug}
                  </span>
                )}
              </button>
            ))}
          </div>
        )}

        {isSelf && <RepositoryTransferInbox />}
        {isSelf && <InvitationInbox />}
        {heatmapDrawn && <TokenActivity username={u.username} isSelf={isSelf} />}
      </main>
      </div>
    </div>
  );
}

/** A new account's first step: what a repository keeps and how to get the first one going. */
function FirstRepository({ username }: { username: string }) {
  const t = useT();
  const example = `cxt setup ${location.origin}/${username}/my-project`;
  return (
    <section className="first-repository" aria-labelledby="first-repository-title">
      <h3 id="first-repository-title">{t('profile.noRepositoriesSelf')}</h3>
      <p>{t('profile.firstRepositoryWhat')}</p>
      <ol>
        <li>{t('profile.firstRepositoryCreate')}</li>
        <li>{t('profile.firstRepositorySetup')} <code>{example}</code></li>
        <li>{t('profile.firstRepositoryGitHub')}</li>
      </ol>
      <AppLink className="first-repository-create" href={repositoryCreationPath()}>{t('createMenu.repository')}</AppLink>
    </section>
  );
}
