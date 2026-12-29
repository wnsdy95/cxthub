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
const site = { ...repository, id: 'acme-site', owner_username: 'acme' };
const organization = { id: 'org-acme', namespace_id: 'ns-acme', name: 'Acme Corporation', slug: 'acme', created_by: bob.id, created_at: '2026-01-01T00:00:00Z' };
const notFound = { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };

interface Options {
  viewer: 'anonymous' | 'owner' | 'other';
  /** A server from before GET /public/namespaces/{slug}: its router answers that path with a plain 404. */
  olderServer?: boolean;
  /** The signed-in viewer's role in the organization, '' for someone who is not a member; member when not given. */
  organizationRole?: '' | 'member' | 'admin' | 'owner';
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
  const orgRole = options.organizationRole ?? 'member';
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
      if (pathname === '/api/v1/public/namespaces/acme') {
        // Someone who is not a member is told these and nothing else.
        const everyone = { kind: 'organization', name: organization.name, slug: organization.slug, repositories: [site] };
        return { body: state.viewer === 'anonymous' || !orgRole ? { ...everyone, viewer_role: '' } : { ...everyone, id: organization.id, created_at: organization.created_at, viewer_role: orgRole } };
      }
      return notFound;
    }
    if (pathname === '/api/v1/public/repositories/acme/site') return { body: site };
    if (pathname === '/api/v1/repos') return { body: [] };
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
    if (pathname === `/api/v1/organizations/${organization.id}/members`) return { body: [{ organization_id: organization.id, user_id: viewerUser()?.id, role: orgRole, user: viewerUser(), created_at: organization.created_at }] };
    if (pathname === `/api/v1/organizations/${organization.id}/repositories` || pathname === `/api/v1/organizations/${organization.id}/teams`) return { body: [] };
    // An owner's settings show the organization's plan, its enterprise and its join requests.
    if (pathname === '/api/v1/billing') return { body: { promotion_until: '2026-12-31T23:59:59Z', spaces: [] } };
    if (pathname === '/api/v1/me/enterprise-join-requests') return { body: { incoming: [], sent: [] } };
    if (pathname === `/api/v1/organizations/${organization.id}/policy`) return { body: { organization_id: organization.id, repository_creation: 'admins', default_repository_visibility: 'private', default_repository_role: '', allow_public_repositories: true } };
    if (pathname === '/api/v1/github/connections') return { body: { enabled: false, identity: null, owners: [] } };
    if (pathname === `/api/v1/organizations/${organization.id}/audit/page`) return { body: { events: [] } };
    if (pathname === `/api/v1/organizations/${organization.id}/invitations`) return { body: [] };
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
    await expect(page.locator('.acct-cols h1')).toHaveText('Bob');
    expect(fixture.sent).not.toContain('me answered');
    await expect(page.locator('.app-bar-actions')).toBeEmpty();
    expect(fixture.sent).toContain('GET /api/v1/public/users/bob/token-activity');
    fixture.state.meGate.open();

    if (viewer === 'anonymous') await expect(page.locator('.app-bar-actions').getByRole('button', { name: en.common.signIn, exact: true })).toBeVisible();
    else await expect(page.getByRole('button', { name: /, Profile menu$/ })).toBeVisible();
    await expect(page.locator('.heatmap-section .heatmap-note')).toContainText(viewer === 'owner' ? en.profile.tokens.scopeSelf : en.profile.tokens.scopeOther);
    await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('bob/site');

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
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(0);
  fixture.state.namespaceGate.open();
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('bob/site');
  expect(fixture.sent.filter((entry) => entry === 'GET /api/v1/repositories')).toHaveLength(1);
  expect(fixture.unexpected).toEqual([]);
});

test('signing in and out never shows the heatmap answered to the other viewer', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'anonymous' });
  await page.goto('/bob');
  const note = page.locator('.heatmap-section .heatmap-note');
  await expect(note).toContainText(en.profile.tokens.scopeOther);

  await page.locator('.app-bar-actions').getByRole('button', { name: en.common.signIn, exact: true }).click();
  await page.getByLabel(en.auth.emailAria).fill(bob.email);
  await page.getByLabel(en.auth.nameDevAria).fill(bob.name);
  const signedInRead = page.waitForRequest((request) => request.url().includes('/public/users/bob/token-activity'));
  await page.locator('form button[type="submit"]').click();
  await signedInRead;
  await expect(note).toContainText(en.profile.tokens.scopeSelf);

  await page.getByRole('button', { name: /, Profile menu$/ }).click();
  const signedOutRead = page.waitForRequest((request) => request.url().includes('/public/users/bob/token-activity'));
  await page.getByRole('button', { name: en.common.logout, exact: true }).click();
  await signedOutRead;
  await expect(note).toContainText(en.profile.tokens.scopeOther);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('an organization\'s page still opens, asks nothing about people, and keeps its tab until /me answers', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'other' });
  fixture.state.meGate = gate();
  await page.goto('/acme?tab=people');
  await expect(page.locator('.acct-cols h1')).toHaveText(organization.name);
  await expect(page).toHaveURL(/\?tab=people$/);
  fixture.state.meGate.open();
  await expect(page.locator('.ds-page-tabs a', { hasText: en.organization.people })).toHaveAttribute('aria-current', 'page');
  await expect(page).toHaveURL(/\?tab=people$/);
  // No person's heatmap is asked for an organization's name: it would answer 404.
  expect(fixture.sent.filter((entry) => entry.startsWith('GET /api/v1/public/users/'))).toEqual([]);
  expect(fixture.sent).not.toContain('GET /api/v1/public/organizations/acme');
  // The name tells the member their role: the organizations they belong to are not listed.
  await expect(page.locator('#organization-members', { hasText: en.organization.members })).toBeVisible();
  expect(fixture.sent).not.toContain('GET /api/v1/organizations');
  expect(fixture.consoleErrors).toEqual([]);
  expect(errors).toEqual([]);
});

// Over a real network the name's answer often comes last, after /me. Nothing is asked
// about a person until the name is known to be one: an organization's name and an
// unknown one would answer a heatmap read 404, which the browser logs as an error.
for (const name of ['acme', 'nobody'] as const) {
  for (const viewer of ['anonymous', 'other'] as const) {
    test(`/${name} (${viewer}) asks for no token activity when the name answers after /me`, async ({ page }) => {
      const errors = capturePageErrors(page);
      const fixture = await profileFixture(page, { viewer });
      fixture.state.namespaceGate = gate();
      await page.goto(`/${name}`);
      await expect.poll(() => fixture.finished.includes('GET /api/v1/me')).toBe(true);
      // A read, if the page sends one, leaves as soon as /me has answered.
      await page.waitForRequest((request) => request.url().includes('/token-activity'), { timeout: 1_000 }).catch(() => null);
      fixture.state.namespaceGate.open();
      if (name === 'acme') await expect(page.locator('.acct-cols h1')).toHaveText(organization.name);
      else await expect(page.locator('.ds-empty')).toContainText(en.profile.namespaceNotFound);
      await expect(page.locator('.app-bar-actions')).not.toBeEmpty();

      expect(fixture.sent.filter((entry) => entry.includes('token-activity'))).toEqual([]);
      // For a name nobody holds, only the name's own 404.
      expect(fixture.consoleErrors.filter((text) => text.includes('404'))).toHaveLength(name === 'acme' ? 0 : 1);
      expect(errors).toEqual([]);
      expect(fixture.unexpected).toEqual([]);
    });
  }
}

test('a name nobody holds is not found, with one request', async ({ page }) => {
  const fixture = await profileFixture(page, { viewer: 'anonymous' });
  await page.goto('/nobody');
  await expect(page.locator('.ds-empty')).toContainText(en.profile.namespaceNotFound);
  await expect(page.locator('.app-bar-actions').getByRole('button', { name: en.common.signIn, exact: true })).toBeVisible();
  expect(fixture.sent.filter((entry) => entry.includes('/public/') && !entry.includes('token-activity'))).toEqual(['GET /api/v1/public/namespaces/nobody']);
  // No heatmap of the person the name might have been.
  expect(fixture.sent.filter((entry) => entry.includes('token-activity'))).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

test('with a server from before the namespace read, the page asks the two older reads and still opens', async ({ page }) => {
  const fixture = await profileFixture(page, { viewer: 'anonymous', olderServer: true });
  await page.goto('/bob');
  await expect(page.locator('.acct-cols h1')).toHaveText('Bob');
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono')).toHaveText('bob/site');
  expect(fixture.sent).toEqual(expect.arrayContaining(['GET /api/v1/public/organizations/bob', 'GET /api/v1/public/users/bob']));
  expect(fixture.unexpected).toEqual([]);
});

// A link to a member's tab, opened signed out: the page shows what everyone sees, also before /me answers, and keeps
// the address, so that signing in opens the tab.
test('a link to a tab of an organization\'s page opens the tab once its member signs in', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'anonymous' });
  fixture.state.meGate = gate();
  await page.goto('/acme?tab=people');
  await expect(page.getByRole('main').getByRole('link')).toHaveText('site');
  expect(fixture.sent).not.toContain('me answered');
  fixture.state.meGate.open();
  await page.locator('.app-bar-actions').getByRole('button', { name: en.common.signIn, exact: true }).click();
  await page.getByLabel(en.auth.emailAria).fill(bob.email);
  await page.getByLabel(en.auth.nameDevAria).fill(bob.name);
  await page.locator('form button[type="submit"]').click();
  await expect(page.locator('.ds-page-tabs a', { hasText: en.organization.people })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('#organization-members')).toBeVisible();
  await expect(page).toHaveURL(/\/acme\?tab=people$/);
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

// Signing in on an organization's page reads the name again: its answer tells the viewer's role, and the
// signed-out answer told none. The member's tabs then appear without reloading the page.
test('signing in on an organization\'s page shows the member\'s tabs', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'anonymous' });
  await page.goto('/acme');
  await expect(page.locator('.acct-cols h1')).toHaveText(organization.name);
  await expect(page.locator('.ds-page-tabs a', { hasText: en.organization.people })).toHaveCount(0);

  await page.locator('.app-bar-actions').getByRole('button', { name: en.common.signIn, exact: true }).click();
  await page.getByLabel(en.auth.emailAria).fill(bob.email);
  await page.getByLabel(en.auth.nameDevAria).fill(bob.name);
  await page.locator('form button[type="submit"]').click();
  await page.locator('.ds-page-tabs a', { hasText: en.organization.people }).click();
  await expect(page).toHaveURL(/\?tab=people$/);
  await expect(page.locator('#organization-members', { hasText: en.organization.members })).toBeVisible();
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});

// A public repository names its organization. The link opens the organization's page for someone who is not a member
// too: its name and its public repositories, and nothing of it is asked that they may not read.
for (const viewer of ['anonymous', 'other'] as const) {
  test(`the link from a public repository opens its organization's page (${viewer}, not a member)`, async ({ page }) => {
    const errors = capturePageErrors(page);
    const fixture = await profileFixture(page, { viewer, organizationRole: '' });
    await page.goto('/acme/site');
    await page.locator('.app-bar').getByRole('link', { name: 'acme', exact: true }).click();
    await expect(page).toHaveURL(/\/acme$/);
    await expect(page.locator('.acct-cols h1')).toHaveText(organization.name);
    await expect(page.locator('#organization-repositories .ds-count')).toHaveText('1');
    const main = page.getByRole('main');
    await expect(main.getByRole('link')).toHaveText('site');
    await expect(main.getByRole('link')).toHaveAttribute('href', '/acme/site');
    // No tab, no way to create, leave or change anything.
    await expect(page.locator('.ds-page-tabs')).toHaveCount(0);
    await expect(page.locator('.acct-cols').getByRole('button')).toHaveCount(0);
    const signIn = page.locator('.app-bar-actions').getByRole('button', { name: en.common.signIn, exact: true });
    if (viewer === 'anonymous') await expect(signIn).toBeVisible();
    else {
      await expect(page.getByRole('button', { name: /, Profile menu$/ })).toBeVisible();
      await expect(signIn).toHaveCount(0);
    }
    // A tab named in the address is not theirs to open. Signed out it stays in the address, for a member who signs in.
    await page.goto('/acme?tab=people');
    await expect(page).toHaveURL(viewer === 'anonymous' ? /\/acme\?tab=people$/ : /\/acme$/);
    await expect(main.getByRole('link')).toHaveText('site');
    await expect(page.locator('.ds-page-tabs')).toHaveCount(0);
    expect(fixture.sent.filter((entry) => entry.includes('/organizations'))).toEqual([]);
    expect(errors).toEqual([]);
    expect(fixture.unexpected).toEqual([]);
  });
}

// An owner, told by the name, gets every tab: the administration ones open on the organization's own reads.
test('an organization\'s owner gets the administration tabs from the name\'s answer', async ({ page }) => {
  const errors = capturePageErrors(page);
  const fixture = await profileFixture(page, { viewer: 'owner', organizationRole: 'owner' });
  await page.goto('/acme?tab=audit');
  for (const name of [en.organization.audit, en.storage.title, en.organization.settings]) await expect(page.locator('.ds-page-tabs a', { hasText: name })).toBeVisible();
  await expect(page.locator('.ds-page-tabs a', { hasText: en.organization.audit })).toHaveAttribute('aria-current', 'page');
  await page.locator('.ds-page-tabs a', { hasText: en.organization.settings }).click();
  await expect(page).toHaveURL(/\?tab=settings$/);
  await expect(page.locator('main .ds-sec').first()).toBeVisible();
  // Told by the name: the viewer's organizations are not listed.
  expect(fixture.sent).not.toContain('GET /api/v1/organizations');
  expect(errors).toEqual([]);
  expect(fixture.unexpected).toEqual([]);
});
