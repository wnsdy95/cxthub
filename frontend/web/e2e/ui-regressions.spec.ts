import { expect, test } from '@playwright/test';
import { createHash } from 'node:crypto';
import { changeLanguage, capturePageErrors, installApiFixture, openDetails, renderedAnswer, type ApiRequest, type ApiResponse } from './api-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import { DEFAULT_CATALOG } from '../src/billing';
import { expectAccessible } from './axe';

const repoId = 'repo-1';
const repositoryId = 'repository-1';

/** A public repository as someone who is not signed in reads it. It has no session yet. */
function publicRepositoryApi() {
  return ({ method, pathname, searchParams }: ApiRequest): ApiResponse | undefined => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') {
      return { status: 401, body: { error: { message: 'anonymous fixture' } } };
    }
    if (pathname === '/api/v1/public/repositories/alice/cxthub') {
      return {
        body: {
          id: repositoryId,
          name: 'cxthub',
          slug: 'cxthub',
          owner_username: 'alice',
          visibility: 'public',
          public_role: 'viewer',
          created_at: '2026-08-01T00:00:00Z',
        },
      };
    }
    if (pathname === '/api/v1/repos' && searchParams.get('repository') === repositoryId) {
      return {
        body: [
          {
            id: repoId,
            remote_url: 'https://github.com/wnsdy95/cxthub.git',
            default_branch: 'main',
            description: 'Browser E2E fixture',
            topics: ['context'],
          },
        ],
      };
    }
    return undefined;
  };
}

test('the landing page has one thing to do first, and the way from nothing to a commit in six steps', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, anonymousApi);

  await page.goto('/');
  await expect(page.locator('.pub-nav a')).toHaveText(['Sessions at commits', 'Product', 'Security', 'Pricing']);
  // The first screen: one button, which signs up, and no command to install anything.
  const hero = page.locator('.pub-hero');
  await expect(hero.getByRole('button')).toHaveText([en.landing.ctaSignUp]);
  await expect(hero.getByRole('button')).toBeInViewport({ ratio: 1 });
  await expect(hero.locator('code')).toHaveCount(0);

  // The setup command names this server and the address a repository page shows.
  const origin = new URL(page.url()).origin;
  const steps = page.locator('#workflow');
  await expect(steps.locator('ol > li')).toHaveCount(6);
  await expect(steps).toContainText(`cxt setup ${origin}/<creator>/<repository>`);
  await expect(steps.locator('.pub-install')).toContainText(['curl -fsSL', 'irm https://']);
  await expect(steps.locator('.pub-install b')).toHaveText([en.landing.installUnix, en.landing.installWindows]);
  await expect(hero).not.toContainText('cxthub.com');
  // The drawing of the commits says each commit in words and opens one with its conversation.
  await expect(page.locator('#timeline')).toContainText('b7d20f6e91'.slice(0, 7));

  await page.locator('.pub-nav a').filter({ hasText: 'Pricing' }).click();
  await expect(page).toHaveURL(/\/pricing$/);
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
  // Pricing shows the same links, which open the landing at its sections.
  await expect(page.locator('.pub-nav a')).toHaveText(['Sessions at commits', 'Product', 'Security', 'Pricing']);
  await page.locator('.pub-nav a').filter({ hasText: 'Security' }).click();
  await expect(page).toHaveURL(/\/#security$/);
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0);

  // At phone width the setup command wraps inside the page, and the links stay in the header.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/');
  await expect(page.locator('.pub-nav a').first()).toBeVisible();
  const setup = page.locator('#workflow code').filter({ hasText: 'cxt setup' });
  await setup.scrollIntoViewIfNeeded();
  const box = await setup.boundingBox();
  expect(box && box.x + box.width).toBeLessThanOrEqual(390);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

/** A server without billing: the pricing page shows its built-in price list. */
const billingOff: ApiResponse = { status: 503, body: { error: { code: 'billing_unavailable', message: 'billing is not available on this server' } } };

function anonymousApi({ method, pathname }: ApiRequest): ApiResponse | undefined {
  if (method === 'GET' && pathname === '/api/v1/me') return { status: 401, body: { error: { message: 'anonymous fixture' } } };
  if (method === 'GET' && pathname === '/api/v1/billing/plans') return billingOff;
  return undefined;
}

test('sign-in from the landing opens the chosen form, and Back returns to the landing', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, anonymousApi);
  await page.goto('/');
  await page.locator('.pub-bar').getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.locator('.ds-entry')).toBeVisible();
  await expect(page.locator('.ds-entry .ds-b')).toHaveText('DEV');
  await page.goBack();
  await expect(page.locator('.pub-hero')).toBeVisible();
  await expect(page).toHaveURL(/\/$/);

  await page.locator('.pub-bar').getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.locator('.ds-entry').getByRole('button', { name: /Back/ }).click();
  await expect(page.locator('.pub-hero')).toBeVisible();

  // A reload keeps the card's history entry but not the card. A card opened after
  // that still closes on the first Back, from the browser or from the card.
  await page.locator('.pub-bar').getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.reload();
  await expect(page.locator('.pub-hero')).toBeVisible();
  await page.locator('.pub-bar').getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.goBack();
  await expect(page.locator('.pub-hero')).toBeVisible();
  await page.locator('.pub-bar').getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.locator('.ds-entry').getByRole('button', { name: /Back/ }).click();
  await expect(page.locator('.pub-hero')).toBeVisible();
  await expect(page).toHaveURL(/\/$/);
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('the sign-in card says why a link needs an account', async ({ page }) => {
  const unexpected = await installApiFixture(page, (request) => {
    if (request.method === 'GET' && request.pathname === '/api/v1/public/repositories/alice/secret-plans') {
      return { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
    }
    return anonymousApi(request);
  });
  await page.goto('/alice/secret-plans');
  await expect(page.locator('.entry-reason')).toHaveText('alice/secret-plans is private or does not exist. Sign in if you were given access.');
  await page.goto('/login/device?code=WDJB-MJHT');
  await expect(page.locator('.entry-reason')).toContainText('finish connecting cxt on your computer');
  await page.goto('/connect/mcp?request=req_1');
  await expect(page.locator('.entry-reason')).toContainText('whether an agent may read your CXTHub sessions');
  expect(unexpected).toEqual([]);
});

test('device approval names the account and words an expired code in the UI language', async ({ page }) => {
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'GET' && pathname === '/api/v1/me') {
      return { body: { id: 'user-1', email: 'alice@example.test', name: 'Alice', username: 'alice', locale: 'en' } };
    }
    if (method === 'POST' && pathname === '/api/v1/auth/device/approve') {
      return { status: 404, body: { error: { code: 'not_found', message: 'pairing not found' } } };
    }
    return undefined;
  });
  await page.goto('/login/device');
  await expect(page.locator('.ds-entry')).toContainText('Open the link that cxt login printed');
  await expect(page.locator('.ds-code')).toHaveCount(0);
  await page.goto('/login/device?code=WDJB-MJHT');
  await expect(page.locator('.entry-account')).toContainText('Signed in as alice@example.test');
  await page.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(page.locator('.ds-entry [role="alert"] p')).toHaveText('This code has expired or was already used. Run cxt login again in your terminal.');
  await expect(page.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0);
  // The browser's language changes: the message follows it.
  await changeLanguage(page, 'ko');
  await expect(page.locator('.ds-entry [role="alert"] p')).toHaveText(ko.device.expired);
  expect(unexpected).toEqual([]);
});

test('an expired MCP connection request stops asking and says how to start again', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'GET' && pathname === '/api/v1/me') {
      return { body: { id: 'user-1', email: 'alice@example.test', name: 'Alice', username: 'alice', locale: 'en' } };
    }
    if (method === 'GET' && pathname === '/api/v1/oauth/requests/req_old') {
      return { status: 404, body: { error: { code: 'not_found', message: 'authorization request expired' } } };
    }
    return undefined;
  });
  await page.goto('/connect/mcp?request=req_old');
  await expect(page.locator('.ds-entry h1')).toHaveText('This connection request can’t be used');
  await expect(page.locator('.ds-entry [role="alert"] p')).toHaveText('This connection request has expired or does not exist.');
  await expect(page.locator('.ds-entry')).toContainText('Start the connection again from your agent');
  await expect(page.getByRole('button', { name: 'Connect read-only' })).toHaveCount(0);
  await changeLanguage(page, 'ko');
  await expect(page.locator('.ds-entry h1')).toHaveText(ko.oauth.unusableTitle);
  await expect(page.locator('.ds-entry [role="alert"] p')).toHaveText(ko.oauth.requestExpired);
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('joining a repository through an invite link says so, with the role', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const joined = { id: repositoryId, name: 'cxthub', slug: 'cxthub', owner_id: 'user-2', owner_username: 'alice', effective_role: 'member', visibility: 'private', created_at: '2026-08-01T00:00:00Z' };
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method === 'GET' && pathname === '/api/v1/me') {
      return { body: { id: 'user-1', email: 'bob@example.test', name: 'Bob', username: 'bob', locale: 'en' } };
    }
    if (method === 'POST' && pathname === '/api/v1/invites/inv_e2e/accept') return { body: joined };
    if (method === 'GET' && pathname === '/api/v1/repositories') return { body: [joined] };
    if (method === 'GET' && pathname === '/api/v1/repos' && searchParams.get('repository') === repositoryId) return { body: [] };
    if (method === 'GET' && pathname === `/api/v1/repositories/${repositoryId}/members`) return { body: [] };
    return undefined;
  });
  await page.goto('/invite/inv_e2e');
  await expect(page).toHaveURL(/\/alice\/cxthub$/);
  await expect(page.locator('.app-toast p')).toHaveText('Joined repository "cxthub" as Member.');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('an unknown address shows the site header and a way home', async ({ page }) => {
  const unexpected = await installApiFixture(page, anonymousApi);
  await page.goto('/settings/no-such-page');
  await expect(page.locator('.not-found h1')).toHaveText('Page not found.');
  await expect(page.locator('.app-bar')).toBeVisible();
  await page.locator('.not-found').getByRole('link', { name: 'Home', exact: true }).click();
  await expect(page.locator('.pub-hero')).toBeVisible();
  expect(unexpected).toEqual([]);
});

test('signed in, the landing and pricing lead to my repositories', async ({ page }) => {
  // Only where the buttons lead is checked here; the pages they open have their own tests.
  await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'GET' && pathname === '/api/v1/me') {
      return { body: { id: 'user-1', email: 'alice@example.test', name: 'Alice', username: 'alice', locale: 'en' } };
    }
    return undefined;
  });
  await page.goto('/');
  await page.locator('.pub-hero').getByRole('link', { name: 'My repositories', exact: true }).click();
  await expect(page).toHaveURL(/\/alice$/);
  await page.goto('/');
  await page.locator('#workflow').getByRole('link', { name: 'Create a repository', exact: true }).click();
  await expect(page).toHaveURL(/\/settings\/repositories\/new$/);
  await page.goto('/pricing');
  await page.getByRole('button', { name: 'Go to my repositories', exact: true }).click();
  await expect(page).toHaveURL(/\/alice$/);
});

test('pricing shows Free, Basic and Pro per seat and Enterprise bundles, with the launch offer', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'GET' && pathname === '/api/v1/me') {
      return { status: 401, body: { error: { message: 'anonymous fixture' } } };
    }
    if (method === 'GET' && pathname === '/api/v1/billing/plans') return { body: { ...DEFAULT_CATALOG, promotion_until: '2099-12-31T23:59:59Z' } };
    return undefined;
  });

  await page.goto('/pricing');
  await expect(page).toHaveURL(/\/pricing$/);
  await expect(page.locator('.pub-hero h1')).toHaveText('Start free. Pay only for the people who write.');
  await expect(page.locator('article.pub-plan')).toHaveCount(4);
  // Basic sits between Free and Pro.
  await expect(page.locator('article.pub-plan h2')).toHaveText(['Free', 'Basic', 'Pro', 'Enterprise']);
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText('$6/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="first"]')).toHaveText('First month $0, then $6/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="unit"]')).toHaveText('One repository, 10 GiB for the repository');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="includes"]')).toContainText('People who only read are free');
  for (const tier of ['free', 'basic', 'pro', 'enterprise']) {
    await expect(page.locator(`.pub-plan[data-tier="${tier}"] [data-part="includes"]`)).toContainText('Unlimited teammates');
  }
  await expect(page.locator('#pricing-pro-title')).toHaveText('Pro');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText('$8/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="offer"]')).toHaveText('First month free');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="first"]')).toHaveText('First month $0, then $8/seat/mo');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="includes"]')).toContainText('People who only read are free');
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="price"]')).toContainText('$190');
  // Each card names its unit.
  await expect(page.locator('.pub-plan[data-tier="free"] [data-part="unit"]')).toHaveText('1 GiB for each private repository');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="unit"]')).toHaveText('A personal space or an organization, 10 GiB per seat, shared by all its repositories');
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="unit"]')).toHaveText('Several teams, no storage limit, $190/mo per 10 people');
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="includes"]')).toContainText('$19/mo per person');
  // Every feature is there, and none is marked as coming.
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="features"] li')).toHaveCount(11);
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="features"] .ds-b')).toHaveCount(0);
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="contact"]')).toContainText('custom contract');
  await expect(page.getByRole('region', { name: en.pricing.rulesTitle })).toContainText('10 GiB for each seat, shared by all the space\'s repositories: 3 seats give 30 GiB');
  await expect(page.locator('[data-part="launch-offer"]')).toContainText('once for each person who pays');
  await page.getByRole('radio', { name: /^Annual/ }).check();
  // A year is shown as a month's price beside the price of a single month, with what is charged once below.
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="price"]')).toHaveText('$4.67/seat/mo Monthly price: $8');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="offer"]')).toHaveText('First year 30% off');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="price"]')).toHaveText('$3.50/seat/mo Monthly price: $6');
  await expect(page.locator('.pub-plan[data-tier="basic"] [data-part="first"] p').first()).toHaveText('First year $42, then $60/seat/yr');
  await expect(page.locator('.pub-plan[data-tier="pro"] [data-part="first"] p').first()).toHaveText('First year $56, then $80/seat/yr');
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="offer"]')).toHaveText('First year 40% off');
  await expect(page.locator('.pub-plan[data-tier="enterprise"] [data-part="first"]')).toContainText('First year $1,140');
  await page.locator('.pub-plan[data-tier="pro"]').getByRole('button').click();
  await expect(page.locator('.ds-entry')).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/pricing');
  await expect(page.locator('.pub-plan').first()).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('members page orders members, invites and role capabilities without page overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') {
      return {
        body: {
          id: 'user-1',
          email: 'alice@example.test',
          name: 'Alice',
          username: 'alice',
          nickname: 'Alice',
          locale: 'en',
        },
      };
    }
    if (pathname === '/api/v1/repositories') {
      return {
        body: [{
          id: repositoryId,
          name: 'cxthub',
          slug: 'cxthub',
          owner_id: 'user-1', effective_role: 'owner',
          owner_username: 'alice',
          visibility: 'private',
          public_role: 'viewer',
          created_at: '2026-08-01T00:00:00Z',
        }],
      };
    }
    if (pathname === `/api/v1/repositories/${repositoryId}/members`) {
      return {
        body: [{
          repository_id: repositoryId,
          user_id: 'user-1',
          role: 'owner',
          user: { id: 'user-1', name: 'Alice', nickname: 'Alice', email: 'alice@example.test' },
        }],
      };
    }
    if (pathname === `/api/v1/repositories/${repositoryId}/invites`) return { body: [] };
    if (pathname === '/api/v1/repos' && searchParams.get('repository') === repositoryId) return { body: [] };
    return undefined;
  });

  await page.goto('/alice/cxthub?tab=members');
  const matrix = page.getByRole('region', { name: 'Role capabilities', exact: true });
  await expect(matrix).toBeVisible();
  // A phone gets a list, a role in each line with what it adds, and the table is not there for anybody.
  await expect(matrix.getByRole('table')).toHaveCount(0);
  await expect(matrix.getByText('Every role also includes what the roles above it can do.', { exact: true })).toBeVisible();
  await expect(matrix.getByRole('list', { name: 'Repository capabilities by role', exact: true }).getByRole('listitem')).toHaveText([
    'viewerRead sessions on the web', 'pullerDownload team settings and secrets', 'memberUpload sessions', 'maintainerManage secrets · team settings', 'ownerAdminister repository',
  ]);

  // Who is here first, then who may join, then what each role may do.
  await expect(page.locator('main').getByRole('heading', { level: 1 })).toHaveText(/^Members/);
  await expect(page.locator('main').getByRole('heading', { level: 2 })).toHaveText([/^Invites/, 'Role capabilities']);

  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

  // Where the table fits it stands in the place of the list, and nothing of it is cut off.
  await page.setViewportSize({ width: 801, height: 844 });
  await expect(matrix.getByRole('list')).toHaveCount(0);
  await expect(matrix.locator('thead th')).toHaveText(['Capability', 'viewer', 'puller', 'member', 'maintainer', 'owner']);
  await expect(matrix.locator('tbody tr')).toHaveCount(5);
  await expect(matrix.getByRole('cell', { name: /(?<! not) allowed$/ })).toHaveCount(15);
  await expect(matrix.getByRole('cell', { name: / not allowed$/ })).toHaveCount(10);
  const around = matrix.getByRole('table', { name: 'Repository capabilities by role', exact: true }).locator('..');
  const box = await around.evaluate((element) => ({ client: element.clientWidth, scroll: element.scrollWidth }));
  expect(box.scroll).toBeLessThanOrEqual(box.client);
  // Nothing scrolls, so the keyboard does not stop at it.
  await expect(around).not.toHaveAttribute('tabindex');
  await page.setViewportSize({ width: 390, height: 844 });

  await page.reload();
  await expect(matrix).toBeVisible();
  await page.locator('.app-tabs').getByRole('link', { name: /^Code repositories/ }).click();
  await expect(page).toHaveURL(/\/alice\/cxthub\?tab=connections$/);
  await expect(page.locator('.app-tabs [aria-current="page"]')).toContainText('Code repositories');
  await page.goBack();
  await expect(page).toHaveURL(/\/alice\/cxthub\?tab=members$/);
  await expect(matrix).toBeVisible();
  await page.goForward();
  await expect(page.locator('.app-tabs [aria-current="page"]')).toContainText('Code repositories');
  await page.locator('.app-tabs').getByRole('link', { name: 'Settings', exact: true }).click();
  await expect(page).toHaveURL(/\/alice\/cxthub\?tab=settings$/);
  await expect(page.getByRole('region', { name: 'Permissions', exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('region', { name: 'Permissions', exact: true })).toBeVisible();
  await expect(matrix).toHaveCount(0);
  await page.locator('.app-tabs').getByRole('link', { name: /^Members/ }).click();
  await expect(page).toHaveURL(/\/alice\/cxthub\?tab=members$/);
  await expect(matrix).toBeVisible();
  await page.locator('.app-tabs').getByRole('link', { name: 'Sessions', exact: true }).click();
  await expect(page).toHaveURL(/\/alice\/cxthub\?tab=sessions$/);
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('public repository management controls deny non-maintainers without opening dialogs', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') {
      return {
        body: {
          id: 'member-1',
          email: 'member@example.test',
          name: 'Member',
          username: 'member',
          nickname: 'Member',
          locale: 'en',
        },
      };
    }
    if (pathname === '/api/v1/repositories') {
      return {
        body: [{
          id: repositoryId,
          name: 'cxthub',
          slug: 'cxthub',
          owner_id: 'owner-1', effective_role: 'member',
          owner_username: 'alice',
          visibility: 'public',
          public_role: 'viewer',
          created_at: '2026-08-01T00:00:00Z',
        }],
      };
    }
    if (pathname === `/api/v1/repositories/${repositoryId}/members`) {
      return {
        body: [{
          repository_id: repositoryId,
          user_id: 'member-1',
          role: 'member',
          user: { id: 'member-1', name: 'Member', nickname: 'Member', email: 'member@example.test' },
        }],
      };
    }
    if (pathname === '/api/v1/repos' && searchParams.get('repository') === repositoryId) {
      return {
        body: [{
          id: repoId,
          remote_url: 'https://github.com/wnsdy95/cxthub.git',
          default_branch: 'main',
        }],
      };
    }
    if (pathname.startsWith(`/api/v1/repos/${repoId}/settings/`)) return { body: null };
    if (pathname === `/api/v1/repos/${repoId}/secrets`) return { body: null };
    return undefined;
  });

  await page.goto('/alice/cxthub');
  const settingsTab = page.locator('.app-tabs').getByRole('link', { name: 'Settings', exact: true });
  await expect(settingsTab).toBeVisible();
  await settingsTab.click();
  await expect(page.getByRole('alert')).toContainText('Repository settings require owner access');
  await expect(page).toHaveURL(/\/alice\/cxthub$/);

  // The refusal stays until it is closed.
  await page.getByRole('alert').getByRole('button', { name: 'Close', exact: true }).click();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await openDetails(page);
  const teamSection = page.getByRole('region', { name: 'Team defaults', exact: true });
  await teamSection.getByRole('button', { name: 'Upload team defaults' }).click();
  await expect(teamSection.getByRole('alert')).toContainText('maintainer or owner');
  await expect(page.getByRole('dialog', { name: 'Upload team defaults' })).toHaveCount(0);

  const secretsSection = page.getByRole('region', { name: '.cxtsecrets', exact: true });
  await secretsSection.getByRole('button', { name: '.cxtsecrets settings' }).click();
  await expect(secretsSection.getByRole('alert')).toContainText('maintainer or owner');
  await expect(page.getByRole('dialog', { name: '.cxtsecrets settings' })).toHaveCount(0);

  await page.goto('/alice/cxthub?tab=settings');
  await expect(page.locator('.access-denied')).toContainText('Repository settings require owner access');
  await expect(page.getByRole('region', { name: 'Visibility', exact: true })).toHaveCount(0);
  // The denial is not a dead end: it leads to the person's repositories, home, or another account.
  const denied = page.locator('.access-denied');
  await expect(denied.getByRole('link', { name: 'My repositories', exact: true })).toBeVisible();
  await expect(denied.getByRole('link', { name: 'Home', exact: true })).toHaveAttribute('href', '/');
  await expect(denied.getByRole('button', { name: 'Sign in with another account', exact: true })).toBeVisible();
  await expect(page.locator('header.app-bar')).toBeVisible();
  await expectAccessible(page, 'the repository settings denial');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('anonymous public settings URL renders access denial instead of repository context', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const unexpected = await installApiFixture(page, publicRepositoryApi());

  await page.goto('/alice/cxthub?tab=settings');
  await expect(page.locator('.access-denied')).toContainText('Repository settings require owner access');
  await expect(page.locator('.anchor-view')).toHaveCount(0);
  const denied = page.locator('.access-denied');
  await expect(denied.getByRole('link', { name: 'Home', exact: true })).toHaveAttribute('href', '/');
  await denied.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.locator('.ds-entry')).toBeVisible();
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('signed-in non-member stays on the public repository route and gets settings denial', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const publicApi = publicRepositoryApi();
  const unexpected = await installApiFixture(page, (request) => {
    const { method, pathname } = request;
    if (method === 'GET' && pathname === '/api/v1/me') {
      return {
        body: {
          id: 'outsider-1',
          email: 'outsider@example.test',
          name: 'Outsider',
          username: 'outsider',
          nickname: 'Outsider',
          locale: 'en',
        },
      };
    }
    if (method === 'GET' && pathname === '/api/v1/repositories') return { body: [] };
    return publicApi(request);
  });

  await page.goto('/alice/cxthub?tab=settings');
  await expect(page).toHaveURL(/\/alice\/cxthub\?tab=settings$/);
  await expect(page.getByText('Public view', { exact: true })).toBeVisible();
  await expect(page.locator('.access-denied')).toContainText('Repository settings require owner access');
  await expect(page.locator('.app-side-left')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toHaveCount(0);
  await expect(page.locator('.access-denied').getByRole('link', { name: 'My repositories', exact: true })).toHaveAttribute('href', '/outsider');
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});


test('Organization owner opens repositories directly and retains audited administration', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  const organizationId = 'ent_11111111111111111111111111111111';
  const organizationRepositoryId = 'ws_11111111111111111111111111111111';
  const organization = {
    id: organizationId,
    namespace_id: 'ns_11111111111111111111111111111111',
    name: 'Acme Engineering',
    slug: 'acme',
    created_by: 'owner-1',
    created_at: '2026-09-03T00:00:00Z',
  };
  const repository = {
    id: organizationRepositoryId,
    name: 'Platform',
    slug: 'platform',
    owner_id: 'admin-1', effective_role: 'owner',
    owner_namespace_id: organization.namespace_id,
    owner_username: 'acme',
    visibility: 'private',
    created_at: '2026-09-03T00:00:00Z',
  };
  let usageReads = 0;
  let reconciled = false;
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (pathname === `/api/v1/namespaces/${organization.namespace_id}/storage` && method === 'GET') {
      usageReads++;
      return { body: { namespace_id: organization.namespace_id, policy: { plan: 'enterprise', included_bytes: 50 * 2 ** 30, pay_as_you_go: true, max_bytes: 55 * 2 ** 30, grace_bytes: 0, grace_until: null }, policy_revision: 1,
        current_bytes: (reconciled ? 49 : 56) * 2 ** 30, excess_bytes: (reconciled ? 0 : 6) * 2 ** 30, state: reconciled ? 'active' : 'read_only', metered_since: '2026-09-01T00:00:00Z', period_start: '2026-09-01T00:00:00Z', period_end: '2026-09-16T00:00:00Z', overage_byte_hours: '1073741824', entries: [] } };
    }
    if (pathname === `/api/v1/namespaces/${organization.namespace_id}/storage/reconcile` && method === 'POST') { reconciled = true; return { body: { reconciled: true } }; }
    if (method === 'GET' && pathname === '/api/v1/me') {
      return { body: { id: 'owner-1', email: 'owner@acme.test', name: 'Owner', username: 'owner', locale: 'en' } };
    }
    if (method === 'GET' && pathname === '/api/v1/public/namespaces/acme') {
      return { body: { kind: 'organization', ...organization, repositories: [] } };
    }
    if (method === 'GET' && pathname === '/api/v1/organizations') return { body: [organization] };
    if (method === 'GET' && pathname === `/api/v1/organizations/${organizationId}`) return { body: organization };
    if (method === 'GET' && pathname === `/api/v1/organizations/${organizationId}/members`) {
      return {
        body: [{
          organization_id: organizationId,
          user_id: 'owner-1',
          role: 'owner',
          user: { id: 'owner-1', email: 'owner@acme.test', name: 'Owner', username: 'owner' },
          created_at: '2026-09-03T00:00:00Z',
        }],
      };
    }
    if (method === 'GET' && pathname === `/api/v1/organizations/${organizationId}/policy`) {
      return {
        body: {
          organization_id: organizationId,
          repository_creation: 'admins',
          default_repository_visibility: 'private',
          allow_public_repositories: true,
          break_glass_enabled: true,
          break_glass_max_minutes: 60,
          updated_at: '2026-09-03T00:00:00Z',
        },
      };
    }
    if (method === 'GET' && pathname === `/api/v1/organizations/${organizationId}/repositories`) return { body: [repository] };
    if (method === 'GET' && pathname === '/api/v1/repositories') return { body: [repository] };
    if (method === 'GET' && pathname === `/api/v1/organizations/${organizationId}/invitations`) return {body:[]};
    if (method === 'GET' && pathname === '/api/v1/public/repositories/acme/platform') return { body: repository };
    if (method === 'GET' && pathname === '/api/v1/repos' && searchParams.get('repository') === organizationRepositoryId) {
      return { body: [] };
    }
    return undefined;
  });

  await page.goto('/acme');
  await expect(page.locator('.acct-cols h1')).toHaveText('Acme Engineering');
  await expect(page.getByRole('link', { name: 'Members', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Audit log', exact: true })).toBeVisible();
  await expect(page.locator('.ds-card:not(.ds-sk *)').getByRole('link')).toHaveAttribute('href', '/acme/platform');
  await expect(page.getByRole('button',{name:'Emergency read access'})).toHaveCount(0);

  expect(usageReads).toBe(0);
  await page.getByRole('link', { name: 'Storage usage', exact: true }).click();
  await expect(page.locator('main .ds-b[role="status"]')).toHaveText('Storage limit reached');
  await expect(page.locator('main .ds-stats')).toContainText('50 GiB');
  await expect(page.locator('main .ds-stats')).toContainText('56 GiB');
  await expect(page.locator('main')).toContainText('Existing history remains readable');
  await page.getByRole('button', { name: 'Reconcile from stored data' }).click();
  await expect(page.locator('main .ds-b[role="status"]')).toHaveText('Within allowance');
  await expect(page.locator('main .ds-stats')).toContainText('49 GiB');
  expect(usageReads).toBeGreaterThan(1);

	await page.getByRole('link', { name: 'Members', exact: true }).click();
	await expect(page.locator('main')).toContainText('owners have owner access to every repository');
	await expect(page).toHaveURL(/\/acme\?tab=people$/);
	const lastOwnerRole = page.getByRole('combobox', { name: "Change Owner's organization role" });
	await expect(lastOwnerRole).toBeDisabled();
	await expect(lastOwnerRole).toHaveAccessibleDescription('An organization must always keep at least one owner.');
	await expect(page.getByLabel('Email or @username')).toBeVisible();
  await expect(page.getByRole('button', {name:'Create invitation',exact:true})).toBeVisible();
	await page.getByRole('link', { name: 'Repositories', exact: true }).click();

  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});


test('real cxtd wire renders a newly created public profile', async ({ page }, testInfo) => {
  test.skip(!process.env.CXT_E2E_FULLSTACK, 'full-stack smoke runs in CI or with CXT_E2E_FULLSTACK=1');

  const pageErrors = capturePageErrors(page);
  const api = page.context().request;
  const origin = 'http://127.0.0.1:4174';
  const mutationHeaders = { Origin: origin, 'X-Cxt-CSRF': '1' };
  const repositoryName = `Browser_E2E_${testInfo.retry}`;

  const login = await api.post('/api/v1/auth/session', {
    headers: {
      ...mutationHeaders,
      Authorization: 'Bearer dev:browser-e2e@example.test:Browser E2E',
    },
  });
  expect(login.ok()).toBe(true);

  const meResponse = await api.get('/api/v1/me');
  expect(meResponse.ok()).toBe(true);
  const me = (await meResponse.json()) as { username: string };

  const create = await api.post('/api/v1/repositories', {
    headers: mutationHeaders,
    data: { name: repositoryName },
  });
  expect(create.ok()).toBe(true);
  const repository = (await create.json()) as { id: string };

  const publish = await api.patch(`/api/v1/repositories/${encodeURIComponent(repository.id)}`, {
    headers: mutationHeaders,
    data: { visibility: 'public' },
  });
  expect(publish.ok()).toBe(true);

  const logout = await api.delete('/api/v1/auth/session', { headers: mutationHeaders });
  expect(logout.ok()).toBe(true);

  const tokenActivity = renderedAnswer(page, (url) => url.pathname === `/api/v1/public/users/${encodeURIComponent(me.username)}/token-activity`);
  await page.goto(`/${encodeURIComponent(me.username)}`);
  await expect(page.locator('.acct-cols h1')).toHaveText('Browser E2E');
  await expect(page.locator('.ds-card:not(.ds-sk *) .ds-mono').filter({ hasText: repositoryName })).toHaveCount(1);
  // The old capture graph and feed are gone.
  await expect(page.locator('.contrib-legend, .act')).toHaveCount(0);
  // Token activity counts only what a visitor can open, and this person has no session yet: the
  // server says there is nothing (or, without the endpoint yet, 404), and once the page has
  // rendered that answer the section stays out of the way.
  const answer = await tokenActivity;
  expect([200, 404]).toContain(answer.status());
  if (answer.status() === 200) expect(await answer.json()).toMatchObject({ view: 'open', days: [], total: 0, hidden: false });
  await expect(page.locator('.heatmap-section')).toHaveCount(0);
  expect(pageErrors).toEqual([]);
});

test('independent API and MCP complete remote OAuth consent, PKCE, read-only call, and revocation', async ({ page }, info) => {
  test.skip(!process.env.CXT_E2E_FULLSTACK, 'full-stack smoke runs in CI or with CXT_E2E_FULLSTACK=1');

  const pageErrors = capturePageErrors(page);
  const api = page.context().request;
  const origin = 'http://127.0.0.1:4174';
  const callback = `${origin}/e2e-mcp-callback`;
  const verifier = 'v'.repeat(64);
  const challenge = createHash('sha256').update(verifier).digest('base64url');
  const email = `mcp-e2e-${Date.now()}-${info.workerIndex}-${info.retry}@example.test`;

  const login = await api.post('/api/v1/auth/session', {
    headers: { Origin: origin, 'X-Cxt-CSRF': '1', Authorization: `Bearer dev:${email}:MCP E2E` },
  });
  expect(login.ok()).toBe(true);

  const registration = await api.post('/oauth/register', {
    data: {
      client_name: 'Codex App E2E',
      redirect_uris: [callback],
      grant_types: ['authorization_code'],
      response_types: ['code'],
      token_endpoint_auth_method: 'none',
    },
  });
  expect(registration.status()).toBe(201);
  const client = (await registration.json()) as { client_id: string };

  const authorize = new URL('/oauth/authorize', origin);
  authorize.search = new URLSearchParams({
    response_type: 'code',
    client_id: client.client_id,
    redirect_uri: callback,
    code_challenge: challenge,
    code_challenge_method: 'S256',
    resource: `${origin}/mcp`,
    scope: 'mcp:read',
    state: 'playwright-state',
  }).toString();
  await page.goto(authorize.toString());
  await expect(page).toHaveURL(/\/connect\/mcp\?request=/);
  await expect(page.getByRole('heading', { name: 'Connect read-only context to this agent?' })).toBeVisible();
  await expect(page.locator('.ds-entry')).toContainText('Codex App E2E');
  await expect(page.locator('.ds-entry')).toContainText(callback);
  await expect(page.locator('.ds-entry')).toContainText('not verified');

  await page.route(`${callback}**`, async (route) => {
    await route.fulfill({ status: 200, contentType: 'text/html', body: '<main>OAuth callback received</main>' });
  });
  await page.getByRole('button', { name: 'Connect read-only' }).click();
  await expect(page).toHaveURL(new RegExp(`${callback.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\?`));
  const callbackURL = new URL(page.url());
  expect(callbackURL.searchParams.get('state')).toBe('playwright-state');
  const code = callbackURL.searchParams.get('code');
  expect(code).toBeTruthy();

  const tokenResponse = await api.post('/oauth/token', {
    form: {
      grant_type: 'authorization_code',
      client_id: client.client_id,
      redirect_uri: callback,
      code: code ?? '',
      code_verifier: verifier,
      resource: `${origin}/mcp`,
    },
  });
  expect(tokenResponse.ok()).toBe(true);
  const tokens = (await tokenResponse.json()) as { access_token: string; refresh_token: string; scope: string };
  expect(tokens.scope).toBe('mcp:read');

  const mcp = await api.post('/mcp', {
    headers: { Authorization: `Bearer ${tokens.access_token}`, Accept: 'application/json, text/event-stream' },
    data: { jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'repository_list', arguments: {} } },
  });
  expect(mcp.ok()).toBe(true);
  const listing = await mcp.json();
  expect(listing.result.isError).not.toBe(true);
  const catalogue = JSON.parse(listing.result.content[0].text);
  expect(catalogue.repositories).toEqual([]);
  expect(catalogue.next_cursor).toBe('');

  const me = await (await api.get('/api/v1/me')).json();
  const repositoryResponse = await api.post('/api/v1/repositories', {
    headers: { Origin: origin, 'X-Cxt-CSRF': '1' }, data: { name: 'MCP_Link_Status' },
  });
  expect(repositoryResponse.ok(), await repositoryResponse.text()).toBe(true);
  const repository = await repositoryResponse.json();
  const remote = `${origin}/${me.username}/${repository.slug}`;
  const contextRepo = `sha256:${createHash('sha256').update(remote.replace(/^https?:\/\//, '').toLowerCase()).digest('hex')}`;
  const contextRepository = await api.post('/api/v1/repos', {
    headers: { Origin: origin, 'X-Cxt-CSRF': '1' },
    data: { id: contextRepo, remote_url: remote, default_branch: 'main' },
  });
  expect(contextRepository.ok(), await contextRepository.text()).toBe(true);
  // The API and the tool server answer the same thing about the new repository's sessions.
  const sessionsResponse = await api.get(`/api/v1/repos/${encodeURIComponent(contextRepo)}/anchored-sessions`);
  expect(sessionsResponse.ok()).toBe(true);
  expect(await sessionsResponse.json()).toEqual([]);
  const callTool = async (name: string) => {
    const toolResponse = await api.post('/mcp', {
      headers: { Authorization: `Bearer ${tokens.access_token}`, Accept: 'application/json, text/event-stream' },
      data: { jsonrpc: '2.0', id: name, method: 'tools/call', params: { name, arguments: { repository: contextRepo } } },
    });
    expect(toolResponse.ok()).toBe(true);
    return toolResponse.json();
  };
  const listed = await callTool('session_list');
  expect(listed.result.isError, JSON.stringify(listed)).not.toBe(true);
  const piece = JSON.parse(listed.result.content[0].text);
  expect(piece.page_complete).toBe(true);
  expect(JSON.parse(piece.json_fragment)).toEqual({ sessions: [] });
  // A tool that read captures is no longer known.
  const removedTool = await callTool('context_link_status');
  expect(removedTool.result.isError).toBe(true);
  await api.patch('/api/v1/me', {headers:{Origin:origin,'X-Cxt-CSRF':'1'},data:{locale:'en'}});
  await page.goto(`/${me.username}`);
  await page.getByRole('button', { name: /, Profile menu$/ }).click();
  await page.getByRole('link', {name:'Account settings',exact:true}).click();
  await expect(page).toHaveURL(/\/settings\/account$/);
  await expect(page.getByRole('heading', { name: 'Connected MCP applications', exact: true })).toBeVisible();
  await expect(page.getByRole('main')).toContainText('Codex App E2E');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.getByRole('button', {name:'Disconnect application Codex App E2E',exact:true}).click();
  await page.getByRole('group').getByRole('button', {name:'Disconnect application',exact:true}).click();
  await expect(page.getByText(/^No connected applications\./)).toBeVisible();
  const refresh = await api.post('/oauth/token', {form:{grant_type:'refresh_token',client_id:client.client_id,refresh_token:tokens.refresh_token,resource:`${origin}/mcp`}});
  expect(refresh.status()).toBe(400);
  const afterRevoke = await api.post('/mcp', {
    headers: { Authorization: `Bearer ${tokens.access_token}`, Accept: 'application/json, text/event-stream' },
    data: { jsonrpc: '2.0', id: 2, method: 'ping' },
  });
  expect(afterRevoke.status()).toBe(401);
  expect(pageErrors).toEqual([]);
});

// A signed-in person who opens a repository that is private to them, or does not exist, is told the same thing in
// both cases, inside the app's header, with a way on.
test('signed-in person on an unavailable repository gets the app header and next steps', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  let signedIn = true;
  const unexpected = await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'DELETE' && pathname === '/api/v1/auth/session') { signedIn = false; return { body: { status: 'ok' } }; }
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return signedIn
      ? { body: { id: 'outsider-1', email: 'outsider@example.test', name: 'Outsider', username: 'outsider', nickname: 'Outsider', locale: 'en' } }
      : { status: 401, body: { error: { message: 'Sign in required' } } };
    if (pathname === '/api/v1/repositories') return { body: [] };
    if (pathname === '/api/v1/public/repositories/alice/secret') return { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
    return undefined;
  });

  await page.goto('/alice/secret');
  const denied = page.locator('.access-denied');
  await expect(denied).toContainText('This repository is unavailable or private.');
  await expect(page.locator('header.app-bar')).toBeVisible();
  await expect(page.getByRole('button', { name: /, Profile menu$/ })).toBeVisible();
  await expect(denied.getByRole('link', { name: 'My repositories', exact: true })).toHaveAttribute('href', '/outsider');
  await expect(denied.getByRole('link', { name: 'Home', exact: true })).toHaveAttribute('href', '/');
  await expectAccessible(page, 'the unavailable repository page');
  // Another account: signing out leads to sign-in, which says the repository may need another account.
  await denied.getByRole('button', { name: 'Sign in with another account', exact: true }).click();
  await expect(page).toHaveURL(/\/alice\/secret$/);
  await expect(page.locator('.access-denied')).toHaveCount(0);
  await expect(page.locator('.ds-entry')).toBeVisible();
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});
