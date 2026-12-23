// The account area: its pages in a list at the left, the page chosen at the right.
import type { ReactNode } from 'react';
import { useT } from '../i18n';
import { accountPath } from '../route';
import type { User } from '../types';
import { AppBar } from './AppBar';
import { AppLink } from './AppLink';
import { HeaderActions } from './HeaderActions';

/** The pages of the area and their names, in the order of the list and of the account menu. */
export const ACCOUNT_PAGES = { organizations: 'accountNav.organizations', enterprises: 'accountNav.enterprises', github: 'github.title', billing: 'billing.title', account: 'settings.account', deletions: 'deletions.title' } as const;
export type AccountPageName = keyof typeof ACCOUNT_PAGES;

/**
 * `children` is the page's own `<main>`. The list is there only where it stands beside the page: in a narrow window the
 * account menu leads to the same pages, and the bar and the title name the open one.
 */
export function AccountShell({ user, page, children }: { user: User; page: AccountPageName; children: ReactNode }) {
  const t = useT();
  const profile = `/${encodeURIComponent(user.username)}`;
  return <div className="app ds acct">
    <AppBar home={profile} crumb={<span className="app-crumb"><span className="app-crumb-name">{t(ACCOUNT_PAGES[page])}</span></span>}><HeaderActions user={user} /></AppBar>
    <div className="ds-wrap acct-cols">
      <nav aria-label={t('accountNav.navigation')}>
        <ul className="ds-nav-list">
          <li><AppLink href={profile}>{t('accountNav.profile')}</AppLink></li>
          {(Object.keys(ACCOUNT_PAGES) as AccountPageName[]).map((item) => <li key={item}><AppLink href={item === 'github' ? '/connect/github' : accountPath(item)} aria-current={page === item ? 'page' : undefined}>{t(ACCOUNT_PAGES[item])}</AppLink></li>)}
        </ul>
      </nav>
      {children}
    </div>
  </div>;
}
