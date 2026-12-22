// The app's own scrollbar (SPEC.md section 57): a thumb without a track that shows while something scrolls. Scrolling
// stays the browser's; this only draws where it stands. One listener serves every area: when a box scrolls, its thumb is
// put beside it in the page, and taken out again once it has faded, so nothing is measured or kept while nothing moves.
// Where there is no hover, and in high contrast mode, the system's own bar stays and none of this runs.

const HOVER = '(hover: hover) and (pointer: fine)';
const FORCED = '(forced-colors: active)';
/** On <html> while the browser's bars are hidden in favor of the thumb. */
const OWN = 'own-bars';
/** Rows of tabs and chips have no thumb, it would lie on their words; a text field keeps the browser's bar. */
const WITHOUT = '.app-tabs, .ds-segsw-list, textarea, input, select';

/** The number in a token's value: pixels of a size, milliseconds of a time. The build shortens `800ms` to `.8s`. */
export function amount(value: string): number {
  return (parseFloat(value) || 0) * (/\ds\s*$/.test(value) ? 1000 : 1);
}

/** A token as a number: pixels of a size, milliseconds of a duration (0 under reduced motion). */
export function token(name: string): number {
  return amount(getComputedStyle(document.documentElement).getPropertyValue(name));
}

export interface Tokens { width: number; length: number; inset: number; halo: number; linger: number; fade: number }
function readTokens(): Tokens {
  return {
    width: token('--scrollbar-width'), length: token('--scrollbar-length'), inset: token('--scrollbar-inset'), halo: token('--scrollbar-halo-width'),
    linger: token('--scrollbar-hide-delay'), fade: token('--duration-base'),
  };
}

/** Whether the app draws the bars, and not the system. */
export const ownBars = (): boolean => document.documentElement.classList.contains(OWN);

/** Whole pixels of the screen, so that the thumb stays sharp. */
export function sharp(value: number): number {
  const ratio = window.devicePixelRatio || 1;
  return Math.round(value * ratio) / ratio;
}

/** Where the thumb stands along its way: `inset` from the corner at the start and at the end of the content. */
export function thumbPlace(position: number, range: number, view: number, { inset, length }: Pick<Tokens, 'inset' | 'length'>): number {
  const way = view - 2 * inset - length;
  return inset + way * Math.min(1, Math.max(0, position / (range || 1)));
}

/** The thumb of one box in one direction. */
export class Bar {
  readonly el = document.createElement('span');
  readonly halo = document.createElement('i');
  readonly core = document.createElement('i');
  tokens = readTokens();
  /** The divider has it, and says where it is. */
  away = false;
  /** On its way back from the divider: it must not hide yet. */
  kept = false;
  x = 0;
  y = 0;
  private timer = 0;
  private held = false;
  private dragged = false;

  /** `faded` is told when the thumb hides. */
  constructor(readonly box: Element, readonly sideways: boolean, private readonly faded: () => void = () => {}) {
    const { el } = this;
    el.className = `app-thumb${sideways ? ' app-thumb-x' : ''}`;
    el.setAttribute('aria-hidden', 'true');
    el.append(this.halo, this.core);
    el.addEventListener('pointerenter', () => { this.held = true; });
    el.addEventListener('pointerleave', () => { this.held = false; this.rest(this.tokens.linger); });
    el.addEventListener('mousedown', (event) => event.preventDefault());
    el.addEventListener('pointerdown', (event) => this.drag(event));
  }

  private get page(): boolean { return this.box === document.scrollingElement; }
  private get view(): number {
    if (this.sideways) return this.box.clientWidth;
    // The page's way ends above the band of the analytics choice.
    return this.box.clientHeight - (this.page ? token('--consent-height') : 0);
  }
  private get range(): number {
    return this.sideways ? this.box.scrollWidth - this.box.clientWidth : this.box.scrollHeight - this.box.clientHeight;
  }
  private get position(): number { return this.sideways ? this.box.scrollLeft : this.box.scrollTop; }
  private set position(value: number) { if (this.sideways) this.box.scrollLeft = value; else this.box.scrollTop = value; }

  scrolls(): boolean { return ownBars() && this.range > 1 && this.view > 2 * this.tokens.inset + this.tokens.length; }

  put(x: number, y: number): void {
    this.x = x;
    this.y = y;
    this.el.style.transform = `translate(${x}px,${y}px)`;
  }

  /** To where the box stands now. */
  place(): void {
    const at = sharp(thumbPlace(this.position, this.range, this.view, this.tokens));
    this.halo.style.scale = this.core.style.scale = '';
    if (this.sideways) this.put(at, 0); else this.put(0, at);
  }

  show(): void { this.el.classList.add('is-on'); }
  hide(): void { this.el.classList.remove('is-on'); this.faded(); }

  /** Hides it after a wait, unless something scrolls it, points at it or drags it by then. */
  rest(wait: number): void {
    window.clearTimeout(this.timer);
    this.timer = window.setTimeout(() => {
      this.timer = 0;
      if (!this.held && !this.dragged && !this.away && !this.kept) this.hide();
    }, wait);
  }
  busy(): boolean { return this.timer !== 0 || this.held || this.dragged; }

  /** The box scrolled. */
  scrolled(): void {
    if (!this.scrolls()) { if (!this.away && !this.kept) this.hide(); return; }
    if (!this.away) { this.place(); this.show(); }
    this.rest(this.tokens.linger);
  }

  /** Scrolls the box as a wheel event asks. */
  wheel(event: WheelEvent): void {
    const by = this.sideways ? event.deltaX : event.deltaY;
    if (event.ctrlKey || !by) return;
    event.preventDefault();
    this.position += by * (event.deltaMode === WheelEvent.DOM_DELTA_LINE ? token('--line-height-14') : event.deltaMode === WheelEvent.DOM_DELTA_PAGE ? this.view : 1);
  }

  stop(): void { window.clearTimeout(this.timer); this.el.remove(); }

  private drag(event: PointerEvent): void {
    if (event.button !== 0 || this.away) return;
    event.preventDefault();
    event.stopPropagation();
    const { el } = this;
    el.setPointerCapture(event.pointerId);
    this.dragged = true;
    const along = (at: PointerEvent) => (this.sideways ? at.clientX : at.clientY);
    const from = along(event), start = this.position;
    const each = this.range / (this.view - 2 * this.tokens.inset - this.tokens.length);
    const move = (at: PointerEvent) => { this.position = start + (along(at) - from) * each; };
    const up = () => {
      this.dragged = false;
      this.rest(this.tokens.linger);
      el.removeEventListener('pointermove', move);
      el.removeEventListener('pointerup', up);
      el.removeEventListener('pointercancel', up);
    };
    el.addEventListener('pointermove', move);
    el.addEventListener('pointerup', up);
    el.addEventListener('pointercancel', up);
  }
}

/** Boxes whose upright thumb another part of the app draws: the list beside the divider. */
const elsewhere = new Map<Element, Bar>();
export function drawElsewhere(bar: Bar): () => void {
  elsewhere.set(bar.box, bar);
  return () => { elsewhere.delete(bar.box); };
}

/** A thumb in the page beside the box it belongs to. */
class PlacedBar extends Bar {
  private frame = 0;
  private gone = 0;
  private left = NaN;
  private top = NaN;

  constructor(box: Element, sideways: boolean) {
    super(box, sideways, () => this.leave());
    // It is no part of the box that scrolls, so the wheel over it is handed on.
    if (this.beside) this.el.addEventListener('wheel', (event) => this.wheel(event), { passive: false });
  }

  /** The page's thumb stands in the window, and a sheet's in the sheet, which is above everything outside of it. */
  private get beside(): boolean { return this.box !== document.scrollingElement && !(this.box instanceof HTMLDialogElement); }

  override show(): void {
    window.clearTimeout(this.gone);
    if (!this.el.isConnected) {
      this.tokens = readTokens();
      this.left = this.top = NaN;
      this.el.style.left = this.el.style.top = '0';
      this.el.classList.toggle('is-fixed', !this.beside);
      if (this.beside) {
        const layer = Number(getComputedStyle(this.box).zIndex);
        this.el.style.zIndex = layer > token('--z-sticky') ? String(layer) : '';
        this.box.after(this.el);
      } else (this.box === document.scrollingElement ? document.body : this.box).append(this.el);
    }
    super.show();
    this.follow();
  }

  /** Keeps to the edge of the box, wherever that is moved to, for as long as the thumb shows. */
  private follow = (): void => {
    window.cancelAnimationFrame(this.frame);
    const { box, el } = this;
    if (!box.isConnected || getComputedStyle(box).visibility === 'hidden' || box.getClientRects().length === 0) { this.stop(); return; }
    const page = box === document.scrollingElement;
    const edge = page ? { left: 0, top: 0 } : box.getBoundingClientRect();
    const at = el.getBoundingClientRect();
    const left = edge.left + (page ? 0 : box.clientLeft) + (this.sideways ? 0 : box.clientWidth - el.offsetWidth);
    const top = edge.top + (page ? 0 : box.clientTop) + (this.sideways ? box.clientHeight - el.offsetHeight : 0);
    const movedLeft = left - (at.left - this.x), movedTop = top - (at.top - this.y);
    if (Number.isNaN(this.left) || Math.abs(movedLeft) > 0.5 || Math.abs(movedTop) > 0.5) {
      this.left = (this.left || 0) + movedLeft;
      this.top = (this.top || 0) + movedTop;
      el.style.left = `${this.left}px`;
      el.style.top = `${this.top}px`;
    }
    this.frame = window.requestAnimationFrame(this.follow);
  };

  private leave(): void {
    window.clearTimeout(this.gone);
    this.gone = window.setTimeout(() => this.stop(), this.tokens.fade);
  }

  override stop(): void {
    window.cancelAnimationFrame(this.frame);
    window.clearTimeout(this.gone);
    this.el.classList.remove('is-on');
    super.stop();
  }
}

/** Before the first paint, as the theme is: the page would move sideways if the browser's bar went later. */
export function startScrollbars(): void {
  if (typeof window.matchMedia !== 'function') return;
  const root = document.documentElement;
  const hover = window.matchMedia(HOVER), forced = window.matchMedia(FORCED);
  const seen = new WeakMap<Element, { left: number; top: number; bars: [PlacedBar?, PlacedBar?] }>();
  const choose = () => { root.classList.toggle(OWN, hover.matches && !forced.matches); };
  choose();
  hover.addEventListener('change', choose);
  forced.addEventListener('change', choose);
  // Scroll events do not bubble; captured at the document, every area's are seen.
  document.addEventListener('scroll', (event) => {
    const box = event.target === document ? document.scrollingElement : event.target;
    if (!(box instanceof Element) || !ownBars() || box.matches(WITHOUT)) return;
    const was = seen.get(box) ?? { left: 0, top: 0, bars: [] };
    seen.set(box, was);
    const { scrollLeft: left, scrollTop: top } = box;
    const style = getComputedStyle(box), page = box === document.scrollingElement;
    const can = (overflow: string) => page || overflow === 'auto' || overflow === 'scroll';
    if (top !== was.top && can(style.overflowY)) (elsewhere.get(box) ?? (was.bars[0] ??= new PlacedBar(box, false))).scrolled();
    if (left !== was.left && can(style.overflowX)) (was.bars[1] ??= new PlacedBar(box, true)).scrolled();
    was.left = left;
    was.top = top;
  }, { capture: true, passive: true });
}
