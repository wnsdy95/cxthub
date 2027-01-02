// What a person shows teammates before it is pushed: the switch in On Hold, what the person's own pages say then, and
// what a teammate reads of it, until it is turned off again.
import { expect, test, type Page } from '@playwright/test';
import { capturePageErrors } from './api-fixture';
import { expectNoAxeViolations } from './axe';
import { author, closed, endOnly, kept, minutesAgo, pushedBeginning, serve, sha, shownFrom, teammate, type World } from './rest-share-fixture';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import { REST_SHARE_CXT } from '../src/restShare';
import { when } from '../src/timeFormat';

const HELD = '/alice/app?tab=sessions&show=held', ALL = '/alice/app?tab=sessions&show=all';
const session = (id: string, more = '') => `/alice/app?tab=sessions&session=claude%3A${id}${more}`;
const commitPage = (letter: string) => `/alice/app?tab=sessions&commit=${sha(letter)}`;
/** The words beside a part or a heading; the sentence that only the reader sees this list is another one. */
const ONLY_YOU = /(^|\u00b7 )only you$/;
const share = (page: Page) => page.locator('.anchor-share');
const toggle = (page: Page) => page.getByRole('switch', { name: en.anchored.shareLabel });
const menu = (page: Page) => page.getByRole('navigation', { name: 'Sessions, branches and pull requests' });
const numbers = (from: number, to: number) => Array.from({ length: to - from }, (_, at) => from + at);
const count = (asked: string[], request: string) => asked.filter(one => one === request).length;
/** The places of the conversation that were read. */
const offsets = (asked: string[]) => asked.flatMap(one => /\/events\?.*offset=(\d+)/.exec(one)?.[1] ?? []).map(Number);

async function open(page: Page, world: World, path: string) {
  const errors = capturePageErrors(page), served = await serve(page, world);
  await page.goto(path);
  /** Nothing went wrong on the page, and it asked for nothing the world has no answer to. */
  return { ...served, clean: () => { expect(errors).toEqual([]); expect(served.unexpected).toEqual([]); } };
}
/** Reads the conversation to its end; the numbers of the messages on the page. */
async function readAll(page: Page): Promise<number[]> {
  const words = page.getByText(/^words \d+ about settings$/), more = page.getByRole('button', { name: en.anchored.loadMore });
  await expect(words.first()).toBeVisible();
  await expect(async () => {
    if (await more.count()) await more.click({ timeout: 2_000 });
    // While a page is read there is a line for it in the place of the button.
    await expect(more.or(page.getByText(en.context.loadingEvents))).toHaveCount(0, { timeout: 2_000 });
  }).toPass();
  return (await words.allInnerTexts()).map(text => Number(/\d+/.exec(text)));
}

for (const [locale, words] of [['en-US', en.anchored], ['ko-KR', ko.anchored]] as const) for (const width of [390, 1440]) {
  test.describe(`${locale}, ${width} wide`, () => {
    test.use({ locale, viewport: { width, height: 900 } });
    test('the switch says what it does, in each state', async ({ page }) => {
      const since = minutesAgo(100), ended = minutesAgo(70);
      const older = { id: 'c1', own: true, cxt_version: '0.7.0', heard_at: minutesAgo(5), machine: 'laptop', failing: false };
      const states: [string, World, string, boolean][] = [
        ['off', author({ on: false }), words.shareOff, false],
        ['on', { ...author({ on: true, since }, shownFrom(99, 26)), collectors: [older, { ...older, id: 'c2', own: false, machine: 'desk' }, { ...older, id: 'c3', cxt_version: REST_SHARE_CXT, machine: 'tower' }] }, words.shareOn.replace('{time}', when(since)), true],
        ['ended', author({ on: false, ended_at: ended }), words.shareEnded.replace('{time}', when(ended)), false],
        ['public', { ...author({ on: false }), visibility: 'public' }, words.sharePublic, false],
      ];
      for (const [name, world, says, on] of states) {
        const { clean } = await open(page, world, HELD);
        await expect(share(page), name).toHaveAttribute('data-share', name);
        const button = page.getByRole('switch', { name: words.shareLabel });
        await expect(button).toHaveAttribute('aria-checked', String(on));
        await expect(button).toHaveAccessibleDescription(says);
        await (name === 'public' ? expect(button).toBeDisabled() : expect(button).toBeEnabled());
        // While it is on, the lead does not say that nobody else reads any of it.
        await expect(page.getByText(on ? words.heldLeadShown : words.heldLead)).toBeVisible();
        // Only the reader's own computers whose cxt is too old are named, and only while it is on.
        await expect(share(page).locator('[data-share-older]')).toHaveText(on ? [words.shareOlder.replace('{who}', 'laptop').replace('{version}', REST_SHARE_CXT)] : []);
        const what = share(page).getByText(words.shareWhat);
        if (name === 'public') await expect(what).toHaveCount(0);
        else {
          await expect(share(page).getByRole('listitem')).toHaveCount(0);
          await what.click();
          await expect(share(page).getByRole('listitem')).toHaveText([words.shareWho, words.shareStays, words.shareRepeats, words.shareCopied, words.shareVersion.replace('{version}', REST_SHARE_CXT)]);
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${name}: nothing is wider than the page`).toBeLessThanOrEqual(width);
        clean();
        await page.unrouteAll({ behavior: 'wait' });
      }
    });
  });
}

test('turning it on asks once, says since when, and reads everything the tab shows again', async ({ page }) => {
  const world = author({ on: false });
  const { asked, clean } = await open(page, world, HELD);
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'false');
  await page.waitForLoadState('networkidle');
  let answer = () => {};
  const held = new Promise<void>(resolve => { answer = resolve; });
  await page.route('**/rest-share', async route => { if (route.request().method() === 'PUT') await held; await route.fallback(); });
  const lists = count(asked, 'GET /repos/repo/anchored-sessions');
  await toggle(page).click();
  // It stands where it will be while it is saved, and a second press does nothing.
  await expect(toggle(page)).toHaveAttribute('aria-busy', 'true');
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'true');
  await toggle(page).click();
  answer();
  await expect(share(page)).toHaveAttribute('data-share', 'on');
  await expect(toggle(page)).toHaveAccessibleDescription(/^On since \d{4}-\d\d-\d\d \d\d:\d\d: teammates can read what is said from then on\. If you turn it off, everything not pushed closes at once\.$/);
  await expect.poll(() => count(asked, 'GET /repos/repo/anchored-sessions')).toBeGreaterThan(lists);
  expect(count(asked, 'PUT /repos/repo/rest-share')).toBe(1);
  // Nothing said before is read by anybody else: nothing in the list says so.
  await expect(page.locator('[data-share-mark]')).toHaveCount(0);
  clean();
});

test('a switch that could not be saved goes back and says so', async ({ page }) => {
  const world = { ...author({ on: true, since: minutesAgo(100) }, shownFrom(99, 26)), refuses: 503 as number | undefined };
  const { clean } = await open(page, world, HELD);
  await toggle(page).click();
  await expect(share(page).getByRole('alert')).toHaveText('It could not be saved. Try again.');
  await expect(share(page).getByRole('status')).toBeEmpty();
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'true');
  await expect(share(page)).toHaveAttribute('data-share', 'on');
  world.refuses = undefined;
  await toggle(page).click();
  await expect(share(page)).toHaveAttribute('data-share', 'off');
  await expect(share(page).getByRole('alert')).toHaveCount(0);
  // It is said, and a screen reader says it too, until it is turned on again. The sentence at the switch is about turning it on.
  const said = share(page).getByRole('status');
  await expect(said).toHaveText('Turned off. Teammates can no longer read what is not pushed.');
  await expect(toggle(page)).toHaveAccessibleDescription(/^If you turn this on, /);
  // Turned off, the list says again that only its reader sees any of it.
  await expect(page.getByText(en.anchored.heldLead)).toBeVisible();
  await expect(page.locator('[data-share-mark]')).toHaveCount(0);
  await expect(menu(page).getByRole('link', { name: /^On Hold/ })).toContainText('only you');
  await toggle(page).click();
  await expect(share(page)).toHaveAttribute('data-share', 'on');
  await expect(said).toBeEmpty();
  clean();
});

test('a switch that was changed in another tab is read again', async ({ page }) => {
  const world = author({ on: true, since: minutesAgo(100) }, shownFrom(99, 26));
  const { clean } = await open(page, world, HELD);
  await expect(share(page)).toHaveAttribute('data-share', 'on');
  world.share = { on: false, ended_at: minutesAgo(0) };
  world.revision++;
  await expect(share(page)).toHaveAttribute('data-share', 'ended', { timeout: 20_000 });
  clean();
});

test('there is no switch where it could not be used, and only who may use it asks for it', async ({ page }) => {
  const visitors: World = { ...teammate(), signedIn: false, visibility: 'public' };
  closed(visitors);
  const places: [string, World, string, boolean][] = [
    ['a server that does not know it', author(), 'mine', true],
    ['nobody else has access', { ...author({ on: false }), members: ['alice'] }, 'mine', true],
    ['an archived repository', { ...author({ on: false }), archived: true }, 'mine', false],
    ['a viewer', { ...teammate(), role: 'viewer' }, 'theirs', false],
    ['a visitor', visitors, 'theirs', false],
  ];
  for (const [where, world, id, asks] of places) {
    const { asked, clean } = await open(page, world, HELD);
    await page.waitForLoadState('networkidle');
    await expect(share(page), where).toHaveCount(0);
    expect(count(asked, 'GET /repos/repo/rest-share') > 0, `${where}: asked`).toBe(asks);
    await page.goto(session(id));
    await expect(page.locator('.anchor-session-head')).toBeVisible();
    await page.waitForLoadState('networkidle');
    await expect(page.getByRole('link', { name: en.anchored.shareLink }), where).toHaveCount(0);
    if (!asks) expect(count(asked, 'GET /repos/repo/rest-share'), where).toBe(0);
    clean();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('who is alone in a repository can still turn it off, and is not told that anybody reads it', async ({ page }) => {
  const { asked, clean } = await open(page, { ...author({ on: true, since: minutesAgo(100) }, shownFrom(99, 26)), members: ['alice'] }, session('mine'));
  await expect(page.getByText('words 0 about settings', { exact: true })).toBeVisible();
  await page.waitForLoadState('networkidle');
  await expect(page.locator('.anchor-session')).not.toContainText(/teammates can read|only you/i);
  // What the list leaves out then is no reason to read the session twice.
  expect(count(asked, 'GET /repos/repo/anchored-sessions/claude/mine')).toBe(1);
  await page.goto(HELD);
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'true');
  await expect(page.locator('[data-share-mark]')).toHaveCount(0);
  await toggle(page).click();
  await expect(share(page)).toHaveCount(0);
  await page.goto(session('mine'));
  await expect(page.locator('.anchor-session-head')).toBeVisible();
  await expect(page.getByText(/teammates can read/i)).toHaveCount(0);
  clean();
});

test('the author sees from where teammates can read a session, in it and in the lists', async ({ page }) => {
  const since = minutesAgo(99);
  const { asked, clean } = await open(page, author({ on: true, since: minutesAgo(100) }, { since, first_event: 26 }), session('mine'));
  const head = page.locator('.anchor-session-head');
  await expect(head.locator('.anchor-shown')).toHaveText(`Teammates can read what is pushed, and what was said here from ${when(since)} on, pushed or not. Change this`);
  // The notice that nobody else reads the end is not there with it, and nobody is asked for the switch then.
  await expect(head.locator('.anchor-rest-notice')).toHaveCount(0);
  expect(count(asked, 'GET /repos/repo/rest-share')).toBe(0);
  const parts = page.locator('.anchor-parts > ol > li');
  await expect(parts.nth(2).locator('[data-share-mark]')).toHaveText('teammates can read the end');
  await expect(parts.filter({ has: page.locator('[data-share-mark]') })).toHaveCount(1);
  // The segment before it is not pushed and was said before: it does not look like the first one, which everybody reads.
  await expect(parts.filter({ has: page.getByText(ONLY_YOU) })).toHaveCount(1);
  await expect(parts.nth(1)).toContainText('only you');
  expect(await readAll(page)).toEqual(numbers(0, 32));
  await expect(page.locator('[data-part="rest"]')).toContainText('teammates can read the end');
  await expect(page.locator('[data-part="2"]')).toContainText('only you');
  await expect(page.locator('[data-part="1"]')).not.toContainText('only you');
  // The line stands between the last message nobody else can read and the first one teammates can.
  const from = page.getByText('Teammates can read from here');
  await expect(from).toHaveCount(1);
  const [before, line, after] = await Promise.all([page.getByText('words 25 about settings'), from, page.getByText('words 26 about settings')].map(place => place.boundingBox()));
  expect(line!.y).toBeGreaterThan(before!.y);
  expect(line!.y).toBeLessThan(after!.y);

  // The way to the switch is beside the sentence.
  await head.getByRole('link', { name: 'Change this' }).click();
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'true');
  await expect(page.locator('[data-share-mark]')).toHaveText(['teammates can read the end']);
  await expect(page.getByText(ONLY_YOU)).toHaveCount(0);
  clean();
  // Without the list it is not known what everybody reads, and nothing is said of who reads what.
  await page.route('**/repos/repo/anchored-sessions', route => route.fulfill({ status: 500, json: { error: { message: 'refused' } } }));
  await page.goto(session('mine'));
  await expect(page.getByText('words 0 about settings', { exact: true }).last()).toBeVisible();
  await expect(page.locator('.anchor-shown, [data-shown-from], [data-share-mark]')).toHaveCount(0);
  await expect(page.locator('main')).not.toContainText(/teammates can read|only you/i);
});

test('a part that teammates can read as a whole says so, and so does a commit', async ({ page }) => {
  const { clean } = await open(page, author({ on: true, since: minutesAgo(301) }, shownFrom(300, 10)), session('mine'));
  await expect(page.locator('.anchor-parts [data-share-mark]')).toHaveText(['teammates can read it', 'teammates can read it']);
  await expect(page.getByText(ONLY_YOU)).toHaveCount(0);
  await page.goto(HELD);
  await expect(page.locator('[data-share-mark]')).toHaveText(['teammates can read it', 'teammates can read it']);
  // The mark of a commit stands beside the box of its segment, not against it.
  const [box, mark] = await Promise.all(['a.ds-b', '[data-share-mark]'].map(one => page.locator('[data-held-commit]').locator(one).boundingBox()));
  expect(mark!.x - box!.x - box!.width).toBeGreaterThan(2);
  // The graph does not say of a commit teammates know that only its author does.
  await page.goto(commitPage('b'));
  await expect(page.locator('.anchor-unpushed')).toHaveText('Not pushed yet');
  await expect(page.locator('[data-shown-from]')).toHaveText('Teammates can read from here');
  clean();
});

test('the author is told what stays closed, and where to show what comes next', async ({ page }) => {
  const { clean } = await open(page, author({ on: true, since: minutesAgo(100) }), session('earlier'));
  const notice = page.locator('.anchor-rest-notice');
  await expect(notice).toHaveText('No commit yet: Teammates cannot read this part. They can once this session commits and you push. It was said before you turned on showing teammates what is not pushed.');
  await expect(page.locator('[data-part="rest"]')).toContainText('only you');
  await notice.getByRole('link', { name: /^It was said before/ }).click();
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'true');
  // Said partly after it was turned on, by a cxt that does not say when: it is not said to be older.
  await page.goto(session('mine'));
  await expect(notice).toContainText('Teammates cannot read this part');
  await expect(notice).not.toContainText('It was said before');
  await expect(notice.getByRole('link', { name: en.anchored.shareLink })).toHaveCount(0);
  clean();
  await page.unrouteAll({ behavior: 'wait' });

  const off = await open(page, author({ on: false }), session('mine'));
  await expect(notice).toContainText('Teammates cannot read this part');
  await notice.getByRole('link', { name: 'Show it to teammates from now on' }).click();
  await expect(toggle(page)).toHaveAttribute('aria-checked', 'false');
  off.clean();
});

test('a public repository offers nothing that cannot be turned on there, also after its switch was seen', async ({ page }) => {
  const { clean } = await open(page, { ...author({ on: false }), visibility: 'public' }, HELD);
  await expect(toggle(page)).toBeDisabled();
  await page.locator('[data-held-part="claude:mine"]').getByRole('link', { name: 'After the last commit' }).click();
  await expect(page.locator('.anchor-rest-notice')).toContainText('Teammates cannot read this part');
  await expect(page.getByRole('link', { name: en.anchored.shareLink })).toHaveCount(0);
  clean();
});

test('a teammate reads what is shown, and is told where something is left out', async ({ page }) => {
  const world = teammate(), since = world.bodies.theirs.shown!.since;
  const { asked, clean } = await open(page, world, session('theirs'));
  await expect(page.locator('.anchor-shared')).toHaveText(`Session of mina. You read what is pushed, and what was said from ${when(since)} on, which mina shows teammates.`);
  const parts = page.locator('.anchor-parts > ol > li');
  await expect(parts.nth(1)).toContainText('The beginning of this part is not shown.');
  await expect(parts.nth(1)).not.toContainText('command');
  await expect(parts.locator('[data-share-mark]')).toHaveText(['Not pushed yet', 'Not committed yet']);
  expect(await readAll(page)).toEqual([...numbers(0, 10), ...numbers(14, 28), ...numbers(31, 40)]);
  await expect(page.locator('[data-left-out="before"]')).toHaveText('The beginning of this part is not shown.');
  await expect(page.locator('[data-left-out="between"]')).toHaveText('Something said before is not shown here.');
  await expect(page.locator('[data-shown-from]')).toHaveCount(0);
  // The prompts alone are the same conversation: nothing is read again, and nothing that is left out is asked for.
  const read = offsets(asked).length;
  await page.getByText('Prompts only', { exact: true }).click();
  await expect(page.getByText('words 15 about settings')).toHaveCount(0);
  await expect(page.getByText('words 32 about settings')).toBeVisible();
  expect(offsets(asked)).toHaveLength(read);
  // A link to a message that is left out opens the part it is in.
  await page.goto(session('theirs', '&segment=rest&event=29'));
  await expect(page.getByText('words 20 about settings')).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(offsets(asked).filter(at => !world.open.theirs.some(([from, to]) => from <= at && at < to))).toEqual([]);
  clean();
});

test('what everybody reads and what is shown further on are both there, with a line between them', async ({ page }) => {
  const { clean } = await open(page, pushedBeginning(), session('theirs'));
  await expect(page.locator('.anchor-parts [data-share-mark]')).toHaveText(['Not committed yet']);
  expect(await readAll(page)).toEqual([...numbers(0, 18), ...numbers(30, 40)]);
  await expect(page.locator('[data-left-out]')).toHaveText(['Something said before is not shown here.']);
  clean();
});

test('what an author stops showing leaves an open tab, and is not kept', async ({ page }) => {
  const world = teammate();
  // The commit that is not pushed is read first, then the session.
  const { asked, clean } = await open(page, world, commitPage('b'));
  await expect(page.getByText('words 14 about settings')).toBeVisible();
  expect(await kept(page)).not.toEqual([]);
  await menu(page).getByRole('link', { name: /^All sessions/ }).click();
  await page.locator('.anchor-card').getByRole('link', { name: 'Keep old settings names' }).click();
  expect(await readAll(page)).toContain(36);
  closed(world);
  await expect(page.getByText('words 36 about settings')).toHaveCount(0, { timeout: 20_000 });
  await expect(page.locator('.anchor-shared')).toHaveText(/^Session of mina\. .*pushed/);
  await expect(page.locator('.anchor-shared')).not.toContainText('shows teammates');
  // Nothing of it stays in memory either, of the commit, the session or its conversation.
  await expect.poll(() => kept(page)).toEqual([]);
  expect(await readAll(page)).toEqual(numbers(0, 10));
  await expect(page.locator('[data-share-mark], [data-left-out]')).toHaveCount(0);
  // Going back to the commit does not bring it back either.
  await page.goBack();
  await page.goBack();
  await expect(page).toHaveURL(new RegExp(`commit=${sha('b')}`));
  await page.waitForLoadState('networkidle');
  await expect(page.getByText('words 14 about settings')).toHaveCount(0);
  await page.goForward();
  await page.goForward();
  expect(await readAll(page)).toEqual(numbers(0, 10));

  // Shown again from another moment on, it is asked for: nothing on the page comes from what was kept.
  const before = asked.length;
  Object.assign(world, { ...teammate(), revision: world.revision + 1 });
  const again = { ...world.bodies.theirs.shown!, since: minutesAgo(140) };
  world.bodies.theirs = { ...world.bodies.theirs, shown: again };
  world.sessions = [{ ...world.sessions[0], shown: { since: again.since, first_event: again.first_event } }];
  await expect(page.locator('.anchor-shared')).toContainText(when(again.since), { timeout: 20_000 });
  expect(await readAll(page)).toContain(36);
  expect(offsets(asked.slice(before))).toEqual(expect.arrayContaining([0, 14, 31]));
  clean();
});

for (const late of [false, true]) test(`a session opened by its link is read once, and nothing of it is kept${late ? ', when the list comes after it' : ''}`, async ({ page }) => {
  const world = teammate();
  let answer = () => {};
  const held = new Promise<void>(resolve => { answer = resolve; });
  if (late) await page.route('**/repos/repo/anchored-sessions', async route => { await held; await route.fallback(); });
  const { asked, clean } = await open(page, world, session('theirs', '&segment=2'));
  await expect(page.getByText('words 14 about settings')).toBeVisible();
  answer();
  await expect(page.locator('.anchor-shared')).toContainText('mina shows teammates');
  await page.waitForLoadState('networkidle');
  expect(count(asked, 'GET /repos/repo/anchored-sessions/claude/theirs')).toBe(1);
  expect(offsets(asked).filter(at => at === 14)).toHaveLength(1);
  expect(asked.filter(one => /\/tools\?.*offset=14/.test(one))).toHaveLength(1);
  closed(world);
  await expect(page.getByText('words 14 about settings')).toHaveCount(0, { timeout: 20_000 });
  await expect.poll(() => kept(page)).toEqual([]);
  clean();
});

for (const status of [403, 404]) test(`who loses access reads nothing more of it in an open tab, and reads it again with access (${status})`, async ({ page }) => {
  const world = teammate();
  const { unexpected } = await open(page, world, commitPage('b'));
  await expect(page.getByText('words 14 about settings')).toBeVisible();
  const box = page.getByRole('searchbox', { name: 'Search' });
  await box.fill('settings');
  await box.press('Enter');
  await expect(page.locator('.anchor-refs > li')).toHaveCount(3);
  await menu(page).getByRole('link', { name: /^All sessions/ }).click();
  await page.locator('.anchor-card').getByRole('link', { name: 'Keep old settings names' }).click();
  expect(await readAll(page)).toContain(36);
  expect((await kept(page)).join()).toContain('anchored-search');
  world.lost = status;
  await expect(page.getByText(/^words \d+ about settings$/)).toHaveCount(0, { timeout: 20_000 });
  await expect(page.locator('main')).not.toContainText('You read what is pushed');
  await expect(page.locator('main')).not.toContainText('Keep old settings names');
  await expect.poll(() => kept(page)).toEqual([]);
  world.lost = undefined;
  await expect(page.locator('.anchor-shared')).toContainText('mina shows teammates', { timeout: 20_000 });
  expect(await readAll(page)).toContain(36);
  expect(unexpected).toEqual([]);
});

test('a teammate is never told what its author is told, also when the list of sessions is missing', async ({ page }) => {
  const head = page.locator('.anchor-session-head');
  const says = async () => {
    await expect(page.getByText('words 14 about settings')).toBeVisible();
    await expect(head.locator('.anchor-shared')).toHaveText(/^Session of a member\. You read what is pushed, and what was said from .+ on, which that member shows teammates\.$/);
    await expect(page.locator('.anchor-shown, [data-shown-from]')).toHaveCount(0);
    await expect(page.locator('main')).not.toContainText(/teammates can read|only you/i);
  };
  // The list does not name the session yet.
  const world = teammate(), { sessions } = world;
  world.sessions = [];
  const { clean } = await open(page, world, session('theirs', '&segment=2'));
  await says();
  Object.assign(world, { sessions, revision: world.revision + 1 });
  await expect(head.locator('.anchor-shared')).toContainText('Session of mina.', { timeout: 20_000 });
  clean();
  // It cannot be read.
  await page.route('**/repos/repo/anchored-sessions', route => route.fulfill({ status: 500, json: { error: { message: 'refused' } } }));
  await page.reload();
  await says();
});

test('nothing false is counted where only the end of a session is shown', async ({ page }) => {
  const { clean } = await open(page, endOnly(), ALL);
  const card = page.locator('.anchor-card', { hasText: 'Keep old settings names' });
  await expect(card).toContainText('40 records \u00b7 1 segment');
  await expect(card).not.toContainText('command');
  await page.goto(session('theirs'));
  await expect(page.getByText('words 14 about settings')).toBeVisible();
  await expect(page.locator('.anchor-session-head')).toContainText('2 segments');
  await expect(page.locator('.anchor-session-head')).not.toContainText('command');
  // The server does not say where a part was worked whose beginning is left out; that is not an unknown place.
  await expect(page.locator('.anchor-parts-place')).toHaveText('Worked in: Claude Code on a computer \u00b7 desk');
  await expect(page.locator('.anchor-parts > ol')).not.toContainText('Worked where unknown');
  await page.goto(commitPage('b'));
  await expect(page.getByText('words 14 about settings')).toBeVisible();
  await expect(page.locator('[data-segment="claude:theirs#2"]')).toContainText(/Segment 2(?! of)/);
  await page.getByText('About this segment').click();
  await expect(page.locator('[data-about="segment"]')).toContainText('1 segment');
  await expect(page.locator('[data-about="segment"]')).not.toContainText('command');
  clean();
});

test('a commit nobody pushed is not taken for one of the remote, and leaves with what showed it', async ({ page }) => {
  const world = teammate();
  const { clean } = await open(page, world, commitPage('b'));
  const pane = page.getByRole('region', { name: 'Selected item' });
  await expect(pane.locator('[data-share-mark]').first()).toHaveText('Not pushed yet');
  await expect(pane.getByText('words 14 about settings')).toBeVisible();
  await expect(pane.getByText('words 20 about settings')).toHaveCount(0);
  // Nobody else has it in a clone, so nothing is started from it.
  await expect(pane.getByRole('button', { name: /fork/i })).toHaveCount(0);
  await expect(page.getByText('not on the remote')).toHaveCount(0);
  await expect(page.locator('.anchor-unpushed')).toHaveText('Not pushed yet');
  await expect(page.locator(`[data-commit="${sha('b')}"]`).first()).toContainText('Not pushed yet');

  closed(world);
  await expect(page.locator('.anchor-unpushed')).toHaveCount(0, { timeout: 20_000 });
  await expect(page.getByText('words 14 about settings')).toHaveCount(0);
  await expect(page.locator('.anchor-shell, .anchor-page, main').first()).not.toContainText('Keep old settings names');
  clean();
});

test('a pushed commit leads to where its session goes on in what is not pushed', async ({ page }) => {
  const { clean } = await open(page, teammate(), commitPage('a'));
  await page.getByRole('link', { name: 'Goes on after this commit, not pushed yet' }).click();
  await expect(page).toHaveURL(/session=claude%3Atheirs&segment=2&event=14/);
  await expect(page.getByText('words 14 about settings')).toBeVisible();
  clean();
});

test('lists and a search say what of a teammate is not pushed', async ({ page }) => {
  const world = teammate();
  const { clean } = await open(page, world, ALL);
  await expect(page.locator('.anchor-card [data-share-mark]')).toHaveText(['Not pushed yet', 'Not committed yet']);
  await expect(page.getByText(en.anchored.ownOnlyShown)).toBeVisible();
  await page.goto('/alice/app?tab=sessions&q=settings');
  const hits = page.locator('.anchor-refs > li');
  await expect(hits).toHaveCount(3);
  await expect(hits.nth(0).locator('[data-share-mark]')).toHaveText('Not committed yet');
  await expect(hits.nth(1).locator('[data-share-mark]')).toHaveCount(0);
  await expect(hits.nth(2).locator('[data-share-mark]')).toHaveText('Not pushed yet');
  // What was found and is not shown any more is not there, also while the search is made again.
  await page.route('**/anchored-search?*', () => { /* no answer */ });
  closed(world);
  await expect(hits).toHaveCount(1, { timeout: 20_000 });
  clean();
});

test('the screens of what is shown before a push hold to WCAG 2.2 AA, light and dark', async ({ page }) => {
  test.slow();
  const mine = () => author({ on: true, since: minutesAgo(100) }, shownFrom(99, 26));
  const screens: [string, World, string][] = [['On Hold', mine(), HELD], ['the author\'s session', mine(), session('mine')], ['a teammate\'s session', teammate(), session('theirs')], ['a commit that is not pushed', teammate(), commitPage('b')]];
  for (const [name, world, path] of screens) {
    const { clean } = await open(page, world, path);
    if (path === HELD) await share(page).getByText(en.anchored.shareWhat).click();
    await page.waitForLoadState('networkidle');
    for (const colorScheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
      await expectNoAxeViolations(page, `${name}, ${colorScheme}`);
    }
    clean();
    await page.unrouteAll({ behavior: 'wait' });
  }
});
