// Pages in files of their own (parts.ts), read when the page is opened (components/OnDemand.tsx) or a
// little earlier: when a link that leads there is pointed at or focused, and when the browser starts at their address.
import { parseRoute, type Route } from './route';

export interface Part<T> {
  /** What was read, once it was. */
  now?: T;
  /** Reads the file once. After a failure the next call tries again. */
  load(): Promise<T>;
}

const parts: { at: (route: Route) => boolean; warm: () => void }[] = [];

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
  let warmed = false;
  parts.push({ at, warm() {
    if (warmed) return; // Read, or tried once in the background: from now on the page itself asks.
    warmed = true;
    made.load().catch(() => undefined);
  } });
  return made;
}

/** How many pages wait for their file: such a page is not open yet. */
let waiting = 0;
const listeners = new Set<() => void>();
export const partsRead = (): boolean => waiting === 0;
export function onPartsRead(changed: () => void): () => void {
  listeners.add(changed);
  return () => { listeners.delete(changed); };
}
/** Returns the function that ends the wait. */
export function waitForPart(): () => void {
  const count = (by: number) => { waiting += by; for (const listener of [...listeners]) listener(); };
  count(1);
  return () => count(-1);
}

/** How many parts on the page show what they are for while the page still reads something else. */
let showing = 0;
export const pageShows = (): boolean => showing > 0;
export function onPageShows(changed: () => void): () => void {
  listeners.add(changed);
  return () => { listeners.delete(changed); };
}
/** Says that the page shows something, however much of it is still being read. Returns the function that takes it back. */
export function showsPage(): () => void {
  const count = (by: number) => { showing += by; for (const listener of [...listeners]) listener(); };
  count(1);
  return () => count(-1);
}

/** Reads early what the address shows, once. A failure is left to the page itself. */
export function warm(href: string): void {
  if (!href.startsWith('/')) return;
  const [path, search = ''] = href.split('#')[0].split('?');
  const route = parseRoute(path, search);
  for (const each of parts) if (each.at(route)) each.warm();
}
