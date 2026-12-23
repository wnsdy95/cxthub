import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture, openDetails } from './api-fixture';

const INSTALL = 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';
const INSTALL_WINDOWS = 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex';

/**
 * An owner with a public repository (nothing uploaded yet) and a private one, as the mock API answers them. They say
 * can_transfer_ownership so that the danger zone draws every section on a phone; the real server says it only for
 * organization repositories.
 */
async function ownerFixture(page: Page) {
  const user = { id: 'owner', username: 'alice', name: 'Alice', nickname: 'Alice', email: 'alice@example.test', locale: 'en' };
  const repositories = [
    { id: 'repo-main', owner_username: 'alice', owner_namespace_id: 'ns-alice', name: 'cxthub', slug: 'cxthub', visibility: 'public', public_role: 'viewer',
      owner_id: user.id, effective_role: 'owner', can_transfer_ownership: true, created_at: '2026-11-01T09:00:00Z' },
    { id: 'repo-private', owner_username: 'alice', owner_namespace_id: 'ns-alice', name: 'notes', slug: 'notes', visibility: 'private',
      owner_id: user.id, effective_role: 'owner', can_transfer_ownership: true, created_at: '2026-11-02T09:00:00Z' },
  ];
  const unexpected = await installApiFixture(page, ({ method, pathname, searchParams }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: user };
    if (pathname === '/api/v1/repositories') return { body: repositories };
    if (pathname === '/api/v1/repos') return { body: [{ id: `code-${searchParams.get('repository')}`, default_branch: 'main', remote_url: '',
      description: 'Sessions kept with the commits they made.', topics: ['context'] }] };
    if (/\/repositories\/[^/]+\/members$/.test(pathname)) return { body: [{ user_id: user.id, role: 'owner', user }] };
    if (/\/repositories\/[^/]+\/invites$/.test(pathname)) return { body: [] };
    const resource = pathname.match(/^\/api\/v1\/repos\/[^/]+\/(.+)$/)?.[1];
    if (resource && (resource.startsWith('settings/') || resource === 'secrets')) return { body: null };
    return undefined;
  });
  return unexpected;
}

/** The text of each line the element is drawn on. */
async function drawnLines(page: Page, selector: string, nth = 0): Promise<string[]> {
  return page.locator(selector).nth(nth).evaluate((element) => {
    const range = document.createRange();
    const lines: { top: number; text: string }[] = [];
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const text = node.nodeValue ?? '';
      for (let i = 0; i < text.length; i++) {
        range.setStart(node, i);
        range.setEnd(node, i + 1);
        const top = Math.round(range.getBoundingClientRect().top);
        const last = lines[lines.length - 1];
        if (last && Math.abs(last.top - top) < 3) last.text += text[i];
        else lines.push({ top, text: text[i] });
      }
    }
    return lines.map((line) => line.text);
  });
}

/** The page never scrolls sideways, and the element lies inside the screen with at least `margin` on each side. */
async function expectInside(page: Page, selector: string, margin: number) {
  const width = page.viewportSize()!.width;
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  const box = (await page.locator(selector).first().boundingBox())!;
  expect(box.x).toBeGreaterThanOrEqual(margin - 1);
  expect(box.x + box.width).toBeLessThanOrEqual(width - margin + 1);
  return box;
}

test('Copy says it copied, and where the browser refuses, selects the command and says how to copy it', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const errors = capturePageErrors(page);
  const unexpected = await ownerFixture(page);
  await page.goto('/alice/cxthub?tab=sessions');
  const install = page.locator('.anchor-setup .copy-command').first();
  await expect(install.locator('code')).toHaveText(INSTALL);
  await install.getByRole('button', { name: `Copy: ${INSTALL}` }).click();
  await expect(install.getByRole('button')).toHaveText('Copied ✓');
  await expect(install.getByRole('status')).toHaveText('Copied ✓');
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(INSTALL);
  await expect(install.getByRole('button')).toHaveText('Copy', { timeout: 4000 });

  // A browser that does not allow the clipboard (a server reached over plain http, a denied permission).
  await page.evaluate(() => { Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.reject(new Error('denied')) } }); });
  await install.getByRole('button').click();
  await expect(install.getByRole('status')).toHaveText('Selected — press Ctrl+C (⌘C on a Mac) to copy');
  expect(await page.evaluate(() => window.getSelection()?.toString())).toBe(INSTALL);
  // The setup address above the tab works the same way, and selects the whole address.
  await page.locator('.setup-address').getByRole('button').click();
  await expect(page.locator('.setup-address').getByRole('status')).toContainText('Selected');
  expect(await page.evaluate(() => window.getSelection()?.toString())).toBe('http://127.0.0.1:4174/alice/cxthub');
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

for (const width of [360, 375, 390]) {
  test(`at ${width}px the copy boxes and every repository dialog fit the screen with a margin`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    const errors = capturePageErrors(page);
    const unexpected = await ownerFixture(page);
    await page.goto('/alice/cxthub?tab=sessions');
    // Install (macOS and Linux, then Windows) and cxt setup.
    await expect(page.locator('.anchor-setup .copy-command')).toHaveCount(3);
    for (const [index, box] of (await page.locator('.anchor-setup .copy-command').all()).entries()) {
      const rect = (await box.boundingBox())!;
      expect(rect.x + rect.width).toBeLessThanOrEqual(width - 15);
      // The command wraps inside its box; the button stays in it.
      const button = (await box.getByRole('button').boundingBox())!;
      expect(button.x + button.width).toBeLessThanOrEqual(rect.x + rect.width);
      // Each line ends at a space, after a slash or after a dot of the host: never inside a name.
      const lines = await drawnLines(page, '.anchor-setup .copy-command code', index);
      for (const line of lines.slice(0, -1)) expect(line, JSON.stringify(lines)).toMatch(/[ /.]$/);
    }
    expect((await drawnLines(page, '.anchor-setup .copy-command code')).join('')).toBe(INSTALL);
    expect((await drawnLines(page, '.anchor-setup .copy-command code', 1)).join('')).toBe(INSTALL_WINDOWS);
    // The setup address stands in the side menu, which is a drawer here.
    const openMenu = () => page.getByRole('button', { name: 'Menu', exact: true }).click();
    await openMenu();
    // It slides in from the left edge.
    await expect.poll(async () => (await page.locator('.app-side').boundingBox())!.x).toBe(0);
    await expectInside(page, '.app-side-setup', 15);
    // The whole address is shown, its Copy button inside the box.
    const setup = page.locator('.app-side-setup');
    await expect(setup.locator('code')).toHaveText(/\/alice\/cxthub$/);
    const chip = (await setup.boundingBox())!, copy = (await setup.getByRole('button').boundingBox())!;
    expect(copy.x + copy.width).toBeLessThanOrEqual(chip.x + chip.width);
    await page.keyboard.press('Escape');
    await openDetails(page);
    for (const opener of ['Edit repository details', 'Upload team defaults', '.cxtsecrets settings']) {
      await page.getByRole('button', { name: opener, exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toBeVisible();
      // Full width with a 16px margin on each side, nothing cut off at the right.
      const box = await expectInside(page, 'dialog', 16);
      expect(box.width).toBeGreaterThanOrEqual(width - 2 * 16 - 1);
      expect(await dialog.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true);
      for (const button of await dialog.getByRole('button').all()) {
        const rect = (await button.boundingBox())!;
        expect(rect.x + rect.width, opener).toBeLessThanOrEqual(box.x + box.width);
      }
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
    }
    expect(errors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
}

for (const forced of [false, true]) {
  test(`the ring of the chosen theme can be seen on the bar and in the account menu${forced ? ', in high contrast too' : ''}`, async ({ page }) => {
    await ownerFixture(page);
    if (forced) await page.emulateMedia({ forcedColors: 'active' });
    const look = () => page.locator('.ds-theme label:has(:focus-visible)').evaluate((label) => {
      const { outlineColor, outlineStyle, outlineOffset, color, backgroundColor } = getComputedStyle(label);
      const probe = document.body.appendChild(document.createElement('i'));
      probe.style.color = 'CanvasText';
      const text = getComputedStyle(probe).color;
      probe.remove();
      return { ring: outlineColor, drawn: outlineStyle, offset: parseFloat(outlineOffset), icon: color, ground: backgroundColor, text };
    });
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto('/settings/account');
      if (width === 390) await page.getByRole('button', { name: /Profile menu$/ }).click();
      const theme = page.getByRole('group', { name: 'Theme' }).filter({ visible: true });
      await theme.getByRole('radio', { name: 'Auto' }).focus();
      for (const key of ['ArrowRight', 'ArrowRight', 'ArrowRight']) {
        await page.keyboard.press(key);
        const { ring, drawn, offset, icon, ground, text } = await look();
        expect(drawn).toBe('solid');
        expect(icon).not.toBe(ground);
        // Inside the filled one it has the icon's color and stands clear of the edge; around it, on the menu's paper, the
        // color of the filling, or in high contrast that of the text.
        expect(offset).toBe(width === 1440 ? -4 : 2);
        expect(ring).toBe(width === 1440 ? icon : forced ? text : ground);
      }
    }
  });
}

test('the visibility block names both choices, warns only when going public, and the danger zone sits apart', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 800 });
  const errors = capturePageErrors(page);
  const unexpected = await ownerFixture(page);
  await page.goto('/alice/notes?tab=settings');
  const visibility = page.getByRole('radiogroup', { name: 'Visibility' });
  await expect(visibility.getByRole('radio', { name: /^Private/ })).toBeChecked();
  await expect(visibility.getByRole('radio', { name: /^Public/ })).not.toBeChecked();
  await expect(page.getByText('Going public lets anyone', { exact: false })).toHaveCount(0);
  await expect(page.getByText('Default non-member role')).toHaveCount(0);
  await visibility.getByText('Public', { exact: true }).click();
  await expect(visibility.getByRole('radio', { name: /^Public/ })).toBeChecked();
  await expect(page.getByText('Going public lets anyone', { exact: false })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Default non-member role' })).toBeVisible();
  await expect(page.getByText('Unsaved changes')).toBeVisible();
  await visibility.getByText('Private', { exact: true }).click();
  await expect(page.getByText('Going public lets anyone', { exact: false })).toHaveCount(0);
  await expect(page.getByText('Unsaved changes')).toHaveCount(0);
  const danger = page.getByRole('region', { name: 'Danger zone' });
  for (const title of ['Archive (read-only)', 'Change URL (slug)', 'Request a repository transfer', 'Change the primary owner']) {
    await expect(danger.getByText(title, { exact: true }).first()).toBeVisible();
  }
  await danger.getByRole('button', { name: 'Change primary owner', exact: true }).click();
  // What to type to confirm the transfer is a label read whole above the field, not a placeholder a phone cuts.
  const confirm = danger.getByLabel('Type the repository name ("notes") to confirm');
  await expect(confirm).toBeVisible();
  await expect(confirm).not.toHaveAttribute('placeholder');
  const label = (await danger.getByText('Type the repository name ("notes") to confirm').boundingBox())!;
  expect(label.x + label.width).toBeLessThanOrEqual(375 - 15);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

for (const after of ['revoked', 'accepted'] as const) {
  test(`an invitation answered meanwhile (${after}): after a 409 the page reads it again and drops Accept and Decline`, async ({ page }) => {
    const errors = capturePageErrors(page);
    const user = { id: 'owner', username: 'alice', name: 'Alice', email: 'alice@example.test', locale: 'en' };
    let answered = false;
    let reads = 0;
    const unexpected = await installApiFixture(page, ({ method, pathname }) => {
      if (method === 'GET' && pathname === '/api/v1/me') return { body: user };
      if (method === 'GET' && pathname === '/api/v1/invitations/ci_x') {
        reads++;
        return { body: { id: 'ci_x', kind: 'organization', space_id: 'org-1', space_name: 'Acme', space_path: '/acme', role: 'member', email: user.email,
          status: answered ? after : 'pending', expires_at: '2026-12-30T00:00:00Z', created_at: '2026-11-29T09:00:00Z' } };
      }
      if (method === 'POST' && pathname === '/api/v1/invitations/ci_x/accept') {
        answered = true;
        return { status: 409, body: { error: { code: 'conflict', message: 'conflict' } } };
      }
      return undefined;
    });
    await page.goto('/invite/ci_x');
    await page.getByRole('button', { name: 'Accept invitation', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Accept invitation', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Decline', exact: true })).toHaveCount(0);
    expect(reads).toBe(2);
    if (after === 'revoked') {
      await expect(page.getByRole('alert')).toContainText('This invitation is no longer open: it was already answered, cancelled, or it has expired. Ask the person who invited you for a new link.');
      await expect(page.locator('main .ds-name')).toHaveText('Invitation to join the organization Acme as Member');
      await expect(page.locator('main .ds-b')).toHaveText('Cancelled');
    } else {
      await expect(page.getByRole('alert')).toHaveCount(0);
      await expect(page.getByRole('main').getByRole('status')).toContainText('Membership confirmed');
      await expect(page.locator('main .ds-name')).toHaveText('You joined the organization Acme as Member');
    }
    await expect(page.getByText('You’re invited to join', { exact: false })).toHaveCount(0);
    expect(errors).toEqual([]);
    expect(unexpected).toEqual([]);
  });
}
