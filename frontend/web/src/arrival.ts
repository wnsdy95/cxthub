// Where a page opens when its address names a section of it. What stands above the section goes on changing its height for
// a while: a typeface arrives and wraps the lines elsewhere, a part loads. The section keeps its place meanwhile, until the
// reader does something.

/** What a reader does. From then on nothing but them moves the page. */
export const ACTS = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;
const LONGEST_MS = 10_000;

/** Brings `node` to the top of the window and keeps it there. The answer ends it early. */
export function arriveAt(node: Element): () => void {
  const bring = () => node.scrollIntoView({ block: 'start' });
  bring();
  const watch = new ResizeObserver(bring);
  watch.observe(document.body);
  const end = () => {
    watch.disconnect();
    clearTimeout(timer);
    for (const kind of ACTS) removeEventListener(kind, end, true);
  };
  const timer = setTimeout(end, LONGEST_MS);
  for (const kind of ACTS) addEventListener(kind, end, { capture: true, passive: true });
  return end;
}

/** The same for the section the address names. Undefined when it names none that is here. */
export function arriveAtSection(): (() => void) | undefined {
  const node = location.hash ? document.getElementById(location.hash.slice(1)) : null;
  return node ? arriveAt(node) : undefined;
}

/** How far the section an address names may stand from its place and still be where the browser brought it: a typeface came. */
const NEAR = 64;

/** Whether the address had its text on the page before the app was there (scripts/page-files.mjs), and nothing has to be brought into view. */
let there = false;
/** Read before the app is drawn in the place of that text. A reader who has gone on from the section of the address stays where they are. */
export function noteText(root: Element): void {
  const text = root.querySelector('main');
  const section = location.hash ? document.getElementById(location.hash.slice(1)) : null;
  const gone = section !== null && scrollY > 0 && Math.abs(section.getBoundingClientRect().top) > NEAR;
  // A text in another language than the reader's is not shown (index.html), so nobody has read on in it. But whoever loads
  // the page again, or goes back to it, is brought by the browser to where they were.
  const again = performance.getEntriesByType('navigation').some((entry) => ['reload', 'back_forward'].includes((entry as PerformanceNavigationTiming).type));
  // The files of the landing page and of the prices hold theirs hidden, for those who run no scripts.
  there = text !== null && text.getClientRects().length > 0 && (again || getComputedStyle(text).visibility === 'visible') && (section === null || gone);
}
/** The same, until the first page is drawn: whoever comes to a page later begins at its top. */
export function wasThere(): boolean {
  const was = there;
  // After every effect of this page: React runs them twice while it is developed.
  setTimeout(() => { there = false; }, 0);
  return was;
}
