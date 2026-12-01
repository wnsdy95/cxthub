import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, tokenActivityAnswer, todayIn } from './api-fixture';
import { en } from '../src/i18n/locales/en';

// What a profile address asks, and when. Over a real network every request is a
// round trip, so the page asks what it can at once instead of one after another.

const TZ = 'Asia/Seoul';
test.use({ timezoneId: TZ });

const bob = { id: 'bob-id', username: 'bob', name: 'Bob', email: 'bob@example.test', locale: 'en', show_token_activity: true };
const carol = { id: 'carol-id', username: 'carol', name: 'Carol', email: 'carol@example.test', locale: 'en', show_token_activity: true };
const publicBob = { name: 'Bob', username: 'bob', created_at: '2026-01-01T00:00:00Z' };
const repository = { id: 'bob-site', owner_username: 'bob', name: 'site', slug: 'site', visibility: 'public', created_at: '2026-10-01T00:00:00Z' };
const organization = { id: 'org-acme', namespace_id: 'ns-acme', name: 'Acme Corporation', slug: 'acme', created_by: bob.id, created_at: '2026-01-01T00:00:00Z' };
const notFound = { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };

interface Options {
  viewer: 'anonymous' | 'owner' | 'other';
  /** A server from before GET /public/namespaces/{slug}: its router answers that path with a plain 404. */
  olderServer?: boolean;
}

/** A gate: the request it holds is answered once the test opens it. */
function gate() {
  let open!: () => void;
  const opened = new Promise<void>((resolve) => (open = resolve));
  return { open, opened };
}

async function profileFixture(page: Page, options: Options) {
  const state = { viewer: options.viewer as Options['viewer'], meGate: gate(), namespaceGate: null as ReturnType<typeof gate> | null };
  state.meGate.open();
  /** Each API request the page sent, in order, as METHOD path; and those it read to their end. */
  const sent: string[] = [];
  const finished: string[] = [];
  const failed: string[] = [];
  const consoleErrors: string[] = [];
  page.on('console', (message) => {
    if (message.type() === 'error') consoleErrors.push(message.text());
  });
  const label = (request: { url(): string; method(): string }) => `${request.method()} ${new URL(request.url()).pathname}`;
  page.on('request', (request) => {
    if (new URL(request.url()).pathname.startsWith('/api/')) sent.push(label(request));
  });
  // Development's StrictMode aborts a query's first request and sends it again: only finished ones were read.
  page.on('requestfinished', (request) => finished.push(label(request)));
  page.on('requestfailed', (request) => failed.push(label(request)));
  const viewerUser = () => (state.viewer === 'owner' ? bob : state.viewer === 'other' ? carol : null);
  const unexpected = await installApiFixture(page, (request) => {
    const { method, pathname } = request;
    if (pathname === '/api/v1/auth/session' && method === 'POST') {
      state.viewer = 'owner';
      return { body: { user: bob, expires_at: '2027-01-01T00:00:00Z' } };
    }
    if (pathname === '/api/v1/auth/session' && method === 'DELETE') {
      state.viewer = 'anonymous';
      return { body: { status: 'ok' } };
    }
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') {
      const user = viewerUser();
      return user ? { body: user } : { status: 401, body: { error: { code: 'unauthorized', message: 'sign in' } } };
    }
    if (pathname.startsWith('/api/v1/public/namespaces/')) {
      if (options.olderServer) return { status: 404, contentType: 'text/plain', body: '404 page not found' };
      if (pathname === '/api/v1/public/namespaces/bob') return { body: { kind: 'user', user: publicBob, repositories: [repository] } };
      if (pathname === '/api/v1/public/namespaces/acme') return { body: { kind: 'organization', ...organization, repositories: [] } };
      return notFound;
    }
    if (options.olderServer && pathname === '/api/v1/public/users/bob') return { body: { user: publicBob, repositories: [repository] } };
    if (options.olderServer && pathname.startsWith('/api/v1/public/organizations/')) return notFound;
    if (pathname === '/api/v1/public/users/bob/token-activity') {
      const day = todayIn(TZ);
      return tokenActivityAnswer(request, { view: state.viewer === 'owner' ? 'uploader' : 'open', days: [{ date: day, tokens: 1_500 }] });
    }
    // As the server answers a name that is no person's.
    if (/^\/api\/v1\/public\/users\/[^/]+\/token-activity$/.test(pathname)) return notFound;
    if (pathname === '/api/v1/repositories') return { body: [{ ...repository, effective_role: 'owner' }] };
    if (pathname === '/api/v1/organizations') return { body: state.viewer === 'anonymous' ? [] : [{ ...organization, effective_role: 'member' }] };
    if (pathname === `/api/v1/organizations/${organization.id}`) return { body: organization };
    if (pathname === `/api/v1/organizations/${organization.id}/members`) return { body: [{ organization_id: organization.id, user_id: viewerUser()?.id, role: 'member', user: viewerUser(), created_at: organization.created_at }] };
    if (pathname === `/api/v1/organizations/${organization.id}/repositories` || pathname === `/api/v1/organizations/${organization.id}/teams`) return { body: [] };
    if (pathname === `/api/v1/organizations/${organization.id}/policy`) return { body: { organization_id: organization.id, repository_creation: 'admins', default_repository_visibility: 'private', default_repository_role: '', allow_public_repositories: true } };
    if (pathname === '/api/v1/github/connections') return { body: { enabled: false, identity: null, owners: [] } };
    return undefined;
  });
  // Registered last, so these see their requests first; each waits for its gate, then lets the fixture answer.
  await page.route('**/api/v1/me', async (route) => {
    if (route.request().method() === 'GET') {
      await state.meGate.opened;
      sent.push('me answered');
    }
    await route.fallback();
  });
  await page.route('**/api/v1/public/namespaces/**', async (route) => {
    if (state.namespaceGate) await state.namespaceGate.opened;
    await route.fallback();
  });
  return { state, sent, finished, failed, consoleErrors, unexpected };
}

const before = (sent: string[], first: string, second: string) => {
  const a = sent.indexOf(first);
  const b = sent.indexOf(second);
  return a >= 0 && b >= 0 && a < b;
};

for (const viewer of ['anonymous', 'other', 'owner'] as const) {
  test(`a person's page (${viewer}) asks for its name once and asks nothing about organizations, without waiting for /me`, async ({ page }) => {
    const errors = capturePageErrors(page);
    const fixture = await profileFixture(page, { viewer });
    fixture.state.meGate = gate();
    await page.goto('/bob');
    // Drawn while /me has not answered: the header waits for it, the page does not.
    await expect(page.locator('.profile-name')).toHaveText('Bob');
    expect(fixture.sent).not.toContain('me answered');
    await expect(page.locator('.topbar .who')).toBeEmpty();
    expect(fixture.sent).toContain('GET /api/v1/public/users/bob/token-activity');
    fixture.state.meGate.open();

    if (viewer === 'anonymous') await expect(page.locator('.topbar .who').getByRole('button', { name: en.common.signIn, exact: true })).toBeVisible();
    else await expect(page.getByRole('button', { name: 'Profile menu', exact: true })).toBeVisible();
    await expect(page.locator('.heatmap-section .heatmap-note')).toContainText(viewer === 'owner' ? en.profile.tokens.scopeSelf : en.profile.tokens.scopeOther);
    await expect(page.locator('.repository-card-name')).toHaveText('bob/site');

    expect(fixture.sent.filter((entry) => entry === 'GET /api/v1/public/namespaces/bob').length).toBeGreaterThanOrEqual(1);
    expect(fixture.sent.filter((entry) => /\/public\/(organizations|users\/bob$)/.test(entry))).toEqual([]);
    expect(before(fixture.sent, 'GET /api/v1/public/namespaces/bob', 'me answered')).toBe(true);
    expect(before(fixture.sent, 'GET /api/v1/public/users/bob/token-activity', 'me answered')).toBe(true);
    // Asked again after /me answered would mean the answer was dropped and asked for the right viewer.
    expect(fixture.sent.slice(fixture.sent.indexOf('me answered'))).not.toContain('GET /api/v1/public/users/bob/token-activity');
    expect(fixture.consoleErrors.filter((text) => text.includes('404'))).toEqual([]);
    expect(errors).toEqual([]);
    expect(fixture.unexpected).toEqual([]);
  });
}

test('the owner\'s repositories and invitations are asked once /me says the page is theirs, not after it is drawn', async ({ page }) => {
  const fixture = await profileFixture(page, { viewer: 'owner' });
  fixture.state.namespaceGate = gate();
  await page.goto('/bob');
  await expect.poll(() => fixture.sent.includes('GET /api/v1/repositories') && fixture.sent.includes('GET /api/v1/me/invitations')).toBe(true);
  await expect(page.locator('.profile-name')).toHaveCount(0);
  fixture.state.namespaceGate.open();
  await expect(page.locator('.repository-card-name')).toHaveText('bob/site');
  expect(fixture.sent.filter((entry) => entry === 'GET /api/v1/repositories')).toHaveLength(1);
  expect(fixture.unexpected).toEqual([]);
});

test('signing in and out never shows the heatmap answered to the other viewer', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'anonymous' });
  await page.goto('/bob');
  const note = page.locator('.heatmap-section .heatmap-note');
  await expect(note).toContainText(en.profile.tokens.scopeOther);

  await page.locator('.topbar .who').getByRole('button', { name: en.common.signIn, exact: true }).click();
  await page.getByLabel(en.auth.emailAria).fill(bob.email);
  await page.getByLabel(en.auth.nameDevAria).fill(bob.name);
  const signedInRead = page.waitForRequest((request) => request.url().includes('/public/users/bob/token-activity'));
  await page.locator('form button[type="submit"]').click();
  await signedInRead;
  await expect(note).toContainText(en.profile.tokens.scopeSelf);

  await page.getByRole('button', { name: 'Profile menu', exact: true }).click();
  const signedOutRead = page.waitForRequest((request) => request.url().includes('/public/users/bob/token-activity'));
  await page.getByRole('button', { name: en.common.logout, exact: true }).click();
  await signedOutRead;
  await expect(note).toContainText(en.profile.tokens.scopeOther);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('an organization\'s page still opens, asks nothing about people beyond one heatmap read, and keeps its tab until /me answers', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'other' });
  fixture.state.meGate = gate();
  await page.goto('/acme?tab=people');
  await expect(page.locator('.profile-name')).toHaveText(organization.name);
  await expect(page).toHaveURL(/\?tab=people$/);
  fixture.state.meGate.open();
  await expect(page.locator('.tab', { hasText: en.organization.people })).toHaveAttribute('aria-current', 'page');
  await expect(page).toHaveURL(/\?tab=people$/);
  // The heatmap is asked alongside the name, before its kind is known, and then never again.
  expect(fixture.finished.filter((entry) => entry.startsWith('GET /api/v1/public/users/'))).toEqual(['GET /api/v1/public/users/acme/token-activity']);
  expect(fixture.sent).not.toContain('GET /api/v1/public/organizations/acme');
  expect(errors).toEqual([]);
});

// Over a real network the name's answer often comes last: the heatmap read has failed
// and /me has answered while the name is still asked. That failure is the answer for
// a name that is no person's, so it is not asked again while the page waits for the name.
for (const name of ['acme', 'nobody'] as const) {
  for (const viewer of ['anonymous', 'other'] as const) {
    test(`/${name} (${viewer}) asks for token activity once when the name answers after /me and the heatmap read`, async ({ page }) => {
      const errors = capturePageErrors(page);
      const fixture = await profileFixture(page, { viewer });
      fixture.state.namespaceGate = gate();
      const activityPath = `GET /api/v1/public/users/${name}/token-activity`;
      await page.goto(`/${name}`);
      await expect.poll(() => fixture.finished.includes('GET /api/v1/me') && fixture.finished.includes(activityPath)).toBe(true);
      // A second read, if the page sends one, leaves as soon as both have answered.
      await page.waitForRequest((request) => request.url().includes(`/public/users/${name}/token-activity`), { timeout: 1_000 }).catch(() => null);
      fixture.state.namespaceGate.open();
      if (name === 'acme') await expect(page.locator('.profile-name')).toHaveText(organization.name);
      else await expect(page.locator('.space-not-found')).toContainText(en.profile.namespaceNotFound);
      await expect(page.locator('.topbar .who')).not.toBeEmpty();

      expect(fixture.finished.filter((entry) => entry === activityPath)).toEqual([activityPath]);
      // The heatmap read's 404, and for a name nobody holds the name's own.
      expect(fixture.consoleErrors.filter((text) => text.includes('404'))).toHaveLength(name === 'acme' ? 1 : 2);
      expect(errors).toEqual([]);
      expect(fixture.unexpected).toEqual([]);
    });
  }
}

test('a name nobody holds is not found, with one request', async ({ page }) => {
  const fixture = await profileFixture(page, { viewer: 'anonymous' });
  await page.goto('/nobody');
  await expect(page.locator('.space-not-found')).toContainText(en.profile.namespaceNotFound);
  await expect(page.locator('.topbar .who').getByRole('button', { name: en.common.signIn, exact: true })).toBeVisible();
  expect(fixture.sent.filter((entry) => entry.includes('/public/') && !entry.includes('token-activity'))).toEqual(['GET /api/v1/public/namespaces/nobody']);
  // The heatmap of the person the name might have been, asked alongside it, and not again once /me answered.
  expect(fixture.finished.filter((entry) => entry.includes('token-activity'))).toEqual(['GET /api/v1/public/users/nobody/token-activity']);
  expect(fixture.unexpected).toEqual([]);
});

test('with a server from before the namespace read, the page asks the two older reads and still opens', async ({ page }) => {
  const fixture = await profileFixture(page, { viewer: 'anonymous', olderServer: true });
  await page.goto('/bob');
  await expect(page.locator('.profile-name')).toHaveText('Bob');
  await expect(page.locator('.repository-card-name')).toHaveText('bob/site');
  expect(fixture.sent).toEqual(expect.arrayContaining(['GET /api/v1/public/organizations/bob', 'GET /api/v1/public/users/bob']));
  expect(fixture.unexpected).toEqual([]);
});
