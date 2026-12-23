// Pages that few readers open are files of their own, read when the page is opened (components/OnDemand.tsx) or a
// little earlier: when a link that leads there is pointed at or focused, and when the browser starts at their address.
import { parseRoute, type Route } from './route';
import { unsaved } from './leaving';

export interface Part<T> {
  /** What was read, once it was. */
  now?: T;
  /** Reads the file once. After a failure the next call tries again. */
  load(): Promise<T>;
}

const parts: { at: (route: Route) => boolean; load: () => Promise<unknown> }[] = [];

/** A part of the app in a file of its own. `at` says which addresses show it. */
export function part<T>(at: (route: Route) => boolean, read: () => Promise<T>): Part<T> {
  let reading: Promise<T> | undefined;
  const made: Part<T> = {
    load() {
      reading ??= read().then(
        (value) => { made.now = value; return value; },
        (error: unknown) => { reading = undefined; throw error; },
      );
      return reading;
    },
  };
  parts.push({ at, load: made.load });
  return made;
}

/** Reads early what the address shows. A failure is left to the page itself. */
export function warm(href: string): void {
  if (!href.startsWith('/')) return;
  const [path, search = ''] = href.split('#')[0].split('?');
  const route = parseRoute(path, search);
  for (const each of parts) if (each.at(route)) each.load().catch(() => undefined);
}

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
  build: import.meta.url ? new URL(import.meta.url).pathname : '',
  page: async () => (await fetch('/', { cache: 'no-store', signal: AbortSignal.timeout(5_000) })).text(),
  store: () => sessionStorage,
  unsaved,
};

/**
 * Whether a file that could not be read is gone because CXTHub was deployed since the page was opened, and the page may
 * be loaded again by itself: once for each build, and never over changes that are not saved. A network that fails is no
 * reason: the browser's own error would take the place of the page.
 */
export async function mayReload({ build, page, store, unsaved: changes }: Deployed = browser): Promise<boolean> {
  try {
    const served = await page();
    if (!served.includes('id="root"') || served.includes(build)) return false;
    if (changes() || store().getItem(RELOADED) === build) return false;
    store().setItem(RELOADED, build);
    return true;
  } catch {
    return false; // No answer, or a browser that keeps nothing: then it could not be known that this was done before.
  }
}
