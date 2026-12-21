import { gunzipSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import { expect, test, type Page } from '@playwright/test';

// What a page of a private repository may say, none of which may reach PostHog: names in the path, a token in the
// query, the fragment, the title, link targets, classes, ids, labels, text, and what is typed or chosen in a form.
const CANARIES = [
  'alice', 'private-repo', 'abc123secret', 'fragment-secret', 'Secret Document Title', 'invite-token-77', 'repo-link',
  'danger-zone', 'delete-button-id', 'Delete the repository', 'typed-secret-slug', 'bob-choice', 'Unresponsive panel',
];
const PAGE = '/alice/private-repo?tab=sessions&token=abc123secret#fragment-secret';
const HTML = `<!doctype html><html><head><title>Secret Document Title alice/private-repo</title></head><body>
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

/** Every event the SDK sent, decoded from each request body however it was encoded. */
async function open(page: Page, clicks: boolean) {
  const sent: Record<string, unknown>[] = [];
  const bodies: string[] = [];
  await page.route('**/__analytics-harness.js', (route) => route.fulfill({ contentType: 'text/javascript', body: bundle }));
  await page.route(`**${'/alice/private-repo'}*`, (route) => route.fulfill({ contentType: 'text/html', body: HTML }));
  await page.route('https://ph.e2e.invalid/**', async (route) => {
    const raw = route.request().postDataBuffer() ?? Buffer.alloc(0);
    let text = '';
    try { text = gunzipSync(raw).toString('utf8'); } catch { text = raw.toString('utf8'); }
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
  return { sent, bodies };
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
  await page.mouse.move(10, 10);
  await page.mouse.move(200, 120);
  // A dead click is decided after a few seconds; heatmaps are sent every few seconds and when the visitor leaves.
  await page.waitForTimeout(3_500);
  await page.evaluate(() => window.dispatchEvent(new Event('beforeunload')));
}

const names = (sent: Record<string, unknown>[]) => sent.map((e) => String(e.event));
const leaks = (bodies: string[]) => CANARIES.filter((c) => bodies.some((b) => b.includes(c)));

test('with consent, clicks and heatmaps carry only tags, positions and the route template', async ({ page }) => {
  const { sent, bodies } = await open(page, true);
  await interact(page);
  await expect.poll(() => names(sent), { timeout: 20_000 }).toEqual(expect.arrayContaining(['$autocapture', '$rageclick', '$dead_click', '$$heatmap']));
  expect(leaks(bodies)).toEqual([]);
  for (const event of sent) {
    const properties = event.properties as Record<string, unknown>;
    if (typeof properties.$current_url === 'string') expect(properties.$current_url).toMatch(/\/:owner\/:repo$/);
    if (event.event === '$$heatmap') {
      for (const key of Object.keys(properties.$heatmap_data as object)) expect(key).toMatch(/\/:owner\/:repo$/);
    }
    for (const element of (properties.$elements as Record<string, unknown>[] | undefined) ?? []) {
      expect(Object.keys(element).every((k) => ['tag_name', 'nth_child', 'nth_of_type'].includes(k))).toBe(true);
    }
  }
});

test('without consent, no click or heatmap leaves', async ({ page }) => {
  const without = await open(page, false);
  await interact(page);
  await page.waitForTimeout(3_000);
  expect(names(without.sent).filter((n) => ['$autocapture', '$rageclick', '$dead_click', '$$heatmap'].includes(n))).toEqual([]);
  expect(leaks(without.bodies)).toEqual([]);
});

test('withdrawing consent stops clicks at once', async ({ page }) => {
  const { sent, bodies } = await open(page, true);
  await page.click('#delete-button-id');
  await expect.poll(() => names(sent), { timeout: 15_000 }).toContain('$autocapture');
  await page.evaluate(() => window.analyticsHarness.setInteractions(false));
  const before = sent.length;
  await interact(page);
  await page.waitForTimeout(3_000);
  expect(names(sent.slice(before)).filter((n) => ['$autocapture', '$rageclick', '$dead_click', '$$heatmap'].includes(n))).toEqual([]);
  expect(leaks(bodies)).toEqual([]);
});
