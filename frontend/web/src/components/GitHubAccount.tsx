import { useMutation } from '@tanstack/react-query';
import { AuthFailure, firebaseLinkGitHub, githubLoginEnabled } from '../auth';
import { useT } from '../i18n';
import { errorCategory, track } from '../telemetry/events';
import { Failure } from './Failure';

/** Signing in with GitHub to this account: a row of the connections. */
export function GitHubAccount({ uid }: { uid: string }) {
  const t = useT();
  const link = useMutation({ mutationFn: () => firebaseLinkGitHub(uid, t),
    onSuccess: () => track('github_account_linked', { result: 'success' }),
    onError: (error) => track('github_account_linked', { result: 'failure', error_category: error instanceof AuthFailure ? error.category : errorCategory(error) }) });
  if (!githubLoginEnabled) return null;
  return <li>
    <div><h3>{t('auth.linkGitHub')}</h3><p className="ds-meta">{t('auth.linkGitHubHint')}</p></div>
    <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={link.isPending} onClick={() => link.mutate()}>{t('auth.linkGitHubDo')}<span className="ds-vh"> {t('auth.linkGitHub')}</span></button></div>
    {link.isSuccess && <p className="ds-full ds-small" role="status">{t('auth.linkedGitHub')}</p>}
    {/* A failure of the sign-in says what it means in the reader's language; any other is said as every error is. */}
    {link.error && <div className="ds-full"><Failure message={link.error instanceof AuthFailure && link.error.known ? link.error.message : undefined} error={link.error} /></div>}
  </li>;
}
