import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  buildDays,
  calendarLayout,
  calendarPosition,
  cellAt,
  clampPosition,
  dateOf,
  dayNumber,
  entryPosition,
  levelOf,
  levelThresholds,
  monthLayout,
  move,
  stats,
  weekdayLayout,
  weekdayOf,
  type HeatDay,
  type Layout,
  type Position,
} from '../src/activityHeatmap.ts';
import { validateTokenActivity } from '../src/api.ts';
import { I18nProvider } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { TokenActivity, TOKEN_ACTIVITY_DAYS, browserTimeZone, tokenActivityKey, tokenActivityQuery } from '../src/components/TokenActivity.tsx';
import type { TokenActivity as TokenActivityBody, User } from '../src/types.ts';

// Every function takes explicit dates: CI runs in UTC, people do not.
const TO = '2026-11-30'; // a Monday
const FROM = dateOf(dayNumber(TO) - 364);
const d = (date: string) => dayNumber(date);
const year = (values: Record<string, number> = {}, from = FROM, to = TO) =>
  buildDays(Object.entries(values).map(([date, value]) => ({ date, value })), from, to);
const dateAt = (layout: Layout, position: Position) => cellAt(layout, position)?.date;
const press = (layout: Layout, position: Position, key: string, ctrlKey = false) => move(layout, position, { key, ctrlKey });

test('days are integers read from YYYY-MM-DD in UTC', () => {
  assert.equal(dayNumber('1970-01-01'), 0);
  assert.equal(dateOf(0), '1970-01-01');
  assert.equal(weekdayOf(0), 4, '1970-01-01 was a Thursday');
  assert.equal(weekdayOf(d(TO)), new Date(`${TO}T00:00:00Z`).getUTCDay());
  assert.equal(weekdayOf(d(TO)), 1);
  for (const date of ['2024-02-29', '2026-03-08', '2026-11-01', '2026-12-31']) assert.equal(dateOf(d(date)), date);
  for (const bad of ['2026-02-30', '2026-13-01', '2026-1-1', '', 'today']) assert.ok(Number.isNaN(dayNumber(bad)), bad);
  assert.equal(FROM, '2025-12-01');
});

test('buildDays fills every day of the range and keeps only its own days', () => {
  const days = buildDays([
    { date: '2026-11-26', value: 5 },
    { date: '2026-11-30', value: 3 },
    { date: '2026-11-26', value: 1 },
    { date: '2026-12-01', value: 9 },
    { date: '2026-11-24', value: 9 },
    { date: 'nonsense', value: 9 },
    { date: '2026-11-27', value: -4 },
  ], '2026-11-25', '2026-11-30');
  assert.deepEqual(days.map((day) => [day.date, day.value]), [
    ['2026-11-25', 0], ['2026-11-26', 6], ['2026-11-27', 0], ['2026-11-28', 0], ['2026-11-29', 0], ['2026-11-30', 3],
  ]);
  assert.deepEqual(buildDays([], '2026-11-30', '2026-11-29'), [], 'a reversed range has no days');
  assert.deepEqual(buildDays([], 'bad', TO), []);
});

test('the calendar has 53 week columns for a year ending on any weekday, with placeholders outside the range', () => {
  for (let offset = 0; offset < 7; offset++) {
    const to = dateOf(d(TO) + offset);
    const days = year({}, dateOf(d(to) - 364), to);
    const layout = calendarLayout(days);
    assert.equal(layout.weeks, 53, to);
    assert.equal(layout.rows.length, 7);
    assert.ok(layout.rows.every((row) => row.cells.length === 53));
    const cells = layout.rows.flatMap((row) => row.cells);
    assert.equal(cells.filter(Boolean).length, 365, to);
    assert.equal(cells.length, 371);
    assert.equal(weekdayOf(layout.start), 0, 'columns start on Sunday');
    assert.deepEqual(calendarPosition(layout, d(to)), { row: weekdayOf(d(to)), col: 52 });
    assert.equal(dateAt(layout, entryPosition(layout)!), to, 'the keyboard enters at the last day');
  }
  const layout = calendarLayout(year());
  assert.equal(dateOf(layout.start), '2025-11-30');
  assert.equal(layout.rows[0].cells[0], null, 'the Sunday before the first day is a placeholder');
  assert.equal(layout.rows[1].cells[0]?.date, FROM);
  assert.deepEqual(layout.rows.slice(2).map((row) => row.cells[52]), [null, null, null, null, null], 'days after the last are placeholders');
  assert.deepEqual(layout.rows.map((row) => row.head), [0, 1, 2, 3, 4, 5, 6]);

  const monday = calendarLayout(year(), 1);
  assert.equal(monday.weeks, 53);
  assert.equal(monday.rows[0].cells[0]?.date, FROM, 'a week that starts on Monday starts at the first day here');
  assert.deepEqual(monday.rows.map((row) => row.head), [1, 2, 3, 4, 5, 6, 0]);
  assert.deepEqual(calendarPosition(monday, d(TO)), { row: 0, col: 52 });
});

test('month labels sit above the column holding the 1st, never crowded and never at the very end', () => {
  const layout = calendarLayout(year());
  assert.deepEqual(layout.months.map((label) => dateOf(label.day).slice(0, 7)), [
    '2025-12', '2026-01', '2026-02', '2026-03', '2026-04', '2026-05', '2026-06', '2026-07', '2026-08', '2026-09', '2026-10', '2026-11',
  ]);
  assert.equal(layout.months[0].col, 0);
  for (const label of layout.months) {
    const position = calendarPosition(layout, label.day)!;
    assert.equal(position.col, label.col, 'a label is above its 1st');
  }
  for (let i = 1; i < layout.months.length; i++) assert.ok(layout.months[i].col - layout.months[i - 1].col >= 3);

  // The month the range starts in is named when there is room before the next label.
  const november = calendarLayout(year({}, '2025-11-03', '2026-11-02'));
  assert.equal(dateOf(november.months[0].day).slice(0, 7), '2025-11');
  assert.equal(november.months[0].col, 0);
  // The 1st of November 2026 falls in the last column: no room for its label.
  assert.ok(november.months.every((label) => label.col <= november.weeks - 3));
  assert.notEqual(dateOf(november.months[november.months.length - 1].day).slice(0, 7), '2026-11');

  // A partial first month one column before the next 1st is not named.
  const late = calendarLayout(year({}, '2026-01-29', '2026-12-31'));
  assert.equal(dateOf(late.months[0].day).slice(0, 7), '2026-02');
  assert.equal(late.months[0].col, 1);
});

test('weekday rows hold every day of their weekday, largest first, then by date', () => {
  const days = year({ '2026-11-08': 5, '2026-11-22': 5, '2026-11-15': 9, '2026-11-30': 2 }, '2026-11-01', '2026-11-30');
  const layout = weekdayLayout(days);
  assert.deepEqual(layout.rows.map((row) => row.cells.length), [5, 5, 4, 4, 4, 4, 4]);
  assert.deepEqual(layout.rows[0].cells.map((cell) => cell?.date.slice(8)), ['15', '08', '22', '01', '29']);
  assert.equal(layout.rows[0].total, 19);
  assert.equal(layout.rows[0].active, 3);
  assert.deepEqual(layout.rows[1].cells.map((cell) => cell?.date.slice(8)), ['30', '02', '09', '16', '23']);
  assert.deepEqual(weekdayLayout(days, 1).rows.map((row) => row.head), [1, 2, 3, 4, 5, 6, 0]);
  const full = weekdayLayout(year());
  assert.equal(full.rows[1].cells.length, 53, 'the range starts and ends on a Monday');
  assert.ok(full.rows.every((row, index) => row.cells.length === (index === 1 ? 53 : 52)));
});

test('months stack only their active days, largest first, two squares wide', () => {
  const values: Record<string, number> = {};
  for (let day = d('2026-01-01'); day <= d('2026-01-31'); day++) values[dateOf(day)] = day - d('2026-01-01') + 1;
  values['2026-03-05'] = 7;
  values['2026-03-02'] = 7;
  values['2026-03-09'] = 40;
  const layout = monthLayout(year(values, '2025-11-15', TO));
  assert.equal(layout.rows.length, 13, 'partial months come first and last');
  assert.deepEqual([layout.rows[0].key, layout.rows[12].key], ['2025-11', '2026-11']);
  const january = layout.rows.find((row) => row.key === '2026-01')!;
  assert.equal(january.cells.length, 31);
  assert.equal(january.cells[0]?.date, '2026-01-31', 'the darkest day is the base of the stack');
  assert.equal(january.total, (31 * 32) / 2);
  assert.equal(layout.stackRows, 16, '31 days in stacks two wide are 16 squares tall');
  const march = layout.rows.find((row) => row.key === '2026-03')!;
  assert.deepEqual(march.cells.map((cell) => cell?.date), ['2026-03-09', '2026-03-02', '2026-03-05']);
  assert.equal(layout.rows.find((row) => row.key === '2026-02')!.cells.length, 0);
  assert.equal(monthLayout(year()).stackRows, 1, 'an empty year still has a stack one square tall');
});

test('levels are the quartiles of the non-zero days, and the largest day is always level 4', () => {
  const levels = (values: number[]) => {
    const thresholds = levelThresholds(values);
    return values.map((value) => levelOf(value, thresholds));
  };
  assert.deepEqual(levels([0, 0]), [0, 0]);
  assert.deepEqual(levels([0, 5, 5]), [0, 4, 4], 'one distinct value is the top level');
  assert.deepEqual(levels([3, 7]), [3, 4]);
  assert.deepEqual(levels([1, 2, 3]), [2, 3, 4], 'fewer than four distinct values fill the top levels');
  assert.deepEqual(levels([1, 2, 3, 4, 5, 6, 7, 8]), [1, 1, 2, 2, 3, 3, 4, 4]);
  assert.deepEqual(levels([8, 1, 7, 2, 6, 3, 5, 4]), [4, 1, 4, 1, 3, 2, 3, 2], 'order does not matter');
  assert.deepEqual(levels([1, 2, 3, 4, 4, 4, 4, 4]), [1, 1, 2, 4, 4, 4, 4, 4], 'ties at the top stay at level 4');
  const bottom = levels([1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 3, 4]);
  assert.equal(bottom[0], 1);
  assert.equal(bottom[11], 4);
  assert.equal(levelOf(0, levelThresholds([1, 2])), 0);
  assert.equal(levelOf(-3, levelThresholds([1, 2])), 0);
  const scale = levels([1_000, 20_000, 300_000, 4_000_000, 50_000_000]);
  assert.equal(scale[0], 1);
  assert.equal(scale[4], 4);
});

test('stats count the total, active days and streaks; a quiet today does not end the current streak', () => {
  const today = d(TO);
  const of = (values: Record<string, number>) => stats(year(values), today);
  assert.deepEqual(of({}), { total: 0, activeDays: 0, longestStreak: 0, currentStreak: 0 });
  assert.deepEqual(of({ [TO]: 5 }), { total: 5, activeDays: 1, longestStreak: 1, currentStreak: 1 });
  const ago = (n: number) => dateOf(today - n);
  assert.deepEqual(of({ [ago(1)]: 1, [ago(2)]: 1, [ago(3)]: 1 }), { total: 3, activeDays: 3, longestStreak: 3, currentStreak: 3 }, 'today has nothing yet');
  assert.equal(of({ [ago(2)]: 1, [ago(3)]: 1 }).currentStreak, 0, 'yesterday was quiet too');
  const gap = of({ [ago(5)]: 1, [ago(4)]: 1, [ago(2)]: 1, [ago(1)]: 1, [TO]: 1, [ago(40)]: 1, [ago(41)]: 1, [ago(42)]: 1, [ago(43)]: 1 });
  assert.equal(gap.longestStreak, 4);
  assert.equal(gap.currentStreak, 3);
  assert.equal(gap.activeDays, 9);
  assert.equal(of({ [ago(1)]: 1, [ago(3)]: 1, [TO]: 1 }).currentStreak, 2);
  assert.equal(of({ [FROM]: 2 }).longestStreak, 1, 'the first day counts');
});

test('calendar keys: weeks left and right, days up and down, Home/End, Ctrl+Home/End and pages', () => {
  const layout = calendarLayout(year());
  const to = entryPosition(layout)!;
  assert.deepEqual(to, { row: 1, col: 52 });
  assert.equal(dateAt(layout, press(layout, to, 'ArrowLeft')), '2026-11-23', 'one week back');
  assert.deepEqual(press(layout, to, 'ArrowRight'), to, 'nothing after the last week');
  assert.equal(dateAt(layout, press(layout, to, 'ArrowUp')), '2026-11-29', 'the day before');
  assert.deepEqual(press(layout, to, 'ArrowDown'), to, 'nothing after the last day');
  const saturday = calendarPosition(layout, d('2026-11-28'))!;
  assert.equal(dateAt(layout, press(layout, saturday, 'ArrowDown')), '2026-11-29', 'the next day is in the next column');
  const sunday = calendarPosition(layout, d('2025-12-07'))!;
  assert.equal(dateAt(layout, press(layout, sunday, 'ArrowUp')), '2025-12-06', 'the previous day is in the previous column');
  assert.deepEqual(press(layout, sunday, 'ArrowLeft'), sunday, 'a placeholder takes no focus');
  const first = calendarPosition(layout, d(FROM))!;
  assert.deepEqual(press(layout, first, 'ArrowUp'), first, 'nothing before the first day');
  assert.equal(dateAt(layout, press(layout, to, 'Home')), FROM, 'the first week on the same weekday');
  assert.equal(dateAt(layout, press(layout, { row: 0, col: 30 }, 'Home')), '2025-12-07', 'the first Sunday in range');
  assert.equal(dateAt(layout, press(layout, { row: 2, col: 10 }, 'End')), '2026-11-24', 'the last Tuesday in range');
  assert.equal(dateAt(layout, press(layout, { row: 4, col: 20 }, 'Home', true)), FROM);
  assert.equal(dateAt(layout, press(layout, { row: 4, col: 20 }, 'End', true)), TO);
  assert.equal(dateAt(layout, move(layout, { row: 4, col: 20 }, { key: 'End', metaKey: true })), TO, 'Cmd works as Ctrl');
  assert.equal(dateAt(layout, press(layout, to, 'PageUp')), '2026-11-02', 'four weeks back');
  assert.equal(dateAt(layout, press(layout, { row: 0, col: 2 }, 'PageUp')), '2025-12-07', 'clamped to the first week');
  assert.equal(dateAt(layout, press(layout, { row: 2, col: 50 }, 'PageDown')), '2026-11-24', 'clamped to the last week');
  assert.deepEqual(press(layout, to, 'Enter'), to);
});

test('weekday keys: along the row, the same place in the next row (clamped), Home/End', () => {
  const layout = weekdayLayout(year({}, '2026-11-01', '2026-11-30'));
  assert.deepEqual(entryPosition(layout), { row: 0, col: 0 });
  assert.deepEqual(press(layout, { row: 0, col: 0 }, 'ArrowRight'), { row: 0, col: 1 });
  assert.deepEqual(press(layout, { row: 0, col: 0 }, 'ArrowLeft'), { row: 0, col: 0 });
  assert.deepEqual(press(layout, { row: 0, col: 4 }, 'ArrowRight'), { row: 0, col: 4 });
  assert.deepEqual(press(layout, { row: 1, col: 4 }, 'ArrowDown'), { row: 2, col: 3 }, 'clamped to the shorter row');
  assert.deepEqual(press(layout, { row: 2, col: 2 }, 'ArrowUp'), { row: 1, col: 2 });
  assert.deepEqual(press(layout, { row: 0, col: 2 }, 'ArrowUp'), { row: 0, col: 2 });
  assert.deepEqual(press(layout, { row: 6, col: 2 }, 'ArrowDown'), { row: 6, col: 2 });
  assert.deepEqual(press(layout, { row: 3, col: 2 }, 'Home'), { row: 3, col: 0 });
  assert.deepEqual(press(layout, { row: 3, col: 0 }, 'End'), { row: 3, col: 3 });
  assert.deepEqual(press(layout, { row: 3, col: 1 }, 'End', true), { row: 6, col: 3 });
  assert.deepEqual(press(layout, { row: 3, col: 1 }, 'Home', true), { row: 0, col: 0 });
  // A range shorter than a week leaves rows empty: they are skipped.
  const short = weekdayLayout(year({}, '2026-11-30', '2026-12-01'));
  assert.deepEqual(entryPosition(short), { row: 1, col: 0 });
  assert.deepEqual(press(short, { row: 1, col: 0 }, 'ArrowDown'), { row: 2, col: 0 });
  assert.deepEqual(press(short, { row: 1, col: 0 }, 'ArrowUp'), { row: 1, col: 0 });
});

test('month keys follow the stacks as drawn, skipping months with no active day', () => {
  const values: Record<string, number> = { '2026-03-02': 3, '2026-03-03': 2, '2026-03-04': 1, '2026-04-10': 1 };
  for (let day = 1; day <= 5; day++) values[`2026-01-0${day}`] = 10 - day;
  const layout = monthLayout(year(values, '2026-01-01', '2026-04-30'));
  assert.deepEqual(layout.rows.map((row) => row.cells.length), [5, 0, 3, 1]);
  assert.deepEqual(entryPosition(layout), { row: 0, col: 0 });
  assert.deepEqual(press(layout, { row: 0, col: 0 }, 'ArrowUp'), { row: 0, col: 2 }, 'a square up the stack');
  assert.deepEqual(press(layout, { row: 0, col: 4 }, 'ArrowUp'), { row: 0, col: 4 }, 'the top of the stack');
  assert.deepEqual(press(layout, { row: 0, col: 2 }, 'ArrowDown'), { row: 0, col: 0 });
  assert.deepEqual(press(layout, { row: 0, col: 1 }, 'ArrowDown'), { row: 0, col: 1 }, 'the bottom of the stack');
  assert.deepEqual(press(layout, { row: 0, col: 0 }, 'ArrowRight'), { row: 0, col: 1 }, 'the other square of the pair');
  assert.deepEqual(press(layout, { row: 0, col: 1 }, 'ArrowRight'), { row: 2, col: 0 }, 'on to March: February has no active day');
  assert.deepEqual(press(layout, { row: 0, col: 3 }, 'ArrowRight'), { row: 2, col: 2 }, 'the same height');
  assert.deepEqual(press(layout, { row: 0, col: 4 }, 'ArrowRight'), { row: 2, col: 2 }, 'clamped to a lower stack');
  assert.deepEqual(press(layout, { row: 2, col: 0 }, 'ArrowLeft'), { row: 0, col: 1 }, 'back to January, its right square');
  assert.deepEqual(press(layout, { row: 0, col: 0 }, 'ArrowLeft'), { row: 0, col: 0 });
  assert.deepEqual(press(layout, { row: 3, col: 0 }, 'ArrowRight'), { row: 3, col: 0 });
  assert.deepEqual(press(layout, { row: 3, col: 0 }, 'Home'), { row: 0, col: 0 });
  assert.deepEqual(press(layout, { row: 0, col: 2 }, 'End'), { row: 3, col: 0 });
  assert.equal(entryPosition(monthLayout(year())), null, 'no active day, no stop');
});

test('a position survives new data when it can, and otherwise returns to the entry cell', () => {
  const layout = weekdayLayout(year({}, '2026-11-01', '2026-11-30'));
  assert.deepEqual(clampPosition(layout, { row: 2, col: 9 }), { row: 2, col: 3 });
  assert.deepEqual(clampPosition(layout, null), { row: 0, col: 0 });
  const calendar = calendarLayout(year());
  assert.deepEqual(clampPosition(calendar, { row: 0, col: 0 }), { row: 1, col: 52 }, 'a placeholder is not a position');
});

test('token activity answers are checked before the page uses them', () => {
  const body = { measure: 'output_tokens', view: 'open', tz: 'UTC', from: FROM, to: TO, days: [{ date: TO, tokens: 5 }], total: 5, hidden: false };
  assert.deepEqual(validateTokenActivity(body), body);
  assert.deepEqual(validateTokenActivity({ ...body, days: null, total: undefined }).days, []);
  assert.equal(validateTokenActivity({ ...body, total: undefined }).total, 5);
  for (const bad of [null, [], { ...body, view: 'other' }, { ...body, from: 'yesterday' }, { ...body, days: [{ date: TO }] }, { ...body, days: [{ date: TO, tokens: -1 }] }, { user: {}, repositories: [] }]) {
    assert.throws(() => validateTokenActivity(bad), /Invalid token activity/);
  }
});

// --- The profile section, rendered with its answer already in the cache.

const alice: User = { id: 'alice-id', username: 'alice', name: 'Alice', email: 'alice@example.test', show_token_activity: true };

function answer(overrides: Partial<TokenActivityBody> = {}): TokenActivityBody {
  return {
    measure: 'output_tokens', view: 'uploader', tz: 'UTC', from: FROM, to: TO,
    days: [{ date: '2026-11-02', tokens: 1_234_567 }, { date: '2026-11-29', tokens: 40_000 }, { date: TO, tokens: 2_500 }],
    total: 1_277_067, hidden: false, ...overrides,
  };
}

function render(options: { body?: TokenActivityBody; me?: User | null; isSelf?: boolean; locale?: 'en' | 'ko'; view?: string } = {}): string {
  const me = options.me === undefined ? alice : options.me;
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], me);
  if (options.body) client.setQueryData(tokenActivityKey('alice', browserTimeZone(), me?.id), options.body);
  const stored: Record<string, string> = options.view ? { 'cxt.heatmapView': options.view } : {};
  const globals = globalThis as { localStorage?: unknown };
  globals.localStorage = { getItem: (key: string) => stored[key] ?? null, setItem: () => {}, removeItem: () => {} };
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { languages: [options.locale ?? 'en'] } });
  // React reports what it dislikes on the console (a layout effect where it renders to a
  // string, a missing key) and renders anyway, and the runner does not fail on it: this does.
  const reports: unknown[][] = [];
  const console_ = { error: console.error, warn: console.warn };
  console.error = (...args: unknown[]) => void reports.push(args);
  console.warn = (...args: unknown[]) => void reports.push(args);
  let html: string;
  try {
    html = renderToStaticMarkup(
      createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, createElement(TokenActivity, { username: 'alice', isSelf: options.isSelf ?? true }))),
    );
  } finally {
    Object.assign(console, console_);
    delete globals.localStorage;
  }
  assert.deepEqual(reports, [], 'React reports nothing while it renders the section');
  return html;
}

const count = (html: string, pattern: RegExp) => (html.match(pattern) ?? []).length;
const text = (html: string) => html.replace(/<[^>]+>/g, ' ').replace(/&#x27;/g, "'").replace(/&quot;/g, '"').replace(/&amp;/g, '&').replace(/\s+/g, ' ');

test('the profile section shows four stats, one tab stop and no live regions (en)', () => {
  const html = render({ body: answer() });
  const page = text(html);
  assert.match(page, new RegExp(en.profile.tokens.heading));
  assert.equal(count(html, /<dt>/g), 4);
  for (const label of [en.heatmap.statTotal, en.heatmap.statActive, en.heatmap.statLongest, en.heatmap.statCurrent]) assert.match(page, new RegExp(label));
  assert.equal(count(html, /role="gridcell"/g), 371);
  assert.equal(count(html, /tabindex="0"/g), 1);
  assert.match(html, /data-date="2026-11-30" tabindex="0"/, 'the tab stop is the last day');
  assert.doesNotMatch(html, /role="(status|alert)"/);
  assert.doesNotMatch(html, /count-badge|profile-section-head/);
  assert.match(page, /1,277,067 output tokens in the last year/);
  assert.match(html, new RegExp(`title="1,277,067"`));
  assert.match(page, new RegExp(new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 }).format(1_277_067)));
  assert.match(page, /Current streak 2 days/);
  assert.match(page, /Longest streak 2 days/);
  assert.match(html, /aria-label="1,234,567 output tokens on Monday, November 2, 2026"/);
  assert.match(html, /aria-label="No tokens on Sunday, November 1, 2026"/);
  assert.match(html, /aria-label="2,500 output tokens on Monday, November 30, 2026"/);
  assert.match(page, new RegExp(en.profile.tokens.scopeSelf));
  assert.doesNotMatch(page, /segments push --usage/, 'the empty hint is for an empty year only');
  assert.match(html, /role="grid" aria-label="Output tokens per day from Dec 1, 2025 to Nov 30, 2026"/);
  assert.equal(count(html, /data-level="4"/g), 2, 'the largest day in the grid and in the legend');
  assert.match(html, /class="ds-tip heatmap-tip" aria-hidden="true"/);
});

test('the profile section speaks Korean with Korean number and date formats', () => {
  const html = render({ body: answer(), locale: 'ko' });
  const page = text(html);
  assert.match(page, new RegExp(ko.profile.tokens.heading));
  assert.match(page, new RegExp(ko.heatmap.statTotal));
  const compact = new Intl.NumberFormat('ko', { notation: 'compact', maximumFractionDigits: 1 }).format(1_277_067);
  assert.match(page, new RegExp(compact.replace('.', '\\.')));
  const longDate = new Intl.DateTimeFormat('ko', { dateStyle: 'full', timeZone: 'UTC' }).format(new Date('2026-11-02T00:00:00Z'));
  assert.ok(html.includes(`aria-label="${longDate}: ${ko.profile.tokens.value.replace('{tokens}', '1,234,567')}"`));
  const days = ko.heatmap.days.replace('{count}', '2');
  assert.ok(page.includes(days));
  assert.ok(page.includes(ko.profile.tokens.summary.replace('{tokens}', '1,277,067')));
  assert.equal(count(html, /tabindex="0"/g), 1);
});

test('the profile section hides itself for visitors with nothing to see, and helps its owner start', () => {
  const open = answer({ view: 'open' });
  assert.equal(render({ body: { ...open, days: [], total: 0 }, isSelf: false, me: null }), '', 'no activity');
  assert.equal(render({ body: { ...open, days: [], total: 0, hidden: true }, isSelf: false, me: null }), '', 'shown to nobody else');
  assert.equal(render({ isSelf: false, me: null }), '', 'a visitor sees no placeholder while it loads');
  const visitor = text(render({ body: open, isSelf: false, me: null }));
  assert.match(visitor, new RegExp(en.profile.tokens.scopeOther));
  assert.doesNotMatch(visitor, /Change who sees this/);

  const loading = render({});
  assert.match(loading, /aria-busy="true"/);
  assert.match(loading, /class="ds-sk [^"]*" aria-hidden="true"/);
  assert.doesNotMatch(text(loading), /\b0\b/, 'a number that is not read is never 0');
  assert.doesNotMatch(loading, /role="(status|alert)"/);

  const empty = render({ body: answer({ days: [], total: 0 }) });
  const page = text(empty);
  assert.match(empty, /<code>cxt segments push --usage<\/code>/);
  assert.match(page, /cxt 0\.3\.4 or later/);
  assert.equal(count(empty, /data-level="0"/g), 365 + 1, 'every day is empty, and the legend starts at empty');
  assert.match(page, /Total 0/);
  assert.match(page, /Current streak 0 days/);

  const hidden = text(render({ body: answer(), me: { ...alice, show_token_activity: false } }));
  assert.match(hidden, new RegExp(en.profile.tokens.scopeHidden));
});

test('whose view it is comes from the answer, not from what the page knows about the viewer', () => {
  // The server knows the viewer from the cookie: the page may not know yet, or may guess wrong.
  const own = render({ body: answer({ view: 'uploader' }), isSelf: false, me: null });
  assert.ok(text(own).includes(en.profile.tokens.scopeSelf), 'the owner copy');
  assert.match(own, new RegExp(`<a [^>]*href="/settings/account"[^>]*>${en.profile.tokens.settings}</a>`), 'with the way to the setting');
  const ownEmpty = render({ body: answer({ view: 'uploader', days: [], total: 0 }), isSelf: false, me: null });
  assert.match(ownEmpty, /<code>cxt segments push --usage<\/code>/, 'an empty year still helps its owner start');

  const visitor = render({ body: answer({ view: 'open' }), isSelf: true });
  assert.ok(text(visitor).includes(en.profile.tokens.scopeOther), 'the visitor copy');
  assert.ok(!visitor.includes(en.profile.tokens.settings), 'and no way to a setting that is not theirs');
  assert.equal(render({ body: answer({ view: 'open', days: [], total: 0 }), isSelf: true }), '', 'a visitor with nothing to see sees nothing');
  assert.equal(render({ body: answer({ view: 'open', hidden: true, days: [], total: 0 }), isSelf: true }), '');
});

test('the section asks once it knows who is asking, and keeps the answer under that viewer', () => {
  const waiting = tokenActivityQuery('alice', 'Asia/Seoul', { isPending: true, data: undefined });
  assert.equal(waiting.enabled, false, 'no request while the account loads: its cookie-bearing answer would be kept under the anonymous key');
  const signedIn = tokenActivityQuery('alice', 'Asia/Seoul', { isPending: false, data: alice });
  assert.equal(signedIn.enabled, true);
  assert.deepEqual(signedIn.queryKey, ['publicUser', 'alice', 'tokenActivity', 'Asia/Seoul', 'alice-id']);
  const anonymous = tokenActivityQuery('alice', 'Asia/Seoul', { isPending: false, data: null });
  assert.equal(anonymous.enabled, true, 'a visitor who is not signed in is known too');
  assert.deepEqual(anonymous.queryKey, ['publicUser', 'alice', 'tokenActivity', 'Asia/Seoul', 'anonymous']);
});

test('the weekdays and months views have a row header per row', () => {
  const weekdays = render({ body: answer(), view: 'weekdays' });
  assert.equal(count(weekdays, /role="rowheader"/g), 7);
  assert.equal(count(weekdays, /role="gridcell"/g), 365);
  assert.equal(count(weekdays, /tabindex="0"/g), 1);
  assert.match(weekdays, /aria-label="Monday: 1,237,067 output tokens, 2 active days"/);
  assert.match(weekdays, /checked="" value="weekdays"|value="weekdays" checked=""/);
  const months = render({ body: answer(), view: 'months' });
  assert.equal(count(months, /role="row"/g), 12);
  assert.equal(count(months, /role="gridcell"/g), 3, 'only active days stand in the stacks');
  assert.match(months, /aria-label="November 2026: 1,277,067 output tokens, 3 active days"/);
  assert.match(months, /aria-label="December 2025: No tokens, 0 active days"/);
  assert.equal(count(render({ body: answer(), view: 'nonsense' }), /role="gridcell"/g), 371, 'an unknown stored view falls back to the calendar');
});

test('the range in the summary follows the answer', () => {
  const page = text(render({ body: answer({ from: '2026-01-01' }) }));
  assert.match(page, /1,277,067 output tokens from Jan 1, 2026 to Nov 30, 2026/);
  const one = text(render({ body: answer({ days: [{ date: TO, tokens: 1 }], total: 1 }) }));
  assert.match(one, /1 output token in the last year/);
  assert.equal(TOKEN_ACTIVITY_DAYS, 365);
});

// Keeps the heatmap's day arithmetic honest about the days it was given.
const sample: HeatDay[] = year({ [TO]: 1 });
assert.equal(sample.length, TOKEN_ACTIVITY_DAYS);
