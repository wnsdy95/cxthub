// The divider between the commits and what is open (SPEC.md section 23). Its line is always there. Its handle is the
// thumb of the list's scrollbar, which comes to the middle of the line when it is wanted and goes back: one piece, not
// two that fade. Where the panes stand is the caller's; this moves the piece and says what the pointer does.
import { Bar, drawElsewhere, sharp, token } from './scrollbars';

export interface DividerParts {
  /** The line, in which the thumb is drawn. */
  line: HTMLElement;
  list: HTMLElement;
  detail: HTMLElement;
  /** The pointer drags the line's left edge to this place in the window. */
  drag: (left: number) => void;
  drop: () => void;
  reset: () => void;
}

export function startDivider({ line, list, detail, drag, drop, reset }: DividerParts): () => void {
  const hover = window.matchMedia('(hover: hover) and (pointer: fine)');
  const less = window.matchMedia('(prefers-reduced-motion: reduce)'), forced = window.matchMedia('(forced-colors: active)');
  const bar = new Bar(list, false);
  const { el, halo, core } = bar;
  const stop = new AbortController();
  const on = { signal: stop.signal };
  line.append(el);
  const forget = drawElsewhere(bar);
  const read = () => ({
    width: token('--divider-handle-width'), length: token('--divider-handle-length'), halo: token('--divider-halo-width'), intent: token('--divider-show-delay'),
    line: token('--border-width-hairline'), out: token('--duration-slow'), back: token('--duration-base'),
    ease: getComputedStyle(document.documentElement).getPropertyValue('--easing-in-out').trim(),
  });
  let sizes = read();
  let running: Animation[] = [];
  /** Whether the piece is the handle, or on its way to be. */
  let handle = false;
  let moving = false;
  let dragging = false;
  let waiting = 0;

  const sized = (part: HTMLElement, width: number, length: number, rim: number) => {
    const own = part === halo ? 2 * bar.tokens.halo : 0;
    return `${(width + 2 * rim) / (bar.tokens.width + own)} ${length ? (length + 2 * rim) / (bar.tokens.length + own) : 0}`;
  };
  const scaleNow = (part: HTMLElement) => { const value = getComputedStyle(part).scale; const [x, y] = value === 'none' ? ['1'] : value.split(' '); return `${x} ${y ?? x}`; };
  const shiftNow = () => { const value = getComputedStyle(el).translate; const [x, y] = value === 'none' ? [] : value.split(' '); return [parseFloat(x ?? '') || 0, parseFloat(y ?? '') || 0]; };
  const middle = () => bar.put(sharp(sizes.line / 2 + bar.tokens.inset + bar.tokens.width / 2), sharp((line.clientHeight - bar.tokens.length) / 2));
  /** Its size where it has no scrollbar to come from: nothing, out of the line; without hover, the quiet handle's. */
  const small = (): [string, string] => (hover.matches ? [sized(halo, sizes.line, 0, 0), sized(core, sizes.line, 0, 0)] : ['1 1', '1 1']);
  const cancel = () => { for (const animation of running) { animation.onfinish = null; animation.cancel(); } running = []; };
  const unwait = () => { window.clearTimeout(waiting); waiting = 0; };

  /** Without hover nobody could find it: a quiet handle stays, as large as the thumb. */
  const quiet = () => {
    bar.away = true;
    el.classList.add('is-on', 'is-away', 'is-quiet');
    halo.style.scale = core.style.scale = '';
    middle();
  };
  const arrived = () => {
    running = [];
    moving = false;
    if (handle) return;
    bar.away = bar.kept = false;
    el.classList.remove('is-away');
    if (!hover.matches) quiet();
    else if (!bar.scrolls()) bar.hide();
    else if (!bar.busy()) bar.rest(0);
  };
  /**
   * Brings the piece from the list's edge to the line, or back. The new place is set at once and an animation starts from
   * where the piece was, so it can turn around half-way, and a list that scrolls meanwhile does not disturb it.
   */
  const go = (out: boolean, time: number) => {
    unwait();
    if (handle === out && !moving) return;
    const grows = !bar.scrolls(), starts = !handle && !moving, was = shiftNow();
    let from: [string, string];
    if (starts && grows) { middle(); from = small(); } else {
      if (starts && !el.classList.contains('is-on')) bar.place();
      from = [scaleNow(halo), scaleNow(core)];
    }
    const x = bar.x + was[0], y = bar.y + was[1];
    cancel();
    handle = out;
    moving = bar.kept = true;
    bar.away = out || grows;
    el.classList.remove('is-quiet');
    el.classList.add('is-away');
    if (bar.away) middle(); else bar.place();
    const to = out ? [sized(halo, sizes.width, sizes.length, sizes.halo), sized(core, sizes.width, sizes.length, 0)] : grows ? small() : ['1 1', '1 1'];
    halo.style.scale = to[0];
    core.style.scale = to[1];
    bar.show();
    if (!time || typeof el.animate !== 'function') { arrived(); return; }
    const how = { duration: time, easing: sizes.ease };
    running = [
      el.animate({ translate: [`${x - bar.x}px ${y - bar.y}px`, '0px 0px'] }, how),
      halo.animate({ scale: [from[0], to[0]] }, how),
      core.animate({ scale: [from[1], to[1]] }, how),
    ];
    running[0].onfinish = arrived;
  };
  /** The start, and again when the way of pointing or the wish for less motion changes. */
  const settle = () => {
    cancel();
    unwait();
    sizes = read();
    handle = moving = bar.away = bar.kept = false;
    el.classList.remove('is-on', 'is-away', 'is-quiet');
    halo.style.scale = core.style.scale = '';
    if (!hover.matches) quiet();
  };
  settle();
  for (const query of [hover, less, forced]) query.addEventListener('change', settle, on);
  const resized = new ResizeObserver(() => { if (bar.away) middle(); });
  resized.observe(line);

  const focused = () => line.matches(':focus-visible');
  const off = () => { unwait(); if (handle && !dragging && !focused()) go(false, sizes.back); };
  line.addEventListener('pointerover', (event) => {
    if (event.pointerType === 'touch') return;
    // A thumb that shows because the list scrolls keeps the pointer while it is on it; everywhere else it is the divider.
    if (el.contains(event.target as Node)) { unwait(); return; }
    if (handle || waiting) return;
    if (moving) go(true, sizes.out); else waiting = window.setTimeout(() => go(true, sizes.out), sizes.intent);
  }, on);
  line.addEventListener('pointerleave', (event) => { if (event.pointerType !== 'touch') off(); }, on);
  line.addEventListener('focus', () => { if (focused()) go(true, 0); }, on);
  line.addEventListener('blur', () => { if (handle && !dragging) go(false, 0); }, on);
  line.addEventListener('dblclick', (event) => { if (!el.contains(event.target as Node)) reset(); }, on);
  line.addEventListener('pointerdown', (event) => {
    if (event.button !== 0) return;
    event.preventDefault();
    line.setPointerCapture(event.pointerId);
    dragging = true;
    if (!handle) go(true, sizes.out);
    // It moves by as much as the pointer does, wherever the pointer took hold.
    const hold = event.clientX - line.getBoundingClientRect().left;
    const done = new AbortController();
    const move = (at: PointerEvent) => drag(at.clientX - hold);
    const up = (at: PointerEvent) => {
      done.abort();
      dragging = false;
      drop();
      const under = document.elementFromPoint(at.clientX, at.clientY);
      if (at.pointerType === 'touch' || !under || !line.contains(under)) off();
    };
    const until = { signal: done.signal };
    line.addEventListener('pointermove', move, until);
    line.addEventListener('pointerup', up, until);
    line.addEventListener('pointercancel', up, until);
  }, on);
  // What can be grabbed lies over both panes, so the wheel there goes to the one it is over.
  line.addEventListener('wheel', (event) => {
    if (event.clientX < line.getBoundingClientRect().left) { bar.wheel(event); return; }
    if (event.ctrlKey || !event.deltaY) return;
    event.preventDefault();
    detail.scrollTop += event.deltaY * (event.deltaMode === WheelEvent.DOM_DELTA_LINE ? token('--line-height-14') : event.deltaMode === WheelEvent.DOM_DELTA_PAGE ? detail.clientHeight : 1);
  }, { passive: false, signal: stop.signal });

  return () => { stop.abort(); resized.disconnect(); unwait(); cancel(); forget(); bar.stop(); };
}
