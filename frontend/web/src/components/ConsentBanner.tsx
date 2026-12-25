// The visitor's choice about the anonymous analytics ID (telemetry/consent.ts). Shown once, until the visitor answers,
// and again from the footer link. A build without analytics shows nothing, and a browser that sends Do Not Track or
// Global Privacy Control is never asked: its answer is already no.
import { useEffect, useRef, useState, useSyncExternalStore, type MouseEvent } from 'react';
import { LEGAL_LINKS } from '../billing';
import { useLocale, useT } from '../i18n';
import { LEGAL_PATHS, ownTermsPage } from '../legal';
import { focusOpener, openerNow } from '../opener';
import { AppLink } from './AppLink';
import { analyticsAvailable } from '../telemetry/analytics';
import { useServerStatus } from './Maintenance';
import { closeConsent, consentChoice, consentReopened, consentShown, onConsentChange, privacySignal, reopenConsent, setConsent } from '../telemetry/consent';

function useConsentState() {
  const shown = useSyncExternalStore(onConsentChange, consentShown, () => false);
  const choice = useSyncExternalStore(onConsentChange, consentChoice, () => null);
  const reopened = useSyncExternalStore(onConsentChange, consentReopened, () => false);
  return { shown, choice, reopened };
}

/** How much of the text shows at least; a window that leaves less room than this has the band at the end of the page. */
const LEAST_LINES = 3;

/**
 * The band's height, told to the page: what stands at the bottom of the window leaves room for it, and a control that
 * takes focus is not scrolled under it. The band is at most half as high as the window, and its long text scrolls by
 * itself; only then is the text a stop for the keyboard. Where half the window cannot hold the heading, three lines and
 * the buttons, the band is the last thing on the page instead, at its full height.
 */
function useOwnRoom(shown: boolean) {
  const band = useRef<HTMLElement>(null);
  const text = useRef<HTMLDivElement>(null);
  const [scrolls, setScrolls] = useState(false);
  useEffect(() => {
    const box = band.current, words = text.current;
    if (!shown || !box || !words) return;
    const root = document.documentElement;
    const measure = () => {
      box.classList.remove('is-whole');
      const least = parseFloat(getComputedStyle(words).lineHeight) * LEAST_LINES;
      const cut = words.scrollHeight > words.clientHeight + 1;
      const whole = box.scrollHeight > box.clientHeight + 1 || (cut && words.clientHeight < least);
      box.classList.toggle('is-whole', whole);
      root.style.setProperty('--consent-height', whole ? '0px' : `${box.offsetHeight}px`);
      setScrolls(cut && !whole);
    };
    measure();
    const watch = new ResizeObserver(measure);
    watch.observe(box);
    watch.observe(words);
    window.addEventListener('resize', measure);
    return () => { watch.disconnect(); window.removeEventListener('resize', measure); root.style.removeProperty('--consent-height'); };
  }, [shown]);
  return { band, text, scrolls };
}

/** The section of the privacy policy on what the browser stores and how to refuse it. */
const POLICY_SECTION = 's8';

/** On the policy's own page the link only moves to the section; the app opens a page at a section by itself. */
function toSection(event: MouseEvent) {
  if (location.pathname !== LEGAL_PATHS.privacy || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
  location.hash = POLICY_SECTION;
  document.getElementById(POLICY_SECTION)?.scrollIntoView();
}

export function ConsentBanner() {
  const t = useT();
  const { shown, choice, reopened } = useConsentState();
  const { phase } = useServerStatus();
  const heading = useRef<HTMLHeadingElement>(null);
  const from = useRef<HTMLElement | null>(null);
  // Nobody is asked while the server is down: it would cover what is said about that. Opened from the footer link it shows.
  const visible = analyticsAvailable() && shown && (phase !== 'down' || reopened);
  const { band, text, scrolls } = useOwnRoom(visible);
  // Opened from the footer link: move focus to it, so a keyboard or screen-reader user lands on what they asked for.
  // Closing it gives focus back to the link.
  useEffect(() => {
    if (reopened) { from.current = openerNow(); heading.current?.focus(); return; }
    focusOpener(from.current);
    from.current = null;
  }, [reopened]);
  const locale = useLocale();
  if (!visible) return null;
  const signal = privacySignal();
  return (
    <section ref={band} className="ds ds-consent consent-banner" aria-labelledby="consent-title" lang={locale}>
      <div className="consent-words">
        <h2 id="consent-title" className="ds-h3 ds-focus-quiet" ref={heading} tabIndex={-1}>{t('analyticsConsent.title')}</h2>
        <div ref={text} className="consent-text ds-small" tabIndex={scrolls ? 0 : undefined} role={scrolls ? 'group' : undefined} aria-labelledby={scrolls ? 'consent-title' : undefined}>
          <p>
            {t(signal ? 'analyticsConsent.signal' : 'analyticsConsent.body')}
            {ownTermsPage(LEGAL_LINKS.terms) && <>{' '}<AppLink href={`${LEGAL_PATHS.privacy}#${POLICY_SECTION}`} onClick={toSection}>{t('analyticsConsent.more')}</AppLink></>}
          </p>
          {choice && !signal && <p role="status"><b>{t(choice === 'granted' ? 'analyticsConsent.current_granted' : 'analyticsConsent.current_denied')}</b></p>}
        </div>
      </div>
      <div className="consent-actions">
        {signal
          ? <button type="button" className="ds-btn ds-btn-l" onClick={closeConsent}>{t('analyticsConsent.close')}</button>
          : <>
            <button type="button" className="ds-btn ds-btn-1 ds-btn-l" onClick={() => setConsent('granted')}>{t('analyticsConsent.accept')}</button>
            <button type="button" className="ds-btn ds-btn-l" onClick={() => setConsent('denied')}>{t('analyticsConsent.decline')}</button>
            {choice && <button type="button" className="ds-btn ds-btn-l" onClick={closeConsent}>{t('analyticsConsent.close')}</button>}
          </>}
      </div>
    </section>
  );
}

/** The footer link that shows the choice again. Nothing in a build without analytics. */
export function ConsentLink() {
  const t = useT();
  if (!analyticsAvailable()) return null;
  return <button type="button" className="consent-link ds-link" onClick={reopenConsent}>{t('analyticsConsent.footerLink')}</button>;
}
