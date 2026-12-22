// The app's own scrollbar and the divider whose handle it becomes (SPEC.md sections 23 and 57).
import { expect, test, type Locator, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { spacePagesAnswer } from './space-pages-fixture';

const sha = (n: number) => n.toString(16).padStart(40, 'a');
const at = (minute: number) => new Date(Date.UTC(2031, 0, 2, 3, minute)).toISOString();

async function sessions(page: Page, count = 60) {
  const errors = capturePageErrors(page);
  const commits = Array.from({ length: count }, (_, n) => ({ sha: sha(n), parents: n + 1 < count ? [sha(n + 1)] : [], author_name: 'alex', authored_at: at(count - n), committed_at: at(count - n), subject: `Change number ${count - n}` }));
  await installApiFixture(page, ({ method, pathname }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'member' }] };
    if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role: 'member' }] };
    if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    if (pathname === '/api/v1/repos/repo/remote-git') return { body: { default_branch: 'main', branches: [{ name: 'main', sha: sha(0) }], commits, pulls: [], synced_at: at(59) } };
    if (pathname.startsWith('/api/v1/repos/repo/settings/') || pathname.endsWith('/secrets')) return { body: null };
    return /\/(anchored-sessions|worktrees|anchored-notes|branch-lifetimes|summaries)$|\/anchored-commits\/[0-9a-f]{40}$/.test(pathname) ? { body: [] } : undefined;
  });
  await page.setViewportSize({ width: 1440, height: 800 });
  await page.goto('/alice/app?tab=sessions');
  await expect(page.locator('.anchor-commit')).toHaveCount(count);
  return errors;
}

const box = async (target: Locator) => (await target.boundingBox())!;
const line = (page: Page) => page.locator('.app-split');
const piece = (page: Page) => page.locator('.app-split > .app-thumb');
const top = (target: Locator) => target.evaluate((el) => el.scrollTop);

test('the list has a thumb while it scrolls, beside the line, and none a moment later', async ({ page }) => {
  const errors = await sessions(page);
  const list = page.locator('.app-pane-list'), thumb = piece(page);
  await expect(thumb).toHaveCSS('opacity', '0');
  expect(await list.evaluate((el) => (el as HTMLElement).offsetWidth - el.clientWidth)).toBe(0);
  const pane = await box(list);
  await page.mouse.move(pane.x + 100, pane.y + 300);
  await page.mouse.wheel(0, 400);
  await expect(thumb).toHaveCSS('opacity', '1');
  const core = await box(thumb.locator('i').last());
  const rule = await box(line(page));
  // Nothing between the list and the line, and the thumb just left of it.
  expect(pane.x + pane.width).toBeCloseTo(rule.x, 1);
  expect(rule.x - (core.x + core.width)).toBeCloseTo(2, 1);
  await expect(thumb).toHaveCSS('opacity', '0', { timeout: 3000 });
  // At the end it stands as far from the corner as from the line.
  await list.evaluate((el) => { el.scrollTop = el.scrollHeight; });
  await expect(thumb).toHaveCSS('opacity', '1');
  const end = await box(thumb);
  expect(pane.y + pane.height - (end.y + end.height)).toBeCloseTo(2, 0);
  expect(errors).toEqual([]);
});

test('a thumb under the pointer stays, and dragging it scrolls; it does not move the divider', async ({ page }) => {
  await sessions(page);
  const list = page.locator('.app-pane-list'), thumb = piece(page);
  await list.evaluate((el) => { el.scrollTop = 200; });
  await expect(thumb).toHaveCSS('opacity', '1');
  const start = await box(thumb), width = (await box(list)).width;
  await page.mouse.move(start.x + start.width - 4, start.y + 10);
  await page.waitForTimeout(1300);
  await expect(thumb).toHaveCSS('opacity', '1');
  await expect(thumb).not.toHaveClass(/is-away/);
  await page.mouse.down();
  await page.mouse.move(start.x + start.width - 4, start.y + 210, { steps: 4 });
  await page.mouse.up();
  expect(await top(list)).toBeGreaterThan(600);
  expect((await box(list)).width).toBe(width);
});

test('the line is always there; its handle comes when the pointer rests on it, and dragging moves the panes', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await sessions(page);
  const rule = line(page), thumb = piece(page);
  const ink = await rule.evaluate((el) => getComputedStyle(el).backgroundColor);
  await expect(rule).toHaveCSS('width', '1px');
  await expect(thumb).toHaveCSS('opacity', '0');
  const before = await box(rule);
  const y = before.y + 200;
  // In the grab area over the padding of what is open, not on the line itself.
  await page.mouse.move(before.x + 10, y);
  await expect(thumb).toHaveClass(/is-away/);
  const core = await box(thumb.locator('i').last());
  expect(Math.abs(core.x + core.width / 2 - before.x - 0.5)).toBeLessThanOrEqual(0.5); // on whole pixels
  expect(core.y + core.height / 2).toBeCloseTo(before.y + before.height / 2, 0);
  expect(await rule.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe(ink);
  await page.mouse.down();
  await page.mouse.move(before.x + 10 + 83, y, { steps: 5 });
  // By as much as the pointer, also from beside the line.
  expect((await box(rule)).x).toBeCloseTo(before.x + 83, 0);
  await page.mouse.move(before.x + 300, y - 400);
  await expect(thumb).toHaveCSS('opacity', '1');
  await page.mouse.up();
  await expect(thumb).not.toHaveClass(/is-away/);
  await expect(rule).toHaveCSS('width', '1px');
  const kept = (await box(rule)).x;
  await page.reload();
  await expect.poll(async () => (await box(rule)).x).toBeCloseTo(kept, 0);
  await page.mouse.dblclick(kept + 5, y);
  await expect(rule).toHaveAttribute('aria-valuenow', '47');
});

test('the keyboard shows the handle at once, and the wheel over the line scrolls the pane it is over', async ({ page }) => {
  await sessions(page);
  const rule = line(page), thumb = piece(page), list = page.locator('.app-pane-list');
  await expect(rule).toHaveAttribute('aria-controls', /^\S+ \S+$/);
  expect(await rule.evaluate((el) => el.getAttribute('aria-controls')!.split(' ').every((id) => document.getElementById(id)))).toBe(true);
  await page.keyboard.press('Tab');
  await rule.focus();
  await expect(thumb).toHaveClass(/is-away/);
  await page.keyboard.press('Shift+Tab');
  await expect(thumb).not.toHaveClass(/is-away/);
  const { x, y } = await box(rule);
  await page.mouse.move(x - 5, y + 300);
  await page.mouse.wheel(0, 300);
  await expect.poll(() => top(list)).toBeGreaterThan(0);
});

test('a pointer that turns around half-way turns the piece around, and it ends where the list stands', async ({ page }) => {
  const errors = await sessions(page);
  const { x, y } = await box(line(page));
  const thumb = piece(page);
  for (let turn = 0; turn < 3; turn++) {
    await page.mouse.move(x + 5, y + 200);
    await page.waitForTimeout(160);
    await page.mouse.move(x + 200, y + 200);
    await page.waitForTimeout(60);
  }
  await expect(thumb).not.toHaveClass(/is-away/, { timeout: 3000 });
  await expect(thumb).toHaveCSS('opacity', '0', { timeout: 3000 });
  expect(await thumb.evaluate((el) => new DOMMatrix(getComputedStyle(el).transform).m42)).toBeCloseTo(2, 0);
  expect(errors).toEqual([]);
});

test('the page, a wide box and a sheet each have the thumb, and it leaves nothing behind', async ({ page }) => {
  const errors = capturePageErrors(page);
  await installApiFixture(page, (request) => spacePagesAnswer(request));
  await page.setViewportSize({ width: 1000, height: 420 });
  await page.goto('/settings/account');
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await page.waitForLoadState('networkidle');
  const thumb = page.locator('.app-thumb.is-on');
  const width = await page.evaluate(() => document.documentElement.clientWidth);
  expect(width).toBe(1000);
  await page.mouse.move(500, 300);
  await page.mouse.wheel(0, 200);
  await expect(thumb).toHaveCount(1);
  const seen = await box(thumb.locator('i').last());
  expect(1000 - (seen.x + seen.width)).toBeCloseTo(2, 0);
  await expect(page.locator('.app-thumb')).toHaveCount(0, { timeout: 3000 });
  // A box anywhere in the page, here one with a border inside a positioned part that scrolls along.
  await page.evaluate(() => {
    const made = document.createElement('div');
    made.innerHTML = '<div id="wide" style="width:300px;overflow:auto;border:3px solid"><div style="width:900px;height:80px"></div></div>';
    document.querySelector('main')!.prepend(made);
    window.scrollTo(0, 0);
  });
  await expect(page.locator('.app-thumb')).toHaveCount(0, { timeout: 3000 });
  await page.locator('#wide').evaluate((el) => { el.scrollLeft = el.scrollWidth; });
  await expect(thumb).toHaveClass(/app-thumb-x/);
  const wide = await box(page.locator('#wide')), end = await box(thumb);
  expect(wide.x + wide.width - 3 - (end.x + end.width)).toBeCloseTo(2, 0);
  expect(wide.y + wide.height - 3 - (end.y + end.height)).toBeCloseTo(0, 0);
  await page.locator('#wide').evaluate((el) => el.remove());
  await expect(page.locator('.app-thumb')).toHaveCount(0, { timeout: 500 });
  // A sheet is above everything else in the page, so its thumb is drawn inside of it and stays at its edge.
  await page.evaluate(() => {
    const sheet = document.createElement('dialog');
    sheet.className = 'ds ds-sheet';
    sheet.innerHTML = '<div class="ds-sheet-body"><div style="height:900px">Text</div></div>';
    document.body.append(sheet);
    sheet.showModal();
  });
  const sheet = page.getByRole('dialog');
  await page.waitForTimeout(400);
  const edge = await box(sheet);
  await page.mouse.move(edge.x + 40, edge.y + 60);
  await page.mouse.wheel(0, 150);
  await expect(sheet.locator('.app-thumb.is-on')).toHaveCount(1);
  const inSheet = await box(sheet.locator('.app-thumb'));
  expect(inSheet.x + inSheet.width).toBeCloseTo(edge.x + edge.width - 1, 0);
  // Dragged, it takes the content along.
  await page.mouse.move(inSheet.x + inSheet.width - 4, inSheet.y + 5);
  await page.mouse.down();
  await page.mouse.move(inSheet.x + inSheet.width - 4, inSheet.y + 400, { steps: 3 });
  await page.mouse.up();
  expect(await sheet.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThan(2);
  expect(errors).toEqual([]);
});

test('without hover, and in high contrast, the system draws the bars; a wide touch screen keeps a quiet handle', async ({ browser, page }) => {
  await page.emulateMedia({ forcedColors: 'active' });
  await sessions(page);
  await expect(page.locator('html')).not.toHaveClass(/own-bars/);
  await page.locator('.app-pane-list').evaluate((el) => { el.scrollTop = 300; });
  await expect(piece(page)).toHaveCSS('opacity', '0');
  const context = await browser.newContext({ hasTouch: true, isMobile: true, viewport: { width: 1440, height: 800 }, baseURL: new URL(page.url()).origin });
  const touch = await context.newPage();
  await sessions(touch);
  await expect(touch.locator('html')).not.toHaveClass(/own-bars/);
  await expect(piece(touch)).toHaveClass(/is-quiet/);
  await expect(piece(touch)).toHaveCSS('opacity', '1');
  await context.close();
});
