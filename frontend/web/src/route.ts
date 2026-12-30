// Canonical product routes are /{owner}/{repository}?tab=.... Exact legacy
// connection paths are resolved by the server, never guessed from tab names.
import { articleOf, type ArticleSlug } from './articles';
import { guidePageOf, type GuideSlug } from './guidePages';
import type { Repo, Repository } from './types';
import type { Locale } from './i18n';
import type { LegalDocument } from './legal';
import { privacyEditionOf, type PrivacyEdition } from './privacyEditions';

type RepositoryAddress = Pick<Repository, 'id' | 'owner_username' | 'slug'>;
const RESERVED = new Set(['invite', 'w', 'login', 'settings', 'pricing', 'legal', 'api', 'assets', 'public', 'admin', 'static', 'cxt', 'connect', 'oauth', 'mcp', 'enterprises', 'install', 'landing', 'guide']);
/** The tabs of a repository. An address that names none shows the sessions tab. */
type RepositoryTab = 'members' | 'connections' | 'sessions' | 'settings';
export type AccountSection = 'organizations' | 'enterprises' | 'account' | 'billing' | 'deletions';
const TABS = new Set<RepositoryTab>(['members', 'connections', 'sessions', 'settings']);
/** What the sessions tab shows. It is the only selection below a tab that the address holds. */
export type AnchoredSelection =
 | { kind: 'all' }
 | { kind: 'held' }
 /** The pushes without a session that still wait for a computer with cxt to report them, and how long they wait. */
 | { kind: 'waiting' }
 | { kind: 'archived' }
 /** What the repository is about, and the settings and secrets its members share. */
 | { kind: 'details' }
 | { kind: 'search'; query: string }
 | { kind: 'commit'; sha: string; /** The commit this one is compared with: what lies between the two is shown. */ base?: string;
   /** Which of the segments that end at the commit is read, and how its conversation is shown when not as a conversation only. */
   segment?: AnchoredSegmentRef; view?: 'prompts' | 'all' }
 | { kind: 'branch'; name: string }
 | { kind: 'worktree'; name: string; machine?: string }
 | { kind: 'pull'; number: number }
 | { kind: 'session'; provider: 'claude' | 'codex'; id: string; segment?: number; rest?: true;
   /** The event a link points to, as a search hit, and how the conversation is shown when not as a conversation only. */
   event?: number; view?: 'prompts' | 'all' };
/** One segment of a session, as an address names it. */
export interface AnchoredSegmentRef { provider: 'claude' | 'codex'; id: string; no: number }
const SEGMENT_REF = /^(claude|codex):([A-Za-z0-9._-]{1,128}):([1-9][0-9]{0,6})$/;
const SESSION_ID = /^[A-Za-z0-9._-]{1,128}$/;
const COMMIT_SHA = /^[0-9a-f]{40}(?:[0-9a-f]{24})?$/;
const PLACE_NAME = /^[^\u0000-\u001f\u007f]{1,256}$/;
/** Why a verification was refused. A code this web does not know reads as `failed`. */
export type VerificationRefusal = 'old_company_sign_in' | 'old_login' | 'failed';
export type Route =
 | { kind: 'repositoryCreate' }
 | { kind: 'account'; section: AccountSection; create?: true }
 | { kind: 'githubConnections' }
 | { kind: 'repository'; username: string; slug: string; tab?: RepositoryTab; anchored?: AnchoredSelection }
 | { kind: 'repositoryId'; id: string; tab?: RepositoryTab; anchored?: AnchoredSelection }
 | { kind: 'user'; username: string }
 | { kind: 'enterprise'; slug: string }
 /** Where a person the enterprise's identity provider provisioned verifies and joins. */
 | { kind: 'enterpriseJoin'; slug: string }
 /** Where the server sends a browser whose identity verification it refused, with a fixed code and the enterprise's ID. */
 | { kind: 'verificationRefused'; reason: VerificationRefusal; enterprise?: string }
 | { kind: 'invite'; token: string }
 | { kind: 'settingRequest'; id: string }
 | { kind: 'device'; code: string }
 /** Where the link of an account e-mail leads: a new password, or an address that is confirmed. */
 | { kind: 'accountEmail'; code: string; forPassword: boolean }
 | { kind: 'mcpConsent'; request: string }
 | { kind: 'pricing' } | { kind: 'guide'; /** One of its pages; without it, the list of them. */ page?: GuideSlug } | { kind: 'article'; slug: ArticleSlug }
 /** `lang` shows the document in that language, whatever the browser's is; no other page reads it. */
 | { kind: 'legal'; doc: LegalDocument; /** An earlier version of the privacy policy. */ edition?: PrivacyEdition; lang?: Locale }
 | { kind: 'notFound' }
 | null;

export function repositoryPath(repository: RepositoryAddress, tab?: RepositoryTab): string {
 const base = repository.owner_username && repository.slug
  ? `/${encodeURIComponent(repository.owner_username)}/${encodeURIComponent(repository.slug)}`
  : `/w/${repository.id}`;
 return tab ? `${base}?tab=${tab}` : base;
}
/** Address of the sessions tab with one selection. Every link to it is built here. */
export function anchoredPath(repository: RepositoryAddress, selection?: AnchoredSelection): string {
 const params = new URLSearchParams({ tab: 'sessions' });
 if (selection?.kind === 'all') params.set('show', 'all');
 if (selection?.kind === 'held') params.set('show', 'held');
 if (selection?.kind === 'waiting') params.set('show', 'waiting');
 if (selection?.kind === 'archived') params.set('show', 'archived');
 if (selection?.kind === 'details') params.set('show', 'details');
 if (selection?.kind === 'search') params.set('q', selection.query);
 if (selection?.kind === 'commit') {
  params.set('commit', selection.sha);
  if (selection.base) params.set('base', selection.base);
  if (selection.segment) params.set('segment', `${selection.segment.provider}:${selection.segment.id}:${selection.segment.no}`);
  if (selection.view) params.set('view', selection.view);
 }
 if (selection?.kind === 'branch') params.set('branch', selection.name);
 if (selection?.kind === 'worktree') {
  params.set('worktree', selection.name);
  if (selection.machine) params.set('machine', selection.machine);
 }
 if (selection?.kind === 'pull') params.set('pull', String(selection.number));
 if (selection?.kind === 'session') {
  params.set('session', `${selection.provider}:${selection.id}`);
  if (selection.segment) params.set('segment', String(selection.segment));
  else if (selection.rest) params.set('segment', 'rest');
  if (selection.event !== undefined) params.set('event', String(selection.event));
  if (selection.view) params.set('view', selection.view);
 }
 return `${repositoryPath(repository)}?${params}`;
}
/** Reads the selection of the sessions tab. A value that is not well formed selects nothing. */
function parseAnchoredSelection(query: URLSearchParams): AnchoredSelection | undefined {
 const session = query.get('session');
 if (session !== null) {
  const split = session.indexOf(':');
  const provider = session.slice(0, split), id = session.slice(split + 1);
  if ((provider !== 'claude' && provider !== 'codex') || !SESSION_ID.test(id)) return undefined;
  const raw = query.get('segment');
  // A segment is named by its number; "rest" names the part after the last commit.
  const segment = raw !== null && /^[1-9][0-9]{0,6}$/.test(raw) ? { segment: Number(raw) } : raw === 'rest' ? { rest: true as const } : {};
  const event = query.get('event');
  const view = query.get('view');
  return { kind: 'session', provider, id, ...segment, ...(event !== null && /^(0|[1-9][0-9]{0,8})$/.test(event) ? { event: Number(event) } : {}),
   ...(view === 'prompts' || view === 'all' ? { view } : {}) };
 }
 const commit = query.get('commit');
 if (commit !== null) {
  // The beginning of a number, as Git prints it, opens the search for it.
  if (/^[0-9a-f]{7,39}$/i.test(commit)) return { kind: 'search', query: commit };
  if (!COMMIT_SHA.test(commit)) return undefined;
  const base = query.get('base');
  const segment = SEGMENT_REF.exec(query.get('segment') ?? '');
  const view = query.get('view');
  return { kind: 'commit', sha: commit, ...(base !== null && COMMIT_SHA.test(base) ? { base } : {}),
   ...(segment ? { segment: { provider: segment[1] as 'claude' | 'codex', id: segment[2], no: Number(segment[3]) } } : {}),
   ...(view === 'prompts' || view === 'all' ? { view } : {}) };
 }
 const pull = query.get('pull');
 if (pull !== null) return /^[1-9][0-9]{0,8}$/.test(pull) ? { kind: 'pull', number: Number(pull) } : undefined;
 const branch = query.get('branch');
 if (branch !== null) return PLACE_NAME.test(branch) ? { kind: 'branch', name: branch } : undefined;
 const worktree = query.get('worktree');
 if (worktree !== null) {
  if (!PLACE_NAME.test(worktree)) return undefined;
  const machine = query.get('machine');
  return { kind: 'worktree', name: worktree, ...(machine && PLACE_NAME.test(machine) ? { machine } : {}) };
 }
 const search = query.get('q');
 if (search !== null) return search.trim() !== '' && search.length <= 256 ? { kind: 'search', query: search } : undefined;
 const show = query.get('show');
 return show === 'all' || show === 'held' || show === 'waiting' || show === 'archived' || show === 'details' ? { kind: show } : undefined;
}
export function enterprisePath(slug: string): string { return `/enterprises/${encodeURIComponent(slug)}`; }
export function enterpriseJoinPath(slug: string): string { return `${enterprisePath(slug)}/join`; }
export function accountPath(section: AccountSection): string { return `/settings/${section}`; }
export function repositoryCreationPath(): string { return '/settings/repositories/new'; }
export function accountCreationPath(section: 'organizations' | 'enterprises'): string { return `${accountPath(section)}/new`; }
export function invitePath(token: string): string { return `/invite/${encodeURIComponent(token)}`; }
/** Pages the web holds itself. They open without the server. */
export const heldByWeb = (route: Route): boolean => route === null || route.kind === 'pricing' || route.kind === 'guide' || route.kind === 'article' || route.kind === 'legal' || route.kind === 'accountEmail';
export function parseRoute(pathname: string = location.pathname, search: string = typeof location === 'undefined' ? '' : location.search): Route {
 let segments: string[];
 try { segments = pathname.split('/').filter(Boolean).map(decodeURIComponent); }
 catch { return { kind: 'notFound' }; }
 if (segments.length === 0) return null;
 if (segments.some((part) => part === '.' || part === '..' || part.includes('/') || part.includes('\\'))) return { kind: 'notFound' };
 const query = new URLSearchParams(search);
 if (segments[0] === 'settings') {
  const section = segments[1];
  if (segments.length === 3 && section === 'repositories' && segments[2] === 'new') return { kind: 'repositoryCreate' };
  if (segments.length === 3 && section === 'requests') return { kind: 'settingRequest', id: segments[2] };
  const refused = query.get('refused');
  if (segments.length === 2 && section === 'enterprises' && refused !== null) {
   const enterprise = query.get('enterprise');
   return { kind: 'verificationRefused', reason: refused === 'old_company_sign_in' || refused === 'old_login' ? refused : 'failed', ...(enterprise ? { enterprise } : {}) };
  }
  if (segments.length === 2 && (section === 'account' || section === 'organizations' || section === 'enterprises' || section === 'billing' || section === 'deletions')) return { kind: 'account', section };
  if (segments.length === 3 && segments[2] === 'new' && (section === 'organizations' || section === 'enterprises')) return { kind: 'account', section, create: true };
  return { kind: 'notFound' };
 }
 if (segments[0] === 'pricing' && segments.length === 1) return { kind: 'pricing' };
 if (segments[0] === 'guide' && segments.length === 1) return { kind: 'guide' };
 if (segments[0] === 'guide' && segments.length === 2) {
  const page = guidePageOf(segments[1]), article = articleOf(segments[1]);
  if (page) return { kind: 'guide', page: page.slug };
  if (article) return { kind: 'article', slug: article.slug };
 }
 if (segments[0] === 'legal' && (segments[1] === 'terms' || segments[1] === 'refund' || segments[1] === 'privacy')) {
  const edition = segments.length === 3 && segments[1] === 'privacy' ? privacyEditionOf(segments[2]) : undefined;
  const lang = query.get('lang');
  if (segments.length === 2 || edition) return { kind: 'legal', doc: segments[1], ...(edition ? { edition } : {}), ...(lang === 'ko' || lang === 'en' ? { lang } : {}) };
 }
 if (segments[0] === 'enterprises' && segments.length === 2) return { kind: 'enterprise', slug: segments[1] };
 if (segments[0] === 'enterprises' && segments.length === 3 && segments[2] === 'join') return { kind: 'enterpriseJoin', slug: segments[1] };
 if (segments[0] === 'invite' && segments.length === 2) return { kind: 'invite', token: segments[1] };
 if (segments[0] === 'login' && segments[1] === 'device' && segments.length === 2) return { kind: 'device', code: query.get('code') ?? '' };
 // The query is Firebase's own: it adds the code to the address that its console names.
 if (segments[0] === 'login' && segments[1] === 'email' && segments.length === 2) return { kind: 'accountEmail', code: query.get('oobCode') ?? '', forPassword: query.get('mode') === 'resetPassword' };
 if (segments[0] === 'connect' && segments[1] === 'github' && segments.length === 2) return { kind: 'githubConnections' };
 if (segments[0] === 'connect' && segments[1] === 'mcp' && segments.length === 2) return { kind: 'mcpConsent', request: query.get('request') ?? '' };
 const rawTab = query.get('tab');
 // The sessions tab is where an address without a tab leads. An address of the earlier On Hold tab leads to the
 // list of the same name inside it.
 const sessions = rawTab === null || rawTab === 'sessions' || rawTab === 'onhold' || !TABS.has(rawTab as RepositoryTab);
 const anchored = !sessions ? undefined : rawTab === 'onhold' ? { kind: 'held' as const } : parseAnchoredSelection(query);
 const tab = sessions
  ? { ...(rawTab === 'sessions' || rawTab === 'onhold' ? { tab: 'sessions' as const } : {}), ...(anchored ? { anchored } : {}) }
  : { tab: rawTab as RepositoryTab };
 if (segments[0] === 'w' && segments.length === 2) return { kind: 'repositoryId', id: segments[1], ...tab };
 // No name holds a dot (Slugify, backend/internal/domain/identity.go).
 if (RESERVED.has(segments[0]) || segments[0].includes('.')) return { kind: 'notFound' };
 if (segments.length === 1) return { kind: 'user', username: segments[0] };
 if (segments.length > 3 || segments[2] === '-') return { kind: 'notFound' };
 // A three-segment address is accepted only if the backend has this exact
 // historical alias. PublicBrowse redirects its resolved canonical address.
 return { kind: 'repository', username: segments[0], slug: segments.slice(1).join('/'), ...tab };
}
export function findByRoute(route: Route, list: Repository[]): Repository | undefined {
 if (route?.kind === 'repositoryId') return list.find((repository) => repository.id === route.id);
 if (route?.kind === 'repository') return list.find((repository) => repository.owner_username === route.username && repository.slug === route.slug);
 return undefined;
}
export function findRepositoryByRoute(route: Route, list: Repo[]): Repo | undefined {
 if (route?.kind !== 'repository' && route?.kind !== 'repositoryId') return undefined;
 return list.length === 1 ? list[0] : undefined;
}
/** The tab an address shows. An address of a repository that names none shows the sessions tab. */
export function resolvedRepositoryTab(route: Route): RepositoryTab | undefined {
 return route?.kind === 'repository' || route?.kind === 'repositoryId' ? route.tab ?? 'sessions' : undefined;
}
function notifyRoute(): void { window.dispatchEvent(new PopStateEvent('popstate')); }
export function navigate(path: string): void { history.pushState(null, '', path); notifyRoute(); }
export function replacePath(path: string): void { history.replaceState(null, '', path); notifyRoute(); }
export function upgradeLegacyHash(): void { if (location.hash.startsWith('#/')) history.replaceState(null, '', location.hash.slice(1)); }
