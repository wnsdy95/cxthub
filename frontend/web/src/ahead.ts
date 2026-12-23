/** What fetching ahead goes by. The browser's own, except in a test. */
export interface Quiet {
  saveData: boolean;
  /** Calls back when the page is drawn and the browser has nothing to do. */
  idle: (then: () => void) => void;
}

const browser = (): Quiet => ({
  saveData: Boolean((navigator as { connection?: { saveData?: boolean } }).connection?.saveData),
  idle: (then) => requestAnimationFrame(() => {
    if ('requestIdleCallback' in window) window.requestIdleCallback(() => then());
    else setTimeout(then, 1_000); // Safari
  }),
});

/**
 * Reads a file the reader is likely to need next, once and in the background, and not for a reader who saves data. That
 * it could not be read, or that the page was left meanwhile, is nobody's error: the page that needs it asks again.
 */
export function ahead(load: () => Promise<unknown>, { saveData, idle }: Quiet = browser()): void {
  if (!saveData) idle(() => { load().catch(() => undefined); });
}
