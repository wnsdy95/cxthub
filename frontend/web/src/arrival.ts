// Where a page opens when its address names a section of it. What stands above the section goes on changing its height for
// a while: a typeface arrives and wraps the lines elsewhere, a part loads. The section keeps its place meanwhile, until the
// reader does something.

/** What a reader does. From then on nothing but them moves the page. */
const ACTS = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;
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
