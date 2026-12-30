import { expect, type APIRequestContext, type Page, type Response } from '@playwright/test';

export interface ApiRequest {
  method: string;
  pathname: string;
  searchParams: URLSearchParams;
  /** The parsed JSON body of a write, or undefined. */
  body?: unknown;
}

export interface ApiResponse {
  body: unknown;
  status?: number;
  contentType?: string;
}

export type ApiResponder = (request: ApiRequest) => ApiResponse | undefined;

/** Today as `YYYY-MM-DD` in an IANA zone; an unknown zone counts in UTC, as the server does. */
export function todayIn(tz: string, now = new Date()): string {
  const format = (timeZone: string) => new Intl.DateTimeFormat('en-CA', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' }).format(now);
  try {
    return format(tz);
  } catch {
    return format('UTC');
  }
}

/** The date `days` days before `date` (both `YYYY-MM-DD`). */
export function daysBefore(date: string, days: number): string {
  return new Date(Date.parse(`${date}T00:00:00Z`) - days * 86_400_000).toISOString().slice(0, 10);
}

/**
 * The answer of GET /public/users/{username}/token-activity for the request's
 * zone and range: nobody's tokens unless a test gives some. Days outside the
 * range are left out, like the server leaves them out. `today` is the day the
 * range ends when the request names none; the server takes the zone's own.
 */
export function tokenActivityAnswer(
  request: ApiRequest,
  options: { view?: 'uploader' | 'open'; days?: { date: string; tokens: number }[]; hidden?: boolean; today?: string } = {},
): ApiResponse {
  const tz = knownZone(request.searchParams.get('tz') || 'UTC');
  const to = request.searchParams.get('to') || options.today || todayIn(tz);
  const from = daysBefore(to, Number(request.searchParams.get('days') || 371) - 1);
  const hidden = Boolean(options.hidden) && options.view !== 'uploader';
  const days = hidden ? [] : (options.days ?? []).filter((day) => day.tokens > 0 && day.date >= from && day.date <= to).sort((a, b) => a.date.localeCompare(b.date));
  return {
    body: {
      measure: 'output_tokens',
      view: options.view ?? 'open',
      tz,
      from,
      to,
      days,
      total: days.reduce((sum, day) => sum + day.tokens, 0),
      hidden,
    },
  };
}

function knownZone(tz: string): string {
  try {
    new Intl.DateTimeFormat('en', { timeZone: tz });
    return tz;
  } catch {
    return 'UTC';
  }
}

/**
 * What a signed-in person with no organization and no invitation is answered,
 * and what a repository with no session and nothing read from its Git host
 * answers. The sessions tab is where a repository opens, so a test about
 * something else need not repeat these; a test about them supplies its own.
 */
function emptyAnswers(request: ApiRequest): ApiResponse | undefined {
  if (request.method !== 'GET') return undefined;
  // What the page asks to tell a failed request from a server that is down.
  if (request.pathname === '/api/v1/health') return { body: { status: 'ok' } };
  if (['/api/v1/organizations', '/api/v1/organizations/left', '/api/v1/me/invitations'].includes(request.pathname)) return { body: [] };
  // A profile's token activity: none, as a visitor sees it, unless a test says otherwise.
  if (/^\/api\/v1\/public\/users\/[^/]+\/token-activity$/.test(request.pathname)) return tokenActivityAnswer(request);
  if (/^\/api\/v1\/repositories\/[^/]+\/notifications$/.test(request.pathname)) return { body: [] };
  // A repository's storage: Free's own 1 GiB, nothing held yet, unless a test says otherwise.
  if (/^\/api\/v1\/repositories\/[^/]+\/storage$/.test(request.pathname)) {
    return { body: { scope: 'repository', plan: 'free', current_bytes: 0, limit_bytes: 2 ** 30, state: 'active', repository_bytes: 0, space_visible: false, can_upgrade: true } };
  }
  // Repository transfer requests: none, unless a test says otherwise.
  if (/^\/api\/v1\/repositories\/[^/]+\/transfer-request$/.test(request.pathname)) return { body: { request: null } };
  if (request.pathname === '/api/v1/me/repository-transfers') return { body: { incoming: [], outgoing: [] } };
  const resource = request.pathname.match(/^\/api\/v1\/repos\/[^/]+\/(.+)$/)?.[1];
  if (resource === 'remote-git') return { body: { commits: [] } };
  // The mark an open Sessions tab follows: it never moves unless a test moves it.
  if (resource === 'revision') return { body: { revision: '0.0.0' } };
  // Where pushes came from: nothing is known unless a test says so.
  if (resource === 'push-origins') return { body: { collectors: [], pushes: [] } };
  // The connection with GitHub: a server without a GitHub App unless a test says otherwise.
  if (resource === 'github-connection') return { body: { state: 'not_configured' } };
  // Showing teammates what is not pushed: a server that does not know it, unless a test says otherwise.
  if (resource === 'rest-share') return { status: 404, body: { error: { message: 'not found' } } };
  // What a segment used: nothing, unless a test says otherwise.
  if (resource && /^anchored-sessions\/[^/]+\/[^/]+\/tools$/.test(resource)) return { body: { mcp: [], skills: [], next: -1 } };
  if (resource && ['anchored-sessions', 'anchored-notes', 'branch-lifetimes', 'worktrees'].includes(resource)) return { body: [] };
  return undefined;
}

/** Answers every API request of the page from `responder`. Returns the requests nothing answered. */
export async function installApiFixture(page: Page, responder: ApiResponder): Promise<string[]> {
  const unexpected: string[] = [];
  await page.route('**/api/v1/**', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const key = `${request.method()} ${url.pathname}${url.search}`;
    let body: unknown;
    try {
      body = request.postDataJSON() ?? undefined;
    } catch {
      body = undefined;
    }
    const input = { method: request.method(), pathname: url.pathname, searchParams: url.searchParams, body };
    const response = responder(input) ?? emptyAnswers(input);
    if (!response) {
      unexpected.push(key);
      await route.fulfill({
        status: 501,
        contentType: 'application/json',
        body: JSON.stringify({ error: { message: `Unhandled E2E API request: ${key}` } }),
      });
      return;
    }
    await route.fulfill({
      status: response.status ?? 200,
      contentType: response.contentType ?? 'application/json',
      body: response.contentType === 'text/event-stream' ? String(response.body) : JSON.stringify(response.body),
    });
  });
  return unexpected;
}

/**
 * The answer to the next request whose URL `matches`, once the page has read it to
 * its end and had its chance to show it: a task and two frames pass, in which React
 * renders it. Something absent after this is absent because of the answer, not
 * because the answer has not been rendered yet. Call it before the step that sends
 * the request. A request the page aborts is passed over: in development, StrictMode
 * aborts a query's first request and sends it again, and on a real network the
 * aborted one can get its response headers first, whose body then never finishes.
 */
export async function renderedAnswer(page: Page, matches: (url: URL) => boolean): Promise<Response> {
  const request = await page.waitForEvent('requestfinished', (request) => matches(new URL(request.url())));
  await page.evaluate(() => new Promise<void>((resolve) => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(() => resolve())), 0)));
  return (await request.response())!;
}

export function capturePageErrors(page: Page): Error[] {
  const errors: Error[] = [];
  page.on('pageerror', (error) => errors.push(error));
  return errors;
}

/**
 * Makes a person a member of an organization the only way the server allows: an owner or admin invites them, and they
 * accept. `recipient` is their email or @handle; `headers` are the browser headers a write needs.
 */
export async function joinOrganization(inviter: APIRequestContext, invitee: APIRequestContext, organizationId: string, recipient: string,
  role: 'member' | 'admin' | 'owner', headers: Record<string, string>): Promise<void> {
  const invited = await inviter.post(`/api/v1/organizations/${organizationId}/invitations`, { headers, data: { recipient, role } });
  expect(invited.ok(), await invited.text()).toBeTruthy();
  const { id } = await invited.json() as { id: string };
  const accepted = await invitee.post(`/api/v1/invitations/${encodeURIComponent(id)}/accept`, { headers, data: {} });
  expect(accepted.ok(), await accepted.text()).toBeTruthy();
}

/** Opens the repository's details from the side menu, which is a drawer below 1200 pixels. */
export async function openDetails(page: Page) {
  const menu = page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
  const button = page.getByRole('button', { name: 'Menu', exact: true });
  if (await button.getAttribute('aria-expanded') !== 'true') await button.click();
  await menu.getByRole('link', { name: 'Repository details', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Repository details' })).toBeVisible();
}

/** Changes the browser's preferred language while the page is open, as its settings do. */
export async function changeLanguage(page: Page, language: string): Promise<void> {
  await page.evaluate((value) => {
    Object.defineProperty(navigator, 'languages', { configurable: true, get: () => [value] });
    window.dispatchEvent(new Event('languagechange'));
  }, language);
}
