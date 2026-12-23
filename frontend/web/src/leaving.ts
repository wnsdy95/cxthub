// What was typed and not saved is not dropped without a word. A form with changes registers here (SaveBar). A link of the
// app asks before it leads elsewhere (AppLink), and so do Back and Forward. When the tab is closed or loaded again the
// browser asks, in its own words.
type Ask = (go: () => void) => void;

const asking = new Set<Ask>();
/** The address the changes are on. */
let here = '';
/** The reader has said yes to a move that the browser still has to make. */
let going = false;

const place = () => location.pathname + location.search;

function onUnload(event: BeforeUnloadEvent): void { event.preventDefault(); }

/**
 * Back or Forward: the address has changed already, the page has not. The address of the page is put back on top, and
 * the question asked; one step back then leads to where the reader wanted to go.
 */
function onMove(event: PopStateEvent): void {
  if (!asking.size || going || place() === here) { going = false; return; }
  if (!event.isTrusted) { here = place(); return; } // route.ts says so after a move of its own
  event.stopImmediatePropagation();
  history.pushState(null, '', here);
  leave(() => { going = true; history.back(); });
}

// Listeners of the window run in the order they were added, so this one is there before any page adds its own.
if (typeof window !== 'undefined') window.addEventListener('popstate', onMove);

/** Asks with `ask` before the page is left. Returns the function that ends it. */
export function askBeforeLeaving(ask: Ask): () => void {
  if (!asking.size) {
    here = place();
    going = false;
    window.addEventListener('beforeunload', onUnload);
  }
  asking.add(ask);
  return () => {
    asking.delete(ask);
    if (asking.size) return;
    window.removeEventListener('beforeunload', onUnload);
  };
}

/** Whether something typed is not saved. */
export function unsaved(): boolean { return asking.size > 0; }

/** Goes at once, or when the reader says so. Several forms with changes ask one question together. */
export function leave(go: () => void): void {
  const [ask] = asking;
  if (ask) ask(go);
  else go();
}
