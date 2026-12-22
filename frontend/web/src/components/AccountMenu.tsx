import { errorText } from '../accountText';
import { useLogout } from '../hooks';
import { useT } from '../i18n';
import { accountPath } from '../route';
import type { User } from '../types';
import { AvatarSquare } from './Avatar';
import { AppLink } from './AppLink';
import { BarMenu } from './BarMenu';

/** The signed-in reader's own pages, and signing out. */
export function AccountMenu({ user }: { user: User }) {
  const t = useT();
  const logout = useLogout();
  const name = user.nickname || user.name || user.username;
  return (
    <BarMenu label={t('accountNav.menu')} name={name} trigger={<AvatarSquare user={user} />}>
      <span className="app-menu-who">@{user.username}</span>
      <ul>
        <li><AppLink href={`/${encodeURIComponent(user.username)}`}>{t('accountNav.profile')}</AppLink></li>
        <li><AppLink href={accountPath('organizations')}>{t('accountNav.organizations')}</AppLink></li>
        <li><AppLink href={accountPath('enterprises')}>{t('accountNav.enterprises')}</AppLink></li>
        <li><AppLink href="/connect/github">{t('github.title')}</AppLink></li>
        <li><AppLink href={accountPath('billing')}>{t('billing.title')}</AppLink></li>
        <li><AppLink href={accountPath('account')}>{t('settings.account')}</AppLink></li>
        <li><button type="button" disabled={logout.isPending} onClick={() => logout.mutate()}>{t('common.logout')}</button></li>
      </ul>
      {logout.error && <p className="app-menu-who" role="alert">{errorText(t, logout.error)}</p>}
    </BarMenu>
  );
}
