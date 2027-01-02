import { gunzipSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import { expect, test, type Page } from '@playwright/test';

// What a page of a private repository may say, none of which may reach PostHog: names in the path, a token in the
// query, the fragment, the title, link targets, classes, ids, labels, text, and what is typed or chosen in a form.
const CANARIES = [
  'alice', 'private-repo', 'abc123secret', 'fragment-secret', 'Secret Document Title', 'invite-token-77',
  'delete-button-id', 'Delete the repository', 'typed-secret-slug', 'bob-choice', 'Unresponsive panel', 'later-added',
];
// Class names come from the app's code, never from what a visitor stores. A recording keeps them, since a page is laid
// out by them; clicks and heatmaps never send them.
const CLASS_NAMES = ['repo-link', 'danger-zone'];
// Every address sent is the repository page's route template (the page moves to its settings during the test).
const TEMPLATE = /^http:\/\/127\.0\.0\.1:\d+\/:owner\/:repo(\/[\w:-]+)*$/;
const INTERACTIONS = ['$autocapture', '$rageclick', '$dead_click', '$$heatmap', '$snapshot'];
const PAGE = '/alice/private-repo?tab=sessions&token=abc123secret#fragment-secret';
// Style sheets: the app's own, and one of another origin that the page may read, as an extension may add one.
const OWN_CSS = '.repo-link { color: rgb(1, 2, 3); font-family: "Own Face"; }';
const OTHER_CSS = '.repo-link { content: "other-origin-sheet"; }';
const HTML = `<!doctype html><html><head><title>Secret Document Title alice/private-repo</title>
<link rel="stylesheet" href="/__own.css"><link rel="stylesheet" crossorigin="anonymous" href="https://sheets.e2e.invalid/other.css"></head><body>
<nav><a id="lnk" class="repo-link" href="/alice/private-repo/invitations/invite-token-77" data-owner="alice">alice/private-repo</a></nav>
<section class="danger-zone"><button id="delete-button-id" aria-label="Delete the repository alice/private-repo">Delete the repository</button></section>
<form id="f" action="/alice/private-repo/settings"><input id="slug" name="slug" value="private-repo">
<select id="sel"><option>alice</option><option>bob-choice</option></select><button id="save">Save</button></form>
<div id="dead" style="padding:40px">Unresponsive panel for alice</div>
<script src="/__analytics-harness.js"></script></body></html>`;

// posthog-js drops events from a browser that names itself headless; the page is driven, the payload is real.
test.use({ userAgent: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36' });

let bundle = '';
test.beforeAll(async () => {
  const result = await build({
    entryPoints: [fileURLToPath(new URL('./analytics/harness.ts', import.meta.url))],
    bundle: true, format: 'iife', write: false, logLevel: 'silent',
  });
  bundle = result.outputFiles[0].text;
});

/** Every event the SDK sent, decoded from each request body however it was encoded, and whether each was packed. */
async function open(page: Page, clicks: boolean) {
  const sent: Record<string, unknown>[] = [];
  const bodies: string[] = [];
  const packed: boolean[] = [];
  await page.route('**/__own.css', (route) => route.fulfill({ contentType: 'text/css', body: OWN_CSS }));
  await page.route('https://sheets.e2e.invalid/**', (route) => route.fulfill({ contentType: 'text/css', headers: { 'access-control-allow-origin': '*' }, body: OTHER_CSS }));
  await page.route('**/__analytics-harness.js', (route) => route.fulfill({ contentType: 'text/javascript', body: bundle }));
  await page.route(`**${'/alice/private-repo'}*`, (route) => route.fulfill({ contentType: 'text/html', body: HTML }));
  await page.route('https://ph.e2e.invalid/**', async (route) => {
    const raw = route.request().postDataBuffer() ?? Buffer.alloc(0);
    let text = '';
    try { text = gunzipSync(raw).toString('utf8'); packed.push(true); } catch { text = raw.toString('utf8'); packed.push(false); }
    if (text.startsWith('data=')) text = Buffer.from(decodeURIComponent(text.slice(5)), 'base64').toString('utf8');
    bodies.push(`${route.request().url()} ${text}`);
    try {
      const parsed = JSON.parse(text) as unknown;
      const batch = parsed && typeof parsed === 'object' && 'batch' in parsed ? (parsed as { batch: unknown }).batch : parsed;
      for (const event of Array.isArray(batch) ? batch : [batch]) sent.push(event as Record<string, unknown>);
    } catch { /* not an event batch: still checked for canaries through bodies */ }
    await route.fulfill({ status: 200, contentType: 'application/json', body: '{"status":1}' });
  });
  // Nor may it look automated in other ways the SDK checks.
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'webdriver', { get: () => false });
    Object.defineProperty(navigator, 'userAgentData', { get: () => undefined });
  });
  await page.goto(PAGE);
  await page.evaluate((on) => window.analyticsHarness.start(on), clicks);
  return { sent, bodies, packed };
}

async function interact(page: Page) {
  await page.evaluate(() => {
    document.getElementById('f')!.addEventListener('submit', (e) => e.preventDefault());
    document.getElementById('lnk')!.addEventListener('click', (e) => e.preventDefault());
  });
  for (let i = 0; i < 5; i++) await page.click('#delete-button-id');
  await page.click('#lnk');
  await page.fill('#slug', 'typed-secret-slug');
  await page.selectOption('#sel', 'bob-choice');
  await page.click('#save');
  await page.click('#dead');
  // A dead click is decided after a few seconds without a change on the page.
  await page.waitForTimeout(3_500);
  // A change after the first snapshot: a mutation with text, a link and a title, and a move to another address.
  await page.evaluate(() => {
    const added = document.createElement('a');
    added.href = '/alice/private-repo/later-added?token=abc123secret';
    added.title = 'alice later-added';
    added.textContent = 'later-added alice';
    document.body.appendChild(added);
    document.getElementById('delete-button-id')!.setAttribute('aria-label', 'Delete the repository later-added');
    history.pushState({}, '', '/alice/private-repo/settings?token=abc123secret#fragment-secret');
  });
  await page.mouse.move(10, 10);
  await page.mouse.move(200, 120);
  // Heatmaps are sent every few seconds and when the visitor leaves.
  await page.waitForTimeout(1_000);
  await page.evaluate(() => window.dispatchEvent(new Event('beforeunload')));
}

const names = (sent: Record<string, unknown>[]) => sent.map((e) => String(e.event));
const leaks = (bodies: string[]) => CANARIES.filter((c) => bodies.some((b) => b.includes(c)));
const classLeaks = (sent: Record<string, unknown>[]) =>
  CLASS_NAMES.filter((c) => sent.some((e) => e.event !== '$snapshot' && JSON.stringify(e).includes(c)));
const counted = (sent: Record<string, unknown>[]) => names(sent).filter((n) => INTERACTIONS.includes(n));

test('with consent, clicks, heatmaps and the recording carry only tags, positions, layout and the route template', async ({ page }) => {
  const { sent, bodies, packed } = await open(page, true);
  await interact(page);
  await expect.poll(() => names(sent), { timeout: 20_000 }).toEqual(expect.arrayContaining(INTERACTIONS));
  expect(leaks(bodies)).toEqual([]);
  expect(classLeaks(sent)).toEqual([]);
  const recorded = sent.filter((e) => e.event === '$snapshot')
    .flatMap((e) => (e.properties as { $snapshot_data: { type: number }[] }).$snapshot_data);
  const whole = recorded.filter((e) => e.type === 2);
  expect(whole, 'the page was recorded in full once').toHaveLength(1);
  // It is laid out by the app's own style sheet; the one of another origin is masked.
  const sheets = [...JSON.stringify(whole).matchAll(/"_cssText":("(?:[^"\\]|\\.)*")/g)].map((m) => String(JSON.parse(m[1])));
  expect(sheets).toEqual([OWN_CSS, '*']);
  expect(bodies.some((b) => b.includes('other-origin-sheet'))).toBe(false);
  expect(packed.length).toBeGreaterThan(0);
  expect(packed.every(Boolean), 'what is sent is packed').toBe(true);
  expect(recorded.some((e) => e.type === 3), 'and its changes after').toBe(true);
  for (const event of sent) {
    const properties = event.properties as Record<string, unknown>;
    if (typeof properties.$current_url === 'string') expect(properties.$current_url).toMatch(TEMPLATE);
    if (event.event === '$$heatmap') {
      for (const key of Object.keys(properties.$heatmap_data as object)) expect(key).toMatch(TEMPLATE);
    }
    if (event.event === '$snapshot') {
      const recorded = properties.$snapshot_data as { type: number; data: Record<string, unknown> }[];
      for (const e of recorded) {
        if (e.type === 4) expect(e.data.href).toMatch(TEMPLATE);
        if (e.type === 5) expect(String((e.data.payload as { href: string }).href)).toMatch(TEMPLATE);
      }
    }
    for (const element of (properties.$elements as Record<string, unknown>[] | undefined) ?? []) {
      expect(Object.keys(element).every((k) => ['tag_name', 'nth_child', 'nth_of_type'].includes(k))).toBe(true);
    }
  }
});

test('without consent, no click, heatmap or recording leaves', async ({ page }) => {
  const without = await open(page, false);
  await interact(page);
  await page.waitForTimeout(3_000);
  expect(counted(without.sent)).toEqual([]);
  expect(leaks(without.bodies)).toEqual([]);
});

test('withdrawing consent stops clicks and the recording at once', async ({ page }) => {
  const { sent, bodies } = await open(page, true);
  await page.click('#delete-button-id');
  await expect.poll(() => names(sent), { timeout: 15_000 }).toContain('$autocapture');
  await page.evaluate(() => window.analyticsHarness.setInteractions(false));
  const before = sent.length;
  await interact(page);
  await page.waitForTimeout(3_000);
  expect(counted(sent.slice(before))).toEqual([]);
  expect(leaks(bodies)).toEqual([]);
});

for (const consented of [true, false]) test(`declining drops what waits and stops every request, ${consented ? 'after consent' : 'without an answer before'}`, async ({ page }) => {
  const { sent, bodies } = await open(page, consented);
  await page.evaluate(() => window.analyticsHarness.capture());
  await expect.poll(() => names(sent), { timeout: 15_000 }).toContain('auth_opened');
  // Events wait a few seconds for their batch: these are waiting when the visitor declines.
  await page.click('#delete-button-id');
  await page.evaluate(() => { window.analyticsHarness.capture(); window.analyticsHarness.decline(); });
  await page.waitForTimeout(200); // a request that had gone out before
  const count = bodies.length;
  await page.evaluate(() => window.analyticsHarness.capture());
  await interact(page);
  await page.evaluate(() => window.dispatchEvent(new Event('pagehide')));
  await page.waitForTimeout(6_000);
  expect(bodies.length - count).toBe(0);
  expect(await page.evaluate(() => [...Object.keys(localStorage), ...Object.keys(sessionStorage)].filter((k) => k.includes('ph_')))).toEqual([]);
  // The visitor changes their mind: from then on events are sent again.
  await page.evaluate(() => { window.analyticsHarness.resume(); window.analyticsHarness.capture(); });
  await expect.poll(() => bodies.length, { timeout: 15_000 }).toBeGreaterThan(count);
});

test('a failed request is not tried again after the visitor declined', async ({ page }) => {
  await open(page, false);
  let tried = 0;
  await page.route('https://ph.e2e.invalid/**', async (route) => { tried += 1; await route.fulfill({ status: 500, body: '' }); });
  await page.evaluate(() => window.analyticsHarness.capture());
  await expect.poll(() => tried, { timeout: 15_000 }).toBeGreaterThan(0);
  await page.evaluate(() => window.analyticsHarness.decline());
  const count = tried;
  await page.waitForTimeout(12_000);
  expect(tried).toBe(count);
});
