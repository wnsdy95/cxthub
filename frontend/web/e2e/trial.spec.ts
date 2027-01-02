import { expect, test, type Page, type Route } from '@playwright/test';
import { capturePageErrors, installApiFixture, renderedAnswer, type ApiResponse } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { DEFAULT_CATALOG, type BillingCatalog, type BillingOverview, type BillingSpace, type BillingSubscription, type TrialTier } from '../src/billing';
import { koTrial } from '../src/i18n/locales/ko.trial';
import type { User } from '../src/types';

const GiB = 2 ** 30;
const user = { id: 'trial-user', username: 'mina', name: 'Mina', nickname: '', email: 'mina@example.test', locale: 'en', show_token_activity: true, created_at: '2026-01-01T00:00:00Z' };
/** A server that offers trials, and one that does not: the same but for the days. */
const open: BillingCatalog = { ...DEFAULT_CATALOG, plans: DEFAULT_CATALOG.plans.map((plan) => ({ ...plan, ...(['basic', 'pro'].includes(plan.terms.tier) && { trial_days: 14 }) })) };
const closed: BillingCatalog = DEFAULT_CATALOG;
const later = (count: number) => new Date(Date.now() + count * 86_400_000).toISOString();

const offered = { trial: { state: 'offered' as const } };
const personal: BillingSpace = {
  subject: { kind: 'namespace', id: 'ns-mina' }, kind: 'user', slug: 'mina', name: 'Mina',
  entitlement: { tier: 'free', quantity: 1, storage_bytes: GiB }, subscription: null, next_billing_at: null, ends_at: null,
  pending_approval: false, payer_left: false, promotion_eligible: false, people: 1, required_quantity: 1,
  storage: { plan: '', current_bytes: 0.25 * GiB, limit_bytes: 0, state: 'metering' },
};
const org: BillingSpace = { ...personal, subject: { kind: 'namespace', id: 'ns-acme' }, kind: 'organization', slug: 'acme-labs', name: 'Acme Labs', people: 6, required_quantity: 6 };
const web: BillingSpace = { ...org, subject: { kind: 'repository', id: 'ws-web' }, kind: 'repository', slug: 'acme-labs/web', name: 'web', parent: org.subject,
  storage: { plan: 'free', current_bytes: 6 * GiB, limit_bytes: GiB, state: 'active' } };
const group: BillingSpace = { ...personal, subject: { kind: 'enterprise', id: 'ep-1' }, kind: 'enterprise', slug: 'acme-group', name: 'Acme Group', people: 23, required_quantity: 3,
  enterprise_settings: { open: false, grace_until: null, reason: 'no_subscription' } };

/** A space whose trial of a plan ends in `left` days, or ended so many days ago. */
const tried = (space: BillingSpace, tier: TrialTier, left: number): BillingSpace => {
  const running = left > 0, ends_at = later(left);
  const subscription: BillingSubscription = { provider: 'operator', subscription_id: 'trial-1', subject: space.subject, created_by: user.id, tier, interval: 'monthly', quantity: 6, status: running ? 'ACTIVE' : 'EXPIRED',
    current_period_end: ends_at, promo: false, activated_at: null, shortfall_due_at: null, created_at: later(-14), updated_at: later(-14) };
  return { ...space, subscription, trial: { state: running ? 'running' : 'ended', ends_at }, entitlement: running ? { tier, quantity: 6, storage_bytes: 60 * GiB, subscription_id: 'trial-1' } : space.entitlement,
    storage: running ? { plan: tier, current_bytes: 21 * GiB, limit_bytes: 60 * GiB, state: 'active' } : space.storage };
};
const under = (space: BillingSpace, left: number): BillingSpace => ({ ...space, covered_by: 'pro', covered_until: later(left) });
const answers = { name: 'Mina', job_level: 'lead', role: 'engineering', company_size: 's11_50', purposes: ['software'] };
const started = (space: BillingSpace, tier: TrialTier): BillingOverview => ({ spaces: [personal, tried(space, tier, 14)], promotion_until: '2026-12-31T23:59:59Z', trial_answers: answers });

async function fixture(page: Page, spaces: BillingSpace[], { catalog = open, answer, last, consented }: { catalog?: BillingCatalog; answer?: () => ApiResponse; last?: BillingOverview['trial_answers']; /** What this person said of advertising by e-mail before. */ consented?: boolean } = {}) {
  const sent: unknown[] = [], patches: unknown[] = [];
  let me: User = user;
  const says = (word?: boolean) => { if (word !== undefined) me = { ...me, marketing_consent: { consented: word, at: later(0) } }; };
  says(consented);
  let reads = 0;
  let next: ApiResponse | undefined;
  let overview: BillingOverview = { spaces, promotion_until: '2026-12-31T23:59:59Z', ...(last && { trial_answers: last }) };
  const unexpected = await installApiFixture(page, ({ method, pathname, body }) => {
    if (method === 'PATCH' && pathname === '/api/v1/me') { patches.push(body); says((body as { marketing_consent?: boolean }).marketing_consent); }
    if (pathname === '/api/v1/me') return { body: me };
    if (pathname === '/api/v1/billing/plans') return { body: catalog };
    if (method === 'GET' && pathname === '/api/v1/billing') { reads++; return next ?? { body: overview }; }
    if (method === 'POST' && pathname === '/api/v1/billing/trial') {
      sent.push(body);
      const out = answer?.() ?? { body: started(org, 'pro') };
      if (!out.status) { overview = out.body as BillingOverview; says((body as { marketing?: boolean }).marketing); }
      return out;
    }
    if (method === 'GET' && ['/api/v1/me/invitations', '/api/v1/organizations', '/api/v1/enterprises'].includes(pathname)) return { body: [] };
    return undefined;
  });
  /** Some minutes later the connection is lost for a moment, and the plans are read again: with `answer`, and with the price list of `sold`. */
  const readAgain = async (answer: ApiResponse, sold = catalog) => {
    next = answer;
    catalog = sold;
    await page.clock.setSystemTime(Date.now() + 6 * 60_000);
    const read = [renderedAnswer(page, (url) => url.pathname === '/api/v1/billing'), renderedAnswer(page, (url) => url.pathname === '/api/v1/billing/plans')];
    await connection(page, 'offline');
    await connection(page, 'online');
    await Promise.all(read);
  };
  /** What the server holds from now on, changed somewhere else. */
  const now = (spaces: BillingSpace[]) => { overview = { ...overview, spaces }; };
  return { sent, patches, unexpected, reads: () => reads, readAgain, says, now };
}
/** The next requests like `address` wait until they are let go. */
async function hold(page: Page, address: string, method: string) {
  let release = () => {};
  const waits = new Promise<void>((resolve) => { release = resolve; });
  await page.route(address, async (route) => { if (route.request().method() === method) await waits; await route.fallback(); });
  return release;
}
/** The browser loses its connection, or has it again. On a machine without a network it is offline from the start and tells of no change, so the page is told here. */
async function connection(page: Page, state: 'offline' | 'online') {
  await page.context().setOffline(state === 'offline');
  await page.evaluate((name) => { window.dispatchEvent(new Event(name)); }, state);
}
/** The connection is gone until `back`, and nothing is answered, the question for the server's health neither. */
async function disconnect(page: Page) {
  const writes: string[] = [];
  const lost = (route: Route) => { if (route.request().method() !== 'GET') writes.push(new URL(route.request().url()).pathname); return route.abort('internetdisconnected'); };
  await page.route('**/api/v1/**', lost);
  await connection(page, 'offline');
  return { writes, back: async () => { await page.unroute('**/api/v1/**', lost); await connection(page, 'online'); } };
}
/** Shorter than the wait before the server's health is asked a second time (serverStatus.ts). */
const AT_ONCE = { timeout: 2_500 };
const refused = (status: number, code: string) => (): ApiResponse => ({ status, body: { error: { code, message: 'the words of the server' } } });

const form = (page: Page, name = 'Try Pro free for 14 days') => page.getByRole('dialog', { name });
const title = (page: Page, space: BillingSpace) => page.locator(`#billing-space-${space.subject.kind}-${space.subject.id}`);
const card = (page: Page, space: BillingSpace) => page.locator('section.bill-space', { has: title(page, space) });

/** Answers the four questions that are open; the name stands there already. */
async function answerAll(page: Page, name?: string) {
  const sheet = form(page, name);
  await sheet.getByLabel('Job level').selectOption('lead');
  await sheet.getByLabel('Role').selectOption('engineering');
  await sheet.getByLabel('Company size').selectOption('s11_50');
  await sheet.getByLabel('Building software').check();
}

const advertising = (page: Page) => form(page).getByRole('checkbox', { name: 'Send me advertising by e-mail (optional)' });
const PRO = '/settings/billing?tier=pro&interval=monthly&trial=1';

test.describe('the form of a trial', () => {
  test('says what the trial is, asks for what is missing, and starts it with the answers', async ({ page }) => {
    const errors = capturePageErrors(page);
    const api = await fixture(page, [personal, { ...org, ...offered }]);
    await page.goto(PRO);
    const sheet = form(page);
    await expect(page).toHaveURL(/\/settings\/billing$/);
    await expect(sheet).toContainText('Organization \u00b7 acme-labs');
    for (const text of ['No card needed, and nothing is charged.', 'Then Acme Labs is on Free.', 'PayPal accounts registered in South Korea cannot pay for now.', 'We keep them for 12 months']) await expect(sheet).toContainText(text);
    await expect(sheet.getByLabel('Your name', { exact: true })).toHaveValue('Mina');

    // Nothing is sent before all five are answered; the reader is taken to the first that is not.
    await sheet.getByLabel('Your name', { exact: true }).fill(' ');
    await sheet.getByRole('button', { name: 'Start the trial' }).click();
    await expect(sheet.getByText('Enter a name.')).toBeVisible();
    await expect(sheet.getByText('Choose one.', { exact: true })).toHaveCount(3);
    await expect(sheet.getByText('Choose at least one.')).toBeVisible();
    await expect(sheet.getByLabel('Your name', { exact: true })).toBeFocused();
    await expect(sheet.getByRole('group')).toHaveAccessibleDescription(/Choose at least one/);
    await sheet.getByLabel('Your name', { exact: true }).fill('Mina K');
    await sheet.getByRole('button', { name: 'Start the trial' }).click();
    await expect(sheet.getByLabel('Job level')).toBeFocused();
    await answerAll(page);
    await expect(sheet.locator('.ds-err')).toHaveCount(0);

    // "Other" asks for what, and that has to be answered too.
    await sheet.getByLabel('Building software').uncheck();
    await sheet.getByLabel('Code review and handover').check();
    await expect(sheet.getByLabel('What for?')).toHaveCount(0);
    await sheet.getByRole('group').getByLabel('Other').check();
    await sheet.getByRole('button', { name: 'Start the trial' }).click();
    await expect(sheet.getByText('Enter what it is for.')).toBeVisible();
    await expect(sheet.getByLabel('What for?')).toBeFocused();
    await sheet.getByLabel('What for?').fill('courses');
    await expect(sheet.locator('.ds-err')).toHaveCount(0);
    expect(api.sent).toEqual([]);

    await sheet.getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page)).toHaveCount(0);
    expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers: { name: 'Mina K', job_level: 'lead', role: 'engineering', company_size: 's11_50', purposes: ['review', 'other'], purpose_other: 'courses' } }]);
    await expect(card(page, org).getByRole('status')).toContainText('Your trial of Pro has started. It runs until');
    await expect(title(page, org)).toBeFocused();
    await expect(title(page, org)).toHaveText('Acme Labs: Pro');
    expect(errors).toEqual([]);
    expect(api.unexpected).toEqual([]);
  });

  test('starts from the keyboard alone, without the consent to advertising', async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }]);
    await page.goto('/settings/billing');
    const offer = card(page, org).getByRole('button', { name: 'Try Pro free for 14 days (acme-labs)' });
    await offer.focus();
    await page.keyboard.press('Enter');
    const sheet = form(page);
    await expect(sheet).toBeVisible();
    await sheet.getByLabel('Your name', { exact: true }).focus();
    for (const question of ['Job level', 'Role', 'Company size']) {
      await page.keyboard.press('Tab');
      await expect(sheet.getByLabel(question)).toBeFocused();
      await page.keyboard.press('End');
    }
    for (let box = 0; box < 9; box++) await page.keyboard.press('Tab');
    await expect(sheet.getByRole('group').getByLabel('Just exploring')).toBeFocused();
    await page.keyboard.press('Space');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect(sheet.getByRole('link', { name: 'Privacy Policy' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(advertising(page)).toBeFocused();
    await expect(advertising(page)).not.toBeChecked();
    await page.keyboard.press('Tab');
    await page.keyboard.press('Enter');
    await expect(form(page)).toHaveCount(0);
    expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers: { name: 'Mina', job_level: 'independent', role: 'other', company_size: 's1001', purposes: ['exploring'] } }]);
  });

  test('asks for the consent to advertising apart from the start, and the account settings take it back', async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }]);
    await page.goto('/settings/account');
    const settings = page.getByRole('switch', { name: 'Advertising by e-mail' });
    await expect(page.getByRole('switch', { name: 'Show my token activity to others' })).toBeVisible();
    await expect(settings).toHaveCount(0);
    await page.goto(PRO);
    await expect(advertising(page)).not.toBeChecked();
    await expect(advertising(page)).toHaveAccessibleDescription(/^DLYKS, which runs CXTHub, will e-mail you advertising .+ your e-mail address, your name and the answers above .+ The trial starts all the same without this\. You can withdraw at any time in your account settings/);
    await answerAll(page);
    await advertising(page).check();
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page)).toHaveCount(0);
    expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers, marketing: true }]);
    await expect(card(page, org).getByRole('status')).toContainText(/On .+ you agreed to receive advertising by e-mail from DLYKS \(CXTHub\)\. It can now be sent to you\./);

    // In the same visit: the switch is there, and off means off at once.
    await page.evaluate(() => { history.pushState(null, '', '/settings/account'); window.dispatchEvent(new PopStateEvent('popstate')); });
    await expect(settings).toBeChecked();
    await settings.click();
    await expect(settings).not.toBeChecked();
    await expect(settings).toHaveAccessibleDescription(/On .+ you withdrew your consent to advertising by e-mail from DLYKS \(CXTHub\)\. Nothing more is sent\./);
    expect(api.patches).toEqual([{ marketing_consent: false }]);
    await page.reload();
    await expect(settings).not.toBeChecked();
  });

  test('without a connection the account settings say at once that the consent was not changed, and do not change it later', async ({ page }) => {
    const api = await fixture(page, [personal], { consented: true });
    await page.goto('/settings/account');
    const settings = page.getByRole('switch', { name: 'Advertising by e-mail' });
    await expect(settings).toBeChecked();
    const { writes, back } = await disconnect(page);
    await settings.click();
    await expect(page.getByText('Could not change this setting. Try again.')).toBeVisible(AT_ONCE);
    await expect(settings).toBeChecked();
    expect(writes).toEqual(['/api/v1/me']);
    await back();
    expect(api.patches).toEqual([]);
    await settings.click();
    await expect(settings).not.toBeChecked();
    expect(api.patches).toEqual([{ marketing_consent: false }]);
  });

  for (const [said, press, marketing] of [[true, false, undefined], [true, true, false], [false, false, undefined]] as const) {
    test(`opens with what was said of advertising before (${said ? 'yes' : 'no'}), and sends only a change (${press ? 'changed' : 'left alone'})`, async ({ page }) => {
      const api = await fixture(page, [personal, { ...org, ...offered }], { last: answers, consented: said });
      await page.goto(PRO);
      await expect(advertising(page)).toBeChecked({ checked: said });
      if (press) {
        // It is lost with the form like any other answer, so it is asked about.
        await advertising(page).click();
        await page.keyboard.press('Escape');
        await expect(page.getByRole('button', { name: 'Leave without saving' })).toBeVisible();
        await page.keyboard.press('Escape');
      }
      await form(page).getByRole('button', { name: 'Start the trial' }).click();
      await expect(form(page)).toHaveCount(0);
      expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers, ...(marketing !== undefined && { marketing }) }]);
      await expect(card(page, org).getByRole('status').getByText(/advertising/)).toHaveText(press ? [/you withdrew your consent/] : []);
    });
  }

  for (const [said, told] of [[true, /you agreed to receive advertising/], [false, /you withdrew your consent/]] as const) {
    test(`while it is sent nothing in it can be changed, and what is told then is what was sent (${said ? 'agreed' : 'withdrawn'})`, async ({ page }) => {
      const last = { ...answers, purposes: ['software', 'other'], purpose_other: 'reports' };
      const api = await fixture(page, [personal, { ...org, ...offered }], { last, consented: said ? undefined : true });
      const release = await hold(page, '**/api/v1/billing/trial', 'POST');
      await page.goto(PRO);
      const sheet = form(page);
      await advertising(page).click();
      await sheet.getByLabel('Your name', { exact: true }).press('Enter');
      const sending = sheet.getByRole('button', { name: 'Starting\u2026' });
      await expect(sending).toBeVisible();
      // The field that had the focus is closed: the keyboard goes on from the button.
      await expect(sending).toBeFocused();
      const fields = sheet.locator('input, select');
      await expect(fields).not.toHaveCount(0);
      expect(await fields.evaluateAll((all) => all.filter((field) => !field.matches(':disabled')).length)).toBe(0);
      await advertising(page).click({ force: true });
      await expect(advertising(page)).toBeChecked({ checked: said });
      release();
      await expect(form(page)).toHaveCount(0);
      expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers: last, marketing: said }]);
      await expect(card(page, org).getByRole('status').getByText(/advertising/)).toHaveText(told);
    });
  }

  for (const said of [true, false]) test(`opens with what the account says of advertising by then, not as the page was opened (${said ? 'agreed' : 'withdrawn'} meanwhile)`, async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }], { last: answers, consented: !said });
    await page.goto('/settings/billing');
    const offer = card(page, org).getByRole('button', { name: /^Try Pro/ });
    await expect(offer).toBeVisible();
    api.says(said);
    await offer.click();
    await expect(advertising(page)).toBeChecked({ checked: said });
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page)).toHaveCount(0);
    expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers }]);
  });

  test('a box that was pressed before the account was read again stays as it is', async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }], { last: answers, consented: true });
    await page.goto('/settings/billing');
    const offer = card(page, org).getByRole('button', { name: /^Try Pro/ });
    await expect(offer).toBeVisible();
    const release = await hold(page, '**/api/v1/me', 'GET');
    await offer.click();
    await advertising(page).click();
    const read = renderedAnswer(page, (url) => url.pathname === '/api/v1/me');
    release();
    await read;
    await expect(advertising(page)).not.toBeChecked();
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page)).toHaveCount(0);
    expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers, marketing: false }]);
  });

  test('shows the last answers again, and sends them once however often it is pressed', async ({ page }) => {
    let answer = () => {};
    const waits = new Promise<void>((resolve) => { answer = resolve; });
    const last = { name: 'Mina K', job_level: 'manager', role: 'product', company_size: 's2_10', purposes: ['audit', 'other'], purpose_other: 'reports' };
    const api = await fixture(page, [personal, { ...org, ...offered }], { last });
    let posts = 0;
    await page.route('**/api/v1/billing/trial', async (route) => { posts++; await waits; await route.fallback(); });
    await page.goto(PRO);
    const sheet = form(page);
    await expect(sheet.getByLabel('Role')).toHaveValue('product');
    await expect(sheet.getByLabel('What for?')).toHaveValue('reports');
    await sheet.getByLabel('Your name', { exact: true }).press('Enter');
    await expect(sheet.getByRole('button', { name: 'Starting\u2026' })).toHaveAttribute('aria-busy', 'true');
    await sheet.getByRole('button', { name: 'Starting\u2026' }).click();
    await sheet.getByLabel('Your name', { exact: true }).press('Enter');
    answer();
    await expect(form(page)).toHaveCount(0);
    expect(posts).toBe(1);
    expect(api.sent).toEqual([{ subject: org.subject, tier: 'pro', answers: last }]);
  });

  for (const [status, code, said] of [
    [409, 'trial_used', 'This trial has already been used.'],
    [409, 'subscription_exists', 'A plan or a trial is already running here.'],
    [409, 'conflict', 'A plan above now covers this. There is nothing to try.'],
    [503, 'billing_unavailable', 'Trials cannot be started right now.'],
    [503, 'billing_plan_unverified', 'Trials cannot be started right now.'],
  ] as const) test(`says why it cannot start (${code}), and reads the plans again`, async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }], { answer: refused(status, code) });
    await page.goto('/settings/billing');
    const offer = card(page, org).getByRole('button', { name: /^Try Pro/ });
    await offer.press('Enter');
    await answerAll(page);
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    const alert = form(page).getByRole('alert');
    await expect(alert).toContainText(said);
    await expect(alert).not.toContainText('the words of the server');
    const before = api.reads();
    // The button that opened the form goes with the offer: the focus is at the name of the space instead.
    api.now([personal, { ...org, trial: { state: 'account_used' } }]);
    await alert.getByRole('button', { name: 'Close and read the plans again' }).press('Enter');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect.poll(api.reads).toBeGreaterThan(before);
    await expect(offer).toHaveCount(0);
    await expect(title(page, org)).toBeFocused();
  });

  test('a repository that cannot be tried any more may also have become public', async ({ page }) => {
    const api = await fixture(page, [personal, org, { ...web, ...offered }], { answer: refused(409, 'conflict'), last: answers });
    await page.goto('/settings/billing');
    await page.getByRole('button', { name: /^Try Basic/ }).click();
    const sheet = form(page, 'Try Basic free for 14 days');
    await sheet.getByRole('button', { name: 'Start the trial' }).click();
    await expect(sheet.getByRole('alert')).toContainText('A plan above now covers this repository, or it has become public. There is nothing to try.');
    api.now([personal, org, { ...web, public: true }]);
    await sheet.getByRole('button', { name: 'Close and read the plans again' }).click();
    await expect(page.getByRole('button', { name: /^Try Basic/ })).toHaveCount(0);
    await expect(title(page, web)).toBeFocused();
  });

  for (const [status, code] of [[429, 'rate_limited'], [422, 'unprocessable'], [500, 'internal']] as const) test(`keeps the answers when it fails (${status})`, async ({ page }) => {
    let fails = true;
    const api = await fixture(page, [personal, { ...org, ...offered }], { answer: () => (fails ? refused(status, code)() : { body: started(org, 'pro') }) });
    await page.goto(PRO);
    await answerAll(page);
    await form(page).getByLabel('Your name', { exact: true }).press('Enter');
    await expect(form(page).getByRole('alert')).toContainText('Your answers are still here.');
    await expect(form(page).getByRole('button', { name: 'Start the trial' })).toBeFocused();
    await expect(form(page).getByLabel('Role')).toHaveValue('engineering');
    await expect(form(page).getByLabel('Role')).toBeEnabled();
    fails = false;
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(card(page, org).getByRole('status')).toContainText('Your trial of Pro has started.');
    expect(api.sent).toHaveLength(2);
  });

  test('says at once that there is no connection, and is not sent later by itself', async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }]);
    await page.goto(PRO);
    await answerAll(page);
    const { writes, back } = await disconnect(page);
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page).getByRole('alert')).toContainText('Can\u2019t reach CXTHub. Check your connection and try again. Your answers are still here.', AT_ONCE);
    await expect(form(page).getByLabel('Role')).toHaveValue('engineering');
    expect(writes).toEqual(['/api/v1/billing/trial']);
    // Given up, it stays so when the connection is back.
    await form(page).getByRole('button', { name: 'Cancel' }).click();
    await page.getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await back();
    await card(page, org).getByRole('button', { name: /^Try Pro/ }).click();
    await answerAll(page);
    expect(api.sent).toEqual([]);
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(card(page, org).getByRole('status')).toContainText('Your trial of Pro has started.');
    expect(api.sent).toHaveLength(1);
  });

  test('closed while it is being sent, it says that the trial may start all the same; and it is told of when it does', async ({ page }) => {
    let answer = () => {};
    const waits = new Promise<void>((resolve) => { answer = resolve; });
    const last = { name: 'Mina K', job_level: 'manager', role: 'product', company_size: 's2_10', purposes: ['audit'] };
    await fixture(page, [{ ...personal, ...offered }, { ...org, ...offered }], { last });
    await page.route('**/api/v1/billing/trial', async (route) => { await waits; await route.fallback(); });
    await page.goto('/settings/billing');
    await card(page, org).getByRole('button', { name: /^Try Pro/ }).click();
    // Nothing was typed that could be lost: what is asked about is the request.
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page).getByRole('button', { name: 'Starting\u2026' })).toBeVisible();
    await page.keyboard.press('Escape');
    const asked = page.getByRole('dialog', { name: 'Close the form?' });
    await expect(asked).toContainText('It has been sent, so the trial may start all the same. Settings > Billing then shows it.');
    await asked.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    // The answer closes the form that was sent, and no other one opened since.
    await card(page, personal).getByRole('button', { name: /^Try Pro/ }).click();
    await form(page).getByLabel('Role').selectOption('design');
    answer();
    await expect(card(page, org)).toContainText('Your trial of Pro has started.');
    await expect(form(page)).toContainText('Personal space \u00b7 mina');
    await expect(form(page).getByLabel('Role')).toHaveValue('design');
  });

  test('stays with its answers when a later read of the plans fails', async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }]);
    await page.goto(PRO);
    await answerAll(page);
    await api.readAgain(refused(500, 'internal')());
    await expect(form(page).getByLabel('Role')).toHaveValue('engineering');
    // What went wrong shows once the form is gone.
    await form(page).getByRole('button', { name: 'Cancel' }).click();
    await page.getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
  });

  for (const [what, spaces, sold, status, code, said] of [
    ['another owner started it', [personal, tried(org, 'pro', 14)], open, 409, 'subscription_exists', 'A plan or a trial is already running here.'],
    ['trials were closed', [personal, org], closed, 503, 'billing_unavailable', 'Trials cannot be started right now.'],
  ] as const) test(`stays with its answers when the plans no longer offer it (${what}), and says why once it is sent`, async ({ page }) => {
    const api = await fixture(page, [personal, { ...org, ...offered }], { answer: refused(status, code) });
    await page.goto(PRO);
    await answerAll(page);
    await api.readAgain({ body: { spaces, promotion_until: '2026-12-31T23:59:59Z' } }, sold);
    await expect(card(page, org).getByRole('button', { name: /^Try Pro/, includeHidden: true })).toHaveCount(0);
    await expect(form(page).getByLabel('Role')).toHaveValue('engineering');
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page).getByRole('alert')).toContainText(said);
    await form(page).getByRole('button', { name: 'Close and read the plans again' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByText('There is nothing left to try Pro on')).toHaveCount(0);
  });

  test('a refusal is of the space it was asked for: another one starts without it', async ({ page }) => {
    let refuses = true;
    let answer = () => {};
    const waits = new Promise<void>((resolve) => { answer = resolve; });
    const api = await fixture(page, [{ ...personal, ...offered }, { ...org, ...offered }], { answer: () => (refuses ? refused(409, 'trial_used')() : { body: started(org, 'pro') }) });
    await page.route('**/api/v1/billing/trial', async (route) => { await waits; await route.fallback(); });
    await page.goto(PRO);
    await answerAll(page);
    const which = form(page).getByLabel('For', { exact: true });
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page).getByRole('button', { name: 'Starting\u2026' })).toBeVisible();
    await expect(which).toBeDisabled();
    answer();
    await expect(form(page).getByRole('alert')).toContainText('This trial has already been used.');
    refuses = false;
    await which.selectOption('Organization \u00b7 acme-labs');
    await expect(form(page).getByRole('alert')).toHaveCount(0);
    await expect(form(page).getByLabel('Role')).toHaveValue('engineering');
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(card(page, org).getByRole('status')).toContainText('Your trial of Pro has started.');
    expect(api.sent.map((each) => (each as { subject: unknown }).subject)).toEqual([personal.subject, org.subject]);
  });

  test('asks which space, where there are several, and names the one it was opened for', async ({ page }) => {
    const api = await fixture(page, [{ ...personal, ...offered }, { ...org, ...offered }]);
    await page.goto(PRO);
    const which = form(page).getByLabel('For', { exact: true });
    await expect(which.locator('option')).toHaveText(['Personal space \u00b7 mina', 'Organization \u00b7 acme-labs']);
    await expect(form(page)).toContainText('Then Mina is on Free.');
    await which.selectOption('Organization \u00b7 acme-labs');
    await expect(form(page)).toContainText('Then Acme Labs is on Free.');
    await answerAll(page);
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(form(page)).toHaveCount(0);
    expect(api.sent[0]).toMatchObject({ subject: org.subject });
  });

  test('says how much is stored of a space that has a repository with a Basic of its own, and of one that has none', async ({ page }) => {
    // Basic from the operator, and a trial of Basic: only the first keeps the limits of the space's repositories apart.
    const basic = { ...web, entitlement: { tier: 'basic' as const, quantity: 6, storage_bytes: 10 * GiB } };
    const mine = { ...tried({ ...web, slug: 'mina/notes', parent: personal.subject }, 'basic', 9), subject: { kind: 'repository' as const, id: 'ws-notes' } };
    await fixture(page, [{ ...personal, ...offered }, { ...org, ...offered }, basic, mine]);
    await page.goto(PRO);
    await expect(form(page)).toContainText('Everyone with write access is included, with 10 GiB each.');
    await form(page).getByLabel('For', { exact: true }).selectOption('Organization \u00b7 acme-labs');
    await expect(form(page)).toContainText('A repository here already has a Basic of its own, so each private repository has 10 GiB.');
    await expect(form(page)).not.toContainText('with 10 GiB each');
  });

  test('opened from an organization\'s own settings, it is for that organization', async ({ page }) => {
    await fixture(page, [{ ...personal, ...offered }, { ...org, ...offered }]);
    await page.goto(`/settings/billing?tier=pro&trial=1#billing-space-namespace-${org.subject.id}`);
    await expect(form(page)).toContainText('Organization \u00b7 acme-labs');
    await expect(form(page).getByLabel('For', { exact: true })).toHaveCount(0);
  });

  test('asks before the answers are thrown away, and not when there are none', async ({ page }) => {
    await fixture(page, [personal, { ...org, ...offered }]);
    await page.goto(PRO);
    await expect(form(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await card(page, org).getByRole('button', { name: /^Try Pro/ }).click();
    await form(page).getByLabel('Role').selectOption('design');
    await form(page).getByRole('button', { name: 'Cancel' }).click();
    const asked = page.getByRole('dialog').last();
    await expect(asked).not.toHaveAccessibleName('Try Pro free for 14 days');
    await expect(form(page)).toHaveCount(1);
  });

  test('can be closed at its title where it is longer than the window, without scrolling to its end', async ({ page }) => {
    await fixture(page, [personal, { ...org, ...offered }]);
    await page.setViewportSize({ width: 375, height: 700 });
    await page.goto(PRO);
    const close = form(page).getByRole('button', { name: 'Close', exact: true });
    await expect(close).toBeInViewport({ ratio: 1 });
    await expect(close).not.toBeFocused();
    // Read in one go: the form is still coming in.
    const beside = await close.evaluate((button) => {
      const at = button.getBoundingClientRect(), name = button.parentElement!.querySelector('h2')!.getBoundingClientRect();
      return { right: at.left - name.right, lower: at.top - name.top };
    });
    expect(beside.right).toBeGreaterThanOrEqual(0);
    expect(Math.abs(beside.lower)).toBeLessThanOrEqual(1);
    // It is the same way out as Cancel: it asks first when something was typed, and that question has no second Close.
    await form(page).getByLabel('Role').selectOption('design');
    await close.click();
    const asked = page.getByRole('dialog').last();
    await expect(asked).not.toHaveAccessibleName('Try Pro free for 14 days');
    await expect(asked.getByRole('button')).toHaveCount(2);
    await asked.getByRole('button').first().click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  test('has no second way out at its title in a window that shows it whole', async ({ page }) => {
    await fixture(page, [personal, { ...org, ...offered }]);
    await page.setViewportSize({ width: 1440, height: 2400 });
    await page.goto(PRO);
    await expect(form(page).getByRole('button', { name: 'Cancel' })).toBeInViewport({ ratio: 1 });
    await expect(form(page).getByRole('button', { name: 'Close', exact: true })).toHaveCount(0);
  });
});

test.describe('the billing page', () => {
  test('shows a running trial as one, and a purchase that says what it does to it', async ({ page }) => {
    const api = await fixture(page, [{ ...personal, trial: { state: 'account_used' } }, tried(org, 'pro', 12), under(web, 12)]);
    await page.goto('/settings/billing');
    const acme = card(page, org);
    await expect(acme).toContainText('12 days left');
    await expect(acme).toContainText(/Ends by itself on .+ Nothing is charged\./);
    await expect(acme).toContainText('On its space\'s Pro trial until');
    for (const no of ['Subscribed', 'Provided by the operator', 'Cancel subscription', 'The trial ends on']) await expect(acme).not.toContainText(no);
    await expect(page.getByText(/^Next payment/)).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Try / })).toHaveCount(0);
    // Without trial=1 the plan of a running trial is a plan to buy.
    await page.goto('/settings/billing?tier=pro&interval=monthly');
    const checkout = page.getByRole('dialog', { name: 'Subscribe to Pro' });
    await expect(checkout).toContainText('acme-labs');
    await expect(checkout).toContainText('Your trial ends when you subscribe. The 12 days left are not added.');
    expect(api.sent).toEqual([]);
  });

  test('tells the owners what follows in the last three days, and for two weeks what followed', async ({ page }) => {
    await fixture(page, [personal, tried(org, 'pro', 2), under(web, 2)]);
    await page.goto('/settings/billing');
    await expect(card(page, org).getByRole('note')).toContainText('1 repository holds more than that. It can take uploads for 7 more days.');
    await page.unrouteAll();
    await fixture(page, [tried(personal, 'pro', -20), tried(org, 'pro', -2), web]);
    await page.goto('/settings/billing');
    await expect(card(page, org)).toContainText('Nothing was charged, and nothing is deleted.');
    await expect(card(page, personal)).toContainText(/The trial of Pro ended on [^.]+\./);
    await expect(card(page, personal)).not.toContainText('Nothing was charged');
    await expect(card(page, org).getByRole('button', { name: 'Subscribe to Pro' })).toBeVisible();
  });

  test('says where to begin, beside the trial, and leads to those pages of the guide', async ({ page }) => {
    await fixture(page, [personal, { ...org, ...offered }], { answer: () => ({ body: { ...started(org, 'pro'), trial_answers: { ...answers, role: 'security', purposes: ['review'] } } }) });
    await page.goto(PRO);
    await answerAll(page);
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await expect(card(page, org).getByRole('heading', { name: 'Where to begin' })).toBeVisible();
    const links = card(page, org).locator('a[href^="/guide/"]');
    await expect(links).toHaveText(['Invite your team', 'Hand over and review', 'Secrets']);
    // It stays while the trial runs.
    await page.goto('/settings/billing');
    await expect(links).toHaveCount(3);
    await links.first().click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Invite your team');
    await page.goBack();
    await expect(links).toHaveCount(3);
  });

  test('a paid Basic under a trial of its space can still be cancelled', async ({ page }) => {
    const paid = tried(web, 'basic', 12);
    await fixture(page, [personal, tried(org, 'pro', 12), under({ ...paid, trial: undefined, next_billing_at: later(9), subscription: { ...paid.subscription!, provider: 'paypal', next_payment_cents: 4800 } }, 12)]);
    await page.goto('/settings/billing');
    await expect(card(page, org)).toContainText('On its space\'s Pro trial until');
    await expect(card(page, org)).toContainText('$48');
    await expect(card(page, org).getByRole('button', { name: 'Cancel subscription' })).toBeVisible();
  });

  for (const [what, tier, spaces, said, creates] of [
    ['a trial this account has used', 'pro', [{ ...personal }, { ...org, trial: { state: 'account_used' } }], 'You have already used your trial of Pro. Another owner can start one, or subscribe.', ''],
    ['no private repository', 'basic', [personal], 'Basic is for a private repository, and you have none yet. Public ones are already free.', ''],
    ['a personal space alone that had its trial', 'pro', [tried(personal, 'pro', -30)], 'Your personal space has had its trial or a plan. Create an organization, or subscribe.', 'Create an organization'],
  ] as [string, TrialTier, BillingSpace[], string, string][]) test(`${what}: says so instead of opening a form or a checkout`, async ({ page }) => {
    await fixture(page, spaces);
    await page.goto(`/settings/billing?tier=${tier}&interval=monthly&trial=1`);
    await expect(page.getByText(said)).toBeVisible();
    if (creates) await expect(page.getByRole('link', { name: creates }).first()).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  test('while trials are closed nothing of them shows, a link to one opens nothing, and their words are not read', async ({ page }) => {
    const errors = capturePageErrors(page);
    const scripts: string[] = [];
    page.on('request', (request) => { if (request.resourceType() === 'script') scripts.push(request.url()); });
    await fixture(page, [personal, org, group], { catalog: closed });
    await page.goto(PRO);
    await expect(title(page, org)).toBeVisible();
    await page.waitForLoadState('networkidle');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    expect(await page.locator('main').last().innerText()).not.toMatch(/trial|Try /i);
    await page.goto('/pricing');
    await expect(page.locator('.pub-plan')).toHaveCount(4);
    await page.waitForLoadState('networkidle');
    expect(await page.locator('main').innerText()).not.toMatch(/\btrial|Try it/i);
    expect(scripts.filter((url) => /trial/i.test(url))).toEqual([]);
    expect(errors).toEqual([]);
  });
});

test('a price card offers the trial beside its plan, and leads to the form', async ({ page }) => {
  await fixture(page, [personal, { ...org, ...offered }]);
  await page.goto('/pricing');
  const pro = page.locator('.pub-plan[data-tier="pro"]');
  await expect(pro).toContainText('No card needed. Ends by itself.');
  await expect(page.locator('.pub-plan[data-tier="free"]').getByRole('button')).toHaveCount(1);
  await expect(page.locator('.pub-plan-try')).toHaveCount(2);
  await expect(page.locator('.pub-plan[data-tier="enterprise"]')).not.toContainText('Try it');
  await expect(page.getByText('Can I try a paid plan first?')).toBeVisible();
  await pro.getByRole('button', { name: 'Try it free for 14 days (Pro)' }).click();
  await expect(form(page)).toContainText('Organization \u00b7 acme-labs');
  await expect(page).toHaveURL(/\/settings\/billing$/);
});

test('the places of a plan on the price list name the one that tries it, and it can be bought', async ({ page }) => {
  await fixture(page, [personal, { ...org, subject: { kind: 'namespace', id: 'ns-tools' }, slug: 'acme-tools', name: 'Acme Tools' }, tried(org, 'pro', 6)]);
  await page.goto('/pricing');
  const pro = page.locator('.pub-plan[data-tier="pro"]');
  await pro.getByRole('button', { name: 'Choose Pro' }).click();
  const places = pro.locator('.app-menu a[href*="for="]');
  await expect(places).toHaveText([/^acme-labs \u00b7 Organization\s*Trial$/, /^mina \u00b7 Personal space$/, /^acme-tools \u00b7 Organization$/]);
  await places.first().click();
  await expect(page.getByRole('dialog')).toContainText('Your trial ends when you subscribe.');
});

test('a visitor who signs in to try a plan comes back to its form', async ({ page }) => {
  let signedIn = false;
  await installApiFixture(page, ({ method, pathname }) => {
    if (method === 'POST' && pathname === '/api/v1/auth/session') { signedIn = true; return { body: { user, expires_at: '2099-01-01T00:00:00Z' } }; }
    if (pathname === '/api/v1/me') return signedIn ? { body: user } : { status: 401, body: { error: { message: 'anonymous' } } };
    if (pathname === '/api/v1/billing/plans') return { body: open };
    if (pathname === '/api/v1/billing') return { body: { spaces: [{ ...personal, ...offered }], promotion_until: '2026-12-31T23:59:59Z' } };
    if (['/api/v1/me/invitations', '/api/v1/organizations', '/api/v1/enterprises'].includes(pathname)) return { body: [] };
    return undefined;
  });
  await page.goto('/pricing');
  await page.locator('.pub-plan[data-tier="pro"]').getByRole('button', { name: /^Try it free/ }).click();
  await page.locator('.ds-entry input[type="email"]').fill('mina@example.test');
  await page.locator('.ds-entry button[type="submit"]').click();
  await expect(form(page)).toContainText('Personal space \u00b7 mina');
});

test.describe('in Korean, on a phone', () => {
  test.use({ locale: 'ko-KR', viewport: { width: 375, height: 700 } });
  test('the form and the states of a trial fit, in their own words', async ({ page }) => {
    await fixture(page, [{ ...personal, ...offered }, tried({ ...org, name: 'Acme Labs and all of its friends in one long name' }, 'pro', 2), under(web, 2)], { last: { ...answers, purposes: ['onboarding', 'audit'] } });
    const fits = async (where: string) => expect(await page.evaluate(() => document.documentElement.scrollWidth), where).toBe(375);
    await page.goto('/pricing');
    await expect(page.getByText(koTrial.noCard).first()).toBeVisible();
    await fits('the prices');
    await page.goto('/settings/billing');
    await expect(page.getByText(koTrial.badge, { exact: true }).first()).toBeVisible();
    await expect(page.getByRole('link', { name: koTrial.pages['three-people-one-week'].name })).toBeVisible();
    await fits('Billing');
    await page.goto(PRO);
    const sheet = page.getByRole('dialog');
    await expect(sheet.getByText(koTrial.questions)).toBeVisible();
    await sheet.getByRole('checkbox', { name: koTrial.uses.onboarding }).uncheck();
    await sheet.getByRole('checkbox', { name: koTrial.uses.audit }).uncheck();
    await sheet.getByRole('button', { name: koTrial.start }).click();
    await expect(sheet.getByText(koTrial.chooseSome)).toBeVisible();
    await expect(sheet.getByRole('checkbox', { name: koTrial.marketing })).not.toBeChecked();
    await fits('the form');
    expect(await sheet.evaluate((el) => [...el.querySelectorAll('*')].filter((each) => each.getBoundingClientRect().right > 375.5).length)).toBe(0);
  });
});

for (const scheme of ['light', 'dark'] as const) test.describe(`${scheme}, for everyone`, () => {
  test.use({ colorScheme: scheme, contextOptions: { reducedMotion: 'reduce' } });
  test('the form, the states of a trial and the price cards have no accessibility violations', async ({ page }) => {
    await fixture(page, [{ ...personal, ...offered }, tried(org, 'pro', 2), under(web, 2)], { last: answers, consented: true });
    await page.goto('/settings/account');
    await expect(page.getByRole('switch', { name: 'Advertising by e-mail' })).toBeVisible();
    await expectNoAxeViolations(page, `the account settings (${scheme})`);
    await page.goto('/settings/billing');
    await expect(card(page, org).getByRole('note')).toBeVisible();
    await expect(card(page, org).getByRole('heading', { name: 'Where to begin' })).toBeVisible();
    await expectNoAxeViolations(page, `the states of a trial (${scheme})`);
    await page.goto(PRO);
    await form(page).getByRole('group').getByLabel('Building software').uncheck();
    await form(page).getByRole('button', { name: 'Start the trial' }).click();
    await form(page).getByRole('group').getByLabel('Other').check();
    await expectNoAxeViolations(page, `the form with what is missing (${scheme})`);
    await page.goto('/pricing');
    await expect(page.getByText('No card needed. Ends by itself.').first()).toBeVisible();
    await expectNoAxeViolations(page, `the price cards (${scheme})`);
  });
});
