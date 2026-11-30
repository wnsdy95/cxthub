// The arithmetic behind the activity heatmap: days, levels, stats, the three layouts
// and the keyboard model. Pure and free of React and the DOM, so it is unit-tested in Node.
//
// A day is an integer: the number of days since 1970-01-01, read from a `YYYY-MM-DD`
// string as a UTC date. No local `Date` is ever made, so the browser's own zone and
// its daylight-saving changes cannot move a day: the server already bucketed the
// values into the viewer's local dates.

const DAY_MS = 86_400_000;

export interface HeatInput {
  date: string;
  value: number;
  estimated?: boolean;
}

export interface HeatDay {
  day: number;
  date: string;
  value: number;
  estimated: boolean;
}

/** The day number of a `YYYY-MM-DD` date, or NaN when the text is not a real date. */
export function dayNumber(date: string): number {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date);
  if (!match) return NaN;
  const [year, month, day] = [Number(match[1]), Number(match[2]), Number(match[3])];
  const ms = Date.UTC(year, month - 1, day);
  const back = new Date(ms);
  if (back.getUTCFullYear() !== year || back.getUTCMonth() !== month - 1 || back.getUTCDate() !== day) return NaN;
  return Math.round(ms / DAY_MS);
}

export function dateOf(day: number): string {
  return new Date(day * DAY_MS).toISOString().slice(0, 10);
}

/** A UTC instant inside the day, for `Intl.DateTimeFormat(..., { timeZone: 'UTC' })`. */
export function instantOf(day: number): Date {
  return new Date(day * DAY_MS);
}

/** 0 = Sunday … 6 = Saturday. Day 0 (1970-01-01) was a Thursday. */
export function weekdayOf(day: number): number {
  return (((day + 4) % 7) + 7) % 7;
}

/** The first day of the week holding `day`, for weeks that start on `weekStart`. */
export function weekStartOf(day: number, weekStart = 0): number {
  return day - ((weekdayOf(day) - weekStart + 7) % 7);
}

/** Every day from `from` to `to`, both included, with the values of `sparse` (missing days are 0). */
export function buildDays(sparse: readonly HeatInput[], from: string, to: string): HeatDay[] {
  const first = dayNumber(from);
  const last = dayNumber(to);
  if (!Number.isFinite(first) || !Number.isFinite(last) || last < first) return [];
  const values = new Map<number, { value: number; estimated: boolean }>();
  for (const item of sparse) {
    const day = dayNumber(item.date);
    if (!Number.isFinite(day) || day < first || day > last) continue;
    const value = Number.isFinite(item.value) && item.value > 0 ? item.value : 0;
    const known = values.get(day);
    values.set(day, { value: (known?.value ?? 0) + value, estimated: Boolean(known?.estimated || item.estimated) });
  }
  const days: HeatDay[] = [];
  for (let day = first; day <= last; day++) {
    const known = values.get(day);
    days.push({ day, date: dateOf(day), value: known?.value ?? 0, estimated: known?.estimated ?? false });
  }
  return days;
}

// ── Levels ────────────────────────────────────────────────────────────

/** Upper bounds of levels 1, 2 and 3; anything above the last is level 4. */
export type Thresholds = readonly [number, number, number];

function quantile(sorted: readonly number[], p: number): number {
  const at = (sorted.length - 1) * p;
  const low = Math.floor(at);
  const high = Math.ceil(at);
  return sorted[low] + (sorted[high] - sorted[low]) * (at - low);
}

/**
 * Levels adapt to the person's own scale: the quartiles of the non-zero values.
 * Fewer than four distinct values go onto the top levels in ascending order, so the
 * largest day is always level 4. Ties at the top would otherwise push the largest
 * days below level 4; the last bound then drops to the next lower distinct value.
 */
export function levelThresholds(values: readonly number[]): Thresholds {
  const sorted = values.filter((value) => value > 0).sort((a, b) => a - b);
  const distinct = [...new Set(sorted)];
  const none = -Infinity;
  if (distinct.length === 0) return [none, none, none];
  if (distinct.length === 1) return [none, none, none];
  if (distinct.length === 2) return [none, none, distinct[0]];
  if (distinct.length === 3) return [none, distinct[0], distinct[1]];
  const max = distinct[distinct.length - 1];
  let t3 = quantile(sorted, 0.75);
  if (t3 >= max) t3 = distinct[distinct.length - 2];
  const t2 = Math.min(quantile(sorted, 0.5), t3);
  const t1 = Math.min(quantile(sorted, 0.25), t2);
  return [t1, t2, t3];
}

export function levelOf(value: number, thresholds: Thresholds): 0 | 1 | 2 | 3 | 4 {
  if (!(value > 0)) return 0;
  if (value <= thresholds[0]) return 1;
  if (value <= thresholds[1]) return 2;
  if (value <= thresholds[2]) return 3;
  return 4;
}

// ── Stats ─────────────────────────────────────────────────────────────

export interface HeatStats {
  total: number;
  activeDays: number;
  longestStreak: number;
  currentStreak: number;
}

/**
 * Totals over the days given (ascending and consecutive, as `buildDays` makes them).
 * The current streak is the run of active days that ends at `today`; while `today` has
 * nothing yet, the run that ends the day before still counts, because the day is not over.
 */
export function stats(days: readonly HeatDay[], today: number): HeatStats {
  let total = 0;
  let activeDays = 0;
  let longestStreak = 0;
  let run = 0;
  const active = new Set<number>();
  for (const day of days) {
    total += day.value;
    if (day.value > 0) {
      activeDays++;
      active.add(day.day);
      run++;
      longestStreak = Math.max(longestStreak, run);
    } else {
      run = 0;
    }
  }
  let currentStreak = 0;
  let cursor = active.has(today) ? today : today - 1;
  while (active.has(cursor)) {
    currentStreak++;
    cursor--;
  }
  return { total, activeDays, longestStreak, currentStreak };
}

// ── Layouts ───────────────────────────────────────────────────────────
//
// Every layout is a list of ARIA rows of cells; a cell is a day or an empty
// placeholder (null) that takes no focus and has no color. A position is
// { row, col } in those ARIA terms.

export type HeatmapView = 'calendar' | 'weekdays' | 'months';
export const HEATMAP_VIEWS: readonly HeatmapView[] = ['calendar', 'weekdays', 'months'];

export interface Position {
  row: number;
  col: number;
}

export interface LayoutRow {
  key: string;
  /** The weekday (0 = Sunday) or the first day of the month, for the row's header. */
  head: number;
  total: number;
  active: number;
  cells: (HeatDay | null)[];
}

export interface MonthLabel {
  col: number;
  /** A day inside the month, to format its name. */
  day: number;
}

export interface CalendarLayout {
  kind: 'calendar';
  rows: LayoutRow[];
  weeks: number;
  /** The first day of column 0 (the week start on or before the first day). */
  start: number;
  first: number;
  last: number;
  months: MonthLabel[];
}

export interface WeekdayLayout {
  kind: 'weekdays';
  rows: LayoutRow[];
}

export interface MonthLayout {
  kind: 'months';
  rows: LayoutRow[];
  /** The height of the tallest stack, in squares. */
  stackRows: number;
}

export type Layout = CalendarLayout | WeekdayLayout | MonthLayout;

/** Months view: a month's active days stand in a stack this many squares wide. */
export const MONTH_STACK_WIDTH = 2;
/** Calendar: a month label is skipped when it would sit fewer columns than this after the previous one. */
const LABEL_SPACING = 3;

function sum(days: readonly HeatDay[]) {
  let total = 0;
  let active = 0;
  for (const day of days) {
    total += day.value;
    if (day.value > 0) active++;
  }
  return { total, active };
}

/** Weeks as columns and weekdays as rows, oldest week first; empty cells before the first and after the last day. */
export function calendarLayout(days: readonly HeatDay[], weekStart = 0): CalendarLayout {
  if (days.length === 0) return { kind: 'calendar', rows: [], weeks: 0, start: 0, first: 0, last: -1, months: [] };
  const first = days[0].day;
  const last = days[days.length - 1].day;
  const start = weekStartOf(first, weekStart);
  const weeks = Math.floor((last - start) / 7) + 1;
  const byDay = new Map(days.map((day) => [day.day, day]));
  const rows: LayoutRow[] = [];
  for (let row = 0; row < 7; row++) {
    const cells: (HeatDay | null)[] = [];
    for (let col = 0; col < weeks; col++) cells.push(byDay.get(start + col * 7 + row) ?? null);
    const present = cells.filter((cell): cell is HeatDay => cell !== null);
    rows.push({ key: `weekday-${row}`, head: (weekStart + row) % 7, ...sum(present), cells });
  }
  // A label goes above the first column that holds the 1st of a month.
  const labels: MonthLabel[] = [];
  for (let col = 0; col < weeks; col++) {
    for (let row = 0; row < 7; row++) {
      const day = start + col * 7 + row;
      if (day < first || day > last || dateOf(day).slice(8) !== '01') continue;
      const previous = labels[labels.length - 1];
      if (col <= weeks - LABEL_SPACING && (!previous || col - previous.col >= LABEL_SPACING)) labels.push({ col, day });
    }
  }
  // The month the range starts in gets a label too when it has room before the next one.
  if (dateOf(first).slice(8) !== '01' && (labels.length === 0 || labels[0].col >= LABEL_SPACING)) labels.unshift({ col: 0, day: first });
  return { kind: 'calendar', rows, weeks, start, first, last, months: labels };
}

function byValueThenDate(a: HeatDay, b: HeatDay) {
  return b.value - a.value || a.day - b.day;
}

/** One row per weekday; each holds every day of that weekday, the largest first, so a row reads as a bar. */
export function weekdayLayout(days: readonly HeatDay[], weekStart = 0): WeekdayLayout {
  const rows: LayoutRow[] = [];
  for (let row = 0; row < 7; row++) {
    const weekday = (weekStart + row) % 7;
    const cells = days.filter((day) => weekdayOf(day.day) === weekday).sort(byValueThenDate);
    rows.push({ key: `weekday-${weekday}`, head: weekday, ...sum(cells), cells });
  }
  return { kind: 'weekdays', rows };
}

/** One row (drawn as a column) per calendar month; only its active days, the largest first, stacked from the bottom. */
export function monthLayout(days: readonly HeatDay[]): MonthLayout {
  const rows: LayoutRow[] = [];
  for (const day of days) {
    const key = day.date.slice(0, 7);
    let row = rows[rows.length - 1];
    if (!row || row.key !== key) {
      row = { key, head: day.day, total: 0, active: 0, cells: [] };
      rows.push(row);
    }
    row.total += day.value;
    if (day.value > 0) {
      row.active++;
      row.cells.push(day);
    }
  }
  for (const row of rows) row.cells.sort((a, b) => byValueThenDate(a as HeatDay, b as HeatDay));
  const stackRows = Math.max(1, ...rows.map((row) => Math.ceil(row.cells.length / MONTH_STACK_WIDTH)));
  return { kind: 'months', rows, stackRows };
}

export function layoutFor(view: HeatmapView, days: readonly HeatDay[], weekStart = 0): Layout {
  if (view === 'weekdays') return weekdayLayout(days, weekStart);
  if (view === 'months') return monthLayout(days);
  return calendarLayout(days, weekStart);
}

export function cellAt(layout: Layout, position: Position | null): HeatDay | null {
  if (!position) return null;
  return layout.rows[position.row]?.cells[position.col] ?? null;
}

/** Where the calendar holds `day`, or null outside its days. */
export function calendarPosition(layout: CalendarLayout, day: number): Position | null {
  if (day < layout.first || day > layout.last) return null;
  const offset = day - layout.start;
  return { row: offset % 7, col: Math.floor(offset / 7) };
}

/** The cell a keyboard user lands on when the grid takes focus: the last day in the calendar, else the first cell. */
export function entryPosition(layout: Layout): Position | null {
  if (layout.kind === 'calendar') return calendarPosition(layout, layout.last);
  const row = layout.rows.findIndex((entry) => entry.cells.length > 0);
  return row < 0 ? null : { row, col: 0 };
}

/** The same cell if it still exists, else the nearest one in its row, else the entry cell. */
export function clampPosition(layout: Layout, position: Position | null): Position | null {
  if (position && cellAt(layout, position)) return position;
  if (position && layout.kind !== 'calendar') {
    const cells = layout.rows[position.row]?.cells ?? [];
    if (cells.length > 0) return { row: position.row, col: Math.min(position.col, cells.length - 1) };
  }
  return entryPosition(layout);
}

export interface KeyInput {
  key: string;
  ctrlKey?: boolean;
  metaKey?: boolean;
}

/** The keys `move` handles; the component lets every other key through. */
export const MOVE_KEYS = new Set(['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End', 'PageUp', 'PageDown']);

/**
 * The keyboard model. Returns the new position, or the same one when the key
 * leads nowhere (an edge, a placeholder). Arrow keys follow what is seen:
 *
 * - Calendar: ←/→ the previous/next week, ↑/↓ the previous/next day, Home/End the
 *   first/last week on the same weekday, Ctrl+Home/End the first/last day,
 *   PageUp/PageDown four weeks back/ahead.
 * - Weekdays: ←/→ within the row, ↑/↓ the same place in the weekday above/below
 *   (clamped to that row's end), Home/End the row's start/end.
 * - Months: each month is an ARIA row drawn as a column, a stack two squares wide
 *   that grows from the bottom. ↑/↓ move a square up/down the stack; ←/→ move to
 *   the other square of the pair, then on to the previous/next month at the same
 *   height (clamped), skipping months with no active day; Home/End go to the
 *   first/last month. This departs from the usual grid keys on purpose, so the
 *   keys match the picture rather than the ARIA rows.
 */
export function move(layout: Layout, position: Position, input: KeyInput): Position {
  const ctrl = Boolean(input.ctrlKey || input.metaKey);
  if (layout.kind === 'calendar') return moveCalendar(layout, position, input.key, ctrl);
  if (layout.kind === 'weekdays') return moveWeekdays(layout, position, input.key, ctrl);
  return moveMonths(layout, position, input.key);
}

function moveCalendar(layout: CalendarLayout, position: Position, key: string, ctrl: boolean): Position {
  const here = cellAt(layout, position);
  if (!here) return position;
  const row = layout.rows[position.row].cells;
  const firstCol = row.findIndex((cell) => cell !== null);
  let lastCol = row.length - 1;
  while (lastCol > 0 && row[lastCol] === null) lastCol--;
  const at = (day: number) => calendarPosition(layout, day) ?? position;
  const inRow = (col: number) => (row[col] ? { row: position.row, col } : position);
  switch (key) {
    case 'ArrowLeft': return inRow(position.col - 1);
    case 'ArrowRight': return inRow(position.col + 1);
    case 'ArrowUp': return at(here.day - 1);
    case 'ArrowDown': return at(here.day + 1);
    case 'Home': return ctrl ? at(layout.first) : { row: position.row, col: firstCol };
    case 'End': return ctrl ? at(layout.last) : { row: position.row, col: lastCol };
    case 'PageUp': return { row: position.row, col: Math.max(firstCol, position.col - 4) };
    case 'PageDown': return { row: position.row, col: Math.min(lastCol, position.col + 4) };
    default: return position;
  }
}

function filledRows(layout: Layout): number[] {
  return layout.rows.flatMap((row, index) => (row.cells.length > 0 ? [index] : []));
}

function moveWeekdays(layout: WeekdayLayout, position: Position, key: string, ctrl: boolean): Position {
  const cells = layout.rows[position.row]?.cells ?? [];
  if (!cells[position.col]) return position;
  const rows = filledRows(layout);
  const index = rows.indexOf(position.row);
  const toRow = (row: number | undefined): Position => {
    if (row === undefined) return position;
    return { row, col: Math.min(position.col, layout.rows[row].cells.length - 1) };
  };
  switch (key) {
    case 'ArrowLeft': return { row: position.row, col: Math.max(0, position.col - 1) };
    case 'ArrowRight': return { row: position.row, col: Math.min(cells.length - 1, position.col + 1) };
    case 'ArrowUp': return toRow(rows[index - 1]);
    case 'ArrowDown': return toRow(rows[index + 1]);
    case 'Home': return ctrl ? { row: rows[0], col: 0 } : { row: position.row, col: 0 };
    case 'End': {
      if (!ctrl) return { row: position.row, col: cells.length - 1 };
      const row = rows[rows.length - 1];
      return { row, col: layout.rows[row].cells.length - 1 };
    }
    default: return position;
  }
}

function moveMonths(layout: MonthLayout, position: Position, key: string): Position {
  const cells = layout.rows[position.row]?.cells ?? [];
  if (!cells[position.col]) return position;
  const rows = filledRows(layout);
  const index = rows.indexOf(position.row);
  const height = Math.floor(position.col / MONTH_STACK_WIDTH);
  const side = position.col % MONTH_STACK_WIDTH;
  const toMonth = (row: number | undefined, wantSide: number): Position => {
    if (row === undefined) return position;
    const length = layout.rows[row].cells.length;
    return { row, col: Math.min(height * MONTH_STACK_WIDTH + wantSide, length - 1) };
  };
  switch (key) {
    case 'ArrowUp': return position.col + MONTH_STACK_WIDTH < cells.length ? { row: position.row, col: position.col + MONTH_STACK_WIDTH } : position;
    case 'ArrowDown': return position.col - MONTH_STACK_WIDTH >= 0 ? { row: position.row, col: position.col - MONTH_STACK_WIDTH } : position;
    case 'ArrowRight':
      if (side < MONTH_STACK_WIDTH - 1 && position.col + 1 < cells.length) return { row: position.row, col: position.col + 1 };
      return toMonth(rows[index + 1], 0);
    case 'ArrowLeft':
      if (side > 0) return { row: position.row, col: position.col - 1 };
      return toMonth(rows[index - 1], MONTH_STACK_WIDTH - 1);
    case 'Home': return toMonth(rows[0], side);
    case 'End': return toMonth(rows[rows.length - 1], side);
    default: return position;
  }
}
