// Pages that few readers open are files of their own, read when the page is opened (components/OnDemand.tsx) or a
// little earlier: when a link that leads there is pointed at or focused, and when the browser starts at their address.
import { parseRoute, type Route } from './route';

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
