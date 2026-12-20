// The visitor's choice about the anonymous analytics ID (telemetry/consent.ts). Shown once, until the visitor answers,
// and again from the footer link. A build without analytics shows nothing, and a browser that sends Do Not Track or
// Global Privacy Control is never asked: its answer is already no.
import { useEffect, useRef, useSyncExternalStore } from 'react';
import { useT } from '../i18n';
import { analyticsAvailable } from '../telemetry/analytics';
import { closeConsent, consentChoice, consentReopened, consentShown, onConsentChange, privacySignal, reopenConsent, setConsent } from '../telemetry/consent';

function useConsentState() {
  const shown = useSyncExternalStore(onConsentChange, consentShown, () => false);
  const choice = useSyncExternalStore(onConsentChange, consentChoice, () => null);
  const reopened = useSyncExternalStore(onConsentChange, consentReopened, () => false);
  return { shown, choice, reopened };
}

export function ConsentBanner() {
  const t = useT();
  const { shown, choice, reopened } = useConsentState();
  const heading = useRef<HTMLHeadingElement>(null);
  // Opened from the footer link: move focus to it, so a keyboard or screen-reader user lands on what they asked for.
  useEffect(() => { if (reopened) heading.current?.focus(); }, [reopened]);
  if (!analyticsAvailable() || !shown) return null;
  const signal = privacySignal();
  return (
    <section className="consent-banner" role="region" aria-labelledby="consent-title">
      <h2 id="consent-title" ref={heading} tabIndex={-1}>{t('analyticsConsent.title')}</h2>
      <p>{t(signal ? 'analyticsConsent.signal' : 'analyticsConsent.body')}</p>
      {choice && !signal && <p className="hint" role="status">{t(choice === 'granted' ? 'analyticsConsent.current_granted' : 'analyticsConsent.current_denied')}</p>}
      <div className="consent-actions">
        {signal
          ? <button type="button" onClick={closeConsent}>{t('analyticsConsent.close')}</button>
          : <>
            <button type="button" className="btn-primary" onClick={() => setConsent('granted')}>{t('analyticsConsent.accept')}</button>
            <button type="button" onClick={() => setConsent('denied')}>{t('analyticsConsent.decline')}</button>
            {choice && <button type="button" className="ghost" onClick={closeConsent}>{t('analyticsConsent.close')}</button>}
          </>}
      </div>
    </section>
  );
}

/** The footer link that shows the choice again. Nothing in a build without analytics. */
export function ConsentLink() {
  const t = useT();
  if (!analyticsAvailable()) return null;
  return <button type="button" className="consent-link" onClick={reopenConsent}>{t('analyticsConsent.footerLink')}</button>;
}
