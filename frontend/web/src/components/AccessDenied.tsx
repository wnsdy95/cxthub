import { useLogout, useMe } from '../hooks';
import { useT } from '../i18n';
import { AppLink } from './AppLink';

/**
 * Says why this person cannot see or change something, and offers a way on: their repositories (or the home page when
 * signed out), signing in, or signing in with another account. It says nothing the page around it has not already shown.
 */
export function AccessDenied({ message, title, onSignIn }: {
  message: string;
  /** The first line, when the words alone do not name what is missing. */
  title?: string;
  /** Opens sign-in for a person who is signed out. */
  onSignIn?: () => void;
}) {
  const t = useT();
  const me = useMe().data;
  const logout = useLogout();

  return (
    <div className="ds-note access-denied" role="alert">
      <b>{t('common.noAccess')}</b>
      <div>
        {title && <p><b>{title}</b></p>}
        <p>{message}</p>
        <div className="ds-row">
          {me ? (
            <AppLink className="ds-btn ds-btn-1" href={`/${encodeURIComponent(me.username)}`}>{t('landing.goRepositories')}</AppLink>
          ) : onSignIn ? (
            <button type="button" className="ds-btn ds-btn-1" onClick={onSignIn}>{t('common.signIn')}</button>
          ) : null}
          <AppLink className="ds-btn" href="/">{t('common.home')}</AppLink>
          {me && (
            // Signing out leads to the same address signed out, which offers sign-in.
            <button type="button" className="ds-btn" disabled={logout.isPending} onClick={() => logout.mutate()}>
              {t('common.signInAnotherAccount')}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
