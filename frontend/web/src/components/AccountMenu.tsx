import { errorText } from '../accountText';
import { useLogout } from '../hooks';
import { useT } from '../i18n';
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
        <li><AppLink href={`/${encodeURIComponent(user.username)}`}>{t('accountNav.profile')}</AppLink></li>
        <li><AppLink href={accountPath('organizations')}>{t('accountNav.organizations')}</AppLink></li>
        <li><AppLink href={accountPath('enterprises')}>{t('accountNav.enterprises')}</AppLink></li>
        <li><AppLink href="/connect/github">{t('github.title')}</AppLink></li>
        <li><AppLink href={accountPath('billing')}>{t('billing.title')}</AppLink></li>
        <li><AppLink href={accountPath('account')}>{t('settings.account')}</AppLink></li>
        <li><AppLink href={accountPath('deletions')}>{t('deletions.title')}</AppLink></li>
        <li><button type="button" disabled={logout.isPending} onClick={() => leave(() => logout.mutate())}>{t('common.logout')}</button></li>
      </ul>
      {/* On a phone the theme is here and not on the bar (shell.css). */}
      <div className="app-menu-theme"><ThemeToggle words /></div>
      {logout.error && <p className="app-menu-who" role="alert">{errorText(t, logout.error)}</p>}
    </BarMenu>
  );
}
