import { useEffect, useState } from 'react';
import { api, type OAuthConsentRequest } from '../api';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { entryErrorMessage, isGone } from '../entryErrors';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { Note } from './Form';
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

  // Without a request there is nothing to connect: say so instead of asking.
  const unusable = failure !== null && !request;
  const refusal = failure === 'invalid'
    ? <Note level="bad" word={t('common.errorWord')} role="alert"><p>{t('oauth.invalidRequest')}</p></Note>
    : failure && <Failure message={isGone(failure.cause) ? entryErrorMessage(failure.cause, 'oauth', t) : undefined} error={failure.cause} />;
  // The client name is supplied by the requesting app: show it as typed, apart from the sentence.
  const [descriptionBefore, descriptionAfter = ''] = t('oauth.description', { client: '\u0000' }).split('\u0000');

  return (
    <EntryCard title={t(unusable ? 'oauth.unusableTitle' : 'oauth.title')} badge={t('oauth.chip')}>
      {!request && !failure && <><p role="status">{t('oauth.loading')}</p><div className="ds-sk" aria-hidden="true"><i /><i /><i /><i /></div></>}
      {request && (
        <>
          <p className="entry-client">{descriptionBefore}<b>{request.client_name}</b>{descriptionAfter}</p>
          {me && <p className="ds-meta">{t('oauth.signedInAs', { email: me.email })}</p>}
          <dl className="ds-dl">
            <dt>{t('oauth.permission')}</dt><dd>{t('oauth.readContext')}</dd>
            <dt>{t('oauth.resource')}</dt><dd><code>{request.resource}</code></dd>
            <dt>{t('oauth.returnDestination')}</dt><dd><code>{request.redirect_uri}</code></dd>
          </dl>
          <p className="ds-meta">{t('oauth.boundary')}</p>
          <Note level="warn" word={t('common.checkWord')}><p>{t('oauth.verifyDestination')}</p></Note>
        </>
      )}
      {refusal}
      {unusable && <p className="ds-meta">{t('oauth.restartHint')}</p>}
      {request && (
        <div className="ds-two">
          <button type="button" className="ds-btn ds-btn-l" disabled={busy} onClick={() => void decide(false)}>{t('common.cancel')}</button>
          <button type="button" className="ds-btn ds-btn-1 ds-btn-l" aria-busy={busy || undefined} onClick={() => { if (!busy) void decide(true); }}>{busy ? t('oauth.connecting') : t('oauth.approve')}</button>
        </div>
      )}
    </EntryCard>
  );
}
