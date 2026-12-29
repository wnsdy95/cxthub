import type { MouseEvent, ReactNode } from 'react';
import mark from '../assets/cxt-mark-dark-theme.svg';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { Count } from './Skeleton';
import { ThemeToggle } from './ThemeToggle';

/** One tab of a repository on the bar: a link, so that it opens in a new tab as any other. */
export interface AppBarTab { href: string; label: string; /** Null while it is counted. */ count?: number | null; current: boolean; onOpen?: (event: MouseEvent<HTMLAnchorElement>) => void }

/**
 * Keeps the height of the bar's buttons until it is known which ones they are, so that the page does not move under a reader
 * who is not signed in. The bar of one who is has a row less on a phone, and there it does move.
 */
export const BarRoom = () => <span className="app-bar-btn" aria-hidden="true" />;

/**
 * The bar at the top of every page of the app: the button of the side menu, the logo, where the page is, the search,
 * the theme, and what the signed-in or visiting reader can do from anywhere. The repository's tabs stand under it.
 */
export function AppBar({ home, word, menu, crumb, search, tabs, tabsLabel, children }: {
  /** Where the logo leads. */
  home: string;
  /** Keeps the word beside the logo on a phone too: a public page or an entry card, not a page of the app. */
  word?: boolean;
  menu?: { open: boolean; controls: string; buttonId: string; toggle: () => void };
  crumb?: ReactNode;
  search?: ReactNode;
  tabs?: AppBarTab[];
  tabsLabel?: string;
  /** The actions at the end of the bar. */
  children?: ReactNode;
}) {
  const t = useT();
  return (
    <header className={`app-bar ds${word ? ' has-word' : ''}${crumb ? ' has-crumb' : ''}${search ? ' has-search' : ''}`}>
      <div className="app-bar-row">
        {menu && (
          <button type="button" id={menu.buttonId} className="app-bar-menu" aria-expanded={menu.open} aria-controls={menu.controls} onClick={menu.toggle}>
            <svg className="ds-icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M2 4.5h12M2 8h12M2 11.5h12" /></svg>
            <span>{t('anchored.navToggle')}</span>
          </button>
        )}
        <AppLink className="app-bar-logo" href={home} aria-label={`CXTHub, ${t('common.home')}`}>
          <img src={mark} alt="" /><span>CXTHub</span>
        </AppLink>
        {crumb}
        {search ? <div className="app-bar-search">{search}</div> : <div className="app-bar-gap" />}
        <ThemeToggle />
        <div className="app-bar-actions">{children}</div>
      </div>
      {tabs && (
        <nav className="app-tabs" aria-label={tabsLabel}>
          {tabs.map((tab) => (
            <AppLink key={tab.href} href={tab.href} aria-current={tab.current ? 'page' : undefined} onClick={tab.onOpen}>
              {tab.label}{tab.count !== undefined && <> <Count of={tab.count ?? undefined} /></>}
            </AppLink>
          ))}
        </nav>
      )}
    </header>
  );
}
