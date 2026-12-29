// Which edges of a box that scrolls hide something. The styles fade those (`data-fade`, components.css).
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
  return useRead(ref, fadeOf, 'none');
}

/** The same for a list that scrolls down, with how many of its items are further on: below, or, at its end, above. */
export interface ListFade { fade: 'none' | 'top' | 'bottom' | 'ends'; more: number }

function listFadeOf(box: HTMLElement): string {
  const top = box.scrollTop > 1;
  const bottom = box.scrollTop + box.clientHeight < box.scrollHeight - 1;
  const edge = box.getBoundingClientRect();
  // An item of which the edge shows less than half is one of those further on.
  const more = [...box.querySelectorAll('li')].filter((item) => {
    const { top: from, bottom: to } = item.getBoundingClientRect(), middle = (from + to) / 2;
    return bottom ? middle > edge.bottom : middle < edge.top;
  }).length;
  return `${top && bottom ? 'ends' : top ? 'top' : bottom ? 'bottom' : 'none'} ${more}`;
}

export function useListFade(ref: RefObject<HTMLElement | null>): [ListFade, () => void] {
  const [now, read] = useRead(ref, listFadeOf, 'none 0');
  const [fade, more] = now.split(' ');
  return [{ fade: fade as ListFade['fade'], more: Number(more) }, read];
}

function useRead<T extends string>(ref: RefObject<HTMLElement | null>, look: (box: HTMLElement) => T, first: T): [T, () => void] {
  const [now, setNow] = useState<T>(first);
  const read = useCallback(() => { if (ref.current) setNow(look(ref.current)); }, [ref, look]);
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
  return [now, read];
}
