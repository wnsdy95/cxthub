// What the page is still reading, counted in one place, so that a screen reader hears it once for the whole page
// (ReadingStatus) and not once for every part.
import { useEffect, useState, useSyncExternalStore } from 'react';

/** A wait shorter than this shows and says nothing. The sheets have it as --delay-loading. */
export const LOADING_DELAY = 300;

const waits = new Map<object, string>();
const listeners = new Set<() => void>();
/** Since when this address has been read without a break: a skeleton of the page that takes over from another does not start its wait again. */
let began: { at: number; path: string } | undefined;

function start(text: string): () => void {
  const wait = {};
  if (!waits.size && began?.path !== location.pathname) began = { at: performance.now(), path: location.pathname };
  waits.set(wait, text);
  changed();
  return () => {
    waits.delete(wait);
    changed();
    // What takes over is drawn in the same step, so the page has been read only if nothing waits after it.
    window.setTimeout(() => { if (!waits.size) began = undefined; }, 0);
  };
}

function changed() {
  for (const listener of [...listeners]) listener();
}

function onChange(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

const reading = () => waits.size > 0;

/** Counts one wait while `on`. `text` is said if no other part has words of its own; otherwise the page's own words are. */
export function useReading(on: boolean, text = ''): void {
  useEffect(() => (on ? start(text) : undefined), [on, text]);
}

/** How many milliseconds of the wait of this address were over when the caller was first drawn. */
export function useWaited(): number {
  return useState(() => (began && began.path === location.pathname ? performance.now() - began.at : 0))[0];
}

/** What to say, or nothing: said once the wait is over the delay, unchanged until the last part is there. */
export function useReadingText(general: string): string {
  const on = useSyncExternalStore(onChange, reading, () => false);
  const [own, setOwn] = useState<string | null>(null);
  useEffect(() => {
    if (!on) return;
    const timer = window.setTimeout(() => {
      const texts = new Set([...waits.values()].filter(Boolean));
      setOwn(texts.size === 1 ? [...texts][0]! : '');
    }, LOADING_DELAY);
    return () => { window.clearTimeout(timer); setOwn(null); };
  }, [on]);
  return on && own !== null ? own || general : '';
}
