import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors, installApiFixture } from './api-fixture';
import { expectNoAxeViolations } from './axe';

// The people, the commits and the times are invented. A commit is named by two characters here, repeated to 40.
const sha = (name: string) => name.repeat(20);
const at = (minute: number) => `2031-01-02T03:${String(minute).padStart(2, '0')}:00Z`;
const hash = `sha256:${'0'.repeat(64)}`;
const commit = (name: string, minute: number, author: string, subject: string, parents: string[], copies: string[] = []) => (
  { sha: sha(name), parents: parents.map(sha), author_name: author, authored_at: at(minute), committed_at: at(minute), subject, ...(copies.length ? { copies: copies.map(sha) } : {}) });
const pull = (number: number, title: string, state: string, head: string, commits: string[], more: Record<string, unknown> = {}) => (
  { number, title, state, head_ref: head, head_sha: sha(commits[commits.length - 1]), base_ref: 'main', commits: commits.map(sha), updated_at: at(58), ...more });

// Pull request 42 was rebased twice, from 00 to 10 to 20, and then squashed as 30. Pull request 43 was merged by rebase as
// e1 and e2. 46 is open, 41 was closed. A commit of the branch release was picked onto main.
const [CHECK, REJECT] = ['Check the signature of each webhook', 'Reject old signatures'];
const remote = {
  default_branch: 'main', synced_at: at(59), complete: true,
  branches: [{ name: 'main', sha: sha('50') }, { name: 'pool-size', sha: sha('f1') }, { name: 'release', sha: sha('c2') }, { name: 'webhooks-first', sha: sha('a2') }],
  pulls: [
    pull(46, 'Size the pool by load', 'open', 'pool-size', ['f1']), pull(43, 'Count deliveries', 'merged', 'count', ['d1', 'd2'], { merge_sha: sha('e2') }),
    pull(42, 'Accept signed webhooks', 'merged', 'webhooks', ['b5', 'b6'], { merge_sha: sha('30') }), pull(41, 'Send retries by cron', 'closed', 'cron', ['c5']),
  ],
  commits: [
    commit('f1', 52, 'jonas', 'Size the pool by load', ['50']), commit('50', 45, 'mina', 'Retry when the receiver is busy', ['e2'], ['c1']),
    commit('e2', 41, 'jonas', 'Count each delivery', ['e1'], ['d2']), commit('e1', 40, 'jonas', 'Log each delivery', ['30'], ['d1']),
    commit('30', 30, 'priya', 'Accept signed webhooks (#42)', ['20']),
    commit('b6', 23, 'priya', REJECT, ['b5'], ['b2', 'a2']), commit('b5', 22, 'priya', CHECK, ['20'], ['b1', 'a1']),
    commit('20', 20, 'jonas', 'Mask secrets in the delivery log', ['10']),
    commit('c2', 17, 'mina', 'Release 1.4', ['c1']), commit('c1', 16, 'mina', 'Retry when the receiver is busy', ['10'], ['50']), commit('c5', 15, 'mina', 'Send retries by cron', ['10']),
    commit('b2', 13, 'priya', REJECT, ['b1'], ['b6', 'a2']), commit('b1', 12, 'priya', CHECK, ['10'], ['b5', 'a1']),
    commit('10', 10, 'priya', 'Add a retry queue', ['00']),
    commit('d2', 7, 'jonas', 'Count each delivery', ['d1'], ['e2']), commit('d1', 6, 'jonas', 'Log each delivery', ['00'], ['e1']),
    commit('a2', 4, 'priya', REJECT, ['a1'], ['b2', 'b6']), commit('a1', 3, 'priya', CHECK, ['00'], ['b1', 'b5']),
    commit('00', 1, 'priya', 'Receive webhooks', []),
  ],
};
const report = (id: string, ...names: string[]) => ({
  provider: 'claude', session_id: id, sub: false, revision: 1, body_hash: hash, records: 4, commands: 2, segments: names.length, uploader: 'member', started_at: at(0), ended_at: at(5), content: false, updated_at: at(30),
  commits: names.map((name, index) => ({ sha: sha(name), segment_no: index + 1, rule: 'printed-number', subject: remote.commits.find(entry => entry.sha === sha(name))!.subject, created_at: at(20) })),
});
const sessions = [report('first', 'a1'), report('second', 'a2', 'b2'), report('third', 'd1'), report('fourth', 'b6', '20')];

async function repository(page: Page, answer: () => unknown = () => remote) {
  return installApiFixture(page, ({ method, pathname }) => {
    if (method !== 'GET') return undefined;
    if (pathname === '/api/v1/me') return { body: { id: 'member', username: 'alice', locale: 'en' } };
    if (pathname === '/api/v1/repositories') return { body: [{ id: 'repository', name: 'app', slug: 'app', owner_username: 'alice', visibility: 'private', effective_role: 'member' }] };
    if (pathname === '/api/v1/repositories/repository/members') return { body: [{ repository_id: 'repository', user_id: 'member', role: 'member' }] };
    if (pathname === '/api/v1/repos') return { body: [{ id: 'repo', default_branch: 'main', remote_url: 'https://example.test/alice/app' }] };
    const resource = decodeURIComponent(pathname).match(/^\/api\/v1\/repos\/repo\/(.+)$/)?.[1];
    if (!resource) return undefined;
    if (resource.startsWith('settings/') || resource === 'secrets') return { body: null };
    if (resource === 'anchored-sessions') return { body: sessions };
    if (resource === 'remote-git') return { body: answer() };
    if (['worktrees', 'anchored-notes', 'branch-lifetimes'].includes(resource) || /^anchored-commits\//.test(resource)) return { body: [] };
    return undefined;
  });
}
/** The sessions as `named` gives some of them their title; one session has a last part of its own. */
async function titled(page: Page, named: Record<string, string>) {
  await repository(page, () => ({ ...remote, commits: remote.commits.map((entry) => (entry.author_name === 'mina' ? entry : { ...entry, author_name: 'Claude' })) }));
  const list = sessions.map((entry) => (named[entry.session_id] ? { ...entry, title: { text: named[entry.session_id], by: 'person', at_ordinal: 0 } } : entry));
  await page.route('**/api/v1/repos/repo/anchored-sessions', (route) => route.fulfill({ json: list }));
  await page.route('**/api/v1/repos/repo/anchored-sessions/claude/*', (route) => {
    const entry = list.find((one) => one.session_id === new URL(route.request().url()).pathname.split('/').pop())!;
    const segments = entry.commits.map((made, index) => ({ first: `r${index}`, last: `r${index}`, first_ordinal: index, last_ordinal: index, commands: 1, closes_turn: false, commits: [made] }));
    return route.fulfill({ json: { repo_id: 'repo', provider: 'claude', session_id: entry.session_id, uploader: 'member', revision: 1, body_hash: hash, created_at: at(30), updated_at: at(30),
      body: { rule_version: 1, sub: false, ...('title' in entry ? { title: entry.title } : {}), scope: 'working-folder', records: segments.length, commands: 2, copied_records: 0, segments } } });
  });
}
const row = (page: Page, name: string) => page.locator('.anchor-commit-row', { has: page.locator(`[data-commit="${sha(name)}"]`) });
const fold = (page: Page, name: string) => page.locator(`summary[data-fold="${sha(name)}"]`);
/** The commits with a row, top to bottom, those of open folds in their place. */
const listed = (page: Page) => page.locator('.anchor-commit').evaluateAll((all) => all.map((each) => (each as HTMLElement).dataset.commit!.slice(0, 2)));
const ROWS = ['f1', '50', 'e2', 'e1', '30', 'b6', 'b5', '20', 'c2', 'c1', 'c5', '10', '00'];
/** The lanes of the rows that are always there: where each node stands and which colored lines the row draws. */
const drawn = (page: Page) => page.locator('.anchor-commit-list > li > .anchor-commit-row').evaluateAll((all) => all.map((each) => [
  each.querySelector('svg.anchor-lanes > g:last-child')!.innerHTML, ...[...each.querySelectorAll('svg.anchor-lanes > :is(line, path)')].map((line) => line.outerHTML)].join('')));

test('what a rebase left is one line under the new version, and a squash is a large dot with the number of commits', async ({ page }) => {
  const errors = capturePageErrors(page);
  const unexpected = await repository(page);
  await page.setViewportSize({ width: 1440, height: 1600 });
  await page.goto('/alice/app?tab=sessions');
  await expect(row(page, '00')).toBeVisible();
  expect(await listed(page)).toEqual(ROWS);
  await expect(page.getByRole('heading', { name: 'Commits 13 · 6 before a rebase' })).toBeVisible();

  // Pull request 42 was rebased twice: both versions are under its oldest commit, with the branch still at the first.
  await expect(fold(page, 'b5')).toHaveText(`${CHECK}: Branch before the rebase · 2 versions · 4 commits · 2 sessions · Branch webhooks-first`);
  // Pull request 43 was merged by rebase: its commits are under the older copy, and nothing is said to be cherry-picked.
  await expect(fold(page, 'e1')).toHaveText('Log each delivery: Branch before the rebase · 2 commits · 1 session');
  await expect(row(page, 'e2').locator('[data-merge="rebase"]')).toHaveText('Rebase-merged #43 · 2 commits');
  await expect(row(page, 'e1').locator('[data-part-of]')).toHaveText('part of #43');
  await expect(row(page, 'e1').locator('.anchor-commit-held')).toHaveText('1 session before the rebase');
  await expect(page.locator('summary[data-fold]')).toHaveCount(2);
  await expect(page.locator('summary[data-fold] a')).toHaveCount(0);
  // Under the pointer the words are underlined, each part of the line for itself.
  await fold(page, 'e1').hover();
  await expect(fold(page, 'e1').getByText('2 commits')).toHaveCSS('text-decoration-line', 'underline');
  await page.mouse.move(0, 0);

  // The squash: one line with an arrowhead, two commits in the dot, and the sessions of every version.
  await expect(row(page, '30').locator('g[data-node="squash"] text')).toHaveText('2');
  await expect(row(page, '30').locator('path[data-merged]')).toHaveCount(1);
  await expect(row(page, '30').locator('.ds-cg-arrow')).toBeVisible();
  await expect(row(page, '30').locator('[data-through="42"]')).toHaveText('3 sessions via #42');
  await expect(row(page, 'b6').locator('[data-part-of]')).toHaveText('part of #42');
  // The nodes of a pull request that is open and of one that was closed, and a cherry-pick from a branch that is still there.
  await expect(row(page, 'f1').locator('g[data-node="open"]')).toHaveCount(1);
  await expect(row(page, 'c5').locator('g[data-node="closed"]')).toHaveCount(1);
  await expect(row(page, '50').locator('[data-relation="picked-from"]')).toHaveText('Cherry-picked from c1c1c1c1c1');
  // The way there is a line of round dots, which nothing of a rebase is.
  await expect(row(page, '50').locator('path[data-joined]')).toHaveCSS('stroke-dasharray', '0px, 5px');
  await expect(row(page, '50').locator('path[data-joined]')).toHaveCSS('stroke-linecap', 'round');

  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
    await expectNoAxeViolations(page, `the graph, its folds closed, ${theme}`);
  }
  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
});

test('an open fold shows the old commits, joined down to the commit they started from, and moves no other line', async ({ page }) => {
  const errors = capturePageErrors(page);
  await repository(page);
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto('/alice/app?tab=sessions');
  await expect(fold(page, 'b5')).toBeVisible();
  const before = await drawn(page);
  await fold(page, 'b5').click();
  await expect(row(page, 'a1')).toBeVisible();
  expect(await listed(page)).toEqual([...ROWS.slice(0, 7), 'b2', 'b1', 'a2', 'a1', ...ROWS.slice(7)]);
  const versions = page.locator('.anchor-old-branch section');
  await expect(versions.locator('.anchor-old-start')).toHaveText(['Version 2 · started from 1010101010', 'Version 1 · started from 0000000000']);
  await expect(row(page, 'b2').locator('[data-relation]')).toHaveText('Rebased as b6b6b6b6b6');
  await expect(row(page, 'a1').locator('[data-relation]')).toHaveText('Rebased as b5b5b5b5b5');
  await expect(row(page, 'a2').locator('.ds-cg-branch')).toHaveText('Branch webhooks-first, ');
  // The oldest version's line goes on down, past the rows between, to the commit it started from.
  for (const name of ['20', 'c2', 'c1', 'c5', '10']) await expect(row(page, name).locator('[data-old-line="passes"]')).toHaveCount(1);
  await expect(row(page, '00').locator('[data-old-line="ends"]')).toHaveCount(1);
  expect(await drawn(page)).toEqual(before);

  await fold(page, 'e1').click();
  await expect(row(page, 'd1')).toBeVisible();
  await expect(row(page, '00').locator('[data-old-line="ends"]')).toHaveCount(2);
  await expect(row(page, '30').locator('[data-old-line="passes"]')).toHaveCount(1);
  expect(await drawn(page)).toEqual(before);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
    await expectNoAxeViolations(page, `the graph, its folds open, ${theme}`);
  }

  await versions.getByRole('link', { name: '0000000000' }).last().click();
  await expect(page.locator('.anchor-commit-title')).toHaveText('Receive webhooks');
  await fold(page, 'b5').click();
  await expect(row(page, 'a1')).toHaveCount(0);
  await expect(row(page, 'd1')).toBeVisible();
  expect(errors).toEqual([]);
});

test('a fold moves no text while it is closed, and its commits are in line with the rows beside its line', async ({ page }) => {
  await repository(page);
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto('/alice/app?tab=sessions');
  await expect(fold(page, 'b5')).toBeVisible();
  const left = async (name: string) => (await row(page, name).locator('.anchor-commit-subject').boundingBox())!.x;
  // b6 and b5 stand on the same lanes, and only b5 has a fold under it.
  const start = await left('b6');
  expect(await left('b5')).toBe(start);
  expect((await fold(page, 'b5').locator('.anchor-old-says').boundingBox())!.x).toBeGreaterThan(start);
  await fold(page, 'b5').click();
  await expect(row(page, 'a1')).toBeVisible();
  expect(await left('b5')).toBe(start);
  for (const name of ['b2', 'b1', 'a2', 'a1']) expect(await left(name), name).toBe(await left('20'));
  // Every commit in the fold stands back, whether it has a copy or not.
  await expect(row(page, 'a1').locator('.anchor-commit-subject')).toHaveCSS('font-weight', '400');
});

test('opening an old commit opens its fold, which stays open until the reader closes it', async ({ page }) => {
  const errors = capturePageErrors(page);
  await repository(page);
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto(`/alice/app?tab=sessions&commit=${sha('b2')}`);
  await expect(row(page, 'b2')).toHaveClass(/\bon\b/);
  await expect(fold(page, 'b5')).not.toHaveClass(/\bon\b/);
  await expect(row(page, 'd1')).toHaveCount(0);
  // The way to the new version, whose page names the old one.
  await row(page, 'b2').locator('[data-relation] a').click();
  await expect(row(page, 'b6')).toHaveClass(/\bon\b/);
  await expect(row(page, 'b2')).toBeVisible();
  await expect(page.locator('[data-earlier-commits]')).toBeVisible();
  await fold(page, 'b5').click();
  await expect(row(page, 'b2')).toHaveCount(0);
  await row(page, '20').locator('a').first().click();
  await expect(page.locator('.anchor-commit-title')).toHaveText('Mask secrets in the delivery log');
  await expect(row(page, 'b2')).toHaveCount(0);
  await page.goBack();
  await page.locator('[data-earlier-commits] a').first().click();
  await expect(page.locator('.anchor-old-branch[open]')).toHaveCount(1);
  expect(errors).toEqual([]);
});

test('a branch or a pull request picked in the menu marks the fold that holds a commit of it', async ({ page }) => {
  await repository(page);
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto('/alice/app?tab=sessions&pull=43');
  await expect(page.locator('[data-view="pull"], .anchor-commit-list').first()).toBeVisible();
  await expect(fold(page, 'e1')).toHaveClass(/\bin\b/);
  await expect(fold(page, 'b5')).not.toHaveClass(/\bin\b/);
  // Not by the color alone: the line says what it holds.
  await expect(fold(page, 'e1')).toHaveText('Log each delivery: Branch before the rebase · 2 commits · 1 session · Pull request #43');
  await expect(fold(page, 'e1').locator('b')).toHaveText('Pull request #43');
  await fold(page, 'e1').click();
  await expect(row(page, 'd1')).toHaveClass(/\bin\b/);
  // A branch that was left at an old commit is in the line already: its name is bold there and not said twice.
  await page.goto('/alice/app?tab=sessions&branch=webhooks-first');
  await expect(fold(page, 'b5')).toHaveClass(/\bin\b/);
  await expect(fold(page, 'b5')).toHaveText(`${CHECK}: Branch before the rebase · 2 versions · 4 commits · 2 sessions · Branch webhooks-first`);
  await expect(fold(page, 'b5').locator('b')).toHaveText('webhooks-first');
});

test('on a phone an old commit opens its page, and going back finds the fold open', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await repository(page);
  await page.goto('/alice/app?tab=sessions');
  await fold(page, 'b5').click();
  await row(page, 'a1').locator('a').first().click();
  await expect(page.locator('.anchor-commit-title')).toHaveText(CHECK);
  await page.goBack();
  await expect(row(page, 'a1')).toBeInViewport();
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
  }
  expect(errors).toEqual([]);
});

test('a push the server is still reading unfolds nothing', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 2400 });
  let answer: unknown = remote;
  await repository(page, () => answer);
  await page.goto('/alice/app?tab=sessions');
  await fold(page, 'e1').click();
  await expect(row(page, 'd1')).toBeVisible();
  // Something was pushed onto main: its name is at a commit that is not listed yet.
  answer = { ...remote, complete: false, synced_at: at(59), branches: [{ name: 'main', sha: sha('99') }, ...remote.branches.slice(1)] };
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(row(page, '50').locator('.ds-cg-branch')).toHaveCount(0);
  expect(await listed(page)).toEqual([...ROWS.slice(0, 4), 'd2', 'd1', ...ROWS.slice(4)]);
  // Then the commit comes in on top.
  answer = { ...remote, branches: [{ name: 'main', sha: sha('99') }, ...remote.branches.slice(1)], commits: [commit('99', 57, 'mina', 'Log retries', ['50']), ...remote.commits] };
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(row(page, '99')).toBeVisible();
  expect((await listed(page)).filter((name) => name !== '99')).toEqual([...ROWS.slice(0, 4), 'd2', 'd1', ...ROWS.slice(4)]);
});

// Before pull request 42 was rebased for the second time: b2 is the newest commit of its branch.
const later = ['b5', 'b6', '30', 'e1', 'e2', '50', 'f1'];
const earlier = { ...remote, branches: [{ name: 'main', sha: sha('20') }, { name: 'webhooks', sha: sha('b2') }], pulls: [], commits: remote.commits.filter((each) => !later.some((name) => each.sha === sha(name))) };

test('the commit that is open is seen in the list when a rebase puts it in a fold', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 2400 });
  let answer: unknown = earlier;
  await repository(page, () => answer);
  await page.goto('/alice/app?tab=sessions');
  await row(page, 'b2').locator('a').first().click();
  await expect(row(page, 'b2')).toHaveClass(/\bon\b/);
  answer = remote;
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(row(page, 'b6')).toBeVisible();
  await expect(fold(page, 'b5')).toBeVisible();
  await expect(row(page, 'b2')).toHaveClass(/\bon\b/);
  await expect(row(page, 'd1')).toHaveCount(0);
});

test('the focus stays with the commits it was on when their fold moves', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 2400 });
  // a1 and a2 are under b1 first, and under b5 after the second rebase.
  let answer: unknown = earlier;
  await repository(page, () => answer);
  await page.goto('/alice/app?tab=sessions');
  await fold(page, 'b1').focus();
  await expect(fold(page, 'b1')).toBeFocused();
  answer = remote;
  // Asked for without the pointer or a key, as when the page itself hears of a push: the focus is still on the fold.
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  await expect(fold(page, 'b5')).toBeFocused();
  await expect(fold(page, 'b1')).toHaveCount(0);
});

/** Commits on main above 20, the newest first. */
const work = (index: number) => `${String.fromCharCode(103 + Math.floor(index / 10))}${index % 10}`;
const onMain = (count: number) => Array.from({ length: count }, (_, index) => ({ ...commit(work(index), 20, 'mina', `Work ${index}`, [index ? work(index - 1) : '20']), committed_at: new Date(Date.parse(at(20)) + (index + 1) * 10_000).toISOString() })).reverse();

test('an old commit the reader has open stays where it is on the screen when its fold moves', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 700 });
  // Main has 30 commits above the one the branch stood on; the branch is rebased onto the newest of them.
  const top = work(29), commits = [...onMain(30), ...earlier.commits];
  let answer: unknown = { ...earlier, branches: [{ name: 'main', sha: sha(top) }, { name: 'webhooks', sha: sha('b2') }], commits };
  await repository(page, () => answer);
  await page.goto(`/alice/app?tab=sessions&commit=${sha('a1')}`);
  const old = row(page, 'a1').locator('a').first();
  await old.focus();
  await expect(old).toBeInViewport();
  const place = (await old.boundingBox())!.y;
  answer = { ...earlier, branches: [{ name: 'main', sha: sha(top) }, { name: 'webhooks', sha: sha('b6') }],
    commits: [commit('b6', 53, 'priya', REJECT, ['b5'], ['b2', 'a2']), commit('b5', 52, 'priya', CHECK, [top], ['b1', 'a1']), ...commits] };
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  await expect(fold(page, 'b5')).toBeAttached();
  await expect(fold(page, 'b1')).toHaveCount(0);
  await expect(old).toBeFocused();
  await expect(old).toBeInViewport();
  expect(Math.abs((await old.boundingBox())!.y - place)).toBeLessThan(200);
  // The focus on a link beside an old commit is not lost either.
  const link = row(page, 'b2').locator('[data-relation] a');
  await link.focus();
  answer = { ...(answer as typeof earlier), synced_at: at(59), commits: [commit('9a', 55, 'mina', 'Build on the first version', ['b2']), ...(answer as typeof earlier).commits], branches: [...(answer as typeof earlier).branches, { name: 'other', sha: sha('9a') }] };
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  await expect(row(page, '9a')).toBeAttached();
  await expect(row(page, 'b2').locator('a:focus')).toHaveCount(1);
});

/** A branch of 14 commits, more than a window of 500 px shows, and the heads with it. */
const STEPS = Array.from({ length: 14 }, (_, index) => index.toString(16));
const branch = (kind: string, minute: number, on: string, other?: string) => STEPS.map((each, index) => (
  { ...commit(`${kind}${each}`, minute, 'priya', `Step ${index}`, [index ? `${kind}${STEPS[index - 1]}` : on], other ? [`${other}${each}`] : []), committed_at: new Date(Date.parse(at(minute)) + index * 1000).toISOString() })).reverse();
const heads = (tip: string) => [{ name: 'main', sha: sha(work(29)) }, { name: 'steps', sha: sha(tip) }];

test('a force-push of the branch that fills the window shows the new version in its place', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 500 });
  // Its first commit is reworded, so that every commit of it is a new one.
  let answer: unknown = { ...remote, pulls: [], branches: heads('yd'), commits: [...branch('y', 40, work(29)), ...onMain(30)] };
  await repository(page, () => answer);
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({ json: [] }));
  await page.goto('/alice/app?tab=sessions');
  await expect(row(page, 'y9')).toBeAttached();
  await row(page, 'y9').evaluate((each) => each.scrollIntoView({ block: 'center' }));
  await expect(row(page, 'yd')).not.toBeInViewport();
  answer = { ...remote, pulls: [], branches: heads('zd'), commits: [...branch('z', 45, work(29), 'y'), ...branch('y', 40, work(29), 'z'), ...onMain(30)] };
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  await expect(fold(page, 'z0')).toBeAttached();
  await expect(row(page, 'z9')).toBeInViewport();
});

test('the list stays where it was when all that was seen goes into a closed fold', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 500 });
  // The branch is rebased onto the newest commit of main.
  const top = work(29), base = commit('20', 19, 'jonas', 'Mask secrets in the delivery log', []);
  let answer: unknown = { ...remote, pulls: [], branches: heads('yd'), commits: [...onMain(30), ...branch('y', 20, '20'), base] };
  await repository(page, () => answer);
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({ json: [] }));
  await page.goto('/alice/app?tab=sessions');
  await expect(row(page, 'y7')).toBeAttached();
  await row(page, 'y7').evaluate((each) => each.scrollIntoView({ block: 'center' }));
  await expect(row(page, 'y7')).toBeInViewport();
  answer = { ...remote, pulls: [], branches: heads('zd'), commits: [...branch('z', 40, top, 'y'), ...onMain(30), ...branch('y', 20, '20', 'z'), base] };
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  await expect(fold(page, 'z0')).toBeAttached();
  await expect(row(page, 'y7')).toHaveCount(0);
  await expect(row(page, '20')).toBeInViewport();
});

test('the open commit of a fold is still in the list when somebody goes on with the old version', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  // More than one hundred commits stand between the new version and the old one: the list ends above the old one's place.
  const top = work(149), both = (tip: string) => [{ name: 'main', sha: sha(top) }, { name: 'webhooks', sha: sha(tip) }];
  const commits = [commit('b6', 53, 'priya', REJECT, ['b5'], ['b2']), commit('b5', 52, 'priya', CHECK, [top], ['b1']), ...onMain(150),
    ...earlier.commits.filter((each) => ![sha('a1'), sha('a2')].includes(each.sha))];
  let answer: unknown = { ...earlier, branches: both('b6'), commits };
  await repository(page, () => answer);
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({ json: [] }));
  await page.goto('/alice/app?tab=sessions');
  await fold(page, 'b5').click();
  await row(page, 'b1').locator('a').first().click();
  await expect(row(page, 'b1')).toHaveClass(/\bon\b/);
  // A teammate who still had the old version merges both and pushes that: nothing is folded any more.
  answer = { ...earlier, branches: both('9b'), commits: [commit('9b', 55, 'jonas', 'Merge the branch', ['b2', 'b6']), ...commits] };
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  await expect(row(page, '9b')).toBeAttached();
  await expect(fold(page, 'b5')).toHaveCount(0);
  await expect(row(page, 'b1')).toHaveClass(/\bon\b/);
  await expect(row(page, 'b1').locator('a').first()).toBeFocused();
});

test('one press on "Show older commits" reads one page, also when a session names a commit further down', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 2400 });
  // 150 commits in five pages. A session made the first of them, so that one is in the list from the start.
  const all = onMain(150).map((each, index, { length }) => (index === length - 1 ? { ...each, parents: [] } : each));
  const pages = Object.fromEntries(Array.from({ length: 5 }, (_, index) => [index ? String(index) : '', { ...remote, pulls: [], branches: [{ name: 'main', sha: sha(work(149)) }], commits: all.slice(index * 30, index * 30 + 30), ...(index < 4 ? { next: String(index + 1) } : {}) }]));
  const asked: string[] = [];
  await repository(page);
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({ json: [
    { ...report('fourth', '20'), commits: [{ sha: sha(work(0)), segment_no: 1, rule: 'printed-number', subject: 'Work 0', created_at: at(20) }] }] }));
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/remote-git'), async (route) => {
    const before = new URL(route.request().url()).searchParams.get('before') ?? '';
    asked.push(before);
    await route.fulfill({ json: pages[before] });
  });
  await page.goto('/alice/app?tab=sessions');
  await expect(row(page, work(149))).toBeVisible();
  await expect(row(page, work(0))).toBeAttached();
  await page.getByRole('button', { name: 'Show older commits' }).click();
  await expect(row(page, work(90))).toBeAttached();
  // The first one that came takes the focus, though the commit of the session still stands under it.
  await expect(row(page, work(119)).locator('a').first()).toBeFocused();
  await expect(page.getByRole('button', { name: 'Show older commits' })).toBeEnabled();
  expect(new Set(asked)).toEqual(new Set(['', '1']));
  await expect(row(page, work(89))).toHaveCount(0);
});

test('older commits come in although something is pushed meanwhile, and take the focus', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 2400 });
  // The second page begins with old commits, which get no row.
  const cut = remote.commits.findIndex((each) => each.sha === sha('b2'));
  const pages: Record<string, { branches: unknown[]; commits: unknown[]; next?: string }> = { '': { ...remote, branches: remote.branches.slice(0, 3), commits: remote.commits.slice(0, cut), next: 'older' }, older: { ...remote, commits: remote.commits.slice(cut) } };
  const asked: string[] = [];
  let release = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  await repository(page);
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({ json: [] }));
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/remote-git'), async (route) => {
    const before = new URL(route.request().url()).searchParams.get('before') ?? '';
    asked.push(before);
    if (before === 'older' && asked.filter((each) => each === 'older').length === 1) await held;
    await route.fulfill({ json: pages[before] }).catch(() => {});
  });
  await page.goto('/alice/app?tab=sessions');
  await expect(row(page, 'c5')).toBeVisible();
  await expect(row(page, '10')).toHaveCount(0);
  await page.getByRole('button', { name: 'Show older commits' }).click();
  await expect.poll(() => asked.includes('older')).toBe(true);
  // A push is told while they come: the list is read from the top again, with a new row, and the press is not forgotten.
  pages[''] = { ...pages[''], branches: [{ name: 'main', sha: sha('99') }, ...pages[''].branches.slice(1)], commits: [commit('99', 57, 'mina', 'Log retries', ['50']), ...pages[''].commits] };
  await page.getByRole('button', { name: 'Refresh' }).dispatchEvent('click');
  release();
  await expect(row(page, '10')).toBeVisible();
  expect(await listed(page)).toEqual(['99', ...ROWS]);
  await expect(row(page, '10').locator('a').first()).toBeFocused();
});

test('a long fold can be closed from its end, and the focus goes to its line', async ({ page }) => {
  const errors = capturePageErrors(page);
  await page.setViewportSize({ width: 1440, height: 700 });
  const base = commit('20', 19, 'jonas', 'Mask secrets in the delivery log', []);
  await repository(page, () => ({ ...remote, pulls: [], branches: [{ name: 'main', sha: sha(work(2)) }, { name: 'steps', sha: sha('zd') }],
    commits: [...branch('z', 40, work(2), 'y'), ...onMain(3), ...branch('y', 20, '20', 'z'), base] }));
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({ json: [] }));
  await page.goto('/alice/app?tab=sessions');
  await fold(page, 'z0').click();
  await expect(row(page, 'y0')).toBeAttached();
  const line = page.locator('.anchor-old-end');
  // The line of the old branch goes on beside it, down to the commit the branch started from.
  await expect(line.locator('.ds-cg-old')).toHaveCount(1);
  const hide = line.getByRole('button', { name: 'Hide these 14 commits' });
  await hide.focus();
  await expect(fold(page, 'z0')).not.toBeInViewport();
  await page.keyboard.press('Enter');
  await expect(row(page, 'y0')).toHaveCount(0);
  await expect(line).toHaveCount(0);
  await expect(fold(page, 'z0')).toBeFocused();
  // It is seen, and not under the head of the list, which stays at the top.
  await expect(fold(page, 'z0')).toBeInViewport({ ratio: 1 });
  const head = (await page.locator('.anchor-commits-head').boundingBox())!;
  expect((await fold(page, 'z0').boundingBox())!.y).toBeGreaterThanOrEqual(head.y + head.height);
  await page.keyboard.press('Enter');
  await expect(row(page, 'y0')).toBeAttached();
  // In a tall window the line can be inside the list and yet behind its head: nothing is scrolled for that by itself.
  await page.setViewportSize({ width: 1440, height: 1700 });
  await page.locator('.app-pane-list').evaluate((list, name) => { list.scrollTop += document.querySelector(`summary[data-fold="${name}"]`)!.getBoundingClientRect().top - list.getBoundingClientRect().top - 8; }, sha('z0'));
  await expect(hide).toBeInViewport();
  await hide.click();
  await expect(row(page, 'y0')).toHaveCount(0);
  await expect(fold(page, 'z0')).toBeFocused();
  expect((await fold(page, 'z0').boundingBox())!.y).toBeGreaterThanOrEqual(head.y + head.height);
  expect(errors).toEqual([]);
});

test('a fold says why it is marked, and a short one has nothing at its end', async ({ page }) => {
  await repository(page);
  await page.setViewportSize({ width: 1440, height: 2400 });
  // One segment ends at a commit and at the copy a rebase left of the same work.
  const both = { ...report('both', 'b6', 'b2'), segments: 1 };
  await page.route((url) => decodeURIComponent(url.pathname).endsWith('/repos/repo/anchored-sessions'), (route) => route.fulfill({
    json: [{ ...both, commits: both.commits.map((each) => ({ ...each, segment_no: 1 })) }] }));
  await page.goto(`/alice/app?tab=sessions&commit=${sha('b6')}`);
  await expect(fold(page, 'b5')).toBeVisible();
  await page.locator('[data-segment]').first().hover();
  await expect(row(page, 'b6')).toHaveClass(/\bhl\b/);
  // The open commit keeps its own ring.
  await expect(row(page, 'b6').locator('.ds-cg-ring')).toHaveCSS('stroke-width', '2px');
  await expect(fold(page, 'b5')).toHaveClass('hl');
  await expect(fold(page, 'b5')).toHaveText(`${CHECK}: Branch before the rebase · 2 versions · 4 commits · 1 session · Branch webhooks-first · same segment`);
  await expect(fold(page, 'e1')).not.toHaveClass(/./);
  await expect(page.locator('.anchor-old-branch[open]')).toHaveCount(0);
  await page.mouse.move(0, 0);
  await expect(fold(page, 'b5')).not.toHaveText(/same segment/);
  await fold(page, 'b5').click();
  await expect(row(page, 'a1')).toBeVisible();
  await expect(page.locator('.anchor-old-end')).toHaveCount(0);
});

test('the frame of the focus goes around the whole row, and high contrast shows the open commit', async ({ page }) => {
  await repository(page);
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto(`/alice/app?tab=sessions&commit=${sha('b2')}`);
  await expect(row(page, 'b2')).toHaveClass(/\bon\b/);
  await expect(row(page, 'b2')).toHaveCSS('outline-style', 'none');
  await row(page, 'b1').locator('a').first().focus();
  await expect(row(page, 'b1')).toHaveCSS('outline-style', 'solid');
  // The link to the newer version is in the same frame until it has the focus itself.
  await row(page, 'b1').locator('[data-relation] a').focus();
  await expect(row(page, 'b1')).toHaveCSS('outline-style', 'none');
  await page.emulateMedia({ forcedColors: 'active' });
  await expect(row(page, 'b2')).toHaveCSS('outline-style', 'solid');
  await expect(row(page, 'b1')).toHaveCSS('outline-style', 'none');
  // The focus on the commit that is open is more than another color of the same frame.
  const frame = () => row(page, 'b2').evaluate((each) => parseFloat(getComputedStyle(each).outlineWidth));
  const thin = await frame();
  await row(page, 'b2').locator('a').first().focus();
  expect(await frame()).toBeGreaterThan(thin);
  // The number is not lost in its dot, though every ground is alike.
  const colors = await row(page, '30').locator('g[data-node="squash"]').evaluate((node) => [...node.querySelectorAll('.ds-cg-sum, .ds-cg-count')].map((each) => getComputedStyle(each).fill));
  expect(colors).toHaveLength(2);
  expect(colors[0]).not.toBe(colors[1]);
});

test.describe('in Korean', () => {
  test.use({ locale: 'ko-KR' });
  test('the fold says the same', async ({ page }) => {
    await repository(page);
    await page.setViewportSize({ width: 1440, height: 2400 });
    await page.goto('/alice/app?tab=sessions');
    await expect(fold(page, 'e1')).toContainText('\uB9AC\uBCA0\uC774\uC2A4 \uC804 \uBE0C\uB79C\uCE58 · \uCEE4\uBC0B 2\uAC1C · \uC138\uC158 1\uAC1C');
    await fold(page, 'b5').click();
    await expect(page.locator('.anchor-old-start').first()).toHaveText('\uBC84\uC804 2 · \uC2DC\uC791\uD55C \uCEE4\uBC0B 1010101010');
    await expect(row(page, 'b6').locator('[data-part-of]')).toHaveText('#42\uC758 \uC77C\uBD80');
  });
});

test('a commit a tool made under its own name goes by the session that made it, in the list and on its page', async ({ page }) => {
  const errors = capturePageErrors(page);
  // Every commit but one of mina's was made by the tool itself, which commits as "Claude".
  const byTool = { ...remote, commits: remote.commits.map((entry) => (entry.author_name === 'mina' ? entry : { ...entry, author_name: 'Claude' })) };
  await repository(page, () => byTool);
  let answer = () => {};
  const held = new Promise<void>((resolve) => { answer = resolve; });
  await page.route('**/api/v1/repos/repo/anchored-sessions', async (route) => { await held; await route.fallback(); });
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto('/alice/app?tab=sessions');
  const maker = (name: string) => row(page, name).locator('.anchor-commit-meta > :first-child');
  // Until the sessions are read, the tool's name is not shown only to be replaced.
  await expect(maker('50')).toContainText('mina · ');
  await expect(maker('20').locator('.ds-sk')).toHaveCount(1);
  answer();
  await expect(maker('b6')).toContainText('Session Mask secrets in the delivery log · ');
  // At the commit that names the session, its short identifier says which session it is.
  await expect(maker('20')).toContainText('Session fourth · ');
  // A squash says at its right how many sessions its pull request had, and does not say it twice.
  await expect(maker('30')).toHaveText(/^[0-9: -]+$/);
  await expect(row(page, '30').locator('.anchor-through')).toContainText('3 sessions');
  // The last commit of a rebased pull request was not made by the sessions of the others.
  await expect(maker('e2')).toContainText('Claude · ');
  await expect(maker('b5')).toContainText('Session first · ');
  // A person stays, and so does the tool's name where no session is known.
  await expect(maker('50')).toContainText('mina · ');
  await expect(maker('10')).toContainText('Claude · ');
  // The name is cut before the time is, also in a narrow list.
  for (const width of [1440, 1100, 1024, 900, 375]) {
    await page.setViewportSize({ width, height: 2400 });
    expect((await maker('b6').locator('> :first-child').boundingBox())!.width, `the name at ${width}`).toBeGreaterThan(70);
    const cut = await maker('b6').evaluate((el) => { const box = el.getBoundingClientRect(), time = el.querySelector('time')!.getBoundingClientRect(); return { inside: time.right <= box.right + 0.5, lines: el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight) }; });
    expect(cut.inside, `${width}`).toBe(true);
    expect(cut.lines, `${width}`).toBeLessThan(1.5);
  }
  await page.setViewportSize({ width: 1440, height: 2400 });
  await row(page, 'b6').locator('a').first().click();
  const head = page.locator('.anchor-commit-pane > header');
  await expect(head.locator('.anchor-commit-title')).toHaveText(REJECT);
  await expect(head.getByRole('link', { name: 'Session Mask secrets in the delivery log' })).toHaveAttribute('href', '/alice/app?tab=sessions&session=claude%3Afourth');
  await expect(head).not.toContainText('Claude');
  await row(page, '30').locator('a').first().click();
  await expect(head.locator('.anchor-meta-row')).toContainText('3 sessions · ');
  await row(page, '10').locator('a').first().click();
  await expect(head.locator('.anchor-meta-row')).toContainText('Claude · ');
  await expectNoAxeViolations(page, 'a commit made by the tool itself');
  expect(errors).toEqual([]);
});

test('where the sessions could not be read, the tool\'s name stays while they are read again', async ({ page }) => {
  await repository(page, () => ({ ...remote, commits: remote.commits.map((entry) => ({ ...entry, author_name: 'Claude' })) }));
  let answer = () => {}, asked = 0;
  const held = new Promise<void>((resolve) => { answer = resolve; });
  await page.route('**/api/v1/repos/repo/anchored-sessions', async (route) => { if (++asked > 1) await held; await route.fulfill({ status: 500, json: { error: 'no answer' } }); });
  await page.goto('/alice/app?tab=sessions');
  const maker = row(page, '10').locator('.anchor-commit-meta > :first-child');
  await expect(maker).toContainText('Claude · ');
  await page.getByRole('button', { name: 'Refresh', exact: true }).click();
  await expect.poll(() => asked).toBeGreaterThan(1);
  await expect(maker.locator('.ds-sk')).toHaveCount(0);
  await expect(maker).toContainText('Claude · ');
  answer();
});

test('a session goes by its title in the tool wherever it is named, and its newest commit stands on a second line', async ({ page }) => {
  const errors = capturePageErrors(page);
  await titled(page, { fourth: 'Main work session', first: 'Main work session' });
  await page.setViewportSize({ width: 1440, height: 2400 });
  await page.goto('/alice/app?tab=sessions');
  const maker = (name: string) => row(page, name).locator('.anchor-commit-meta > :first-child');
  // Also at the commit the session was named after until now.
  await expect(maker('b6')).toContainText('Session Main work session · ');
  await expect(maker('20')).toContainText('Session Main work session · ');
  await expect(maker('b5')).toContainText('Session Main work session · ');
  await row(page, '20').locator('a').first().click();
  const pane = page.locator('.anchor-commit-pane');
  await expect(pane.locator('> header').getByRole('link', { name: 'Session Main work session' })).toHaveAttribute('href', '/alice/app?tab=sessions&session=claude%3Afourth');
  await expect(pane.locator('.ds-segsw-name')).toHaveText('Main work session');

  // Two sessions of one title are told apart by their identifier and their newest commit.
  await page.goto('/alice/app?tab=sessions&show=all');
  const cards = page.locator('.anchor-card', { has: page.getByRole('link', { name: 'Main work session', exact: true }) });
  await expect(cards).toHaveCount(2);
  await expect(cards.locator('.anchor-session-id')).toHaveText(['fourth', 'first'].sort());
  const fourth = cards.filter({ has: page.locator('.anchor-session-id', { hasText: 'fourth' }) });
  await expect(fourth.locator('.anchor-session-about')).toHaveText('Newest commit: Mask secrets in the delivery log');
  // A session without a title is named as before, and says nothing twice.
  const untitled = page.locator('.anchor-card', { has: page.getByRole('link', { name: 'Log each delivery', exact: true }) });
  await expect(untitled).toHaveCount(1);
  await expect(untitled.locator('.anchor-session-about')).toHaveCount(0);
  await fourth.getByRole('link', { name: 'Main work session' }).click();
  const head = page.locator('.anchor-session-head');
  await expect(head.getByRole('heading', { name: 'Main work session' })).toBeVisible();
  await expect(head.locator('.anchor-session-about')).toHaveText('Newest commit: Mask secrets in the delivery log');
  await expect(head.locator('.anchor-crumb code')).toHaveText('fourth');
  await expectNoAxeViolations(page, 'a session with a title');
  expect(errors).toEqual([]);
});

test('a title in Korean and one of 200 characters stay inside the page', async ({ page }) => {
  const long = 'Rework_the_delivery_log_'.repeat(9).slice(0, 200);
  await titled(page, { fourth: long, first: '\uBA54\uC778 \uC791\uC5C5 \uC138\uC158' });
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    for (const address of ['', '&show=all', `&commit=${sha('20')}`, '&session=claude%3Afourth', '&session=claude%3Afirst']) {
      await page.goto(`/alice/app?tab=sessions${address}`);
      // Beside an open commit the list is in the page but not shown on a phone.
      await expect(page.getByText(address.endsWith('first') ? '\uBA54\uC778 \uC791\uC5C5 \uC138\uC158' : long).filter({ visible: true }).first()).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), `${width}${address}`).toBeLessThanOrEqual(0);
    }
  }
});
