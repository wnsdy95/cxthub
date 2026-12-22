// The theme setting: Auto follows the system, Light and Dark hold one. It is kept in this browser and set on <html>
// as data-theme before anything is drawn; the design system's tokens read their light and dark values from there.
import { create } from 'zustand';

export const THEMES = ['auto', 'light', 'dark'] as const;
export type Theme = (typeof THEMES)[number];

const KEY = 'cxt:theme';

/** The theme a stored value names. Anything else, and nothing at all, is Auto. */
export function themeFromStored(stored: string | null): Theme {
  return stored === 'light' || stored === 'dark' ? stored : 'auto';
}

function readTheme(): Theme {
  try { return themeFromStored(localStorage.getItem(KEY)); } catch { return 'auto'; }
}

/** Puts the theme on the page. Auto leaves no attribute, so that the system decides. */
export function applyTheme(theme: Theme, root: HTMLElement = document.documentElement): void {
  if (theme === 'auto') root.removeAttribute('data-theme');
  else root.setAttribute('data-theme', theme);
}

interface ThemeState { theme: Theme; setTheme: (theme: Theme) => void }

export const useTheme = create<ThemeState>((set) => ({
  theme: readTheme(),
  setTheme: (theme) => {
    try { if (theme === 'auto') localStorage.removeItem(KEY); else localStorage.setItem(KEY, theme); } catch {}
    applyTheme(theme);
    set({ theme });
  },
}));

/** Applies the stored theme at the start, and follows a change made in another tab. */
export function startTheme(): void {
  applyTheme(useTheme.getState().theme);
  window.addEventListener('storage', (event) => {
    if (event.key !== KEY && event.key !== null) return;
    const theme = readTheme();
    applyTheme(theme);
    useTheme.setState({ theme });
  });
}
