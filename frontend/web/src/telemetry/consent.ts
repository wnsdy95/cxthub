// The visitor's choice about the anonymous analytics ID, kept in this browser.
//
// Until the visitor answers, PostHog keeps its identity in page memory only and nothing is stored. After they decline,
// and always when the browser sends Do Not Track or Global Privacy Control, nothing is sent to PostHog at all
// (analytics.ts). After they accept, PostHog keeps one random anonymous ID in localStorage so that a funnel can span visits. The choice itself is kept in localStorage under
// CONSENT_KEY; nothing else is written for it, and no cookie is ever set.

export const CONSENT_KEY = 'cxt.analytics-consent';
export type ConsentChoice = 'granted' | 'denied';

type NavigatorSignals = { doNotTrack?: string | null; msDoNotTrack?: string | null; globalPrivacyControl?: boolean };

/** Whether the browser asks not to be tracked: Do Not Track or Global Privacy Control. */
export function privacySignal(nav: NavigatorSignals | undefined = typeof navigator === 'undefined' ? undefined : navigator as NavigatorSignals,
  win: { doNotTrack?: string | null } | undefined = typeof window === 'undefined' ? undefined : window as { doNotTrack?: string | null }): boolean {
  const yes = (value: unknown) => value === true || value === 1 || value === '1' || value === 'yes';
  return yes(nav?.doNotTrack) || yes(nav?.msDoNotTrack) || yes(win?.doNotTrack) || yes(nav?.globalPrivacyControl);
}

function storage(): Storage | null {
  try { return typeof localStorage === 'undefined' ? null : localStorage; } catch { return null; }
}

/** The choice the visitor made in this browser, or null when they have not made one (or storage is blocked). */
export function readConsent(store: Storage | null = storage()): ConsentChoice | null {
  try {
    const value = store?.getItem(CONSENT_KEY);
    return value === 'granted' || value === 'denied' ? value : null;
  } catch {
    return null;
  }
}

/** Whether PostHog may keep its anonymous ID in localStorage: only with consent and no privacy signal. */
export function storesAnonymousId(choice: ConsentChoice | null = consentChoice(), signal: boolean = privacySignal()): boolean {
  return choice === 'granted' && !signal;
}

/** Whether the visitor declined product analytics: then nothing goes to PostHog. */
export function analyticsDeclined(choice: ConsentChoice | null = consentChoice()): boolean {
  return choice === 'denied';
}

type Listener = () => void;
let current: ConsentChoice | null = null;
const listeners = new Set<Listener>();
let reopened = false;

/** Calls `listener` when the choice changes or the visitor asks to see it again; returns how to stop. */
export function onConsentChange(listener: Listener): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

function notify(): void {
  for (const listener of [...listeners]) listener();
}

/** Records the visitor's choice. Withdrawing a consent is handled by the analytics listener (analytics.ts). */
export function setConsent(choice: ConsentChoice, store: Storage | null = storage()): void {
  try { store?.setItem(CONSENT_KEY, choice); } catch { /* Kept for this page only. */ }
  current = choice;
  reopened = false;
  notify();
}

/** Follows a choice made in another tab of this browser. */
export function followOtherTabs(target: Pick<Window, 'addEventListener'> = window): void {
  target.addEventListener('storage', (event) => {
    if (event.key === CONSENT_KEY || event.key === null) notify();
  });
}

/** The choice, as this page knows it: storage can be blocked, so a choice made here is remembered here too. */
export function consentChoice(): ConsentChoice | null {
  return readConsent() ?? current;
}

/** Shows the choice again (the footer link). */
export function reopenConsent(): void {
  reopened = true;
  notify();
}

/** Whether the visitor asked to see the choice again. */
export function consentReopened(): boolean {
  return reopened;
}

/** Closes the choice without changing it. */
export function closeConsent(): void {
  reopened = false;
  notify();
}

/** Whether the choice is shown: it was never made and the browser sends no privacy signal, or the visitor asked for it. */
export function consentShown(): boolean {
  return reopened || (consentChoice() === null && !privacySignal());
}
