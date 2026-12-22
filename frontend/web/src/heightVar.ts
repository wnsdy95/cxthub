import { useLayoutEffect, useRef } from 'react';

/** Keeps the height of something that stands above the page in a CSS variable, so that the page fits the rest of the window. */
export function useHeightVar<E extends HTMLElement>(name: string, shown: boolean) {
  const box = useRef<E>(null);
  useLayoutEffect(() => {
    if (!shown || !box.current) return;
    const root = document.documentElement.style;
    const sized = new ResizeObserver(() => root.setProperty(name, `${box.current?.offsetHeight ?? 0}px`));
    sized.observe(box.current);
    return () => { sized.disconnect(); root.removeProperty(name); };
  }, [name, shown]);
  return box;
}
