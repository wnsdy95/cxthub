// Takes the pictures of the guide (/guide): the app itself, from the production build, with the invented project of
// story.ts. `npm run guide:shots` takes them, and scripts/guide-shots.py puts them into
// src/assets/guide as small files with their sizes; run it again when the app changes. The numbers in a picture are put there here, at what the guide points at.
import { expect, test, type Locator, type Page } from '@playwright/test';
import { installApiFixture } from '../e2e/api-fixture';
import type { ShotName } from '../src/guide';
import { en } from '../src/i18n/locales/en';
import { story as english } from '../src/i18n/locales/guide.en';
import { story as korean } from '../src/i18n/locales/guide.ko';
import { ko } from '../src/i18n/locales/ko';
import { answers, COMMITS, NOW, SESSIONS, type Moment, type Person } from './story';

const LANGUAGES = { en: { words: en, story: english }, ko: { words: ko, story: korean } };
/**
 * A phone picture is taken in a window as wide as its place on a 375 px phone, so that its words keep their size there:
 * beside the number of a step, or the whole column.
 */
const SIZES = { phone: { width: 319, height: 2400 }, wide: { width: 1280, height: 1800 } };
const PHONE_COLUMN = 343;
/** The widest picture that is shown at its own size: the reading column of the guide. */
const COLUMN = 540;

const OUT = 'test-results/guide-pictures';

/** A window in which a page is as wide as that column. */
const NARROW = 520;

type Words = (typeof LANGUAGES)[keyof typeof LANGUAGES];
interface Scene {
  who: Person; at: Moment; empty?: boolean; path: string;
  /** How wide the window is for the wide picture, when what it shows would not fit the column otherwise. */
  width?: number;
  /** Whether the picture stands in the column itself and not in a numbered step. */
  column?: boolean;
  /**
   * Brings the page to what the picture shows, and gives the parts it is cut to and those that get a number. `frame` is
   * a pane the picture is as wide as, without a strip of what stands beside it.
   */
  take(page: Page, words: Words, phone: boolean): Promise<{ parts: Locator[]; points?: Point[]; frame?: Locator; air?: Air }>;
}
/** What gets a number, and on which side of it the number stands. */
type Point = Locator | { at: Locator; side: 'under' | 'after' };
/** The room over and under the parts, where the usual one would show the edge of something else. */
interface Air { above?: number; below?: number }
const sessions = (rest = '') => `/acme-labs/shop?tab=sessions${rest}`;
const row = (page: Page, commit: string) => page.locator('.anchor-commit-row', { has: page.locator(`[data-commit="${commit}"]`) });
/** The commit alex made, as sam reads it. */
const commitPane = (page: Page) => page.locator('.anchor-commit-pane');

const SCENES: Record<ShotName, Scene> = {
  // A new repository: the commands to copy.
  start: { who: 'alex', at: 'committed', empty: true, path: sessions(), width: NARROW, take: async (page) => {
    const steps = page.locator('.copy-command');
    return { parts: [page.locator('ol', { has: steps.first() }).locator('..')], points: [steps.first(), steps.last()] };
  } },
  github: { who: 'alex', at: 'committed', path: '/connect/github', width: NARROW, take: async (page, { words }) => {
    const ready = page.locator('.ds-stack', { has: page.getByRole('heading', { name: words.github.suggestedTitle, exact: true }) }).last();
    return { parts: [ready], points: [{ at: ready.locator('li p'), side: 'after' }, ready.getByRole('button', { name: words.github.pair })] };
  } },
  invite: { who: 'alex', at: 'pushed', path: '/acme-labs/shop?tab=members', width: NARROW, take: async (page, { words }) => {
    const role = page.getByLabel(words.dashboard.inviteRoleAria), days = page.getByLabel(words.dashboard.inviteExpiryAria), send = page.getByRole('button', { name: words.dashboard.createInvite });
    await days.selectOption('7');
    const address = page.getByRole('textbox').last();
    return { parts: [role.locator('xpath=ancestor::label | ancestor::*[contains(@class,"ds-field")]').first(), days, address, send], points: [role, days, address, send] };
  } },
  held: { who: 'alex', at: 'committed', path: sessions('&show=held'), width: NARROW, take: async (page, { words }) => {
    const held = page.getByRole('region', { name: words.anchored.held });
    // Up to the commit, without the lines that close the list and the section.
    return { parts: [held.locator('h2').first(), held.locator('p').first(), held.locator('.anchor-held-items a').last()], air: { below: 6 }, points: [{ at: held.locator('.anchor-held-items h3'), side: 'after' }] };
  } },
  commit: { who: 'sam', at: 'pushed', column: true, path: sessions(`&commit=${COMMITS.limit}`), take: async (page, { words }) => {
    const pane = commitPane(page);
    await pane.getByText(words.anchored.summary, { exact: true }).click();
    await expect(pane.locator('.msg.user').first()).toBeVisible();
    return { parts: [pane.locator('header').first(), pane.locator('.msg.user').first()], frame: pane, air: { below: -2 }, points: [{ at: pane.locator('h2').first(), side: 'after' }, { at: pane.getByText(words.anchored.summary, { exact: true }), side: 'after' }, pane.locator('.msg.user').first()] };
  } },
  prompts: { who: 'sam', at: 'pushed', path: sessions(`&commit=${COMMITS.limit}`), take: async (page, { words }) => {
    const pane = commitPane(page);
    await expect(pane.locator('.msg.user').first()).toBeVisible();
    const only = pane.getByRole('radio', { name: words.anchored.viewMode_prompts });
    await only.check({ force: true });
    const chosen = only.locator('..');
    return { parts: [pane.locator('.anchor-conversation-bar'), pane.locator('.msg.user').last()], frame: pane, air: { above: -1, below: -2 }, points: [{ at: chosen, side: 'under' }, pane.locator('.msg.user').first()] };
  } },
  search: { who: 'sam', at: 'pushed', path: sessions(), width: NARROW, take: async (page, { words, story }) => {
    const box = page.getByRole('searchbox', { name: words.anchored.search });
    await box.fill(story.searchDay);
    await box.press('Enter');
    const hits = page.locator('.anchor-hits');
    await expect(hits).toBeVisible();
    await box.blur();
    return { parts: [hits.locator('..')], points: [{ at: hits.locator('.anchor-hit-time').first(), side: 'after' }] };
  } },
  fork: { who: 'sam', at: 'pushed', path: sessions(`&commit=${COMMITS.limit}`), take: async (page, { words }, phone) => {
    const pane = commitPane(page), box = pane.locator('.anchor-fork'), button = pane.getByRole('button', { name: words.anchored.fork });
    await button.click();
    // On a phone the next button stands under this one, so the number goes beside it.
    return { parts: [pane.locator('header').first()], frame: pane, points: [phone ? button : { at: button, side: 'under' }, box.locator('.copy-command').first(), box.locator('.copy-command').last()] };
  } },
  graph: { who: 'sam', at: 'squashed', column: true, path: sessions(), take: async (page) => {
    // Beside the list one commit is open. Which one depends on the answer that comes first, so the script chooses it.
    if (page.viewportSize()!.width > 960) await row(page, COMMITS.squashed).locator('.anchor-commit-subject').click();
    return {
      parts: [row(page, COMMITS.squashed), row(page, COMMITS.wait), row(page, COMMITS.limit)], frame: row(page, COMMITS.squashed),
      points: [{ at: row(page, COMMITS.squashed).locator('[data-merge]'), side: 'after' }, { at: row(page, COMMITS.wait).locator('.anchor-commit-subject'), side: 'after' }],
    };
  } },
  pull: { who: 'sam', at: 'review', path: sessions('&pull=13'), take: async (page, { words }) => {
    const detail = page.locator('.anchor-detail');
    return { parts: [detail.locator('h2'), detail.locator('.anchor-use').first()], frame: detail, points: [{ at: detail.getByRole('link', { name: words.anchored.openOnGitHub.replace(/\s*\u2197.*$/, '') }), side: 'after' }, { at: detail.locator('.anchor-use h3').first(), side: 'after' }] };
  } },
  archive: { who: 'alex', at: 'pushed', column: true, path: sessions(`&session=claude%3A${SESSIONS.limit}`), width: NARROW, take: async (page, { words }) => {
    await page.getByRole('button', { name: words.anchored.archiveSession }).click();
    const ask = page.locator('.anchor-archive-confirm');
    return { parts: [page.locator('header', { has: ask })], points: [ask.locator('.copy-command'), ask.getByRole('button', { name: words.anchored.archiveSession })] };
  } },
  reason: { who: 'sam', at: 'friday', path: sessions(), width: NARROW, take: async (page, { words, story }) => {
    const box = page.getByRole('searchbox', { name: words.anchored.search });
    await box.fill(story.searchWeek);
    await box.press('Enter');
    await page.locator('.anchor-hits a').first().click();
    const said = page.locator('.msg.user').first();
    await expect(said).toBeVisible();
    return { parts: [said, page.locator('.msg').nth(1)], points: [said], frame: page.locator('.anchor-page') };
  } },
  // On a phone the title of the second one ends at the number of its commit, so its mark goes one line down.
  week: { who: 'mina', at: 'week', path: sessions(), take: async (page, _, phone) => ({
    parts: [row(page, COMMITS.office), row(page, COMMITS.limit)], points: [COMMITS.limit, COMMITS.wait, COMMITS.merge, COMMITS.office].map((commit) => ({
      at: phone && commit === COMMITS.wait ? row(page, commit).locator('.anchor-commit-meta > span').first() : row(page, commit).locator('.anchor-commit-subject'), side: 'after' as const,
    })), frame: row(page, COMMITS.office),
  }) },
};

for (const [language, words] of Object.entries(LANGUAGES)) for (const [size, viewport] of Object.entries(SIZES)) for (const theme of ['light', 'dark'] as const) {
  for (const [name, scene] of Object.entries(SCENES)) {
    test(`${name} ${language} ${theme} ${size}`, async ({ browser, baseURL }) => {
      const width = size === 'wide' ? scene.width : scene.column && PHONE_COLUMN;
      const context = await browser.newContext({ viewport: { ...viewport, ...(width && { width }) }, locale: language === 'ko' ? 'ko-KR' : 'en-US', colorScheme: theme, reducedMotion: 'reduce', hasTouch: size === 'phone' });
      const page = await context.newPage();
      // The page has the address people know, and what it asks for comes from the build here: nothing reaches the site.
      await context.route('**/*', async (route) => {
        const url = new URL(route.request().url());
        if (url.host !== 'cxthub.io') return url.protocol === 'data:' ? route.continue() : route.abort();
        return route.fulfill({ response: await route.fetch({ url: `${baseURL}${url.pathname}${url.search}` }) });
      });
      await page.clock.setFixedTime(new Date(NOW[scene.at]));
      const unexpected = await installApiFixture(page, answers(scene.who, scene.at, words.story, scene.empty));
      await page.goto(`https://cxthub.io${scene.path}`);
      const { parts, points = [], frame, air } = await scene.take(page, words, size === 'phone');
      for (const part of [...parts, ...points.map((point) => ('at' in point ? point.at : point))]) await expect(part).toBeVisible();
      await page.mouse.move(0, 0);
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({ path: `${OUT}/${language}/${name}-${theme}-${size}.png`, clip: await cut(page, parts, points, frame, air), animations: 'disabled' });
      expect(unexpected).toEqual([]);
      await context.close();
    });
  }
}

/** The rectangle around `parts` with some air, no wider than the column, with a numbered mark at each of `points`. */
async function cut(page: Page, parts: Locator[], points: Point[], frame?: Locator, air: Air = {}) {
  const AIR = 12, MARK = 18;
  const box = async (part: Locator) => (await part.boundingBox())!;
  const boxes = await Promise.all(parts.map(box));
  const pane = frame && await box(frame);
  const beside = points.some((point) => !('at' in point));
  const left = pane ? pane.x : Math.max(0, Math.floor(Math.min(...boxes.map(({ x }) => x)) - (beside ? MARK + 6 : AIR)));
  const right = pane ? pane.x + pane.width : Math.min(page.viewportSize()!.width, Math.ceil(Math.max(...boxes.map(({ x, width }) => x + width)) + AIR));
  const top = Math.max(pane?.y ?? 0, Math.floor(Math.min(...boxes.map(({ y }) => y)) - (air.above ?? AIR)));
  const bottom = Math.ceil(Math.max(...boxes.map(({ y, height }) => y + height)) + (air.below ?? (pane ? 0 : AIR)));
  for (const [index, point] of points.entries()) {
    await ('at' in point ? point.at : point).evaluate((element, { number, side, size, edge, start }) => {
      const words = document.createRange();
      words.selectNodeContents(element);
      const whole = element.getBoundingClientRect(), last = [...words.getClientRects()].pop() ?? whole;
      const button = side === 'before' && element.matches('button') && whole.left - size - 3 < start;
      const [x, y] = button ? [whole.right + 6, whole.top + (whole.height - size) / 2]
        : side === 'after' ? [last.right + 8, last.top + (last.height - size) / 2]
        : side === 'under' ? [whole.left + (whole.width - size) / 2, whole.bottom - 4]
          : [whole.left - size - 3, whole.top + Math.min(6, (whole.height - size) / 2)];
      const mark = document.createElement('b');
      mark.textContent = String(number);
      mark.style.cssText = `position:fixed;z-index:9999;left:${Math.min(Math.max(x, start), edge - size)}px;top:${y}px;width:${size}px;height:${size}px;display:grid;place-items:center;`
        + 'font:700 12px/1 "Pretendard Variable",sans-serif;color:var(--color-on-mark);background:var(--color-mark);outline:1px solid var(--color-on-mark)';
      (document.querySelector('.ds') ?? document.body).append(mark);
    }, { number: index + 1, side: 'at' in point ? point.side : 'before', size: MARK, edge: right - 2, start: left + 1 });
  }
  return { x: left, y: top, width: Math.min(COLUMN, right - left), height: bottom - top };
}
