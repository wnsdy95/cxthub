import { gunzipSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import { expect, test, type Page } from '@playwright/test';
import { collectionStart } from '../src/telemetry/collectionStart';

// The form that starts a trial asks about the person. The place of a click among its boxes, a selected option in a
// recording and the length of a masked text all say what was answered: while it is open none of them may leave, whatever
// the visitor chose, and none of what was typed or chosen ever does. The same holds for the switch for advertising in the
// account settings, and for "Where to begin", whose pages were chosen by the answers. All of it is the app's own.
const INTERACTIONS = ['$autocapture', '$rageclick', '$dead_click', '$$heatmap', '$snapshot'];
const TYPED = ['typed-name', 'typed-purpose'];
const CHOSEN = ['marketing', 'advertising', 'lead', 'data_ai', 's51_200', 'design_system', 'Team lead', 'Data, ML or AI', '51-200', 'Design system'];

// posthog-js drops events from a browser that names itself headless; the page is driven, the payload is real.
test.use({ userAgent: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36' });
test.setTimeout(90_000);

let bundle = '';
test.beforeAll(async () => {
  const result = await build({
    entryPoints: [fileURLToPath(new URL('./analytics/trial.ts', import.meta.url))],
    bundle: true, format: 'iife', write: false, logLevel: 'silent', jsx: 'automatic', define: { 'import.meta.env': '{}' }, loader: { '.svg': 'dataurl' },
  });
  bundle = result.outputFiles[0].text;
});

async function open(page: Page) {
  const sent: { event: string; properties: Record<string, unknown> }[] = [];
  const bodies: string[] = [];
  await page.route('**/__analytics-trial.js', (route) => route.fulfill({ contentType: 'text/javascript', body: bundle }));
  for (const address of ['**/settings/billing', '**/guide/**']) await page.route(address, (route) => route.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><title>Billing</title></head><body><div id="root"></div><script src="/__analytics-trial.js"></script></body></html>' }));
  let consented = false;
  await page.route('**/api/v1/me', (route) => {
    if (route.request().method() === 'PATCH') consented = true;
    return route.fulfill({ json: { id: 'u', username: 'mina', name: 'Mina', email: 'mina@example.test', marketing_consent: { consented, at: '2027-02-01T00:00:00Z' } } });
  });
  await page.route('**/api/v1/billing/trial', (route) => route.fulfill({ json: { spaces: [], promotion_until: '2026-12-31T23:59:59Z' } }));
  await page.route('https://ph.e2e.invalid/**', async (route) => {
    const raw = route.request().postDataBuffer() ?? Buffer.alloc(0);
    let text = '';
    try { text = gunzipSync(raw).toString('utf8'); } catch { text = raw.toString('utf8'); }
    if (text.startsWith('data=')) text = Buffer.from(decodeURIComponent(text.slice(5)), 'base64').toString('utf8');
    bodies.push(text);
    try {
      const parsed = JSON.parse(text) as unknown;
      const batch = parsed && typeof parsed === 'object' && 'batch' in parsed ? (parsed as { batch: unknown }).batch : parsed;
      sent.push(...(Array.isArray(batch) ? batch : [batch]) as typeof sent);
    } catch { /* not an event batch: still read through bodies */ }
    await route.fulfill({ status: 200, contentType: 'application/json', body: '{"status":1}' });
  });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'webdriver', { get: () => false });
    Object.defineProperty(navigator, 'userAgentData', { get: () => undefined });
  });
  // After the day from which clicks and the recording are collected at all (collectionStart.ts).
  await page.clock.setSystemTime(collectionStart() + 86_400_000);
  await page.goto('/settings/billing');
  await expect(page.locator('#beside')).toBeVisible();
  const harness = (step: 'start' | 'load' | 'errors') => page.evaluate((name) => window.trialHarness[name](), step);
  const show = (part?: 'form' | 'begin' | 'switch') => page.evaluate((name) => window.trialHarness.open(name), part);
  const consent = (choice: 'granted' | 'denied') => page.evaluate((value) => window.trialHarness.consent(value), choice);
  const counted = () => sent.map((each) => each.event).filter((name) => INTERACTIONS.includes(name)).length;
  /** Everything that waits is sent: what comes after this began after it. */
  const quiet = async () => {
    let before = -1;
    while (before !== counted()) { before = counted(); await page.waitForTimeout(6_000); }
    return before;
  };
  return { sent, bodies, harness, show, consent, counted, quiet };
}

/** Answers everything with the mouse, and leaves time for a dead click and a heatmap. */
async function fill(page: Page) {
  const form = page.getByRole('dialog');
  await form.getByLabel('Your name', { exact: true }).fill('typed-name');
  await form.getByLabel('Job level').selectOption('lead');
  await form.getByLabel('Role').selectOption('data_ai');
  await form.getByLabel('Company size').selectOption('s51_200');
  for (const box of ['Design system', 'Other', 'Building software', 'Building software', 'Building software']) await form.getByRole('group').getByText(box, { exact: true }).click();
  await form.getByLabel('What for?').fill('typed-purpose');
  await form.getByText('Send me advertising by e-mail (optional)', { exact: true }).click();
  await expect(form.getByRole('checkbox', { name: 'Send me advertising by e-mail' })).toBeChecked();
  await form.getByRole('heading', { name: 'Five short questions' }).click();
  await page.mouse.move(300, 200);
  await page.waitForTimeout(6_500);
}

const beside = async (page: Page) => { for (let i = 0; i < 4; i++) await page.click('#beside'); };

test('with consent, nothing of the form is counted or recorded until it is closed; then clicks are again', async ({ page }) => {
  const analytics = await open(page);
  await analytics.consent('granted');
  await analytics.harness('start');
  await analytics.harness('load');
  await beside(page);
  await expect.poll(() => analytics.sent.map((each) => each.event), { timeout: 20_000 }).toEqual(expect.arrayContaining(['$autocapture', '$$heatmap', '$snapshot']));
  const before = await analytics.quiet();
  await analytics.show('form');
  await fill(page);
  expect(analytics.counted() - before).toBe(0);
  // Sent, it closes; what the product event says of it is the plan and what it was started for.
  await page.getByRole('button', { name: 'Start the trial' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect.poll(() => analytics.sent.find((each) => each.event === 'trial_started')?.properties, { timeout: 15_000 }).toMatchObject({ plan: 'pro', subject_type: 'space' });
  await beside(page);
  for (const event of ['$autocapture', '$$heatmap', '$snapshot']) {
    await expect.poll(() => analytics.sent.slice(-40).filter((each) => each.event === event).length, { timeout: 20_000, message: event }).toBeGreaterThan(0);
  }
  await expect.poll(() => analytics.counted() - before, { timeout: 20_000 }).toBeGreaterThan(2);
  for (const words of [...TYPED, ...CHOSEN]) expect(analytics.bodies.some((body) => body.includes(words)), words).toBe(false);
});

test('consent withdrawn while the form is open: nothing comes back when it closes', async ({ page }) => {
  const analytics = await open(page);
  await analytics.consent('granted');
  await analytics.harness('start');
  await analytics.harness('load');
  await beside(page);
  await expect.poll(analytics.counted, { timeout: 20_000 }).toBeGreaterThan(0);
  await analytics.quiet();
  await analytics.show('form');
  await analytics.consent('denied');
  const before = analytics.bodies.length;
  await fill(page);
  await analytics.show();
  await beside(page);
  await page.waitForTimeout(6_500);
  expect(analytics.bodies.length - before).toBe(0);
});

for (const late of ['the SDK', 'the consent'] as const) test(`${late} comes while the form is open: its clicks are counted only after it closes`, async ({ page }) => {
  const analytics = await open(page);
  if (late === 'the SDK') await analytics.consent('granted');
  await analytics.harness('start');
  if (late === 'the consent') await analytics.harness('load');
  await analytics.show('form');
  if (late === 'the SDK') await analytics.harness('load');
  else await analytics.consent('granted');
  await fill(page);
  await expect.poll(() => analytics.sent.map((each) => each.event), { timeout: 15_000, message: 'it does send' }).toContain('$pageview');
  expect(analytics.counted()).toBe(0);
  await analytics.show();
  await beside(page);
  await expect.poll(() => analytics.sent.map((each) => each.event), { timeout: 20_000 }).toEqual(expect.arrayContaining(['$autocapture', '$$heatmap', '$snapshot']));
  for (const words of TYPED) expect(analytics.bodies.some((body) => body.includes(words)), words).toBe(false);
});

test('with consent, neither the switch for advertising nor "Where to begin" is counted or recorded, and the page it leads to is in no event', async ({ page }) => {
  const analytics = await open(page);
  await analytics.consent('granted');
  await analytics.harness('start');
  await analytics.harness('load');
  await beside(page);
  await expect.poll(() => analytics.sent.map((each) => each.event), { timeout: 20_000 }).toEqual(expect.arrayContaining(['$autocapture', '$$heatmap', '$snapshot']));
  const before = await analytics.quiet();
  const events = analytics.sent.length;
  await analytics.show('switch');
  await page.getByRole('switch', { name: 'Advertising by e-mail' }).click();
  await expect(page.getByRole('switch')).toBeChecked();
  await analytics.show('begin');
  await expect(page.getByRole('link')).toHaveText(['Invite your team', 'Hand over and review', 'Secrets']);
  await page.getByRole('link', { name: 'Secrets' }).click();
  await expect(page).toHaveURL(/\/guide\/secrets\?/);
  // A section of the page, and the page itself in the list of the guide, are still that page: the mark stays.
  await page.locator('.doc-holds a').last().click();
  await expect(page).toHaveURL(/\/guide\/secrets\?from=trial#/);
  await page.locator('.doc-side .doc-list a[aria-current="page"]').click();
  await expect(page).toHaveURL(/\/guide\/secrets\?from=trial$/);
  await beside(page);
  await page.waitForTimeout(6_500);
  expect(analytics.counted() - before).toBe(0);
  expect(analytics.sent.slice(events).map((each) => each.event)).toEqual([]);

  // The next page is one like any other, and says nothing of the one before.
  await page.locator('a[href="/guide/habits"]').last().click();
  await expect.poll(() => analytics.sent.slice(events).find((each) => each.event === '$pageview')?.properties.$pathname, { timeout: 15_000 }).toBe('/guide/habits');
  await beside(page);
  await expect.poll(() => analytics.counted() - before, { timeout: 20_000 }).toBeGreaterThan(2);
  for (const words of ['/guide/secrets', 'from=trial', 'marketing']) expect(analytics.bodies.some((body) => body.includes(words)), words).toBe(false);
});

test('a page of "Where to begin" opened in a tab of its own is in no event either, nor as the beginning of the visit', async ({ page }) => {
  const analytics = await open(page);
  await page.goto('/guide/secrets?from=trial');
  await expect(page.locator('#beside')).toBeVisible();
  await analytics.consent('granted');
  await analytics.harness('start');
  await analytics.harness('load');
  await beside(page);
  await page.waitForTimeout(6_500);
  expect(analytics.sent.map((each) => each.event)).toEqual([]);
  await page.locator('a[href="/guide/habits"]').last().click();
  await beside(page);
  await expect.poll(() => analytics.sent.map((each) => each.event), { timeout: 20_000 }).toEqual(expect.arrayContaining(['$pageview', '$autocapture', '$snapshot']));
  expect(analytics.bodies.some((body) => body.includes('/guide/secrets') || body.includes('from=trial'))).toBe(false);
});

test('an error report and the timings of a visit call a page of "Where to begin" only the guide, there, later and after a reload', async ({ page }) => {
  const reports: string[] = [];
  await page.route('https://errors.e2e.invalid/**', (route) => { reports.push(route.request().postData() ?? ''); return route.fulfill({ json: {} }); });
  const analytics = await open(page);
  const fail = (text: string) => page.evaluate((message) => { setTimeout(() => { throw new Error(message); }); }, text);
  await analytics.harness('errors');
  await analytics.show('begin');
  await page.getByRole('link', { name: 'Secrets' }).click();
  await expect(page).toHaveURL(/\/guide\/secrets\?/);
  await fail('on the page');
  await page.waitForTimeout(3_000);
  await page.locator('a[href="/guide/habits"]').last().click();
  await expect(page).toHaveURL(/\/guide\/habits$/);
  await fail('on the next page');
  await page.waitForTimeout(3_000);
  await page.goto('/guide/secrets?from=trial');
  await analytics.harness('errors');
  await fail('after a reload');
  await page.waitForTimeout(3_000);
  // Leaving sends what still waits.
  await page.goto('about:blank');

  const text = reports.join('\n');
  const parts = reports.flatMap((report) => report.split('\n')).filter(Boolean).map((line) => JSON.parse(line) as { transaction?: string; exception?: { values: { value: string }[] }; items?: { name: string; is_segment: boolean }[] });
  expect(parts.filter((part) => part.exception).map((part) => [part.exception!.values[0].value, part.transaction])).toEqual([
    ['on the page', '/guide'], ['on the next page', '/guide/habits'], ['after a reload', '/guide'],
  ]);
  // A set: a slow click is reported beside the page it was on.
  expect(new Set(parts.flatMap((part) => part.items ?? []).filter((span) => span.is_segment).map((span) => span.name))).toEqual(new Set(['/settings/billing', '/guide', '/guide/habits']));
  for (const words of ['secrets', 'from=']) expect(text.includes(words), words).toBe(false);
});
