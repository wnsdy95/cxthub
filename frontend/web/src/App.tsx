import { Toast } from './components/Toast';
import { Booting } from './components/Booting';
import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { MutationCache, QueryCache, QueryClient, QueryClientProvider, QueryObserver, useIsFetching, type Query } from '@tanstack/react-query';
import { enterpriseAccessRefusal } from './api';
import { useUiStore } from './store';
import { heldByWeb, repositoryPath, parseRoute, replacePath, findByRoute, navigate } from './route';
import { useMe, useAcceptInvite, useRepositories } from './hooks';
import { useLocale, useT } from './i18n';
import { Login } from './components/Login';
import { EnterpriseFrame, EnterpriseWaiting } from './components/EnterpriseFrame';
import { onDemand } from './components/OnDemand';
import { onPageShows, onPartsRead, pageShows, partsRead } from './onDemand';
import { accountEmail, articles, enterprise, enterpriseJoin, guide, workspace } from './parts';
import { LoadingNote, ReadingStatus } from './components/Skeleton';
import { Landing } from './components/Landing';
import { Pricing } from './components/Pricing';
import { LegalPage } from './components/Legal';
import type { OpenSignIn } from './components/MarketingChrome';
import { NotFound } from './components/NotFound';
import { MaintenanceBand, MaintenancePage, ServerBack, useServerStatus } from './components/Maintenance';
import { Notices } from './components/Notices';
import { AppLink } from './components/AppLink';
import { EntryCard } from './components/EntryCard';
import { Failure } from './components/Failure';
import { isGone } from './entryErrors';
import { loginReason, markSignIn, signInEntry, type SignInMode } from './signIn';
import { repositoryRoleLabel } from './accountText';
import { applyPageMeta, pageMeta } from './pageMeta';
import type { AuthSource } from './telemetry/events';
import type { ArticleSlug } from './articles';
import type { GuideSlug } from './guidePages';

const AccountEmail = onDemand(accountEmail, (file) => file.AccountEmail, AccountEmailWaiting);
const AccountPage = onDemand(workspace, (file) => file.AccountPage, Booting);
const CreateRepositoryPage = onDemand(workspace, (file) => file.CreateRepositoryPage, Booting);
const Dashboard = onDemand(workspace, (file) => file.Dashboard, Booting);
const DeviceApprove = onDemand(workspace, (file) => file.DeviceApprove, Booting);
const GitHubSettingsSaved = onDemand(workspace, (file) => file.GitHubSettingsSaved, Booting);
const InvitationPage = onDemand(workspace, (file) => file.InvitationPage, Booting);
const GUIDES = { en: onDemand(guide.en, (page) => page, Booting), ko: onDemand(guide.ko, (page) => page, Booting) };
const ARTICLES = new Map(articles.map(({ slug, file }) => [slug, onDemand(file, (page) => page, Booting)]));
const MCPConsent = onDemand(workspace, (file) => file.MCPConsent, Booting);
const PublicBrowse = onDemand(workspace, (file) => file.PublicBrowse, Booting);
const SettingChangeRequestPage = onDemand(workspace, (file) => file.SettingChangeRequestPage, Booting);
const UserProfile = onDemand(workspace, (file) => file.UserProfile, Booting);
const EnterpriseProfile = onDemand(enterprise, (file) => file.EnterpriseProfile, EnterpriseWaiting);
const EnterpriseJoinPage = onDemand(enterpriseJoin, (file) => file.EnterpriseJoinPage, EnterpriseJoinWaiting);
const VerificationRefusedPage = onDemand(enterpriseJoin, (file) => file.VerificationRefusedPage, VerificationRefusedWaiting);

/** The guide in the reader's language. */
function Guide(props: { page?: GuideSlug; onSignIn?: OpenSignIn }) {
  const Page = GUIDES[useLocale()];
  return <Page {...props} />;
}

function Article({ slug, ...props }: { slug: ArticleSlug; onSignIn?: OpenSignIn }) {
  const Page = ARTICLES.get(slug)!;
  return <Page {...props} />;
}

function AccountEmailWaiting({ children }: { children?: ReactNode }) {
  const t = useT();
  return <EntryCard title={t('accountEmail.title')}>{children || <LoadingNote />}</EntryCard>;
}

function VerificationRefusedWaiting({ children }: { children?: ReactNode }) {
  const t = useT();
  return <EntryCard title={t('verificationRefused.title')}>{children || <LoadingNote />}</EntryCard>;
}

function EnterpriseJoinWaiting({ children }: { children?: ReactNode }) {
  const t = useT();
  return <EntryCard title={t('enterpriseJoin.titleGeneric')}>{children || <LoadingNote />}</EntryCard>;
}

// A request an Enterprise's Require SSO policy refused, from any query or mutation, is
// announced once on the page with the link to verify, instead of only as each part's error.
function noteEnterpriseAccess(error: unknown) {
  const refusal = enterpriseAccessRefusal(error);
  if (refusal) useUiStore.getState().setEnterpriseAccess(refusal);
}

const queryClient = new QueryClient({
  queryCache: new QueryCache({ onError: noteEnterpriseAccess }),
  mutationCache: new MutationCache({ onError: noteEnterpriseAccess }),
  defaultOptions: { queries: { staleTime: 30_000, refetchOnWindowFocus: false } },
});

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <ReadingStatus />
      <ServerBack />
      <Root />
    </QueryClientProvider>
  );
}

const firstRead = (query: Query) => query.state.data === undefined && query.state.fetchStatus !== 'idle';

/**
 * Whether the server is down, and whether this screen was open before: then it stays as it is. A screen counts as open
 * once its file and all it reads have come, for a moment, or once it says that it shows something while it reads the
 * rest (pageShows); one that was still loading when the server went down never opened.
 */
function useMaintenance(screen: string, ready: boolean) {
  const { phase } = useServerStatus();
  const opened = useRef<string | null>(null);
  const loading = useIsFetching({ predicate: firstRead });
  const here = useSyncExternalStore(onPartsRead, partsRead, partsRead);
  const shows = useSyncExternalStore(onPageShows, pageShows, pageShows);
  useEffect(() => {
    if (phase !== 'up' || !ready || !here || (!shows && queryClient.isFetching({ predicate: firstRead }) > 0)) return;
    const timer = window.setTimeout(() => { opened.current = screen; }, 300);
    return () => window.clearTimeout(timer);
  }, [phase, ready, here, shows, screen, loading]);
  // What was read is kept until the server is back, however long that takes, so that going back shows it.
  useEffect(() => {
    if (phase !== 'down') return;
    const kept = queryClient.getQueryCache().getAll().filter((query) => query.state.data !== undefined)
      .map((query) => new QueryObserver(queryClient, { ...query.options, queryKey: query.queryKey, enabled: false }).subscribe(() => {}));
    return () => { for (const release of kept) release(); };
  }, [phase]);
  return { phase, open: opened.current === screen };
}

function Root() {
  // Cookie session validity is determined by the me query (token is unreadable by JS).
  const me = useMe();
  const t = useT();
  const authed = Boolean(me.data);
  const accept = useAcceptInvite();

  // News about something that just happened, and the page it is shown on: it leaves with the page.
  const [notice, setNotice] = useState<{ text: string; path: string } | null>(null);
  // The sign-in card drawn over a public page: the form it opens in, and whether
  // it appeared because the repository at this address cannot be shown.
  const [forceLogin, setForceLogin] = useState<false | SignInMode>(false);
  // Which button opened the card, for product analytics; a page that needs an account opens it as 'gate'.
  const [signInSource, setSignInSource] = useState<AuthSource>('gate');
  const [repositoryUnavailable, setRepositoryUnavailable] = useState(false);

  // When route type changes (repository ↔ profile, etc.), the Root is re-rendered to dispatch the correct component. Since navigate() synthesizes a popstate event, we subscribe here to re-evaluate on path changes.
  const [, routeTick] = useState(0);
  useEffect(() => {
    const onNav = () => {
      // Back from the sign-in card, or a move to another address, closes it.
      // Opening the card never fires this event, so any move leaves the card's
      // entry, even one onto an older sign-in entry that a reload left behind.
      setForceLogin(false);
      setRepositoryUnavailable(false);
      setNotice((shown) => (shown?.path === location.pathname ? shown : null));
      routeTick((n) => n + 1);
    };
    window.addEventListener('popstate', onNav);
    return () => window.removeEventListener('popstate', onNav);
  }, []);
  // Once signed in, the card's work is done; signing out later shows the page again.
  useEffect(() => {
    if (authed) {
      setForceLogin(false);
      setRepositoryUnavailable(false);
    }
  }, [authed]);

  function openSignIn(mode: SignInMode, source: AuthSource = 'header') {
    markSignIn('pushed', history, location.href);
    setSignInSource(source);
    setForceLogin(mode);
  }
  /** From the page of an e-mail's link, whose address has done its work: the card stands over the start page. */
  function openSignInFromStart() {
    replacePath('/');
    openSignIn('login', 'gate');
  }
  function openSignInForUnavailable() {
    markSignIn('replaced', history, location.href);
    setSignInSource('gate');
    setRepositoryUnavailable(true);
    setForceLogin('login');
  }
  function leaveSignIn() {
    if (signInEntry(history.state) === 'pushed') {
      history.back();
      return;
    }
    setForceLogin(false);
    setRepositoryUnavailable(false);
    navigate('/');
  }

  // Invite link (/invite/<token>): Automatically accept if logged in.
  useEffect(() => {
    if (!authed) return;
    const r = parseRoute();
    if (r?.kind !== 'invite' || r.token.startsWith('ci_')) return;
    accept.mutate(r.token, {
      onSuccess: (w) => {
        replacePath(repositoryPath(w)); // Redirect to the joined repository path (/<owner>/<slug>)
        setNotice({ path: location.pathname, text: w.effective_role
          ? t('app.joinedRepositoryAs', { name: w.name, role: repositoryRoleLabel(t, w.effective_role) })
          : t('app.joinedRepository', { name: w.name }) });
      },
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- accept is not a stable reference; only signing in accepts.
  }, [authed]);

  // The title, description, canonical address and robots rule of the page this render shows (see pageMeta.ts).
  // routedContent() notes whether it drew the sign-in card in place of the page; the boot loader keeps the route's own.
  // The maintenance page writes a title of its own.
  const signInShown = useRef(false);
  const maintenanceShown = useRef(false);
  const nothingHere = useUiStore((state) => state.nothingHere);
  useEffect(() => { if (!maintenanceShown.current) applyPageMeta(pageMeta(parseRoute(), signInShown.current ? 'signIn' : nothingHere ? 'nothing' : 'page')); });

  // Boot loader only during initial session check. Without isFetched, background re-fetches (status='pending' on no data) will unmount the entire subtree, causing a remount loop.
  // A profile address (/<name>) does not wait for it: the page asks for the name alongside /me and fills in its header when /me answers.
  // Nor does the guide or an article: its text is on the page already, from the file of its address, and may not go away again.
  signInShown.current = false;
  const route = parseRoute();
  const own = heldByWeb(route) && !forceLogin;
  const tab = route?.kind === 'repository' || route?.kind === 'repositoryId' ? route.tab ?? 'sessions' : '';
  const { phase, open } = useMaintenance(`${location.pathname}?${tab}${forceLogin ? '#sign-in' : ''}`, me.isFetched);
  const down = phase === 'down';
  maintenanceShown.current = down && !own && !open;
  if (maintenanceShown.current) return <MaintenancePage />;
  if (me.isLoading && !me.isFetched && route?.kind !== 'user' && route?.kind !== 'guide' && route?.kind !== 'article' && !(own && phase !== 'up')) return <Booting />;
  const content = routedContent();
  return (
    <>
      {down && <MaintenanceBand own={own} />}
      {!down && <Notices signedIn={authed} />}
      {content}
      {notice && <Toast status message={notice.text} onClose={() => setNotice(null)} />}
    </>
  );

  function routedContent() {
    const r = parseRoute();
    const reason = loginReason(r, repositoryUnavailable);
    const signIn = () => {
      signInShown.current = true;
      return login;
    };
    const login = (
      <Login
        key={forceLogin || 'login'}
        initialMode={forceLogin || 'login'}
        source={forceLogin ? signInSource : 'gate'}
        reason={reason ? t(reason.key, reason.vars) : undefined}
        onBack={leaveSignIn}
      />
    );
    if (r?.kind === 'notFound') return !authed && forceLogin ? signIn() : <NotFound onSignIn={openSignIn} />;
    if (r?.kind === 'accountEmail') return <AccountEmail key={r.code} code={r.code} forPassword={r.forPassword} onSignIn={openSignInFromStart} />;
    // The same element before /me answers, signed in and signed out, so that /me answering does not draw the page again.
    if (r?.kind === 'user' && (authed || !forceLogin)) return <UserProfile username={r.username} onLogin={() => openSignIn('login', 'profile')} />;
    // The tab GitHub sends back after its App settings were saved: a short note, signed in or not, not a second copy of the connections page.
    if (r?.kind === 'githubConnections' && !forceLogin && new URLSearchParams(location.search).get('result') === 'updated') return <GitHubSettingsSaved />;
    if (!authed) {
      // Non-logged in + /<username>/<slug> → public repository: read-only view (determined by server). /login/device re-renders to approval page after login.
      if (r?.kind === 'mcpConsent') return signIn();
      if (!forceLogin && r?.kind === 'repository') {
        return <PublicBrowse route={r} onLogin={(why) => (why === 'unavailable' ? openSignInForUnavailable() : openSignIn('login'))} />;
      }
      if (!forceLogin && r?.kind === 'pricing') {
        return <Pricing onSignIn={openSignIn} />;
      }
      if (!forceLogin && r?.kind === 'guide') return <Guide page={r.page} onSignIn={openSignIn} />;
      if (!forceLogin && r?.kind === 'article') return <Article slug={r.slug} onSignIn={openSignIn} />;
      if (!forceLogin && r?.kind === 'legal') {
        return <LegalPage key={r.edition ?? r.doc} doc={r.doc} edition={r.edition} lang={r.lang} onSignIn={openSignIn} />;
      }
      if (!forceLogin && r === null) {
        // Home (/) — non-logged in: landing (CLI installation + Sign in/up + feature description). Click Login.
        return <Landing onSignIn={openSignIn} />;
      }
      return signIn();
    }
    // One element for every page of the area: its list stays, and with it the focus of who pressed a link in it.
    if (r?.kind === 'account' || r?.kind === 'githubConnections') return <AccountPage user={me.data!} section={r.kind === 'account' ? r.section : 'github'} create={r.kind === 'account' && r.create} />;
    if (r?.kind === 'repositoryCreate') return <CreateRepositoryPage user={me.data!} />;
    if (r?.kind === 'invite' && r.token.startsWith('ci_')) return <InvitationPage key={r.token} id={r.token} />;
    // A repository's link joins at once; this card stands until it has, or says why it could not.
    if (r?.kind === 'invite') {
      return (
        <EntryCard title={t('app.joinTitle')}>
          {accept.error ? <Failure message={isGone(accept.error) ? t('app.joinGone') : undefined} error={accept.error} /> : <p role="status">{t('app.joining')}</p>}
          {accept.error && <AppLink className="ds-btn ds-btn-1 ds-btn-l" href={`/${encodeURIComponent(me.data!.username)}`}>{t('landing.goRepositories')}</AppLink>}
        </EntryCard>
      );
    }
    if (r?.kind === 'settingRequest') return <SettingChangeRequestPage key={r.id} id={r.id} />;
    if (r?.kind === 'device') return <DeviceApprove code={r.code} />;
    if (r?.kind === 'mcpConsent') return <MCPConsent requestId={r.request} />;
    if (r?.kind === 'pricing') return <Pricing />;
    if (r?.kind === 'guide') return <Guide page={r.page} />;
    if (r?.kind === 'article') return <Article slug={r.slug} />;
    if (r?.kind === 'legal') return <LegalPage key={r.edition ?? r.doc} doc={r.doc} edition={r.edition} lang={r.lang} />;
    if (r?.kind === 'enterprise') return <EnterpriseFrame><EnterpriseProfile slug={r.slug} /></EnterpriseFrame>;
    if (r?.kind === 'verificationRefused') return <VerificationRefusedPage reason={r.reason} enterprise={r.enterprise} />;
    if (r?.kind === 'enterpriseJoin') return <EnterpriseJoinPage key={r.slug} slug={r.slug} />;
    if (r?.kind === 'repository') return <AuthenticatedRepository route={r} />;
    // Home (/) shows landing even in login state — clicking logo does not redirect to repository. (Dashboard mounts only in repository paths, so automatic redirects do not occur)
    if (r === null) return <Landing />;
    return <Dashboard />;
  }
}

function AuthenticatedRepository({ route }: { route: Extract<NonNullable<ReturnType<typeof parseRoute>>, { kind: 'repository' }> }) {
  const repositories = useRepositories();
  const silent = useServerStatus().phase === 'checking';
  if (repositories.isLoading && silent) return <Booting />;
  // The page stands while the list is read, and is the same one when the repository turns out to be in it.
  if (repositories.isLoading || repositories.isError) return <Dashboard />;

  if (findByRoute(route, repositories.data ?? [])) return <Dashboard />;

  // A signed-in non-member still uses the public read-only surface. Routing
  // every authenticated repository URL through Dashboard would redirect away
  // before public visibility and access-denial rules can be evaluated.
  return <PublicBrowse route={route} />;
}
