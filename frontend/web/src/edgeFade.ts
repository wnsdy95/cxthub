// Which edges of a box that scrolls sideways hide something. The styles fade those (`data-fade`, components.css).
import { useCallback, useEffect, useLayoutEffect, useState, type RefObject } from 'react';

export const useIsomorphicLayoutEffect = typeof window === 'undefined' ? useEffect : useLayoutEffect;

export type Fade = 'none' | 'left' | 'right' | 'both';

function fadeOf(box: HTMLElement): Fade {
  const left = box.scrollLeft > 1;
  const right = box.scrollLeft + box.clientWidth < box.scrollWidth - 1;
  return left && right ? 'both' : left ? 'left' : right ? 'right' : 'none';
}

/** The edges now, and a function that reads them again: for `onScroll`, and after the page has scrolled the box itself. */
export function useEdgeFade(ref: RefObject<HTMLElement | null>): [Fade, () => void] {
  const [fade, setFade] = useState<Fade>('none');
  const read = useCallback(() => { if (ref.current) setFade(fadeOf(ref.current)); }, [ref]);
  // Before the first picture: what a fade brings with it takes room.
  useIsomorphicLayoutEffect(read, [read]);
  useEffect(() => {
    const box = ref.current;
    if (!box) return undefined;
    window.addEventListener('resize', read, { passive: true });
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(read);
    // What it holds can grow while the box stays as wide as it is.
    for (const each of [box, ...box.children]) observer?.observe(each);
    return () => {
      window.removeEventListener('resize', read);
      observer?.disconnect();
    };
  }, [ref, read]);
  return [fade, read];
}
