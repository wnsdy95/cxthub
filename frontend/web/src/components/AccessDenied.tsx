import { useLogout, useMe } from '../hooks';
import { useT } from '../i18n';
import { AppLink } from './AppLink';

/**
 * Says why this person cannot see or change something, and offers a way on: their repositories (or the home page when
 * signed out), signing in, or signing in with another account. It says nothing the page around it has not already shown.
 */
export function AccessDenied({ message, title, onSignIn }: {
  message: string;
  /** The heading; "Access denied" when not given. */
  title?: string;
  /** Opens sign-in for a person who is signed out. */
  onSignIn?: () => void;
}) {
  const t = useT();
  const me = useMe().data;
  const logout = useLogout();

  return (
    <div className="access-denied" role="alert">
      <span className="access-denied-mark" aria-hidden="true">
        ⊘
      </span>
      <div>
        <strong>{title ?? t('common.accessDenied')}</strong>
        <p>{message}</p>
        <div className="access-denied-actions">
          {me ? (
            <AppLink className="btn-primary" href={`/${encodeURIComponent(me.username)}`}>{t('landing.goRepositories')}</AppLink>
          ) : onSignIn ? (
            <button type="button" className="btn-primary" onClick={onSignIn}>{t('common.signIn')}</button>
          ) : null}
          <AppLink className="landing-secondary" href="/">{t('common.home')}</AppLink>
          {me && (
            // Signing out leads to the same address signed out, which offers sign-in.
            <button type="button" className="landing-secondary" disabled={logout.isPending} onClick={() => logout.mutate()}>
              {t('common.signInAnotherAccount')}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
