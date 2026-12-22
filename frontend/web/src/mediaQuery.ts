import { useSyncExternalStore } from 'react';

/** The width at which the side menu stands beside the content instead of over it. */
export const WIDE_MENU = '(min-width: 1200px)';
/** The width at which the two panes of the sessions tab become a list and what is open from it. */
export const NARROW_REPOSITORY = '(max-width: 960px)';

/** Whether a media query holds, followed as the window changes. */
export function useMediaQuery(query: string): boolean {
  return useSyncExternalStore(
    (notify) => {
      const list = window.matchMedia(query);
      list.addEventListener('change', notify);
      return () => list.removeEventListener('change', notify);
    },
    () => window.matchMedia(query).matches,
    () => false,
  );
}
