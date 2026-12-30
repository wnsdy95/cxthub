// Backend cxtd REST client.
//
// Authentication uses HttpOnly session cookies — JS does not store or attach tokens.
// All requests include 'credentials: 'include' to automatically send cookies to the browser.
// Exception: exchangeSession only sends the IDP token in the Authorization header once,
// and the server sets the session cookie in the Set-Cookie response.
import type { StorageUsageReport, User, Repository, PublicRepository, RepositoryPatch, Membership, Invite, Repo, SettingsUpload, Organization, PublicOrganization, OrganizationMembership, OrganizationPolicy, OrganizationAuditEvent, OrganizationRole } from './types';
import type { DocFragmentPage, GitHubRepositoryConnection, PublicNamespace, PublicProfile, PushOriginView, TokenActivity } from './types';
import { DOCUMENT_DETAIL_BYTES, DOCUMENT_FRAGMENT_BYTES, DOCUMENT_FRAGMENT_RESPONSE_BYTES, DOCUMENT_PAGE_BYTES, readDocumentResponse, scheduleCount, scheduleDocumentRead } from './documentReads';
import { isServerAnswer, outageAt } from './maintenance';
import { confirmDown, serverBack, serverStatus, serverTime } from './serverStatus';
import { translate } from './i18n';
import { DOCUMENT_VISIBLE_MESSAGES, validateAnchoredEventPage, validateDocFragment, type AnchoredEventPage } from './documentPaging';

// Default is same-origin relative path (/api/v1). Dev uses Vite proxy, prod assumes same-domain deployment.
// To serve from a different origin, use an absolute URL with VITE_API_BASE, but cookies must be same-site.
const BASE = (import.meta.env.VITE_API_BASE as string | undefined) ?? '/api/v1';

interface SessionResponse {
  user: User;
  expires_at: string;
  /** Present, and true, only when this sign-in created the account. */
  account_created?: boolean;
  /** Present, and true, only when the sign-in asked for it and the account's other browsers were signed out. */
  others_ended?: boolean;
}

export interface OAuthConsentRequest {
  id: string;
  client_name: string;
  scope: string;
  resource: string;
  redirect_uri: string;
  expires_at: string;
}

export class ApiError extends Error {
  constructor(message: string, public readonly code: string, public readonly status: number, public readonly retryAfterMs?: number, public readonly details?: Record<string, unknown>) { super(message); }
}

/** A repository request an Enterprise's Require SSO (or Require MFA) policy refused, with where to verify. */
export interface EnterpriseAccessRefusal { enterprise: string; reason: 'sso' | 'mfa'; verifyPath: string }

/**
 * The refusal an error carries when an Enterprise access policy refused the request's credential.
 * Only a same-site path under /enterprises/ is accepted as the verification page.
 */
export function enterpriseAccessRefusal(error: unknown): EnterpriseAccessRefusal | undefined {
  if (!(error instanceof ApiError) || (error.code !== 'enterprise_sso_required' && error.code !== 'enterprise_mfa_required')) return undefined;
  const enterprise = typeof error.details?.enterprise === 'string' ? error.details.enterprise : '';
  const verifyPath = typeof error.details?.verify_path === 'string' ? error.details.verify_path : '';
  if (!enterprise || !verifyPath.startsWith('/enterprises/') || verifyPath.startsWith('//')) return undefined;
  return { enterprise, reason: error.code === 'enterprise_mfa_required' ? 'mfa' : 'sso', verifyPath };
}

/** The name asked for is the old address of a repository that moved away: giving it takes the address over. */
export const addressInUse = (error: unknown): boolean => error instanceof ApiError && error.code === 'repository_address_in_use';

export class ApiTransportError extends Error {}

/** A write while the server is down. Its message is for the reader: whether anything was sent, in the page's language. */
export class ServerDownError extends ApiError {
  constructor(sent: boolean) {
    const locale = document.documentElement.lang === 'ko' ? 'ko' : 'en';
    const planned = serverStatus().windows.length > 0 && outageAt(serverStatus().windows, serverTime()).kind !== 'unplanned';
    super(translate(locale, sent ? 'maintenance.cutOff' : planned ? 'maintenance.notSentPlanned' : 'maintenance.notSent'), 'server_down', 503);
  }
}
/** The failures that are not an answer of our server: they raise the question whether it is down. */
const notOurs = new WeakSet<Error>();

export function parseRetryAfter(value: string | null, now = Date.now()): number | undefined {
  if (!value?.trim()) return undefined;
  const trimmed = value.trim();
  if (/^\d+$/.test(trimmed)) {
    const delay = Number(trimmed) * 1000;
    return Number.isSafeInteger(delay) ? delay : undefined;
  }
  if (!/^[A-Za-z]{3}, /.test(trimmed)) return undefined;
  const timestamp = Date.parse(trimmed);
  return Number.isFinite(timestamp) ? Math.max(0, timestamp - now) : undefined;
}

async function readTransport<T>(read: () => Promise<T>): Promise<T> {
  try { return await read(); }
  catch (error) {
    if (error instanceof TypeError) throw new ApiTransportError(error.message, { cause: error });
    throw error;
  }
}

/**
 * One request. While the server is down a read waits until it is back, so an open page keeps what it shows and goes on
 * by itself; a write is refused before it is sent, and is never sent later on its own.
 */
async function call<T>(method: string, path: string, body?: unknown, idpToken?: string, signal?: AbortSignal, maxBytes?: number, additionalHeaders?: Record<string, string>): Promise<T> {
  const reads = method === 'GET';
  for (;;) {
    if (serverStatus().phase === 'down') {
      if (!reads) throw new ServerDownError(false);
      await serverBack(signal);
    }
    try {
      return await send<T>(method, path, body, idpToken, signal, maxBytes, additionalHeaders);
    } catch (error) {
      const unanswered = error instanceof ApiTransportError || (error instanceof ApiError && notOurs.has(error));
      if (!unanswered || !(await confirmDown())) throw error;
      // It may have been carried out before the server stopped, so it is not said that nothing was sent.
      if (!reads) throw new ServerDownError(true);
    }
  }
}

/** A text as UTF-8 in hexadecimal. A firewall reads base64 in an address as well. */
const hexadecimal = (text: string): string =>
  Array.from(new TextEncoder().encode(text), (byte) => byte.toString(16).padStart(2, '0')).join('');

/**
 * Whether something in front of our server refused the request. A firewall there reads it, and can take an example in a text
 * about code, such as ${env:HOME}, for an attack. Our server's own refusals are JSON.
 */
const refusedOnTheWay = (res: Response): boolean => res.status === 403 && !(res.headers.get('Content-Type') ?? '').toLowerCase().includes('json');

/** The answer to a request refused on the way, sent once more with its body packed, which such a firewall does not read as text. */
async function sendPacked(url: string, request: RequestInit & { body: string }, refused: Response): Promise<Response> {
  if (typeof CompressionStream === 'undefined') return refused;
  const body = await new Response(new Blob([request.body]).stream().pipeThrough(new CompressionStream('gzip'))).blob();
  const answer = await fetch(url, { ...request, headers: { ...(request.headers as Record<string, string>), 'Content-Encoding': 'gzip' }, body });
  // A server from before it unpacked bodies reads the first byte of one as JSON.
  const unread = answer.status === 400 && (await answer.clone().text()).includes('\\x1f');
  return unread || refusedOnTheWay(answer) ? refused : answer;
}

async function send<T>(method: string, path: string, body?: unknown, idpToken?: string, signal?: AbortSignal, maxBytes?: number, additionalHeaders?: Record<string, string>): Promise<T> {
  // Compatibility declaration only; cookies continue to carry authentication.
  // Every repository ID the web sends is one the server gave it: a repository
  // whose first address another repository took over is still reached by it.
  const headers: Record<string, string> = {'X-Cxt-Doc-Identities': 'cxt-manifest-sha256-v1', 'X-Cxt-Repo-Id-Source': 'server', ...additionalHeaders};
  if (method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS') headers['X-Cxt-CSRF'] = '1';
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (idpToken) headers['Authorization'] = `Bearer ${idpToken}`; // Only used for exchangeSession
  const res = await readTransport(async () => {
    const request = {
      method,
      signal,
      headers,
      credentials: 'include' as const, // HttpOnly session cookie exchange
      body: body !== undefined ? JSON.stringify(body) : undefined,
    };
    const answer = await fetch(BASE + path, request);
    return request.body !== undefined && refusedOnTheWay(answer) ? sendPacked(BASE + path, { ...request, body: request.body }, answer) : answer;
  });
  if (!res.ok) {
    let detail = `${res.status} ${res.statusText}`;
    let code = '';
    let details: Record<string, unknown> | undefined;
    let answer: unknown;
    try {
      const e = (maxBytes === undefined ? await res.json() : JSON.parse(await readDocumentResponse(res, maxBytes))) as { error?: { message?: string; code?: string; details?: unknown } };
      answer = e;
      code = e?.error?.code ?? '';
      if (e?.error?.message) detail = e.error.message;
      if (e?.error?.details && typeof e.error.details === 'object' && !Array.isArray(e.error.details)) details = e.error.details as Record<string, unknown>;
    } catch {
      /* non-JSON error body */
    }
    const failure = new ApiError(detail, code, res.status, parseRetryAfter(res.headers.get('Retry-After')), details);
    if (!isServerAnswer(res, answer)) notOurs.add(failure);
    throw failure;
  }
  const text = maxBytes === undefined ? await readTransport(() => res.text()) : await readDocumentResponse(res, maxBytes);
  return (text ? JSON.parse(text) : null) as T;
}

/** The fields of PATCH /me; each one present is changed. */
export type UserPatch = { username?: string; nickname?: string; avatar?: string; show_token_activity?: boolean; show_computer_name?: boolean; marketing_consent?: boolean };

const ISO_DATE = /^\d{4}-\d{2}-\d{2}$/;

/** Checks the shape of a token activity answer, so a malformed one shows as an error instead of breaking the page. */
export function validateTokenActivity(value: unknown): TokenActivity {
  const invalid = () => new Error('Invalid token activity response');
  if (!value || typeof value !== 'object') throw invalid();
  const body = value as Partial<Record<keyof TokenActivity, unknown>>;
  const isDate = (text: unknown): text is string => typeof text === 'string' && ISO_DATE.test(text);
  const rawDays = body.days ?? [];
  if ((body.view !== 'uploader' && body.view !== 'open') || !isDate(body.from) || !isDate(body.to) || !Array.isArray(rawDays)) throw invalid();
  const days: TokenActivity['days'] = rawDays.map((entry: unknown) => {
    const day = entry as Partial<Record<'date' | 'tokens' | 'estimated', unknown>> | null;
    if (!day || !isDate(day.date) || typeof day.tokens !== 'number' || !Number.isFinite(day.tokens) || day.tokens < 0) throw invalid();
    return { date: day.date, tokens: day.tokens, ...(day.estimated === true ? { estimated: true } : {}) };
  });
  const total = typeof body.total === 'number' && Number.isFinite(body.total) ? body.total : days.reduce((sum, day) => sum + day.tokens, 0);
  return { measure: 'output_tokens', view: body.view, tz: typeof body.tz === 'string' ? body.tz : 'UTC', from: body.from, to: body.to, days, total, hidden: body.hidden === true };
}

/**
 * A profile address asked as a server from before GET /public/namespaces/{slug} answers it: the organization
 * and the person at once, the organization first when both answer, as that read does. The person's error is the
 * page's, so an unknown name stays not found.
 */
async function publicNamespaceOfTwoReads(slug: string): Promise<PublicNamespace> {
  const [organization, profile] = await Promise.allSettled([api.publicOrganization(slug), api.publicUser(slug)]);
  if (organization.status === 'fulfilled') return { kind: 'organization', ...organization.value };
  if (profile.status === 'fulfilled') return { kind: 'user', ...profile.value };
  throw profile.reason;
}

function anchoredSessionPath(repoId: string, provider: string, sessionId: string) {
  return `/repos/${encodeURIComponent(repoId)}/anchored-sessions/${encodeURIComponent(provider)}/${encodeURIComponent(sessionId)}`;
}

export const api = {
  githubOverview: () => call<import('./github').GitHubOverview>('GET', '/github/connections'),
  githubStart: (namespace_id = '', installation_id = 0) => call<{ url: string }>('POST', '/github/requests', { namespace_id, installation_id }),
  /** Verifies the person's own account on GitHub, after the page said what its teams may give. */
  githubVerify: () => call<{ url: string }>('POST', '/github/requests', { team_access: true }),
  githubAllowTeamAccess: () => call<{ saved: boolean }>('POST', '/github/identity/team-access', {}),
  githubUnlink: () => call<{ unlinked: boolean }>('DELETE', '/github/identity'),
  githubEdit: (namespace: string, edit: import('./github').GitHubEdit) => call<{ saved: boolean }>('POST', `/github/connections/${encodeURIComponent(namespace)}`, edit),
  githubEnterprise: (id: string) => call<import('./github').EnterpriseGitHubConnection[]>('GET', `/enterprises/${encodeURIComponent(id)}/github-connections`),

 mcpApplications: () => call<import('./types').MCPApplication[]>('GET', '/me/mcp-applications'),
 revokeMCPApplication: (id:string) => call('DELETE', `/me/mcp-applications/${encodeURIComponent(id)}`),
 accountAudit: () => call<import('./types').AccountAuditEvent[]>('GET', '/me/audit'),
 renameSpace: (kind: 'organization' | 'enterprise', id: string, expected_slug: string, slug: string) => call<{path:string}>('POST', `/${kind}s/${encodeURIComponent(id)}/rename`, {expected_slug,slug}),
 /** Asks another creator to take a repository; nothing moves until it accepts. */
 requestRepositoryTransfer: (repository: Repository, destination: string) => call<import('./types').RepositoryTransfer>('POST', `/repositories/${encodeURIComponent(repository.id)}/transfer-requests`, {destination,expected_namespace_id:repository.owner_namespace_id,expected_slug:repository.slug}),
 /** The open (or latest recently answered) transfer request of a repository, for its owners. */
 repositoryTransferRequest: (repositoryId: string) => call<{ request: import('./types').RepositoryTransfer | null; repository_bytes?: number }>('GET', `/repositories/${encodeURIComponent(repositoryId)}/transfer-request`),
 repositoryTransfers: () => call<import('./types').RepositoryTransfers>('GET', '/me/repository-transfers'),
 acceptRepositoryTransfer: (id: string) => call<Repository>('POST', `/repository-transfers/${encodeURIComponent(id)}/accept`, {}),
 answerRepositoryTransfer: (id: string, action: 'decline' | 'cancel') => call<import('./types').RepositoryTransfer>('POST', `/repository-transfers/${encodeURIComponent(id)}/${action}`, {}),
 invitationInbox: () => call<import('./types').CollaborationInvitation[]>('GET', '/me/invitations'),
 getCollaborationInvitation: (id: string) => call<import('./types').CollaborationInvitation>('GET', `/invitations/${encodeURIComponent(id)}`),
 listCollaborationInvitations: (kind: 'organization' | 'enterprise', id: string) => call<import('./types').CollaborationInvitation[]>('GET', `/${kind}s/${encodeURIComponent(id)}/invitations`),
 createCollaborationInvitation: (kind: 'organization' | 'enterprise', id: string, recipient: string, role: OrganizationRole) => call<import('./types').CollaborationInvitation>('POST', `/${kind}s/${encodeURIComponent(id)}/invitations`, { recipient, role }),
 actOnCollaborationInvitation: (id: string, action: 'accept' | 'decline' | 'revoke' | 'resend') => call<import('./types').CollaborationInvitation>('POST', `/invitations/${encodeURIComponent(id)}/${action}`, {}),
  notifications: (repository: string, signal?: AbortSignal) => call<import('./types').NotificationJob[]>('GET', `/repositories/${encodeURIComponent(repository)}/notifications`, undefined, undefined, signal),
  retryNotification: (repository: string, id: string) => call('POST', `/repositories/${encodeURIComponent(repository)}/notifications/${encodeURIComponent(id)}/retry`, {}),
  storageUsage: (namespace: string, month: string, signal?: AbortSignal) => call<StorageUsageReport>('GET', `${namespace === 'self' ? '/me' : '/namespaces/' + encodeURIComponent(namespace)}/storage?month=${encodeURIComponent(month)}`, undefined, undefined, signal),
  repositoryStorage: (repositoryId: string, signal?: AbortSignal) => call<import('./billing').RepositoryStorage>('GET', `/repositories/${encodeURIComponent(repositoryId)}/storage`, undefined, undefined, signal),
  reconcileStorage: (namespace: string) => call<{ reconciled: boolean }>('POST', `${namespace === 'self' ? '/me' : '/namespaces/' + encodeURIComponent(namespace)}/storage/reconcile`, {}),
  /** The public price list. A server without billing answers 503 billing_unavailable. */
  billingPlans: (signal?: AbortSignal) => call<import('./billing').BillingCatalog>('GET', '/billing/plans', undefined, undefined, signal),
  billing: (signal?: AbortSignal) => call<import('./billing').BillingOverview>('GET', '/billing', undefined, undefined, signal),
  /**
   * Creates a repository's, a space's or an enterprise's subscription at PayPal; the browser then goes to approve_url. No amount is sent: the server's plan holds the price.
   * quantity is Basic's or Pro's seats, or Enterprise's bundles; 0 leaves it to what the subject's people need (the server buys at least that).
   */
  billingCheckout: (subject: import('./billing').BillingSubject, tier: import('./billing').PaidTier, interval: import('./billing').BillingInterval, quantity = 0) =>
    call<import('./billing').BillingRedirect>('POST', '/billing/checkout', quantity > 0 ? { subject, tier, interval, quantity } : { subject, tier, interval }),
  billingConfirm: (subscription_id: string) => call<import('./billing').BillingOverview>('POST', '/billing/confirm', { subscription_id }),
  billingCancel: (subject: import('./billing').BillingSubject) => call<import('./billing').BillingOverview>('POST', '/billing/cancel', { subject }),
  billingTrial: (subject: import('./billing').BillingSubject, tier: import('./billing').TrialTier, answers: import('./trialAnswers').TrialAnswers, /** The consent to advertising by e-mail; left out, it stays as it is. */ marketing?: boolean) =>
    call<import('./billing').BillingOverview>('POST', '/billing/trial', { subject, tier, answers, marketing }),
  /** Basic, Pro or Enterprise: asks PayPal to change the seats or bundles (at least what the people need); the subscriber approves at approve_url when set. */
  billingQuantity: (subject: import('./billing').BillingSubject, quantity: number) => call<import('./billing').BillingRedirect>('POST', '/billing/quantity', { subject, quantity }),
  anchoredSessions: (repoId: string, signal?: AbortSignal) =>
    call<import('./types').AnchoredSessionSummary[]>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-sessions`, undefined, undefined, signal),
  anchoredSession: (repoId: string, provider: string, sessionId: string, signal?: AbortSignal) =>
    call<import('./types').AnchoredSession>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-sessions/${encodeURIComponent(provider)}/${encodeURIComponent(sessionId)}`, undefined, undefined, signal),
  anchoredCommit: (repoId: string, sha: string, signal?: AbortSignal) =>
    call<import('./types').AnchoredCommitSegment[]>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-commits/${encodeURIComponent(sha)}`, undefined, undefined, signal),
  /** Whether the caller shows teammates what is not pushed. A server that cannot show it answers 404. */
  restShare: (repoId: string, signal?: AbortSignal) =>
    call<import('./types').RestShareState>('GET', `/repos/${encodeURIComponent(repoId)}/rest-share`, undefined, undefined, signal),
  setRestShare: (repoId: string, on: boolean) =>
    call<import('./types').RestShareState>('PUT', `/repos/${encodeURIComponent(repoId)}/rest-share`, { on }),
  /** The summaries written at a commit that the caller may read. */
  setAnchoredSessionArchived: (repoId: string, provider: string, sessionId: string, archived: boolean) =>
    call<import('./types').AnchoredSessionArchive>('PUT', `/repos/${encodeURIComponent(repoId)}/anchored-sessions/${encodeURIComponent(provider)}/${encodeURIComponent(sessionId)}/archive`, { archived }),
  anchoredCommitSummaries: (repoId: string, sha: string, signal?: AbortSignal) =>
    call<import('./types').AnchoredSummary[]>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-commits/${encodeURIComponent(sha)}/summaries`, undefined, undefined, signal),
  /** Looks for a query in what the sessions tab shows, as far as the caller may read it. */
  anchoredSearch: async (repoId: string, query: string, signal?: AbortSignal) => {
    const search = (asked: string) =>
      call<import('./types').AnchoredSearchResult>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-search?${asked}`, undefined, undefined, signal);
    try {
      return await search(`q=${encodeURIComponent(query)}`);
    } catch (error) {
      // Refused on the way for what is looked for (refusedOnTheWay).
      const onTheWay = (failure: unknown) => failure instanceof ApiError && failure.status === 403 && failure.code === '';
      if (!onTheWay(error)) throw error;
      try {
        return await search(`q_hex=${hexadecimal(query)}`);
      } catch (again) {
        // A server from before q_hex finds the query missing (422).
        throw onTheWay(again) || again instanceof ApiError && again.status === 422 ? error : again;
      }
    }
  },
  branchLifetimes: (repoId: string, signal?: AbortSignal) =>
    call<import('./types').BranchLifetime[]>('GET', `/repos/${encodeURIComponent(repoId)}/branch-lifetimes`, undefined, undefined, signal),
  /** A page of a session's conversation, read by the session: the server holds it to what the caller may read. */
  anchoredEvents: (repoId: string, provider: string, sessionId: string, offset: number, signal?: AbortSignal) =>
    scheduleDocumentRead(async () => {
      const params = new URLSearchParams({ offset: String(offset), limit: String(DOCUMENT_VISIBLE_MESSAGES) });
      const page = await call<AnchoredEventPage>('GET', `${anchoredSessionPath(repoId, provider, sessionId)}/events?${params}`, undefined, undefined, signal, DOCUMENT_PAGE_BYTES);
      return validateAnchoredEventPage(page, offset, DOCUMENT_VISIBLE_MESSAGES);
    }, signal),
  /** One event of a session's conversation in full, for a body its page deferred. */
  anchoredEvent: (repoId: string, provider: string, sessionId: string, index: number, signal?: AbortSignal) =>
    scheduleDocumentRead(async () => {
      const page = await call<AnchoredEventPage>('GET', `${anchoredSessionPath(repoId, provider, sessionId)}/events?view=raw&offset=${index}&limit=1`, undefined, undefined, signal, DOCUMENT_DETAIL_BYTES);
      const checked = validateAnchoredEventPage(page, index, 1);
      if (checked.events.length !== 1) throw new Error('Invalid session conversation event');
      return checked.events[0];
    }, signal),
  anchoredEventFragment: (repoId: string, provider: string, sessionId: string, index: number, offset: number, signal?: AbortSignal) =>
    scheduleDocumentRead(async () => {
      const params = new URLSearchParams({ index: String(index), offset: String(offset), budget: String(DOCUMENT_FRAGMENT_BYTES) });
      const page = await call<DocFragmentPage>('GET', `${anchoredSessionPath(repoId, provider, sessionId)}/event-fragments?${params}`, undefined, undefined, signal, DOCUMENT_FRAGMENT_RESPONSE_BYTES);
      return validateDocFragment(page, index, offset);
    }, signal),
  /** Which MCP servers and skills the events from `offset` up to `end` called: one answer, which can stop before `end` (readToolsUsed). */
  anchoredTools: (repoId: string, provider: string, sessionId: string, offset: number, end: number, signal?: AbortSignal) =>
    scheduleCount(() => call<import('./toolsUsed').ToolsCounted>('GET', `${anchoredSessionPath(repoId, provider, sessionId)}/tools?offset=${offset}&end=${end}`,
      undefined, undefined, signal, DOCUMENT_PAGE_BYTES), signal),
  anchoredSessionCalls: (repoId: string, provider: string, sessionId: string, signal?: AbortSignal) =>
    call<import('./types').AnchoredAgentCall[]>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-sessions/${encodeURIComponent(provider)}/${encodeURIComponent(sessionId)}/calls`, undefined, undefined, signal),
  anchoredNotes: (repoId: string, signal?: AbortSignal) =>
    call<import('./types').AnchoredNote[]>('GET', `/repos/${encodeURIComponent(repoId)}/anchored-notes`, undefined, undefined, signal),
  createAnchoredNote: (repoId: string, target: import('./types').AnchoredNoteTarget, body: string) =>
    call<import('./types').AnchoredNote>('POST', `/repos/${encodeURIComponent(repoId)}/anchored-notes`, { target, body }),
  updateAnchoredNote: (repoId: string, noteId: string, body: string) =>
    call<import('./types').AnchoredNote>('PUT', `/repos/${encodeURIComponent(repoId)}/anchored-notes/${encodeURIComponent(noteId)}`, { body }),
  deleteAnchoredNote: (repoId: string, noteId: string) =>
    call<void>('DELETE', `/repos/${encodeURIComponent(repoId)}/anchored-notes/${encodeURIComponent(noteId)}`),
  reportedWorktrees: (repoId: string, signal?: AbortSignal) =>
    call<import('./types').ReportedWorktree[]>('GET', `/repos/${encodeURIComponent(repoId)}/worktrees`, undefined, undefined, signal),
  remoteGit: (repoId: string, before: string, signal?: AbortSignal) =>
    call<import('./types').RemoteGitView>('GET', `/repos/${encodeURIComponent(repoId)}/remote-git${before ? `?before=${encodeURIComponent(before)}` : ''}`, undefined, undefined, signal),
  /** The mark that is another one after anything the Sessions tab shows was stored. */
  viewRevision: (repoId: string, signal?: AbortSignal) =>
    call<{ revision: string }>('GET', `/repos/${encodeURIComponent(repoId)}/revision`, undefined, undefined, signal),
  /** Where the repository's newest pushes came from: a computer where cxt runs, or not. */
  pushOrigins: (repoId: string, signal?: AbortSignal) =>
    call<PushOriginView>('GET', `/repos/${encodeURIComponent(repoId)}/push-origins`, undefined, undefined, signal),
  /** Stops waiting for one collector in the repository, until it reports again. */
  stopWaitingForCollector: (repoId: string, collectorId: string) =>
    call<{ stopped: boolean }>('POST', `/repos/${encodeURIComponent(repoId)}/collectors/${encodeURIComponent(collectorId)}/stop-waiting`),
  /** Sets how many days a push nobody claimed waits for its collectors, 0 to 30. */
  setPushOriginWait: (repoId: string, days: number) =>
    call<{ wait_days: number }>('PUT', `/repos/${encodeURIComponent(repoId)}/push-origins/wait`, { wait_days: days }),
  /** Names one of the caller's collectors, in every repository; the empty name removes it. */
  nameCollector: (repoId: string, collectorId: string, name: string) =>
    call<{ name: string }>('PUT', `/repos/${encodeURIComponent(repoId)}/collectors/${encodeURIComponent(collectorId)}/name`, { name }),
  /** Whether the server reads the repository on GitHub through the GitHub App. */
  githubConnection: (repoId: string, signal?: AbortSignal) =>
    call<GitHubRepositoryConnection>('GET', `/repos/${encodeURIComponent(repoId)}/github-connection`, undefined, undefined, signal),
  // Session — exchangeSession exchanges the IDP token to have the server set the session cookie.
  /** With `endOthers`, the server also signs the account out of its other browsers and says so. One from before that does not. */
  exchangeSession: (idpToken: string, endOthers = false) => call<SessionResponse>('POST', `/auth/session${endOthers ? '?others=end' : ''}`, undefined, idpToken),
  logout: () => call<{ status: string }>('DELETE', '/auth/session'),
  me: () => call<User>('GET', '/me'),
  approveDevice: (code: string) => call<{ status: string }>('POST', '/auth/device/approve', { code }),
  getOAuthConsent: (requestId: string) =>
    call<OAuthConsentRequest>('GET', `/oauth/requests/${encodeURIComponent(requestId)}`),
  decideOAuthConsent: (requestId: string, approve: boolean) =>
    call<{ redirect_url: string }>('POST', `/oauth/requests/${encodeURIComponent(requestId)}`, { approve }),

  listTeams: (organization: string) => call<import('./types').Team[]>('GET', `/organizations/${encodeURIComponent(organization)}/teams`),
  createTeam: (organization: string, name: string, slug: string, description: string) => call<import('./types').Team>('POST', `/organizations/${encodeURIComponent(organization)}/teams`, { name, slug, description }),
  deleteTeam: (organization: string, team: string) => call('DELETE', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}`),
  updateTeam: (organization: string, team: string, expected: Pick<Team, 'name' | 'description'>, profile: Pick<Team, 'name' | 'description'>) => call<Team>('PATCH', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}`, { ...profile, expected }),
  listTeamMembers: (organization: string, team: string) => call<import('./types').TeamMembership[]>('GET', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}/members`),
  setTeamMember: (organization: string, team: string, user: string, role: 'member' | 'maintainer') => call('PUT', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}/members/${encodeURIComponent(user)}`, { role }),
  removeTeamMember: (organization: string, team: string, user: string) => call('DELETE', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}/members/${encodeURIComponent(user)}`),
  listTeamRepositories: (organization: string, team: string) => call<import('./types').TeamRepositoryGrant[]>('GET', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}/repositories`),
  setTeamRepository: (organization: string, team: string, repository: string, role: import('./roles').Role) => call('PUT', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}/repositories/${encodeURIComponent(repository)}`, { role }),
  removeTeamRepository: (organization: string, team: string, repository: string) => call('DELETE', `/organizations/${encodeURIComponent(organization)}/teams/${encodeURIComponent(team)}/repositories/${encodeURIComponent(repository)}`),
  effectiveOrganizationPolicy: (organization: string) => call<OrganizationPolicy>('GET', `/organizations/${encodeURIComponent(organization)}/effective-policy`),
  listEnterprises: () => call<import('./types').Enterprise[]>('GET', '/enterprises'),
  samlView: (id: string) => call<import('./federation').SAMLView>('GET', `/enterprises/${encodeURIComponent(id)}/saml`),
  samlConfigure: (id: string, input: import('./federation').SAMLInput) => call<import('./federation').SAMLView>('POST', `/enterprises/${encodeURIComponent(id)}/saml`, input),
  samlDisable: (id: string, revision: string) => call<{ status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/saml/disable`, { revision }),
  samlAuthorize: (id: string) => call<{ url: string }>('POST', `/enterprises/${encodeURIComponent(id)}/saml/authorize`, {}),
  samlSigning: (id: string, input: import('./federation').SAMLSigningInput) => call<import('./federation').SAMLView>('POST', `/enterprises/${encodeURIComponent(id)}/saml/signing`, input),
  credentialAssurances: (id: string) => call<import('./federation').CredentialAssurancesView>('GET', `/enterprises/${encodeURIComponent(id)}/credential-assurances`),
  credentialAssessment: (id: string) => call<import('./federation').CredentialAssessment>('GET', `/enterprises/${encodeURIComponent(id)}/credential-assessment`),
  enterpriseAccessPolicy: (id: string) => call<import('./federation').EnterpriseAccessPolicyView>('GET', `/enterprises/${encodeURIComponent(id)}/access-policy`),
  updateEnterpriseAccessPolicy: (id: string, input: import('./federation').EnterpriseAccessPolicyInput) => call<import('./federation').EnterpriseAccessPolicyView>('PUT', `/enterprises/${encodeURIComponent(id)}/access-policy`, input),
  ownerRecovery: (id: string) => call<import('./federation').OwnerRecoveryView>('GET', `/enterprises/${encodeURIComponent(id)}/owner-recovery`),
  prepareOwnerRecovery: (id: string, revision: string) => call<import('./federation').PreparedOwnerRecovery>('POST', `/enterprises/${encodeURIComponent(id)}/owner-recovery/prepare`, { revision }),
  confirmOwnerRecovery: (id: string, revision: string, code: string) => call('POST', `/enterprises/${encodeURIComponent(id)}/owner-recovery/confirm`, { revision, code }),
  revokeOwnerRecovery: (id: string, revision: string) => call('POST', `/enterprises/${encodeURIComponent(id)}/owner-recovery/revoke`, { revision }),
  redeemOwnerRecovery: (id: string, code: string) => call<import('./federation').OwnerRecoveryView>('POST', `/enterprises/${encodeURIComponent(id)}/owner-recovery/redeem`, { code }),
  assurancePolicy: (id: string, input: { revision: string; max_age_hours: number }) => call('POST', `/enterprises/${encodeURIComponent(id)}/assurance-policy`, input),
  approveCredential: (id: string, target: string, input: import('./federation').CredentialApprovalInput) => call('POST', `/enterprises/${encodeURIComponent(id)}/credential-assurances/${encodeURIComponent(target)}`, input),
  revokeCredentialAssurance: (id: string, target: string) => call('POST', `/enterprises/${encodeURIComponent(id)}/credential-assurances/${encodeURIComponent(target)}/revoke`, {}),
  oidcView: (id: string) => call<import('./federation').OIDCView>('GET', `/enterprises/${encodeURIComponent(id)}/oidc`),
  oidcConfigure: (id: string, input: import('./federation').OIDCInput) => call<import('./federation').OIDCView>('POST', `/enterprises/${encodeURIComponent(id)}/oidc`, input),
  oidcDisable: (id: string, revision: string) => call<{ status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/oidc/disable`, { revision }),
  oidcAuthorize: (id: string) => call<{ url: string }>('POST', `/enterprises/${encodeURIComponent(id)}/oidc/authorize`, {}),
  enterpriseDomains: (id: string) => call<import('./enterpriseDomains').EnterpriseDomain[]>('GET', `/enterprises/${encodeURIComponent(id)}/domains`),
  enterpriseIPAllowlist: (id: string) => call<import('./enterpriseIPAllowlist').IPAllowlistView>('GET', `/enterprises/${encodeURIComponent(id)}/ip-allowlist`),
  configureEnterpriseIPAllowlist: (id: string, input: import('./enterpriseIPAllowlist').IPAllowlistInput) =>
    call<import('./enterpriseIPAllowlist').IPAllowlistView>('PUT', `/enterprises/${encodeURIComponent(id)}/ip-allowlist`, input),
  enterpriseAuditSink: (id: string) => call<import('./enterpriseAuditSink').AuditSinkView>('GET', `/enterprises/${encodeURIComponent(id)}/audit-sink`),
  configureEnterpriseAuditSink: (id: string, input: import('./enterpriseAuditSink').AuditSinkInput) =>
    call<import('./enterpriseAuditSink').AuditSinkView>('PUT', `/enterprises/${encodeURIComponent(id)}/audit-sink`, input),
  removeEnterpriseAuditSink: (id: string, revision: string) => call<{ status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/audit-sink/remove`, { revision }),
  testEnterpriseAuditSink: (id: string) => call<import('./enterpriseAuditSink').AuditSinkTest>('POST', `/enterprises/${encodeURIComponent(id)}/audit-sink/test`, {}),
  enterpriseSCIM: (id: string) => call<import('./enterpriseSCIM').SCIMView>('GET', `/enterprises/${encodeURIComponent(id)}/scim`),
  createEnterpriseSCIMToken: (id: string, name: string) => call<import('./enterpriseSCIM').SCIMTokenCreated>('POST', `/enterprises/${encodeURIComponent(id)}/scim/tokens`, { name }),
  revokeEnterpriseSCIMToken: (id: string, token: string) => call<{ status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/scim/tokens/${encodeURIComponent(token)}/revoke`, {}),
  enterpriseGroups: (id: string) => call<import('./enterpriseGroups').GroupsView>('GET', `/enterprises/${encodeURIComponent(id)}/groups`),
  previewEnterpriseGroupMapping: (id: string, group: string, organization: string, team: string) =>
    call<import('./enterpriseGroups').GroupPreview>('POST', `/enterprises/${encodeURIComponent(id)}/groups/${encodeURIComponent(group)}/mapping-preview`, { organization_id: organization, team_id: team }),
  mapEnterpriseGroup: (id: string, group: string, organization: string, team: string) =>
    call<import('./enterpriseGroups').GroupMapping>('POST', `/enterprises/${encodeURIComponent(id)}/groups/${encodeURIComponent(group)}/mappings`, { organization_id: organization, team_id: team }),
  previewGitHubTeam: (id: string, organization: string, githubTeam: number, team: string) =>
    call<import('./enterpriseGroups').GroupPreview>('POST', `/enterprises/${encodeURIComponent(id)}/github-teams/mapping-preview`, { organization_id: organization, github_team_id: githubTeam, team_id: team }),
  mapGitHubTeam: (id: string, organization: string, githubTeam: number, team: string) =>
    call<import('./enterpriseGroups').GroupMapping>('POST', `/enterprises/${encodeURIComponent(id)}/github-teams/mappings`, { organization_id: organization, github_team_id: githubTeam, team_id: team }),
  leaveOrganization: (id: string) => call<{ status: string }>('POST', `/organizations/${encodeURIComponent(id)}/leave`, {}),
  returnToOrganization: (id: string) => call<{ status: string }>('POST', `/organizations/${encodeURIComponent(id)}/return`, {}),
  leftOrganizations: () => call<{ id: string; name: string; slug: string; logo?: string; left_at: string }[]>('GET', '/organizations/left'),
  previewEnterpriseGroupRemoval: (id: string, mapping: string) => call<import('./enterpriseGroups').GroupPreview>('GET', `/enterprises/${encodeURIComponent(id)}/group-mappings/${encodeURIComponent(mapping)}/removal-preview`),
  removeEnterpriseGroupMapping: (id: string, mapping: string) => call<{ status: string }>('DELETE', `/enterprises/${encodeURIComponent(id)}/group-mappings/${encodeURIComponent(mapping)}`),
  restoreEnterpriseGroupChange: (id: string, change: string) => call<import('./enterpriseGroups').GroupRestored>('POST', `/enterprises/${encodeURIComponent(id)}/group-changes/${encodeURIComponent(change)}/restore`, {}),
  settleEnterpriseGroupStay: (id: string, stay: import('./enterpriseGroups').GroupStay, action: 'keep' | 'remove') =>
    call<{ status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/group-stays`, { organization_id: stay.organization_id, team_id: stay.team_id ?? '', user_id: stay.user_id, action }),
  enterpriseJoin: (slug: string) => call<import('./enterpriseSCIM').SCIMJoin>('GET', `/enterprise-join/${encodeURIComponent(slug)}`),
  enterpriseRetention: (id: string) => call<import('./enterpriseRetention').RetentionView>('GET', `/enterprises/${encodeURIComponent(id)}/retention`),
  previewEnterpriseRetention: (id: string, days: number) =>
    call<import('./enterpriseRetention').RetentionPreview>('POST', `/enterprises/${encodeURIComponent(id)}/retention/preview`, { days }),
  saveEnterpriseRetention: (id: string, input: import('./enterpriseRetention').RetentionInput) =>
    call<import('./enterpriseRetention').RetentionView>('PUT', `/enterprises/${encodeURIComponent(id)}/retention`, input),
  removeEnterpriseRetention: (id: string, revision: string) => call<{ status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/retention/remove`, { revision }),
  setEnterpriseLegalHold: (id: string, repositoryID: string, held: boolean) =>
    call<import('./enterpriseRetention').RetentionView>('POST', `/enterprises/${encodeURIComponent(id)}/retention/holds`, { repository_id: repositoryID, held }),
  enterpriseDomainCommand: (id: string, action: 'request' | 'verify' | 'release', domain: string, revision: string) => call<import('./enterpriseDomains').EnterpriseDomain | { status: string }>('POST', `/enterprises/${encodeURIComponent(id)}/domains${action === 'request' ? '' : `/${action}`}`, { domain, revision }),
  createEnterprise: (name: string, slug: string) => call<import('./types').Enterprise>('POST', '/enterprises', { name, slug }),
  getEnterprise: (slug: string) => call<import('./types').Enterprise>('GET', `/enterprises/${encodeURIComponent(slug)}`),
  updateEnterprise: (id: string, patch: { name?: string; logo?: string; policy?: import('./types').EnterprisePolicy }) => call<import('./types').Enterprise>('PATCH', `/enterprises/${encodeURIComponent(id)}`, patch),
  listEnterpriseMembers: (id: string) => call<import('./types').EnterpriseMembership[]>('GET', `/enterprises/${encodeURIComponent(id)}/members`),
  setEnterpriseMember: (id: string, user: string, role: 'owner' | 'admin' | 'member') => call('PUT', `/enterprises/${encodeURIComponent(id)}/members/${encodeURIComponent(user)}`, { role }),
  removeEnterpriseMember: (id: string, user: string) => call('DELETE', `/enterprises/${encodeURIComponent(id)}/members/${encodeURIComponent(user)}`),
  listEnterpriseOrganizations: (id: string) => call<Organization[]>('GET', `/enterprises/${encodeURIComponent(id)}/organizations`),
  linkEnterpriseOrganization: (id: string, organization: string) => call('PUT', `/enterprises/${encodeURIComponent(id)}/organizations/${encodeURIComponent(organization)}`, {}),
  unlinkEnterpriseOrganization: (id: string, organization: string) => call<{ status: string; group_people_kept?: number }>('DELETE', `/enterprises/${encodeURIComponent(id)}/organizations/${encodeURIComponent(organization)}`),
  requestOrganizationJoin: (id: string, organization: string) => call<import('./types').EnterpriseJoinRequest>('POST', `/enterprises/${encodeURIComponent(id)}/join-requests`, { organization }),
  requestEnterpriseJoin: (organizationId: string, enterprise: string) => call<import('./types').EnterpriseJoinRequest>('POST', `/organizations/${encodeURIComponent(organizationId)}/join-requests`, { enterprise }),
  listEnterpriseJoins: () => call<import('./types').EnterpriseJoins>('GET', '/me/enterprise-join-requests'),
  answerEnterpriseJoin: (requestId: string, action: 'accept' | 'decline' | 'cancel') => call<import('./types').EnterpriseJoinRequest>('POST', `/enterprise-join-requests/${encodeURIComponent(requestId)}/${action}`),
  enterpriseOrganizationUsage: (id: string) => call<import('./types').EnterpriseOrganizationUsage[]>('GET', `/enterprises/${encodeURIComponent(id)}/organization-usage`),
  listEnterpriseAssignments: (id: string) => call<import('./types').EnterpriseAssignment[]>('GET', `/enterprises/${encodeURIComponent(id)}/assignments`),
  joinEnterpriseOrganization: (id: string, organization: string, role: 'owner' | 'member') => call('POST', `/enterprises/${encodeURIComponent(id)}/organizations/${encodeURIComponent(organization)}/join`, { role }),
  assignEnterpriseMember: (id: string, organization: string, user: string, assign: boolean) => call(assign ? 'PUT' : 'DELETE', `/enterprises/${encodeURIComponent(id)}/organizations/${encodeURIComponent(organization)}/members/${encodeURIComponent(user)}`),
  enterpriseAuditPage: (id: string, cursor = '') =>
    call<{ events: import('./types').EnterpriseAuditEvent[]; next_cursor?: string }>('GET', `/enterprises/${encodeURIComponent(id)}/audit/page?limit=100&cursor=${encodeURIComponent(cursor)}`),
  // Repository · Member · Invite
  listRepositories: () => call<Repository[]>('GET', '/repositories'),
  updateMe: (patch: UserPatch) =>
    call<User>('PATCH', '/me', patch),
  createCliToken: () => call<{ token: string; expires_at: string }>('POST', '/me/cli-tokens'),
  listSessions: () =>
    call<{ suffix: string; label?: string; created_at: string; expires_at: string; current: boolean }[] | null>('GET', '/me/sessions'),
  revokeSession: (suffix: string) => call<{ status: string }>('DELETE', `/me/sessions/${encodeURIComponent(suffix)}`),
  publicRepository: (username: string, slug: string) =>
    call<PublicRepository>('GET', `/public/repositories/${encodeURIComponent(username)}/${encodeURIComponent(slug)}`),
  publicUser: (username: string) =>
    call<PublicProfile>('GET', `/public/users/${encodeURIComponent(username)}`),
  /**
   * What a profile address names, in one request: a person's page asks nothing about organizations. A server from
   * before this read answers it with its router's plain 404, which names no error code, unlike the API's own
   * not_found; it is asked the two older reads instead, so the web can be deployed before the server.
   */
  publicNamespace: async (slug: string): Promise<PublicNamespace> => {
    try {
      return await call<PublicNamespace>('GET', `/public/namespaces/${encodeURIComponent(slug)}`);
    } catch (error) {
      if (!(error instanceof ApiError) || error.status !== 404 || error.code !== '') throw error;
      return publicNamespaceOfTwoReads(slug);
    }
  },
  /** A person's output tokens per local day of `tz`, counted from what the caller may open. */
  userTokenActivity: async (username: string, query: { tz: string; days: number; to?: string }, signal?: AbortSignal) => {
    const params = new URLSearchParams({ tz: query.tz, days: String(query.days) });
    if (query.to) params.set('to', query.to);
    return validateTokenActivity(await call<unknown>('GET', `/public/users/${encodeURIComponent(username)}/token-activity?${params}`, undefined, undefined, signal));
  },
  listCliTokens: () =>
    call<{ suffix: string; label?: string; created_at: string; expires_at: string }[] | null>('GET', '/me/cli-tokens'),
  revokeCliToken: (suffix: string) => call<{ status: string }>('DELETE', `/me/cli-tokens/${encodeURIComponent(suffix)}`),
  // Upload tokens: a computer that cannot sign in uploads sessions with one, and does nothing else.
  createUploadToken: (name: string) => call<import('./types').CreatedUploadToken>('POST', '/me/upload-tokens', { name }),
  listUploadTokens: () => call<import('./types').UploadToken[]>('GET', '/me/upload-tokens'),
  revokeUploadToken: (id: string) => call<{ status: string }>('DELETE', `/me/upload-tokens/${encodeURIComponent(id)}`),
  updateMemberRole: (repositoryId: string, userId: string, role: 'owner' | 'member') =>
    call<{ status: string }>('PATCH', `/repositories/${encodeURIComponent(repositoryId)}/members/${encodeURIComponent(userId)}`, { role }),
  removeMember: (repositoryId: string, userId: string) =>
    call<{ status: string }>('DELETE', `/repositories/${encodeURIComponent(repositoryId)}/members/${encodeURIComponent(userId)}`),
  createRepository: (name: string, takeOverAddress = false) =>
    call<Repository>('POST', '/repositories', takeOverAddress ? { name, take_over_address: true } : { name }),
  updateRepository: (repositoryId: string, patch: RepositoryPatch) =>
    call<Repository>('PATCH', `/repositories/${encodeURIComponent(repositoryId)}`, patch),
  transferRepository: (repositoryId: string, toUserId: string) =>
    call<Repository>('POST', `/repositories/${encodeURIComponent(repositoryId)}/transfer`, { to_user_id: toUserId }),
  // The server checks the typed name again and answers 204. What is deleted waits under /deletions.
  deleteRepository: (repositoryId: string, confirm: string) =>
    call<null>('DELETE', `/repositories/${encodeURIComponent(repositoryId)}`, { confirm }),
  deleteOrganization: (organizationId: string, confirm: string) =>
    call<null>('DELETE', `/organizations/${encodeURIComponent(organizationId)}`, { confirm }),
  deleteEnterprise: (enterpriseId: string, confirm: string) =>
    call<null>('DELETE', `/enterprises/${encodeURIComponent(enterpriseId)}`, { confirm }),
  listDeletions: () => call<{ deletions: import('./deletions').Deletion[] }>('GET', '/deletions'),
  /** names: new names by the ID of what had one another took since; without: the accounts that do not come back. */
  restoreDeletion: (id: string, names: Record<string, string>, without: string[]) =>
    call<import('./deletions').DeletionRestored>('POST', `/deletions/${encodeURIComponent(id)}/restore`, { names, without }),
  deleteForGood: (id: string, confirm: string) => call<null>('DELETE', `/deletions/${encodeURIComponent(id)}`, { confirm }),
  releaseDeletionHolds: (id: string) => call<{ released: number }>('DELETE', `/deletions/${encodeURIComponent(id)}/legal-holds`),
  syncVisibility: (repositoryId: string) => call<Repository>('POST', `/repositories/${encodeURIComponent(repositoryId)}/sync-visibility`),
  listMembers: (repositoryId: string) => call<Membership[]>('GET', `/repositories/${encodeURIComponent(repositoryId)}/members`),
  listInvites: (repositoryId: string) => call<Invite[] | null>('GET', `/repositories/${encodeURIComponent(repositoryId)}/invites`),
  revokeInvite: (repositoryId: string, token: string) =>
    call<{ status: string }>('POST', `/repositories/${encodeURIComponent(repositoryId)}/invites/${encodeURIComponent(token)}/revoke`),
  createInvite: (repositoryId: string, email: string, role: string, expiresInDays: number) =>
    call<Invite>('POST', `/repositories/${encodeURIComponent(repositoryId)}/invites`, { email, role, expires_in_days: expiresInDays }),
  acceptInvite: (token: string) => call<Repository>('POST', `/invites/${encodeURIComponent(token)}/accept`),

  // Organization administration. Organization roles manage this plane only; they
  // grant repository-wide authority only to Organization owners.
  /** Ask the people who may change a setting to change it; the server e-mails them. */
  requestSettingChange: (kind: import('./types').SettingChangeKind, id: string, body: { setting: string; value: string; message: string }) =>
    call<import('./types').SettingChangeRequest>('POST', `/${kind === 'repository' ? 'repositories' : 'organizations'}/${encodeURIComponent(id)}/setting-requests`, body),
  getSettingChangeRequest: (id: string) => call<import('./types').SettingChangeRequestView>('GET', `/setting-requests/${encodeURIComponent(id)}`),
  listOrganizations: () => call<Organization[]>('GET', '/organizations'),
  publicOrganization: (slug: string) =>
    call<PublicOrganization>('GET', `/public/organizations/${encodeURIComponent(slug)}`),
  getOrganization: (organizationId: string) =>
    call<Organization>('GET', `/organizations/${encodeURIComponent(organizationId)}`),
  createOrganization: (name: string, slug: string) => call<Organization>('POST', '/organizations', { name, slug }),
  updateOrganization: (organizationId: string, patch: { name?: string; logo?: string }) =>
    call<Organization>('PATCH', `/organizations/${encodeURIComponent(organizationId)}`, patch),
  listOrganizationMembers: (organizationId: string) =>
    call<OrganizationMembership[]>('GET', `/organizations/${encodeURIComponent(organizationId)}/members`),
  updateOrganizationMember: (organizationId: string, userId: string, role: OrganizationRole) =>
    call<{ status: string }>(
      'PATCH',
      `/organizations/${encodeURIComponent(organizationId)}/members/${encodeURIComponent(userId)}`,
      { role },
    ),
  removeOrganizationMember: (organizationId: string, userId: string, access: 'revoke' | 'retain') =>
    call<{ status: string }>(
      'DELETE',
      `/organizations/${encodeURIComponent(organizationId)}/members/${encodeURIComponent(userId)}?repository_access=${access}`,
    ),
  getOrganizationPolicy: (organizationId: string) =>
    call<OrganizationPolicy>('GET', `/organizations/${encodeURIComponent(organizationId)}/policy`),
  updateOrganizationPolicy: (organizationId: string, patch: Partial<Omit<OrganizationPolicy, 'organization_id' | 'updated_by' | 'updated_at'>> & { expected_updated_at?: string }) =>
    call<OrganizationPolicy>('PATCH', `/organizations/${encodeURIComponent(organizationId)}/policy`, patch),
  listOrganizationRepositories: (organizationId: string) =>
    call<Repository[]>('GET', `/organizations/${encodeURIComponent(organizationId)}/repositories`),
  createOrganizationRepository: (organizationId: string, name: string, takeOverAddress = false) =>
    call<Repository>('POST', `/organizations/${encodeURIComponent(organizationId)}/repositories`, takeOverAddress ? { name, take_over_address: true } : { name }),
  organizationAuditPage: (organizationId: string, cursor = '') =>
    call<{ events: OrganizationAuditEvent[]; next_cursor?: string }>('GET', `/organizations/${encodeURIComponent(organizationId)}/audit/page?limit=100&cursor=${encodeURIComponent(cursor)}`),

  // The Git remotes connected to a repository, their About fields, team settings and secrets.
  listRepos: (repositoryId: string) => call<Repo[]>('GET', `/repos?repository=${encodeURIComponent(repositoryId)}`),
  updateAbout: (
    repoId: string,
    about: { description?: string; website?: string; topics?: string[] },
  ) =>
    call<Repo>('PATCH', `/repos/${encodeURIComponent(repoId)}/about`, about),
  getSettings: (repoId: string, kind: 'claude' | 'agents' | 'codex') =>
    call<{ kind: string; files: { path: string; content_b64: string }[]; updated_at: string; updated_by?: string } | null>(
      'GET',
      `/repos/${encodeURIComponent(repoId)}/settings/${kind}`,
    ),
  putSettings: (repoId: string, kind: 'claude' | 'agents' | 'codex', payload: SettingsUpload) =>
    call<{ kind: string; files: number }>('PUT', `/repos/${encodeURIComponent(repoId)}/settings/${kind}`, payload),
  // The editing revision is captured before editing, never refreshed at save time.
  putSecrets: (repoId: string, envelope: unknown, revision: string, rotate = false, expect = '') =>
    call<{ status: string; revision: string }>(
      'PUT',
      `/repos/${encodeURIComponent(repoId)}/secrets?expected_revision=${encodeURIComponent(revision)}${rotate ? `&rotate=true&expect=${encodeURIComponent(expect)}` : ''}`,
      envelope,
    ),
  getSecrets: (repoId: string) =>
    call<import('./secretscrypto').SecretsEnvelope | null>('GET', `/repos/${encodeURIComponent(repoId)}/secrets`),
};
import type { Team } from './types';
