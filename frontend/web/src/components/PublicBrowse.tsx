// PublicBrowse — Public read-only access for GitHub public repos.
// On entering /<username>/<slug>, if it's a public repository, show the context in read-only mode.
// Its sessions are shown as far as they are pushed.
import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { PublicRepository } from '../types';
import { api } from '../api';
import {
  navigate,
  anchoredPath,
  repositoryPath,
  replacePath,
  findRepositoryByRoute,
  resolvedRepositoryTab,
  type Route,
} from '../route';
import { Logo } from './Logo';
import { LocaleSwitcher } from './LocaleSwitcher';
import { Breadcrumb } from './Breadcrumb';
import { useLocale, useT } from '../i18n';
import { AnchoredView } from './AnchoredView';
import { AccessDenied } from './AccessDenied';
import { AppLink } from './AppLink';
import { useMe, useRepositories } from '../hooks';
import { HeaderActions } from './HeaderActions';
import { RepositorySidebar, RepositorySidebarToggle } from './RepositorySidebar';
import { useUiStore } from '../store';

export function PublicBrowse({
  route,
  onLogin,
}: {
  route: Extract<NonNullable<Route>, { kind: 'repository' }>;
  /** Opens sign-in; 'unavailable' when the repository is private or missing. */
  onLogin?: (why?: 'unavailable') => void;
}) {
  const t = useT();
  const [locale] = useLocale();
  const me = useMe().data;
  const repositories = useRepositories().data ?? [];
  const detailsOpen = useUiStore((state) => state.repositoryDetailsOpen);
  const { username, slug } = route;
  const repositoryQuery = useQuery<PublicRepository>({
    queryKey: ['public-repository', username, slug],
    queryFn: () => api.publicRepository(username, slug),
    retry: false,
  });
  const repositoryMetadata = repositoryQuery.data ?? null;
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
  const tab = resolvedRepositoryTab(route, repos);

  // private or non-existent — Do not leak existence, redirect to login (no setState during render → effect).
  const notFound = !repositoryQuery.isLoading && !repositoryMetadata;
  useEffect(() => {
    if (notFound) onLogin?.('unavailable');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notFound]);

  if (repositoryQuery.isLoading || (notFound && onLogin)) return <div className="loading">…</div>;
  // Signed in: the same words for a private and a missing repository, in the app's header, with a way on.
  if (notFound) {
    return (
      <div className="app" lang={locale}>
        <header className="topbar public-topbar">
          <div className="topbar-left">
            <AppLink className="linkish-logo" href="/" aria-label={t('common.home')}>
              <div className="brand sm">
                <Logo />
              </div>
            </AppLink>
          </div>
          <div className="who">
            <LocaleSwitcher />
            {me && <HeaderActions user={me} />}
          </div>
        </header>
        <main className="main repository-unavailable">
          <AccessDenied title={t('common.repositoryUnavailable')} message={t('common.repositoryUnavailableHint')} />
        </main>
      </div>
    );
  }
  if (!repositoryMetadata) return null;

  return (
    <div className="app" lang={locale}>
      <header className="topbar public-topbar">
        <div className="topbar-left">
          <button className="linkish-logo" onClick={() => navigate('/')} aria-label={t('common.home')}>
            <div className="brand sm">
              <Logo />
            </div>
          </button>
          {repositoryMetadata && (
            <Breadcrumb
              key={repositoryMetadata.id}
              owner={repositoryMetadata.owner_username}
              name={repositoryMetadata.name}
              isPrivate={repositoryMetadata.visibility !== 'public'}
              repositories={me ? repositories : undefined}
              currentId={repositoryMetadata.id}
              onSelect={(entry) => navigate(repositoryPath(entry))}
            />
          )}
        </div>
        <div className="who">
          <LocaleSwitcher />
          {repositoryMetadata.visibility === 'public'
            ? <span className="repository-card-vis public-view-chip">{t('common.publicView')}</span>
            : <span className="vis-chip emergency">{t('organization.emergencyReadOnly')}</span>}
          {activeRepo && <RepositorySidebarToggle />}
          {me && <HeaderActions user={me} />}
          {onLogin && (
            <button
              className="ghost"
              onClick={() => {
                navigate('/');
                onLogin();
              }}
            >
              {t('common.signIn')}
            </button>
          )}
        </div>
      </header>

      <div className={`cols public-cols repository-cols${activeRepo && detailsOpen ? ' has-details' : ''}`}>
        <main className="main">
          <div className="repository-head">
            <h2>
              {repositoryMetadata.name}
              {repositoryMetadata.visibility === 'public'
                ? <span className="repository-card-vis">{t('common.public')}</span>
                : <span className="vis-chip emergency">{t('common.private')}</span>}
            </h2>
            <p className="repository-meta">
              <code>
                {repositoryMetadata.owner_username}/{repositoryMetadata.slug}
              </code>
            </p>
            {repositoryMetadata.visibility !== 'public' && <p className="warn-red">{t('organization.emergencySessionNotice')}</p>}
            {/* A visitor who is not signed in is told what this page is. */}
            {!me && repositoryMetadata.visibility === 'public' && (
              <p className="hint public-about">
                {t('anchored.publicAbout')} <AppLink href="/">{t('anchored.publicAboutLink')}</AppLink>
              </p>
            )}
          </div>

          <nav className="tabs" aria-label={t('dashboard.tabsAria')}>
            <button className={`tab${tab === 'sessions' ? ' on' : ''}`} aria-current={tab === 'sessions' ? 'page' : undefined} onClick={() => navigate(anchoredPath(repositoryMetadata))}>
              {t('dashboard.sessions')}
            </button>
          </nav>

          <section className="panel">
            {tab === 'settings' ? (
              <AccessDenied message={onLogin ? `${t('dashboard.repositoryAccessDenied')} ${t('dashboard.signInAsOwner')}` : t('dashboard.repositoryAccessDenied')}
                onSignIn={onLogin ? () => onLogin() : undefined} />
            ) : activeRepo && (tab === 'sessions' || tab === undefined) ? (
              // Whoever may view the repository reads its sessions as far as they are pushed.
              <AnchoredView key={activeRepo.id} repo={activeRepo} member={false} selection={route.anchored} href={(selection) => anchoredPath(repositoryMetadata, selection)} />
            ) : (
              <div className="empty-box">{t('common.noPushedSessions')}</div>
            )}
          </section>
        </main>
        {activeRepo && <RepositorySidebar key={activeRepo.id} repo={activeRepo} repositoryMetadata={repositoryMetadata} role={null} />}
      </div>
    </div>
  );
}
