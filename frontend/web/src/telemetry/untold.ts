// What a person answers about themselves is in no event of the analytics, and neither is what follows from it.
import { useEffect, useLayoutEffect, useRef } from 'react';
import { holdInteractions } from './analytics';

/**
 * For the part of a page that asks for an answer or shows one: the place of a click there, or a recording of it, would tell
 * the answer. Both are held off before the part can be seen, and until it is gone.
 */
export function useUntold(here = true): void {
  const release = useRef(() => {});
  useLayoutEffect(() => { if (here) release.current = holdInteractions(); }, [here]);
  useEffect(() => (here ? () => release.current() : undefined), [here]);
}
