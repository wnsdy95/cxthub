import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, type ApiRequest, type ApiResponse } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { en } from '../src/i18n/locales/en';
import { enLegal } from '../src/i18n/locales/en.legal';
import { ko } from '../src/i18n/locales/ko';
import { spacePagesAnswer } from './space-pages-fixture';

// The entry screens: signing in, approving a computer, an MCP connection, an address nobody knows, and the band that
// asks about analytics.

const POSTHOG = { VITE_POSTHOG_KEY: 'phc_e2e', VITE_POSTHOG_HOST: 'https://ph.e2e.invalid' };
const FIREBASE = { VITE_FIREBASE_API_KEY: 'e2e-key', VITE_FIREBASE_AUTH_DOMAIN: 'e2e.invalid', VITE_FIREBASE_PROJECT_ID: 'e2e', VITE_GITHUB_LOGIN: 'true' };

/** Serves the app's modules as a build with these variables would have them. Without them there is no band and no provider. */
async function withBuildVariables(page: Page, variables: Record<string, string>): Promise<void> {
  expect(test.info().tags, 'a build has no modules to change').toContain('@source');
  await page.route(/\/src\/.*\.tsx?(\?|$)/, async (route) => {
    const read = await route.fetch().then(async (response) => ({ response, text: await response.text() })).catch(() => null);
    // The page left while it was still reading ahead. If it is there and misses a file, it says so itself.
    if (!read) return route.abort().catch(() => undefined);
    const body = read.text.replace(/import\.meta\.env = (\{.*?\});/, (_, env: string) => `import.meta.env = ${JSON.stringify({ ...JSON.parse(env) as object, ...variables })};`);
    await route.fulfill({ response: read.response, body });
  });
  await page.route('https://ph.e2e.invalid/**', (route) => route.fulfill({ json: {} }));
}

/** An ID token as Firebase makes them, but signed by nobody. */
const part = (value: object) => Buffer.from(JSON.stringify(value)).toString('base64url');
const UNSIGNED = `${part({ alg: 'none' })}.${part({ sub: 'fb-alex', user_id: 'fb-alex', iat: 1, exp: 4_102_444_800, email_verified: true })}.x`;

const consentRequest = { client_name: 'An agent with quite a long name of its own', resource: 'https://cxthub.example.test/mcp', redirect_uri: 'http://localhost:3118/callback/with/a/long/path/that/must/be/read/in/full' };
function answer(signedOut = false) {
  return (request: ApiRequest): ApiResponse | undefined => {
    if (request.pathname === '/api/v1/oauth/requests/req_1') return { body: consentRequest };
    if (request.pathname === '/api/v1/oauth/requests/req_old') return { status: 404, body: { error: { code: 'not_found', message: 'authorization request expired' } } };
    if (request.pathname === '/api/v1/auth/device/approve') return { status: 404, body: { error: { code: 'not_found', message: 'pairing not found' } } };
    if (request.pathname === '/api/v1/invites/inv_old/accept') return { status: 410, body: { error: { code: 'expired', message: 'invite expired' } } };
    return spacePagesAnswer(request, { signedOut });
  };
}

const SIGNED_IN = { device: '/login/device?code=WDJB-MJHT', 'device without a code': '/login/device', consent: '/connect/mcp?request=req_1', 'consent, gone': '/connect/mcp?request=req_old', 'repository invitation, gone': '/invite/inv_old', 'not found': '/settings/no-such-page' };
const SIGNED_OUT = { 'sign in for a computer': '/login/device?code=WDJB-MJHT', 'not found, signed out': '/settings/no-such-page' };

for (const locale of ['en', 'ko'] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`the entry screens are accessible and fit every width in ${locale}`, { tag: '@source' }, async ({ page }) => {
      test.setTimeout(120_000);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await withBuildVariables(page, FIREBASE);
      let signedOut = false;
      const unexpected = await installApiFixture(page, (request) => answer(signedOut)(request));
      for (const out of [false, true]) {
        signedOut = out;
        for (const [name, path] of Object.entries(out ? SIGNED_OUT : SIGNED_IN)) {
          await page.goto(path);
          await expect(page.locator('main h1')).toHaveCount(1);
          await expect(page.getByText((locale === 'ko' ? ko : en).oauth.loading)).toHaveCount(0);
          await expect(page.getByText((locale === 'ko' ? ko : en).app.joining)).toHaveCount(0);
          for (const width of [375, 768, 1440]) {
            await page.setViewportSize({ width, height: 900 });
            expect(await page.evaluate(() => document.documentElement.scrollWidth), `${name} at ${width}`).toBeLessThanOrEqual(width);
          }
          for (const colorScheme of ['light', 'dark'] as const) {
            await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
            await expectNoAxeViolations(page, `${name}, ${locale}, ${colorScheme}`);
          }
        }
      }
      expect(unexpected).toEqual([]);
    });
  });
}

for (const locale of ['en', 'ko'] as const) {
  test.describe(`a refused verification, with the browser in ${locale}`, () => {
    test.use({ locale });
    test(`says why and leads back, in ${locale}`, async ({ page }) => {
      const words = (locale === 'ko' ? ko : en).verificationRefused;
      const unexpected = await installApiFixture(page, answer());
      const [own] = spacePagesAnswer({ method: 'GET', pathname: '/api/v1/enterprises', searchParams: new URLSearchParams() })?.body as { id: string; name: string; slug: string }[];
      for (const width of [390, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        for (const reason of ['failed', 'old_login', 'old_company_sign_in'] as const) {
          await page.goto(`/settings/enterprises?enterprise=${own.id}&refused=${reason}`);
          await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.title);
          await expect(page.getByText(words[reason])).toBeVisible();
          await expect(page.getByRole('link', { name: words.back.replace('{name}', own.name) })).toHaveAttribute('href', `/enterprises/${own.slug}?tab=identity`);
          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        }
        await expectNoAxeViolations(page, `a refused verification, ${locale}, ${width}`);
        // The code of a newer server, and an enterprise that is not in the person's list.
        await page.goto('/settings/enterprises?enterprise=ent_other&refused=%3Cb%3Enew');
        await expect(page.getByText(words.failed)).toBeVisible();
        await expect(page.getByText(words.link)).toBeVisible();
        await expect(page.getByRole('link', { name: words.enterprises })).toHaveAttribute('href', '/settings/enterprises');
      }
      expect(unexpected).toEqual([]);
    });
  });
}

test('the form keeps what was typed and the focus when the sign-in is refused', { tag: '@source' }, async ({ page }) => {
  await withBuildVariables(page, FIREBASE);
  await installApiFixture(page, answer(true));
  let answered = 0;
  await page.route('https://identitytoolkit.googleapis.com/**', (route) => { answered += 1; return route.fulfill({ status: 400, json: { error: { code: 400, message: 'INVALID_LOGIN_CREDENTIALS', errors: [] } } }); });
  await page.goto('/login/device?code=WDJB-MJHT');
  await expect(page.getByLabel('Email', { exact: true })).toBeFocused();
  // The two forms are one choice of a radio group, moved with the arrow keys.
  await page.getByRole('radio', { name: 'Sign in', exact: true }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('radio', { name: 'Sign up', exact: true })).toBeChecked();
  await expect(page.getByLabel('Password', { exact: true })).toHaveAttribute('autocomplete', 'new-password');
  await page.keyboard.press('ArrowLeft');
  await expect(page.getByLabel('Password', { exact: true })).toHaveAttribute('autocomplete', 'current-password');
  await page.getByLabel('Email', { exact: true }).fill('alex@example.test');
  await page.getByLabel('Password', { exact: true }).fill('not-the-one');
  await page.getByRole('button', { name: 'Show password', exact: true }).click();
  await expect(page.getByLabel('Password', { exact: true })).toHaveAttribute('type', 'text');
  await page.getByLabel('Password', { exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('form [role="alert"]')).toHaveText('Incorrect email or password.');
  await expect(page.getByLabel('Password', { exact: true })).toBeFocused();
  await expect(page.getByLabel('Password', { exact: true })).toHaveValue('not-the-one');
  await expect(page.getByLabel('Email', { exact: true })).toHaveValue('alex@example.test');
  expect(answered).toBe(1);
  // A code of the provider that has no sentence of its own is not shown as it is.
  await page.route('https://identitytoolkit.googleapis.com/**', (route) => route.fulfill({ status: 400, json: { error: { code: 400, message: 'SOMETHING_NOBODY_KNOWS', errors: [] } } }));
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.locator('form [role="alert"] > div > p')).toHaveText(en.accountErrors.generic);
});

for (const locale of ['en', 'ko'] as const) {
  test.describe(`the browser is in ${locale}`, () => {
    test.use({ locale });
    test(`a forgotten password gets a link, and no answer tells whether there is an account, in ${locale}`, { tag: '@source' }, async ({ page }) => {
      const words = (locale === 'ko' ? ko : en).auth;
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await withBuildVariables(page, FIREBASE);
      const unexpected = await installApiFixture(page, answer(true));
      const asked: { body: Record<string, unknown>; locale: string | undefined }[] = [];
      let refusal: string | undefined;
      await page.route('https://identitytoolkit.googleapis.com/**', (route) => {
        asked.push({ body: route.request().postDataJSON() as Record<string, unknown>, locale: route.request().headers()['x-firebase-locale'] });
        return refusal ? route.fulfill({ status: 400, json: { error: { code: 400, message: refusal, errors: [] } } }) : route.fulfill({ json: { email: 'alex@example.test' } });
      });
      await page.goto('/login/device?code=WDJB-MJHT');
      const email = page.getByLabel(words.emailAria, { exact: true });
      await email.fill('alex@example.test');
      await page.getByLabel(words.password, { exact: true }).fill('not-the-one');
      await page.getByRole('button', { name: words.forgot, exact: true }).click();

      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.resetTitle);
      await expect(email).toBeFocused();
      await expect(email).toHaveValue('alex@example.test');
      await expect(page.locator('input[type="password"]')).toHaveCount(0);
      await page.getByRole('button', { name: words.resetSend, exact: true }).click();
      const sent = words.resetSent.replace('{email}', 'alex@example.test');
      await expect(page.getByRole('status').filter({ hasText: sent })).toBeVisible();
      expect(asked).toHaveLength(1);
      expect(asked[0]).toMatchObject({ locale, body: { requestType: 'PASSWORD_RESET', email: 'alex@example.test' } });
      // The page the e-mail leads back to is the start page, never the address with the code.
      expect(asked[0].body.continueUrl).toBe(`${new URL(page.url()).origin}/`);
      for (const width of [375, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      }
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
        await expectNoAxeViolations(page, `password reset, ${locale}, ${colorScheme}`);
      }

      // An address without an account gets the same answer.
      refusal = 'EMAIL_NOT_FOUND';
      await email.fill('nobody@example.test');
      await page.getByRole('button', { name: words.resetAgain, exact: true }).click();
      await expect(page.getByRole('status').filter({ hasText: words.resetSent.replace('{email}', 'nobody@example.test') })).toBeVisible();
      await expect(page.locator('main [role="alert"]')).toHaveCount(0);
      // What the reader can do something about is said.
      refusal = 'TOO_MANY_ATTEMPTS_TRY_LATER';
      await page.getByRole('button', { name: words.resetAgain, exact: true }).click();
      await expect(page.locator('form [role="alert"]')).toHaveText(words.errTooMany);
      await expect(page.getByText(sent)).toHaveCount(0);

      await page.getByRole('button', { name: words.resetBack, exact: true }).click();
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.tagline);
      await expect(email).toHaveValue('nobody@example.test');
      await expect(page.getByLabel(words.password, { exact: true })).toHaveValue('');
      await page.getByRole('radio', { name: (locale === 'ko' ? ko : en).common.signUp, exact: true }).check();
      await expect(page.getByRole('button', { name: words.forgot, exact: true })).toHaveCount(0);
      expect(unexpected).toEqual([]);
    });
  });
}

type Does = 'PASSWORD_RESET' | 'VERIFY_EMAIL' | 'VERIFY_AND_CHANGE_EMAIL' | 'RECOVER_EMAIL';
/**
 * Firebase's answers about the code of an e-mail's link, which works once. `refuse` answers the next request with an error.
 * With `others`, a request about something else than a code goes on to the route set up before.
 */
async function withLinkCode(page: Page, does: Does, others = false) {
  const seen = { asked: [] as string[], used: 0, body: {} as Record<string, unknown>, refuse: '' };
  await page.route('https://identitytoolkit.googleapis.com/**', (route) => {
    const path = new URL(route.request().url()).pathname, body = route.request().postDataJSON() as Record<string, unknown> | null;
    if (others && !body?.oobCode) return route.fallback();
    if (body?.oobCode !== 'one-time') return route.fulfill({ status: 400, json: { error: { code: 400, message: 'INVALID_OOB_CODE', errors: [] } } });
    seen.asked.push(`${path.split(':').pop()}${body.newPassword ? ' with a password' : ''}`);
    const refusal = seen.refuse || (seen.used > 0 ? 'INVALID_OOB_CODE' : '');
    seen.refuse = '';
    if (refusal) return route.fulfill({ status: 400, json: { error: { code: 400, message: refusal, errors: [] } } });
    if (body.newPassword || path.endsWith(':update')) { seen.used += 1; seen.body = body; }
    return route.fulfill({ json: { email: 'alex@example.test', ...(does === 'VERIFY_AND_CHANGE_EMAIL' ? { newEmail: 'new@example.test' } : {}), requestType: does } });
  });
  return seen;
}
const linkTo = (mode: string, code = 'one-time') => `/login/email?mode=${mode}&oobCode=${code}&apiKey=other&continueUrl=https%3A%2F%2Felsewhere.example.test%2F&lang=ko`;

for (const locale of ['en', 'ko'] as const) {
  test.describe(`an e-mail's link, with the browser in ${locale}`, () => {
    test.use({ locale });
    const texts = locale === 'ko' ? ko : en, words = texts.accountEmail;
    const looksRight = async (page: Page, name: string) => {
      for (const width of [375, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${name} at ${width}`).toBeLessThanOrEqual(width);
      }
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
        await expectNoAxeViolations(page, `${name}, ${locale}, ${colorScheme}`);
      }
    };

    test(`a new password is chosen on this site, in ${locale}`, { tag: '@source' }, async ({ page }) => {
      await withBuildVariables(page, FIREBASE);
      const unexpected = await installApiFixture(page, answer(true));
      const seen = await withLinkCode(page, 'PASSWORD_RESET');
      await page.goto(linkTo('resetPassword'));
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.choose);
      await expect(page.getByLabel(texts.auth.emailAria, { exact: true })).toHaveValue('alex@example.test');
      const field = page.getByLabel(words.password, { exact: true });
      await expect(field).toBeFocused();
      await expect(field).toHaveAttribute('autocomplete', 'new-password');
      // Looking at the code does not use it up.
      expect(seen.asked).toEqual(['resetPassword']);
      await looksRight(page, 'a new password');

      seen.refuse = 'WEAK_PASSWORD : Password should be at least 6 characters';
      await field.fill('short');
      await page.keyboard.press('Enter');
      await expect(page.locator('form [role="alert"]')).toHaveText(texts.auth.errWeakPassword);
      await expect(field).toHaveValue('short');
      await field.fill('a much longer one');
      await page.keyboard.press('Enter');
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.changed);
      expect(seen.body).toMatchObject({ oobCode: 'one-time', newPassword: 'a much longer one' });
      expect(seen.used).toBe(1);

      // Signing in did not work here, and the change holds all the same.
      const title = page.getByRole('heading', { level: 1 });
      // The button that was pressed is gone: the focus is on the title, which is read with what the card says.
      await expect(title).toBeFocused();
      await expect(title).toHaveCSS('outline-style', 'none');
      await expect(title).toHaveAccessibleDescription(words.changedNext);
      // On to the sign-in card, over the start page: neither the code nor the e-mail's own next address is followed.
      await page.getByRole('button', { name: texts.auth.tabLogin, exact: true }).click();
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(texts.auth.tagline);
      expect(new URL(page.url()).pathname + new URL(page.url()).search).toBe('/');
      expect(unexpected).toEqual([]);
    });

    test(`the new password signs in here and out elsewhere, in ${locale}`, { tag: '@source' }, async ({ page }) => {
      await withBuildVariables(page, FIREBASE);
      const unexpected = await installApiFixture(page, answer(true));
      const asked: string[] = [];
      let answered: object = { others_ended: true };
      await withWorkingSignIn(page, () => undefined);
      await page.route('**/api/v1/auth/session?*', (route) => {
        asked.push(`${route.request().method()} ${new URL(route.request().url()).search} ${route.request().headers()['authorization'] === `Bearer ${UNSIGNED}`}`);
        return route.fulfill({ json: { user: { id: 'u_alex', username: 'alex', nickname: 'Alex', email: 'alex@example.test' }, expires_at: '2027-01-01T00:00:00Z', ...answered } });
      });
      // A server from before it ends no other sign-in, and then the page does not say so.
      for (const [server, said] of [[{ others_ended: true }, words.othersEnded], [{}, words.othersLeft]] as const) {
        answered = server;
        const seen = await withLinkCode(page, 'PASSWORD_RESET', true);
        await page.goto(linkTo('resetPassword'));
        await page.getByLabel(words.password, { exact: true }).fill('a much longer one');
        await page.keyboard.press('Enter');
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.changed);
        await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
        await expect(page.getByRole('heading', { level: 1 })).toHaveAccessibleDescription(`${words.signedIn} ${said} ${words.connected}`);
        expect(seen.used).toBe(1);
        expect(asked.splice(0)).toEqual(['POST ?others=end true']);
        await expect(page.getByRole('link', { name: texts.landing.goRepositories, exact: true })).toHaveAttribute('href', '/alex');
        await expect(page.getByRole('link', { name: texts.settings.account, exact: true })).toHaveAttribute('href', '/settings/account');
        await looksRight(page, 'a changed password');
      }
      expect(unexpected).toEqual([]);
    });

    test(`a link that was used says what to do next, in ${locale}`, { tag: '@source' }, async ({ page }) => {
      await withBuildVariables(page, FIREBASE);
      await installApiFixture(page, answer(true));
      await withLinkCode(page, 'PASSWORD_RESET');
      await page.goto(linkTo('resetPassword', 'used-before'));
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(words.gone);
      await expect(page.getByRole('heading', { level: 1 })).toHaveAccessibleDescription(words.goneForPassword);
      await looksRight(page, 'a used link');
      await page.getByRole('button', { name: words.newLink, exact: true }).click();
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(texts.auth.resetTitle);
      await page.goto(linkTo('verifyEmail', 'used-before'));
      await expect(page.getByRole('heading', { level: 1 })).toHaveAccessibleDescription(words.goneForAddress);
      await expect(page.getByRole('button', { name: words.newLink, exact: true })).toHaveCount(0);
      await page.goto('/login/email');
      await expect(page.getByRole('heading', { level: 1 })).toHaveAccessibleDescription(words.incomplete);
    });

    for (const [does, mode, title, next, email] of [
      ['VERIFY_EMAIL', 'verifyEmail', words.confirmed, words.confirmedNext, 'alex@example.test'],
      ['VERIFY_AND_CHANGE_EMAIL', 'verifyAndChangeEmail', words.confirmed, words.confirmedNext, 'new@example.test'],
      ['RECOVER_EMAIL', 'recoverEmail', words.restored, words.restoredNext, 'alex@example.test'],
    ] as const) {
      test(`${mode} is carried out once, in ${locale}`, { tag: '@source' }, async ({ page }) => {
        await withBuildVariables(page, FIREBASE);
        await installApiFixture(page, answer(true));
        const seen = await withLinkCode(page, does);
        await page.goto(linkTo(mode));
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
        await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
        await expect(page.getByRole('heading', { level: 1 })).toHaveAccessibleDescription(next.replace('{email}', email));
        expect(seen.asked).toEqual(['resetPassword', 'update']);
        await looksRight(page, mode);
        if (does !== 'RECOVER_EMAIL') return;
        await page.getByRole('button', { name: words.newPassword, exact: true }).click();
        await expect(page.getByLabel(texts.auth.emailAria, { exact: true })).toHaveValue(email);
      });
    }

    test(`the e-mail that verifies an address is written in the reader's language, in ${locale}`, { tag: '@source' }, async ({ page }) => {
      await withBuildVariables(page, FIREBASE);
      await installApiFixture(page, answer(true));
      const mails: (string | undefined)[] = [];
      await page.route('https://identitytoolkit.googleapis.com/**', (route) => {
        if (route.request().url().includes(':sendOobCode')) mails.push(route.request().headers()['x-firebase-locale']);
        return route.fulfill({ json: route.request().url().includes('accounts:lookup') ? { users: [{ localId: 'fb-alex', email: 'alex@example.test', emailVerified: false, providerUserInfo: [] }] }
          : { localId: 'fb-alex', email: 'alex@example.test', idToken: UNSIGNED, refreshToken: 'refresh', expiresIn: '3600' } });
      });
      await page.goto('/login/device?code=WDJB-MJHT');
      await page.getByRole('radio', { name: texts.common.signUp, exact: true }).check();
      await page.getByLabel(texts.auth.emailAria, { exact: true }).fill('alex@example.test');
      await page.getByLabel(texts.auth.password, { exact: true }).fill('a long password');
      await page.keyboard.press('Enter');
      await expect(page.getByRole('status').filter({ hasText: texts.auth.verifySent })).toBeVisible();
      expect(mails).toEqual([locale]);
    });
  });
}

test('an e-mail\'s link needs no server of ours, is tried again after a lost connection, and leads a signed-in person to their page', { tag: '@source' }, async ({ page }) => {
  await withBuildVariables(page, FIREBASE);
  await installApiFixture(page, answer(false));
  await withLinkCode(page, 'VERIFY_EMAIL');
  let lost = true;
  await page.route('https://identitytoolkit.googleapis.com/**', (route) => (lost ? route.abort() : route.fallback()));
  await page.goto(linkTo('verifyEmail'));
  await expect(page.locator('main [role="alert"]')).toBeVisible();
  lost = false;
  await page.getByRole('button', { name: en.context.retryRead, exact: true }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(en.accountEmail.confirmed);
  await expect(page.getByRole('link', { name: en.landing.goRepositories, exact: true })).toBeVisible();
});

/**
 * Firebase's answers for a person whose sign-in works. Google's or GitHub's window and the frame that reports it back are
 * stood in for by a script; the app's own Firebase code runs as it is.
 */
async function withWorkingSignIn(page: Page, onSession: () => void): Promise<void> {
  const signedIn = { localId: 'fb-alex', email: 'alex@example.test', emailVerified: true, idToken: UNSIGNED, refreshToken: 'refresh', expiresIn: '3600' };
  await page.route('https://identitytoolkit.googleapis.com/**', (route) => {
    const url = route.request().url();
    if (url.includes('/projects')) return route.fulfill({ json: { projectId: 'e2e', authorizedDomains: ['127.0.0.1'] } });
    if (url.includes('accounts:lookup')) return route.fulfill({ json: { users: [{ localId: 'fb-alex', email: 'alex@example.test', emailVerified: true, providerUserInfo: [] }] } });
    return route.fulfill({ json: signedIn });
  });
  await page.route('https://securetoken.googleapis.com/**', (route) => route.fulfill({ json: { id_token: UNSIGNED, access_token: UNSIGNED, refresh_token: 'refresh', expires_in: '3600', user_id: 'fb-alex' } }));
  await page.route('https://apis.google.com/**', (route) => route.fulfill({ contentType: 'text/javascript', body: `
    const frame = { ping: (done) => { done(); return Promise.resolve(); }, restyle: () => {}, send: (type, message, done) => { setTimeout(() => { try { done([{ webStorageSupport: true }]); } catch { /* Firebase throws here after every answer. */ } }); }, register: (type, handler) => { window.e2eAuthEvent = handler; } };
    window.gapi = { load: (name, options) => (options.callback ?? options)(), iframes: { CROSS_ORIGIN_IFRAMES_FILTER: {}, Iframe: function () {}, getContext: () => ({ open: (options, done) => { const ready = Promise.resolve(frame); done?.(frame); return ready; } }) } };
    window[new URL(document.currentScript.src).searchParams.get('onload')]();` }));
  await page.context().route('https://e2e.invalid/**', async (route) => {
    await route.fulfill({ contentType: 'text/html', body: '<title>The provider</title>' });
    const eventId = new URL(route.request().url()).searchParams.get('eventId');
    await page.evaluate((id) => (window as unknown as { e2eAuthEvent: (event: object) => void }).e2eAuthEvent({ type: 'authEvent', authEvent: { type: 'signInViaPopup', eventId: id, sessionId: 'session', urlResponse: 'http://localhost/?code=provider', postBody: null, tenantId: null } }), eventId);
  });
  await page.route('**/api/v1/auth/session', (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    onSession();
    return route.fulfill({ json: { user: { id: 'alex', username: 'alex', name: 'Alex', email: 'alex@example.test' } } });
  });
}

for (const way of ['password', 'google', 'github'] as const) {
  test(`signing in from the e-mail about lost access leads on to the changes: ${way}`, { tag: '@source' }, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await withBuildVariables(page, FIREBASE);
    let signedOut = true;
    await installApiFixture(page, (request) => answer(signedOut)(request));
    await withWorkingSignIn(page, () => { signedOut = false; });
    const address = '/enterprises/acme-group?tab=settings#group-changes';
    await page.goto(address);
    if (way === 'password') {
      await page.getByLabel('Email', { exact: true }).fill('alex@example.test');
      await page.getByLabel('Password', { exact: true }).fill('a long password');
      await page.keyboard.press('Enter');
    } else {
      const popup = page.waitForEvent('popup');
      await page.getByRole('button', { name: way === 'google' ? /Google/ : /GitHub/ }).click();
      await popup;
    }
    await expect(page.getByRole('heading', { name: en.enterpriseGroups.changes, exact: true })).toBeFocused();
    expect(new URL(page.url()).pathname + new URL(page.url()).search + new URL(page.url()).hash).toBe(address);
  });
}

test('approving a computer is a choice: nothing is focused, and the button waits for the answer', async ({ page }) => {
  const pageErrors = capturePageErrors(page);
  let release!: () => void; const held = new Promise<void>((resolve) => { release = resolve; });
  const unexpected = await installApiFixture(page, (request) => (request.pathname === '/api/v1/auth/device/approve' ? undefined : answer()(request)));
  let sent = 0;
  await page.route('**/api/v1/auth/device/approve', async (route) => { sent += 1; await held; await route.fulfill({ status: 204, body: '' }); });
  await page.goto('/login/device?code=WDJB-MJHT');
  const approve = page.getByRole('button', { name: 'Approve', exact: true });
  await expect(approve).toBeVisible();
  expect(await page.evaluate(() => document.activeElement === document.body)).toBe(true);
  await approve.focus();
  await page.keyboard.press('Enter');
  const waiting = page.getByRole('button', { name: /Approving/ });
  await expect(waiting).toBeFocused();
  await page.keyboard.press('Enter');
  release();
  await expect(page.locator('main h1')).toHaveText('Approved');
  await expect(page.getByRole('button', { name: /Approv/ })).toHaveCount(0);
  expect(sent).toBe(1);
  expect(pageErrors).toEqual([]);
  expect(unexpected).toEqual([]);
});

const band = (page: Page) => page.getByRole('region', { name: en.analyticsConsent.title });
const stored = (page: Page) => page.evaluate(() => Object.keys(localStorage).filter((key) => key === 'cxt.analytics-consent' || key.startsWith('ph_')));

test('the analytics choice keeps its own room, offers both answers alike, and stores nothing before one is given', { tag: '@source' }, async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await withBuildVariables(page, POSTHOG);
  await installApiFixture(page, answer(true));
  for (const width of [1440, 768, 375]) {
    await page.setViewportSize({ width, height: 812 });
    await page.goto('/legal/terms');
    await expect(band(page)).toBeVisible();
    expect(await stored(page)).toEqual([]);
    const accept = band(page).getByRole('button', { name: 'Accept', exact: true }); const decline = band(page).getByRole('button', { name: 'Decline', exact: true });
    const [a, d, b] = await Promise.all([accept.boundingBox(), decline.boundingBox(), band(page).boundingBox()]);
    expect(a!.x).toBeLessThan(d!.x);
    expect(a!.y).toBe(d!.y);
    expect([d!.width, d!.height]).toEqual([a!.width, a!.height]);
    expect(d!.x - a!.x - a!.width).toBe(12);
    // Under the text at the left where the window is narrow; and nothing in it took the focus by itself.
    if (width <= 800) expect(a!.x - b!.x).toBeLessThan(40);
    expect(await band(page).evaluate((el) => el.contains(document.activeElement))).toBe(false);
    const type = (button: typeof accept) => button.evaluate((el) => { const s = getComputedStyle(el); return [s.fontSize, s.fontWeight, s.opacity]; });
    expect(await type(decline)).toEqual(await type(accept));
    // It stands at the bottom of the window, with its buttons in sight and most of the page above it.
    expect(Math.round(b!.y + b!.height)).toBe(812);
    expect(b!.y).toBeGreaterThan(812 * 0.4);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    // At the end of the page nothing is behind it.
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const foot = await page.locator('.pub-foot').boundingBox(); const at = await band(page).boundingBox();
    expect(foot!.y + foot!.height).toBeLessThanOrEqual(at!.y + 1);
    for (const colorScheme of ['light', 'dark'] as const) { await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' }); await expectNoAxeViolations(page, `analytics choice at ${width}, ${colorScheme}`); }
  }
  // One press, no second question.
  await band(page).getByRole('button', { name: 'Decline', exact: true }).click();
  await expect(band(page)).toHaveCount(0);
  expect(await page.evaluate(() => localStorage.getItem('cxt.analytics-consent'))).toBe('denied');
  expect(await stored(page)).toEqual(['cxt.analytics-consent']);
});

test('the analytics choice leads to the section of the privacy policy, from another page and on the policy itself', { tag: '@source' }, async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await withBuildVariables(page, { ...POSTHOG, VITE_BILLING_TERMS_URL: '/legal/terms', VITE_BILLING_REFUND_URL: '/legal/refund' });
  await installApiFixture(page, answer(true));
  await page.goto('/legal/terms');
  const link = band(page).getByRole('link', { name: en.analyticsConsent.more, exact: true });
  const section = page.locator('#s8');
  await link.click();
  await expect(page).toHaveURL(/\/legal\/privacy#s8$/);
  await expect(section).toContainText(enLegal.privacy.s8Title);
  await expect(section).toBeInViewport();
  await page.evaluate(() => window.scrollTo(0, 0));
  await expect(section).not.toBeInViewport();
  await link.click();
  await expect(section).toBeInViewport();
});

test('somebody signed in is told of the changes of the terms, the newer first, until the notice is closed', { tag: '@source' }, async ({ page }) => {
  await withBuildVariables(page, { VITE_BILLING_TERMS_URL: '/legal/terms', VITE_BILLING_REFUND_URL: '/legal/refund' });
  const unexpected = await installApiFixture(page, answer());
  await page.clock.setFixedTime('2026-12-31T00:00:00Z');
  const newer = en.legal.trialNoticeTitle.replace('{trialDate}', 'January 7, 2027');
  const older = en.legal.noticeTitle.replace('{deletionDate}', 'January 1, 2027');
  const notice = page.getByRole('region', { name: newer });
  await page.goto('/settings/account');
  await expect(notice.locator('b')).toHaveText([newer, older]);
  for (const text of [en.legal.trialNoticeBody, en.legal.noticeBody]) await expect(notice).toContainText(text);
  for (const [name, path] of [[en.pricing.legalTerms, '/legal/terms'], [en.pricing.legalRefund, '/legal/refund'], [en.pricing.legalPrivacy, '/legal/privacy']] as const) await expect(notice.getByRole('link', { name, exact: true })).toHaveAttribute('href', path);
  for (const width of [1440, 375]) for (const colorScheme of ['light', 'dark'] as const) {
    await page.setViewportSize({ width, height: 812 });
    await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
    expect(await page.evaluate(() => document.documentElement.scrollWidth), `${width}`).toBeLessThanOrEqual(width);
    await expectNoAxeViolations(page, `the notice at ${width}, ${colorScheme}`);
  }
  await notice.getByRole('button', { name: en.legal.noticeClose, exact: true }).click();
  await expect(page.locator('.terms-notice')).toHaveCount(0);
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.locator('.terms-notice')).toHaveCount(0);

  // Those who closed the notice of the older change are told of the newer one alone, and nobody of either for long.
  await page.evaluate(() => localStorage.setItem('cxt.termsNotice', '2027-01-01/2'));
  await page.reload();
  await expect(notice.locator('b')).toHaveText([newer]);
  await page.clock.setFixedTime('2027-02-08T00:00:00Z');
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.locator('.terms-notice')).toHaveCount(0);
  expect(unexpected).toEqual([]);
});

test('the analytics choice takes at most half the window, only its text scrolls, and in a very low window it is the end of the page', { tag: '@source' }, async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await withBuildVariables(page, { ...POSTHOG, VITE_BILLING_TERMS_URL: '/legal/terms', VITE_BILLING_REFUND_URL: '/legal/refund' });
  await installApiFixture(page, answer(true));
  const text = band(page).getByRole('group', { name: en.analyticsConsent.title });
  for (const [width, height] of [[1440, 900], [1440, 420], [768, 700], [375, 700], [375, 430]] as const) {
    await page.setViewportSize({ width, height });
    await page.goto('/legal/terms');
    const at = `${width}x${height}`;
    const [box, title, accept] = await Promise.all([band(page).boundingBox(), band(page).getByRole('heading').boundingBox(), band(page).getByRole('button', { name: 'Accept', exact: true }).boundingBox()]);
    expect(box!.height, at).toBeLessThanOrEqual(height / 2 + 1);
    expect(Math.round(box!.y + box!.height), at).toBe(height);
    expect(title!.y, at).toBeGreaterThanOrEqual(box!.y);
    expect(accept!.y + accept!.height, at).toBeLessThanOrEqual(height);
    // On a phone the whole text shows, in less than two fifths of the window. A lower window has it scroll.
    if (height === 700 && width === 375) {
      await expect(text).toHaveCount(0);
      expect(box!.height, at).toBeLessThan(height * 0.4);
    }
    if (height === 430) {
      await expect(text).toHaveAttribute('tabindex', '0');
      const seen = (await text.boundingBox())!;
      expect(seen.y + seen.height, at).toBeLessThanOrEqual(accept!.y);
      expect(accept!.height, at).toBe(44);
      await text.focus();
      await page.keyboard.press('End');
      await expect.poll(() => text.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
    }
  }
  await page.setViewportSize({ width: 568, height: 300 });
  await expect(text).toHaveCount(0);
  await expect(band(page)).toHaveCSS('position', 'static');
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await expect(band(page).getByRole('button', { name: 'Accept', exact: true })).toBeInViewport({ ratio: 1 });
  // Room again: it goes back to the bottom of the window.
  await page.setViewportSize({ width: 768, height: 900 });
  await expect(band(page)).toHaveCSS('position', 'sticky');
});

test('the analytics choice opens again from the footer with the answer given, and gives the focus back', { tag: '@source' }, async ({ page }) => {
  await withBuildVariables(page, POSTHOG);
  await installApiFixture(page, answer(true));
  await page.addInitScript(() => localStorage.setItem('cxt.analytics-consent', 'denied'));
  await page.goto('/legal/terms');
  await expect(band(page)).toHaveCount(0);
  const link = page.locator('.pub-foot').getByRole('button', { name: en.analyticsConsent.footerLink, exact: true });
  await link.focus();
  await page.keyboard.press('Enter');
  await expect(band(page).getByRole('heading')).toBeFocused();
  await expect(band(page).getByRole('status')).toHaveText(en.analyticsConsent.current_denied);
  await band(page).getByRole('button', { name: 'Close', exact: true }).press('Enter');
  await expect(band(page)).toHaveCount(0);
  await expect(link).toBeFocused();
  expect(await page.evaluate(() => localStorage.getItem('cxt.analytics-consent'))).toBe('denied');
  // Safari gives a clicked button no focus: the link is still where it goes back to.
  await page.evaluate(() => { document.addEventListener('mousedown', (event) => { event.preventDefault(); (document.activeElement as HTMLElement).blur(); }, true); });
  await link.click();
  await expect(band(page).getByRole('heading')).toBeFocused();
  await band(page).getByRole('button', { name: 'Close', exact: true }).click();
  await expect(link).toBeFocused();
});

test('a page of the app ends above the analytics choice', { tag: '@source' }, async ({ page }) => {
  await withBuildVariables(page, POSTHOG);
  await installApiFixture(page, answer());
  await page.goto('/connect/github');
  await expect(band(page)).toBeVisible();
  await expect(page.locator('.app main')).toBeVisible();
  const main = await page.locator('.app').boundingBox(); const at = await band(page).boundingBox();
  expect(at!.y + at!.height).toBeLessThanOrEqual(page.viewportSize()!.height + 1);
  expect(main!.height).toBeGreaterThan(0);
});

test('news in the corner is closed with Escape and does not take the focus', async ({ page }) => {
  const joined = { id: 'repo-joined', name: 'checkout-service', slug: 'checkout-service', owner_id: 'user-2', owner_username: 'mina', effective_role: 'member', visibility: 'private', created_at: '2026-08-01T00:00:00Z' };
  await installApiFixture(page, (request) => {
    if (request.pathname === '/api/v1/invites/inv_1/accept') return { body: joined };
    if (request.pathname === '/api/v1/repositories') return { body: [joined] };
    if (request.pathname === '/api/v1/repos' || request.pathname.endsWith('/members')) return { body: [] };
    return answer()(request);
  });
  await page.goto('/invite/inv_1');
  const toast = page.locator('.app-toast');
  await expect(toast).toHaveAttribute('role', 'status');
  await expect(toast.locator('p')).toHaveText('Joined repository "checkout-service" as Member.');
  expect(await toast.evaluate((el) => el.contains(document.activeElement))).toBe(false);
  await toast.getByRole('button', { name: 'Close', exact: true }).focus();
  await page.keyboard.press('Escape');
  await expect(toast).toHaveCount(0);
});
