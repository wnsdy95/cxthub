import { useEffect, useRef, type ReactNode } from 'react';
import { useUiStore } from '../store';
import { useMediaQuery, WIDE_MENU } from '../mediaQuery';
import { useT } from '../i18n';

const MENU_ID = 'side-menu';
const BUTTON_ID = 'side-menu-button';

/** The side menu's state for the button on the app bar: beside the content on a wide screen, over it on another. */
export function useSideMenu() {
  const wide = useMediaQuery(WIDE_MENU);
  const { menuOpen, setMenuOpen, drawerOpen, setDrawerOpen } = useUiStore();
  const open = wide ? menuOpen : drawerOpen;
  return { open, wide, controls: MENU_ID, buttonId: BUTTON_ID, toggle: () => (wide ? setMenuOpen(!open) : setDrawerOpen(!open)) };
}

/**
 * The side menu with the content it stands beside. On a narrow screen it is a drawer over the page: opening it moves
 * the focus into it, and Escape, the scrim, its Close button and following a link close it.
 */
export function WithSideMenu({ label, menu, children }: { label: string; menu: ReactNode; children: ReactNode }) {
  const t = useT();
  const { open, wide } = useSideMenu();
  const setDrawerOpen = useUiStore((state) => state.setDrawerOpen);
  const nav = useRef<HTMLElement>(null);
  const drawer = open && !wide;
  useEffect(() => { if (drawer) nav.current?.focus(); }, [drawer]);
  // A drawer left open does not wait on the next page.
  useEffect(() => () => setDrawerOpen(false), [setDrawerOpen]);
  const close = () => {
    setDrawerOpen(false);
    document.getElementById(BUTTON_ID)?.focus();
  };
  return (
    <div className="app-body" data-menu={open ? 'open' : 'closed'} onKeyDown={(event) => {
      if (event.key === 'Escape' && drawer && !event.defaultPrevented) { event.preventDefault(); close(); }
    }}>
      <nav id={MENU_ID} ref={nav} className="app-side" aria-label={label} tabIndex={-1} onClick={(event) => {
        if (drawer && (event.target as Element).closest('a')) setDrawerOpen(false);
      }}>
        <button type="button" className="ds-btn ds-btn-s app-side-close" onClick={close}>{t('common.close')}</button>
        {menu}
      </nav>
      <div className="app-scrim" onClick={close} />
      {children}
    </div>
  );
}
