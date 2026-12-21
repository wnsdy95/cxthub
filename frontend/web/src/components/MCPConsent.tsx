import { useEffect, useState } from 'react';
import { api, type OAuthConsentRequest } from '../api';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { entryErrorMessage } from '../entryErrors';
import { LocaleSwitcher } from './LocaleSwitcher';
import { errorCategory, track } from '../telemetry/events';

export function MCPConsent({ requestId }: { requestId: string }) {
  const t = useT();
  const me = useMe().data;
  const [request, setRequest] = useState<OAuthConsentRequest | null>(null);
  // What went wrong, not its words: the message follows a language change on this page.
  const [failure, setFailure] = useState<{ cause: unknown } | 'invalid' | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let live = true;
    if (!requestId) {
      setFailure('invalid');
      return () => {
        live = false;
      };
    }
    api
      .getOAuthConsent(requestId)
      .then((value) => {
        if (live) setRequest(value);
      })
      .catch((cause: unknown) => {
        if (live) setFailure({ cause });
      });
    return () => {
      live = false;
    };
  }, [requestId]);

  async function decide(approve: boolean) {
    setBusy(true);
    setFailure(null);
    try {
      const result = await api.decideOAuthConsent(requestId, approve);
      track('mcp_app_changed', { action: approve ? 'approved' : 'declined', result: 'success' });
      location.assign(result.redirect_url);
    } catch (cause) {
      track('mcp_app_changed', { action: approve ? 'approved' : 'declined', result: 'failure', error_category: errorCategory(cause) });
      setFailure({ cause });
      setBusy(false);
    }
  }

  const error = failure === 'invalid' ? t('oauth.invalidRequest') : failure ? entryErrorMessage(failure.cause, 'oauth', t) : '';
  // Without a request there is nothing to connect: say so instead of asking.
  const unusable = Boolean(error) && !request;
  // The client name is supplied by the requesting app: show it as typed, apart from the sentence.
  const [descriptionBefore, descriptionAfter = ''] = t('oauth.description', { client: '\u0000' }).split('\u0000');

  return (
    <div className="auth-wrap">
      <main className="auth-card mcp-consent-card">
        <div className="auth-head">
          <div className="brand">
            cxthub<span>/</span>
          </div>
          <div className="auth-head-side">
            <span className="mode-chip">{t('oauth.chip')}</span>
            <LocaleSwitcher className="in-form" />
          </div>
        </div>
        <h1>{unusable ? t('oauth.unusableTitle') : t('oauth.title')}</h1>
        {!request && !error && <p className="sub">{t('oauth.loading')}</p>}
        {request && (
          <>
            <p className="mcp-consent-desc">
              {descriptionBefore}
              <strong className="mcp-consent-client">{request.client_name}</strong>
              {descriptionAfter}
            </p>
            {me && <p className="hint mcp-consent-account">{t('oauth.signedInAs', { email: me.email })}</p>}
            <dl className="mcp-consent-scope">
              <div>
                <dt>{t('oauth.permission')}</dt>
                <dd>{t('oauth.readContext')}</dd>
              </div>
              <div>
                <dt>{t('oauth.resource')}</dt>
                <dd>
                  <code>{request.resource}</code>
                </dd>
              </div>
              <div>
                <dt>{t('oauth.returnDestination')}</dt>
                <dd>
                  <code>{request.redirect_uri}</code>
                </dd>
              </div>
            </dl>
            <p className="hint">{t('oauth.boundary')}</p>
            <p className="hint mcp-consent-warning">{t('oauth.verifyDestination')}</p>
            <div className="mcp-consent-actions">
              <button type="button" className="ghost" disabled={busy} onClick={() => void decide(false)}>
                {t('common.cancel')}
              </button>
              <button type="button" disabled={busy} onClick={() => void decide(true)}>
                {busy ? t('oauth.connecting') : t('oauth.approve')}
              </button>
            </div>
          </>
        )}
        {error && (
          <p className="err" role="alert">
            {error}
          </p>
        )}
        {unusable && <p className="hint">{t('oauth.restartHint')}</p>}
      </main>
    </div>
  );
}
