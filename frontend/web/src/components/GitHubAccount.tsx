import { useMutation } from '@tanstack/react-query';
import { AuthFailure, firebaseLinkGitHub, githubLoginEnabled } from '../auth';
import { useT } from '../i18n';
import { errorCategory, track } from '../telemetry/events';

export function GitHubAccount({ uid }: { uid: string }) {
  const t = useT();
  const link = useMutation({ mutationFn: () => firebaseLinkGitHub(uid, t),
    onSuccess: () => track('github_account_linked', { result: 'success' }),
    onError: (error) => track('github_account_linked', { result: 'failure', error_category: error instanceof AuthFailure ? error.category : errorCategory(error) }) });
  if (!githubLoginEnabled) return null;
  return <section className="account-github-login">
    <p className="hint">{t('auth.linkGitHubHint')}</p>
    <button type="button" className="ghost" disabled={link.isPending} onClick={() => link.mutate()}>{t('auth.linkGitHub')}</button>
    {link.isSuccess && <p role="status">{t('auth.linkedGitHub')}</p>}
    {link.error && <p className="err" role="alert">{link.error.message}</p>}
  </section>;
}
