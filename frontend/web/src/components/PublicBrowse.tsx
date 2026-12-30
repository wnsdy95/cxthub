// PublicBrowse — Public read-only access for GitHub public repos.
// On entering /<username>/<slug>, if it's a public repository, show the context in read-only mode.
// Its sessions are shown as far as they are pushed.
import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { PublicRepository } from '../types';
import { api, ApiError } from '../api';
import { saidGone } from '../entryErrors';
import { useNothingHere } from '../store';
import {
  navigate,
  anchoredPath,
  repositoryPath,
  replacePath,
  findRepositoryByRoute,
  resolvedRepositoryTab,
  type AnchoredSelection,
  type Route,
} from '../route';
import { AppBar } from './AppBar';
import { Breadcrumb } from './Breadcrumb';
import { useLocale, useT } from '../i18n';
import { AnchoredView } from './AnchoredView';
import { AccessDenied } from './AccessDenied';
import { AppLink } from './AppLink';
import { useEarlyReads, useMe, useRepositories } from '../hooks';
import { HeaderActions } from './HeaderActions';
import { RepositoryDetails } from './RepositoryDetails';
import { SessionSearch } from './SessionSearch';
import { useSideMenu } from './SideMenu';
import { Failure } from './Failure';
import { LoadingNote } from './Skeleton';

export function PublicBrowse({
  route,
  onLogin,
}: {
  route: Extract<NonNullable<Route>, { kind: 'repository' }>;
  /** Opens sign-in; 'unavailable' when the repository is private or missing. */
  onLogin?: (why?: 'unavailable') => void;
}) {
  const t = useT();
  const locale = useLocale();
  const me = useMe().data;
  const repositories = useRepositories().data ?? [];
  const menu = useSideMenu();
  const { username, slug } = route;
  const repositoryQuery = useQuery<PublicRepository>({
    queryKey: ['public-repository', username, slug],
    queryFn: () => api.publicRepository(username, slug),
    retry: false,
  });
  const repositoryMetadata = repositoryQuery.data ?? null;
  // Read again in the background, a repository that is shown stays, whatever the answer is.
  const failure = repositoryMetadata ? null : repositoryQuery.error;
  useNothingHere(saidGone(failure));
  const reposQ = useQuery({
    queryKey: ['repos', repositoryMetadata?.id],
    queryFn: () => api.listRepos(repositoryMetadata!.id),
    enabled: Boolean(repositoryMetadata),
  });
  const repos = reposQ.data ?? [];
  useEffect(() => {
    if (repositoryMetadata && (repositoryMetadata.owner_username !== username || repositoryMetadata.slug !== slug)) {
      replacePath(repositoryPath(repositoryMetadata) + location.search);
    }
  }, [repositoryMetadata, username, slug]);
  const routedRepo = findRepositoryByRoute(route, repos);
  const activeRepo = routedRepo;
  const tab = resolvedRepositoryTab(route);
  useEarlyReads(tab === 'sessions' || tab === undefined ? repositoryMetadata?.context_repo_id : undefined);

  // private or non-existent — Do not leak existence, redirect to login (no setState during render → effect).
  // Any other failure says nothing of the repository: the page says what went wrong, and asks again.
  const notFound = saidGone(failure) || (failure instanceof ApiError && (failure.status === 401 || failure.status === 403));
  useEffect(() => {
    if (notFound) onLogin?.('unavailable');
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when nothing is found; onLogin is a new function in every render.
  }, [notFound]);

  // Signed in: the same words for a private and a missing repository, in the app's header, with a way on.
  if (notFound && !onLogin) {
    return (
      <div className="app ds" lang={locale}>
        <AppBar home="/">{me && <HeaderActions user={me} />}</AppBar>
        <main className="ds-wrap ds-page-main">
          <AccessDenied title={t('common.repositoryUnavailable')} message={t('common.repositoryUnavailableHint')} />
        </main>
      </div>
    );
  }
  // Until the server has answered, the names in the address are what is known.
  const address = repositoryMetadata ?? { id: '', owner_username: username, slug, name: slug };

  const searchable = !failure && (Boolean(activeRepo) || reposQ.isPending);
  const shell = searchable && (tab === 'sessions' || tab === undefined);
  const href = (selection?: AnchoredSelection) => anchoredPath(address, selection);
  const open = repositoryMetadata?.visibility === 'public';
  // A visitor who is not signed in is told what this page is; a reader let in for an emergency, what that means.
  const about = !repositoryMetadata ? null : open ? !me && (
    <p className="ds-small public-about">{t('anchored.publicAbout')} <AppLink href="/">{t('anchored.publicAboutLink')}</AppLink></p>
  ) : <div className="ds-note ds-note-warn" role="note"><b>{t('organization.emergencyReadOnly')}</b><p>{t('organization.emergencySessionNotice')}</p></div>;
  return (
    <div className={`app ds${shell ? ' app-shell' : ''}`} lang={locale}>
      <AppBar home="/" menu={shell ? menu : undefined} tabsLabel={t('dashboard.tabsAria')}
        tabs={[{ href: anchoredPath(address), label: t('dashboard.sessions'), current: tab === 'sessions' || tab === undefined }]}
        crumb={<Breadcrumb key={address.id} owner={address.owner_username} name={address.name} isPrivate={repositoryMetadata ? !open : undefined} badge={open && me ? t('common.publicView') : undefined}
          repositories={me && repositoryMetadata ? repositories : undefined} currentId={address.id} onSelect={(entry) => navigate(repositoryPath(entry))} />}
        search={searchable && <SessionSearch selection={route.anchored} href={href} />}>
        {me && <HeaderActions user={me} />}
        {onLogin && <button type="button" className="app-bar-btn" onClick={() => { navigate('/'); onLogin(); }}>{t('common.signIn')}</button>}
      </AppBar>
      {shell ? (
        // Whoever may view the repository reads its sessions as far as they are pushed.
        <AnchoredView key={`${username}/${slug}`} repo={activeRepo} title={address.name} member={false} selection={route.anchored} href={href} strip={about}
          details={repositoryMetadata && activeRepo && <RepositoryDetails repo={activeRepo} repositoryMetadata={repositoryMetadata} role={null} />} />
      ) : (
        <main className="ds-wrap ds-page-main ds-stack ds-wide">
          <h1>{address.name}</h1>
          {about}
          {failure ? <Failure error={failure} retry={() => void repositoryQuery.refetch()} /> : !repositoryMetadata ? <LoadingNote /> : tab === 'settings' ? (
            <AccessDenied message={onLogin ? `${t('dashboard.repositoryAccessDenied')} ${t('dashboard.signInAsOwner')}` : t('dashboard.repositoryAccessDenied')}
              onSignIn={onLogin ? () => onLogin() : undefined} />
          ) : reposQ.error ? <Failure error={reposQ.error} retry={() => void reposQ.refetch()} /> : <p className="ds-empty">{t('common.noPushedSessions')}</p>}
        </main>
      )}
    </div>
  );
}
