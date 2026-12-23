// A file of the app that cannot be read: whether loading the page again by itself is the answer.
import { unsaved } from './leaving';

/** What the decision to load the page again rests on. The browser's own, except in a test. */
export interface Deployed {
  /** The file this page began with. Its name follows its content, so each build has its own. */
  build: string;
  /** The page the web host serves now. */
  page: () => Promise<string>;
  store: () => Pick<Storage, 'getItem' | 'setItem'>;
  unsaved: () => boolean;
}

const RELOADED = 'cxt:reloaded';

const browser: Deployed = {
  get build() { return new URL(document.querySelector<HTMLScriptElement>('script[type="module"][src]')!.src).pathname; },
  page: async () => (await fetch('/', { cache: 'no-store', signal: AbortSignal.timeout(5_000) })).text(),
  store: () => sessionStorage,
  unsaved,
};

/**
 * Whether a file that could not be read is gone because CXTHub was deployed since the page was opened, and the page may
 * be loaded again by itself: once for each build, and never over changes that are not saved. A network that fails is no
 * reason: the browser's own error would take the place of the page.
 */
export async function mayReload(from: Deployed = browser): Promise<boolean> {
  try {
    const { build, page, store, unsaved: changes } = from;
    const served = await page();
    if (!served.includes('id="root"') || served.includes(build)) return false;
    if (changes() || store().getItem(RELOADED) === build) return false;
    store().setItem(RELOADED, build);
    return true;
  } catch {
    return false; // No answer, or a browser that keeps nothing: then it could not be known that this was done before.
  }
}

/**
 * Loads the page again when the reader asks for it. First the files this page asked for are read past the browser's cache,
 * which may hold for a year that one of them is missing. Whatever comes of that, it takes 5 seconds at most.
 */
export async function reloadAfresh(here: () => boolean): Promise<void> {
  const files = new Set(performance.getEntriesByType('resource').map((entry) => entry.name).filter((name) => name.startsWith(`${location.origin}/assets/`)));
  const signal = AbortSignal.timeout(5_000);
  // Read to the end: only then does the browser keep it.
  await Promise.allSettled([...files].map(async (file) => (await fetch(file, { cache: 'reload', signal })).arrayBuffer()));
  if (here()) location.reload();
}

/** After a file could not be read: loads the page again, or answers that the reader has to be told, if still `here`. */
export async function stayWithout(here: () => boolean): Promise<boolean> {
  const reload = here() && await mayReload();
  if (!here()) return false;
  if (reload) location.reload();
  return !reload;
}
