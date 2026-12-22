// A calendar heatmap of one value per day, in three views: the year as weeks
// (calendar), each weekday as a bar (weekdays), and each month as a stack of its
// active days (months). It knows nothing about what the value is: the caller names
// it through `describeValue`. Written for this app; the arithmetic is in
// ../activityHeatmap.ts. Styles are in ../ui/heatmap.css.
//
// Accessibility: one tab stop with roving focus over role="grid" cells, arrow keys
// as described at `move`, and one tooltip that repeats each cell's accessible
// name for sighted readers (so it is aria-hidden). The tooltip is fixed to the
// viewport outside the scroll box, so neither its overflow nor its edge fade clip it.
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type FocusEvent, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react';
import { useLocale, useT, type Locale } from '../i18n';
import {
  HEATMAP_VIEWS,
  MOVE_KEYS,
  buildDays,
  cellAt,
  clampPosition,
  dayNumber,
  instantOf,
  layoutFor,
  levelOf,
  levelThresholds,
  move,
  stats,
  type HeatDay,
  type HeatInput,
  type HeatmapView,
  type Layout,
  type Position,
} from '../activityHeatmap';

/** useLayoutEffect in the browser, useEffect where React renders to a string (it warns about the former there). */
export const useIsomorphicLayoutEffect = typeof window === 'undefined' ? useEffect : useLayoutEffect;

/** Whether the person asked for less motion; false where matchMedia is missing. */
export function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() => {
    try {
      return typeof window !== 'undefined' && Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)').matches);
    } catch {
      return false;
    }
  });
  useEffect(() => {
    let query: MediaQueryList | undefined;
    try {
      query = window.matchMedia?.('(prefers-reduced-motion: reduce)');
    } catch {
      return undefined;
    }
    if (!query) return undefined;
    const update = () => setReduced(query.matches);
    query.addEventListener?.('change', update);
    return () => query.removeEventListener?.('change', update);
  }, []);
  return reduced;
}

export interface HeatmapFormats {
  number: (value: number) => string;
  compact: (value: number) => string;
  longDate: (day: number) => string;
  mediumDate: (day: number) => string;
  monthShort: (day: number) => string;
  monthLong: (day: number) => string;
  weekdayShort: (weekday: number) => string;
  weekdayLong: (weekday: number) => string;
}

/** Day 3 (1970-01-04) was a Sunday: the day of a weekday, for formatting its name. */
const SUNDAY = 3;

/** Number and date formats in the UI language. Dates are day numbers, read in UTC so no zone moves them. */
export function heatmapFormats(locale: Locale): HeatmapFormats {
  const number = new Intl.NumberFormat(locale);
  const compact = new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 });
  const date = (options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(locale, { ...options, timeZone: 'UTC' });
  const longDate = date({ dateStyle: 'full' });
  const mediumDate = date({ dateStyle: 'medium' });
  const monthShort = date({ month: 'short' });
  const monthLong = date({ year: 'numeric', month: 'long' });
  const weekdayShort = date({ weekday: 'short' });
  const weekdayLong = date({ weekday: 'long' });
  return {
    number: (value) => number.format(value),
    compact: (value) => compact.format(value),
    longDate: (day) => longDate.format(instantOf(day)),
    mediumDate: (day) => mediumDate.format(instantOf(day)),
    monthShort: (day) => monthShort.format(instantOf(day)),
    monthLong: (day) => monthLong.format(instantOf(day)),
    weekdayShort: (weekday) => weekdayShort.format(instantOf(SUNDAY + weekday)),
    weekdayLong: (weekday) => weekdayLong.format(instantOf(SUNDAY + weekday)),
  };
}

export interface ActivityHeatmapProps {
  /** Values per day; days that are missing are zero. */
  days: readonly HeatInput[];
  /** The first and last day shown, `YYYY-MM-DD`, both included. */
  from: string;
  to: string;
  /** Controlled view; with `onViewChange`. Otherwise `defaultView` starts an uncontrolled one. */
  view?: HeatmapView;
  defaultView?: HeatmapView;
  onViewChange?: (view: HeatmapView) => void;
  /** 0 = Sunday. */
  weekStart?: number;
  /** The grid's accessible name. */
  label: string;
  /** The value in full words: "51,234 output tokens", "No tokens". */
  describeValue: (value: number) => string;
  /** The heading, above everything. */
  title?: ReactNode;
  /** A line beside the view switch. */
  summary?: ReactNode;
  /** A note beside the legend. */
  note?: ReactNode;
  className?: string;
}

const positionKey = (position: Position) => `${position.row}:${position.col}`;
const cssVars = (vars: Record<string, number>) => vars as CSSProperties;

function readPosition(target: EventTarget | null, grid: HTMLElement | null): Position | null {
  if (!(target instanceof Element) || !grid) return null;
  const cell = target.closest<HTMLElement>('[data-pos]');
  if (!cell || !grid.contains(cell)) return null;
  const [row, col] = (cell.dataset.pos ?? '').split(':').map(Number);
  return Number.isInteger(row) && Number.isInteger(col) ? { row, col } : null;
}

type Fade = 'none' | 'left' | 'right' | 'both';

function fadeOf(box: HTMLElement): Fade {
  const left = box.scrollLeft > 1;
  const right = box.scrollLeft + box.clientWidth < box.scrollWidth - 1;
  return left && right ? 'both' : left ? 'left' : right ? 'right' : 'none';
}

const TIP_GAP = 8;
const EDGE = 8;
/** Where the page starts under the sticky top bar: a tooltip above a cell must clear it. */
const barBottom = () => Math.max(0, document.querySelector('.app-bar')?.getBoundingClientRect().bottom ?? 0);

export function ActivityHeatmap({
  days: input,
  from,
  to,
  view: controlledView,
  defaultView = 'calendar',
  onViewChange,
  weekStart = 0,
  label,
  describeValue,
  title,
  summary,
  note,
  className,
}: ActivityHeatmapProps) {
  const t = useT();
  const locale = useLocale();
  const formats = useMemo(() => heatmapFormats(locale), [locale]);
  const reducedMotion = usePrefersReducedMotion();
  const ids = useId();
  const [ownView, setOwnView] = useState<HeatmapView>(defaultView);
  const view = controlledView ?? ownView;

  const days = useMemo(() => buildDays(input, from, to), [input, from, to]);
  const thresholds = useMemo(() => levelThresholds(days.map((day) => day.value)), [days]);
  const totals = useMemo(() => stats(days, dayNumber(to)), [days, to]);
  const layout = useMemo(() => layoutFor(view, days, weekStart), [view, days, weekStart]);

  const [active, setActive] = useState<Position | null>(null);
  const [hover, setHover] = useState<Position | null>(null);
  const [focused, setFocused] = useState(false);
  const [suppressed, setSuppressed] = useState(false);
  const position = clampPosition(layout, active);
  const tipPosition = hover ?? (focused && !suppressed ? position : null);
  const tipCell = cellAt(layout, tipPosition);
  // While the tooltip fades out it keeps saying what it said, rather than shrinking to an empty box.
  const lastTip = useRef<HeatDay | null>(null);
  if (tipCell) lastTip.current = tipCell;
  const tipText = tipCell ?? lastTip.current;

  const scrollRef = useRef<HTMLDivElement>(null);
  const gridRef = useRef<HTMLDivElement>(null);
  const tipRef = useRef<HTMLDivElement>(null);
  const [fade, setFade] = useState<Fade>('none');

  function chooseView(next: HeatmapView) {
    if (next === view) return;
    setActive(null);
    setHover(null);
    if (controlledView === undefined) setOwnView(next);
    onViewChange?.(next);
  }

  // The newest days are at the right in the calendar and months views, the heaviest
  // days at the left in the weekdays view: show that end first, without animation.
  useIsomorphicLayoutEffect(() => {
    const box = scrollRef.current;
    if (!box) return;
    box.scrollLeft = view === 'weekdays' ? 0 : box.scrollWidth;
    setFade(fadeOf(box));
  }, [view, days.length]);

  useEffect(() => {
    const box = scrollRef.current;
    if (!box) return undefined;
    const update = () => setFade(fadeOf(box));
    window.addEventListener('resize', update, { passive: true });
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(update);
    observer?.observe(box);
    return () => {
      window.removeEventListener('resize', update);
      observer?.disconnect();
    };
  }, []);

  // The tooltip follows the cell it describes: placed from the cell's box, above it
  // unless the topbar is in the way, kept inside the viewport, and placed again
  // whenever anything scrolls (scroll events do not bubble, so they are caught on the way down)
  // or the window is resized.
  const tipAt = useRef<Position | null>(null);
  tipAt.current = tipCell ? tipPosition : null;
  const placeTip = useCallback(() => {
    const tip = tipRef.current;
    const at = tipAt.current;
    const cell = at && gridRef.current?.querySelector<HTMLElement>(`[data-pos="${positionKey(at)}"]`);
    if (!tip || !cell) return;
    const rect = cell.getBoundingClientRect();
    const width = tip.offsetWidth;
    const height = tip.offsetHeight;
    let top = rect.top - TIP_GAP - height;
    if (top < barBottom() + EDGE) top = rect.bottom + TIP_GAP;
    const left = Math.min(Math.max(EDGE, rect.left + rect.width / 2 - width / 2), Math.max(EDGE, window.innerWidth - EDGE - width));
    tip.style.left = `${Math.round(left)}px`;
    tip.style.top = `${Math.round(top)}px`;
  }, []);
  const tipKey = tipCell && tipPosition ? `${view}:${positionKey(tipPosition)}:${tipCell.value}` : '';

  useIsomorphicLayoutEffect(() => {
    if (!tipKey) return undefined;
    placeTip();
    window.addEventListener('scroll', placeTip, { capture: true, passive: true });
    window.addEventListener('resize', placeTip, { passive: true });
    return () => {
      window.removeEventListener('scroll', placeTip, { capture: true });
      window.removeEventListener('resize', placeTip);
    };
  }, [placeTip, tipKey]);

  function focusCell(next: Position) {
    const cell = gridRef.current?.querySelector<HTMLElement>(`[data-pos="${positionKey(next)}"]`);
    if (!cell) return;
    cell.focus({ preventScroll: true });
    cell.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: reducedMotion ? 'auto' : 'smooth' });
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'Escape') {
      if (tipCell) {
        setSuppressed(true);
        setHover(null);
        event.stopPropagation();
      }
      return;
    }
    if (!MOVE_KEYS.has(event.key) || event.altKey || !position) return;
    event.preventDefault();
    const next = move(layout, position, event);
    setSuppressed(false);
    setHover(null);
    if (next.row !== position.row || next.col !== position.col) focusCell(next);
  }

  function onFocus(event: FocusEvent<HTMLDivElement>) {
    const next = readPosition(event.target, gridRef.current);
    if (!next || !cellAt(layout, next)) return;
    setFocused(true);
    setActive(next);
  }

  function onBlur(event: FocusEvent<HTMLDivElement>) {
    if (event.relatedTarget instanceof Node && gridRef.current?.contains(event.relatedTarget)) return;
    setFocused(false);
    setSuppressed(false);
  }

  function onPointerOver(event: PointerEvent<HTMLDivElement>) {
    const next = readPosition(event.target, gridRef.current);
    if (next && cellAt(layout, next)) {
      setSuppressed(false);
      setHover(next);
    } else setHover(null);
  }

  const cellName = (day: HeatDay) => t('heatmap.cell', { date: formats.longDate(day.day), value: describeValue(day.value) });
  const rowName = (name: string, total: number, active: number) => t('heatmap.rowSummary', { name, value: describeValue(total), count: active });

  function renderCell(day: HeatDay | null, at: Position) {
    if (!day) return <div key={positionKey(at)} role="gridcell" className="heatmap-cell" data-empty="" />;
    const isActive = position?.row === at.row && position.col === at.col;
    return (
      <div
        key={positionKey(at)}
        role="gridcell"
        className="heatmap-cell"
        data-pos={positionKey(at)}
        data-level={levelOf(day.value, thresholds)}
        data-date={day.date}
        tabIndex={isActive ? 0 : -1}
        aria-label={cellName(day)}
      />
    );
  }

  return (
    <div className={className ? `heatmap ds-hm ${className}` : 'heatmap ds-hm'} data-view={view}>
      {title}
      <div className="ds-row ds-row-end">
        {summary}
        <fieldset className="ds-seg heatmap-views">
          <legend className="ds-vh">{t('heatmap.views')}</legend>
          {HEATMAP_VIEWS.map((choice) => (
            <label key={choice}>
              <input type="radio" name={`${ids}-view`} value={choice} checked={view === choice} onChange={() => chooseView(choice)} />
              {t(choice === 'calendar' ? 'heatmap.viewCalendar' : choice === 'weekdays' ? 'heatmap.viewWeekdays' : 'heatmap.viewMonths')}
            </label>
          ))}
        </fieldset>
      </div>
      <dl className="ds-stats heatmap-stats">
        <div>
          <dt>{t('heatmap.statTotal')}</dt>
          <dd title={formats.number(totals.total)}>
            <span aria-hidden="true">{formats.compact(totals.total)}</span>
            <span className="ds-vh">{formats.number(totals.total)}</span>
          </dd>
        </div>
        <div>
          <dt>{t('heatmap.statActive')}</dt>
          <dd>{formats.number(totals.activeDays)}</dd>
        </div>
        <div>
          <dt>{t('heatmap.statLongest')}</dt>
          <dd>{t('heatmap.days', { count: totals.longestStreak })}</dd>
        </div>
        <div>
          <dt>{t('heatmap.statCurrent')}</dt>
          <dd>{t('heatmap.days', { count: totals.currentStreak })}</dd>
        </div>
      </dl>
      <div className="heatmap-body">
        {layout.kind === 'calendar' && (
          <div className="heatmap-axis" aria-hidden="true">
            {layout.rows.map((row) => (
              <span key={row.key}>{row.head % 2 === 1 ? formats.weekdayShort(row.head) : ''}</span>
            ))}
          </div>
        )}
        <div
          ref={scrollRef}
          className="heatmap-scroll"
          data-fade={fade}
          onScroll={(event) => setFade(fadeOf(event.currentTarget))}
        >
          {layout.kind === 'calendar' && (
            <div className="heatmap-month-labels" aria-hidden="true" style={cssVars({ '--heatmap-weeks': layout.weeks })}>
              {layout.months.map((month) => (
                <span key={month.col} style={{ gridColumn: month.col + 1 }}>{formats.monthShort(month.day)}</span>
              ))}
            </div>
          )}
          <div
            ref={gridRef}
            key={view}
            role="grid"
            aria-label={label}
            aria-describedby={`${ids}-keys`}
            className="heatmap-grid"
            data-view={view}
            style={layout.kind === 'calendar' ? cssVars({ '--heatmap-weeks': layout.weeks }) : layout.kind === 'months' ? cssVars({ '--heatmap-stack-rows': layout.stackRows }) : undefined}
            onKeyDown={onKeyDown}
            onFocus={onFocus}
            onBlur={onBlur}
            onPointerOver={onPointerOver}
            onPointerLeave={() => setHover(null)}
          >
            <GridRows layout={layout} formats={formats} rowName={rowName} renderCell={renderCell} />
          </div>
        </div>
      </div>
      <p id={`${ids}-keys`} className="ds-vh">{t('heatmap.keyboardHint')}</p>
      <div className="ds-hm-foot">
        {note}
        <div className="ds-hm-key heatmap-legend" aria-hidden="true">
          <span>{t('heatmap.less')}</span>
          {[0, 1, 2, 3, 4].map((level) => <span key={level} className="heatmap-cell" data-level={level} />)}
          <span>{t('heatmap.more')}</span>
        </div>
      </div>
      <div ref={tipRef} className="ds-tip heatmap-tip" aria-hidden="true" data-open={tipCell ? 'true' : 'false'}>
        {tipText && (
          <>
            <strong>{describeValue(tipText.value)}</strong>
            <span>{formats.longDate(tipText.day)}</span>
          </>
        )}
      </div>
    </div>
  );
}

function GridRows({ layout, formats, rowName, renderCell }: {
  layout: Layout;
  formats: HeatmapFormats;
  rowName: (name: string, total: number, active: number) => string;
  renderCell: (day: HeatDay | null, at: Position) => ReactNode;
}) {
  if (layout.kind === 'calendar') {
    return layout.rows.map((row, rowIndex) => (
      <div key={row.key} role="row" className="heatmap-row">
        {row.cells.map((cell, col) => renderCell(cell, { row: rowIndex, col }))}
      </div>
    ));
  }
  if (layout.kind === 'weekdays') {
    return layout.rows.map((row, rowIndex) => (
      <div key={row.key} role="row" className="heatmap-row">
        <div role="rowheader" className="heatmap-rowhead" aria-label={rowName(formats.weekdayLong(row.head), row.total, row.active)}>
          {formats.weekdayShort(row.head)} · {formats.compact(row.total)}
        </div>
        {row.cells.map((cell, col) => renderCell(cell, { row: rowIndex, col }))}
      </div>
    ));
  }
  return layout.rows.map((row, rowIndex) => (
    <div key={row.key} role="row" className="heatmap-month">
      <div role="rowheader" className="heatmap-month-name" aria-label={rowName(formats.monthLong(row.head), row.total, row.active)}>
        {formats.monthShort(row.head)}
      </div>
      <div role="presentation" className="heatmap-stack">
        {row.cells.map((cell, col) => renderCell(cell, { row: rowIndex, col }))}
      </div>
    </div>
  ));
}
