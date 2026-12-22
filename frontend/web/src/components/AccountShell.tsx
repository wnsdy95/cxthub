// The account area: its pages in a list at the left, the page chosen at the right.
import { useEffect, type ReactNode } from 'react';
import { useT } from '../i18n';
import { accountPath } from '../route';
import type { User } from '../types';
import { AppBar } from './AppBar';
import { AppLink } from './AppLink';
import { useFold } from './fold';
import { HeaderActions } from './HeaderActions';

/** The pages of the area and their names, in the order of the list. */
export const ACCOUNT_PAGES = { organizations: 'accountNav.organizations', enterprises: 'accountNav.enterprises', billing: 'billing.title', github: 'github.title', account: 'settings.account', deletions: 'deletions.title' } as const;
export type AccountPageName = keyof typeof ACCOUNT_PAGES;

/**
 * `children` is the page's own `<main>`. Where the list stands above the page and not beside it, it is closed: a button
 * opens it, and it closes again when another page is there. The bar and the title name the open page.
 */
export function AccountShell({ user, page, children }: { user: User; page: AccountPageName; children: ReactNode }) {
  const t = useT();
  const fold = useFold();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- only another page closes it; the focus goes to the button.
  useEffect(() => { if (fold.open) fold.close(); }, [page]);
  const profile = `/${encodeURIComponent(user.username)}`;
  return <div className="app ds acct">
    <AppBar home={profile} crumb={<span className="app-crumb"><span className="app-crumb-name">{t(ACCOUNT_PAGES[page])}</span></span>}><HeaderActions user={user} /></AppBar>
    <div className="ds-wrap acct-cols">
      <nav aria-label={t('accountNav.navigation')} {...fold.row}>
        <button type="button" className="acct-nav-btn" {...fold.button} aria-controls={fold.id}>{t('accountNav.allPages')}<svg className="ds-icon ds-icon-s" viewBox="0 0 12 12" aria-hidden="true"><path d="m2 4 4 4 4-4" /></svg></button>
        <ul className="ds-nav-list" id={fold.id} data-open={fold.open || undefined}>
          <li><AppLink href={profile}>{t('accountNav.profile')}</AppLink></li>
          {(Object.keys(ACCOUNT_PAGES) as AccountPageName[]).map((item) => <li key={item}><AppLink href={item === 'github' ? '/connect/github' : accountPath(item)} aria-current={page === item ? 'page' : undefined}>{t(ACCOUNT_PAGES[item])}</AppLink></li>)}
        </ul>
      </nav>
      {children}
    </div>
  </div>;
}
