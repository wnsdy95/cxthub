import { errorText } from '../accountText';
import { useLogout } from '../hooks';
import { useT, type MsgKey } from '../i18n';
import { leave } from '../leaving';
import { accountPath } from '../route';
import type { User } from '../types';
import { AvatarSquare } from './Avatar';
import { AppLink } from './AppLink';
import { BarMenu } from './BarMenu';
import { ThemeToggle } from './ThemeToggle';

/** The signed-in reader's own pages, and signing out. */
export function AccountMenu({ user }: { user: User }) {
  const t = useT();
  const logout = useLogout();
  const name = user.nickname || user.name || user.username;
  return (
    <BarMenu account label={t('accountNav.menu')} name={name} trigger={<AvatarSquare user={user} />}>
      <span className="app-menu-who">@{user.username}</span>
      <ul>
        <Pages user={user} />
        <li><button type="button" disabled={logout.isPending} onClick={() => leave(() => logout.mutate())}>{t('common.logout')}</button></li>
      </ul>
      {/* On a phone the theme is here and not on the bar (shell.css). */}
      <div className="app-menu-theme"><ThemeToggle words /></div>
      {logout.error && <p className="app-menu-who" role="alert">{errorText(t, logout.error)}</p>}
    </BarMenu>
  );
}

/** The reader's pages, the open one marked. They are there only while the menu is, and it closes when the page changes. */
function Pages({ user }: { user: User }) {
  const t = useT();
  const { pathname } = location;
  const profile = `/${encodeURIComponent(user.username)}`;
  const pages: [string, MsgKey][] = [
    [profile, 'accountNav.profile'],
    [accountPath('organizations'), 'accountNav.organizations'],
    [accountPath('enterprises'), 'accountNav.enterprises'],
    ['/connect/github', 'github.title'],
    [accountPath('billing'), 'billing.title'],
    [accountPath('account'), 'settings.account'],
    [accountPath('deletions'), 'deletions.title'],
  ];
  // What lies under an account page belongs to it; what lies under a name is a repository, which is no page of this list.
  const open = (href: string) => pathname === href || href !== profile && pathname.startsWith(`${href}/`);
  return pages.map(([href, name]) => <li key={href}><AppLink href={href} aria-current={open(href) ? 'page' : undefined}>{t(name)}</AppLink></li>);
}
