// DeviceApprove — CLI pairing approval page (/login/device?code=…).
// When cxt login confirms the code in this browser, the CLI polls for the token.
// The secret is not passed through this page — only an approval signal is sent.
import { useState } from 'react';
import { api } from '../api';
import { errorText } from '../accountText';
import { useLogout, useMe } from '../hooks';
import { useT } from '../i18n';
import { entryErrorMessage } from '../entryErrors';
import { LocaleSwitcher } from './LocaleSwitcher';
import { errorCategory, track } from '../telemetry/events';

export function DeviceApprove({ code }: { code: string }) {
  const t = useT();
  const me = useMe().data;
  const logout = useLogout('device_page');
  const [state, setState] = useState<'idle' | 'busy' | 'done' | 'error'>('idle');
  // The cause, not its words: the message follows a language change on this page.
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
    <div className="auth-wrap">
      <div className="auth-card device-card">
        <div className="auth-head">
          <div className="brand">
            cxthub<span>/</span>
          </div>
          <LocaleSwitcher className="in-form" />
        </div>
        <p className="sub">{t('device.title')}</p>
        {state === 'done' ? (
          <>
            <p className="device-done">{t('device.approved')}</p>
            <p className="hint">{t('device.approvedHint')}</p>
          </>
        ) : !code ? (
          <p className="device-help" role="status">{t('device.noCodeHelp')}</p>
        ) : (
          <>
            <div className="device-code">{code}</div>
            {state === 'error' ? (
              <p className="err" role="alert">{entryErrorMessage(err, 'device', t)}</p>
            ) : (
              <>
                <p className="warn-red">
                  {t('device.warnPre')}
                  <strong>{t('device.warnStrong')}</strong>
                  {t('device.warnPost')}
                </p>
                <button onClick={approve} disabled={state === 'busy'} style={{ width: '100%' }}>
                  {state === 'busy' ? t('device.approving') : t('device.approve')}
                </button>
              </>
            )}
          </>
        )}
        {me && state !== 'done' && (
          <p className="hint device-account">
            {t('device.signedInAs', { email: me.email })}{' '}
            <button type="button" className="auth-link" disabled={logout.isPending} onClick={() => logout.mutate()}>
              {t('device.notYou')}
            </button>
          </p>
        )}
        {logout.error && <p className="err" role="alert">{errorText(t, logout.error)}</p>}
      </div>
    </div>
  );
}
