// DeviceApprove — CLI pairing approval page (/login/device?code=…).
// When cxt login confirms the code in this browser, the CLI polls for the token.
// The secret is not passed through this page — only an approval signal is sent.
import { useState } from 'react';
import { api } from '../api';
import { useLogout, useMe } from '../hooks';
import { useT } from '../i18n';
import { entryErrorMessage, isGone } from '../entryErrors';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { Note } from './Form';
import { errorCategory, track } from '../telemetry/events';

export function DeviceApprove({ code }: { code: string }) {
  const t = useT();
  const me = useMe().data;
  const logout = useLogout('device_page');
  const [state, setState] = useState<'idle' | 'busy' | 'done' | 'error'>('idle');
  // The cause, not its words: the message follows a change on this page.
  const [err, setErr] = useState<unknown>(null);

  async function approve() {
    setState('busy');
    try {
      await api.approveDevice(code);
      track('device_approved', { result: 'success' });
      setState('done');
    } catch (x) {
      track('device_approved', { result: 'failure', error_category: errorCategory(x) });
      setErr(x);
      setState('error');
    }
  }

  return (
    <EntryCard title={t(state === 'done' ? 'device.approved' : 'device.title')}>
      {state === 'done' ? (
        <p role="status">{t('device.approvedHint')}</p>
      ) : !code ? (
        <p role="status">{t('device.noCodeHelp')}</p>
      ) : (
        <>
          <p className="ds-code">{code}</p>
          {state === 'error' ? (
            <Failure message={isGone(err) ? entryErrorMessage(err, 'device', t) : undefined} error={err} />
          ) : (
            <>
              <Note level="warn" word={t('common.checkWord')}><p>{t('device.warnPre')}<b>{t('device.warnStrong')}</b>{t('device.warnPost')}</p></Note>
              <button type="button" className="ds-btn ds-btn-1 ds-btn-l" onClick={() => { if (state !== 'busy') void approve(); }} aria-busy={state === 'busy' || undefined}>
                {state === 'busy' ? t('device.approving') : t('device.approve')}
              </button>
            </>
          )}
        </>
      )}
      {me && state !== 'done' && <>
        <p className="ds-meta entry-account">{t('device.signedInAs', { email: me.email })}</p>
        <p><button type="button" className="ds-quiet" disabled={logout.isPending} onClick={() => logout.mutate()}>{t('device.notYou')}</button></p>
        {logout.error && <Failure error={logout.error} />}
      </>}
    </EntryCard>
  );
}
