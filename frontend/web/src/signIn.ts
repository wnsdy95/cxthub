// Opening the sign-in card from a page, and saying why it appeared.
//
// The card is not a route of its own: it is drawn over the address the person
// is on. Opening it from a button adds a history entry with the same address,
// so the browser's Back closes the card instead of leaving the site. Opening it
// because the page cannot be shown (a private or missing repository) replaces
// the entry, so Back does not return to a page that opens the card again.
import type { Route } from './route';
import type { MsgKey, Vars } from './i18n';

/** Which form the sign-in card opens in. */
export type SignInMode = 'login' | 'signup';

/** How the card's history entry was made. */
export type SignInEntry = 'pushed' | 'replaced';

const KEY = 'cxtSignIn';

type HistoryLike = Pick<History, 'pushState' | 'replaceState'>;

/** The sign-in entry a history state records, if it is one. */
export function signInEntry(state: unknown): SignInEntry | null {
  if (!state || typeof state !== 'object') return null;
  const value = (state as Record<string, unknown>)[KEY];
  return value === 'pushed' || value === 'replaced' ? value : null;
}

/** Records that the sign-in card is open at the current address. */
export function markSignIn(entry: SignInEntry, history: HistoryLike, href: string): void {
  const state = { [KEY]: entry };
  if (entry === 'pushed') history.pushState(state, '', href);
  else history.replaceState(state, '', href);
}

/** Why the sign-in card appeared, for an address that needs an account. */
export function loginReason(route: Route, repositoryUnavailable: boolean): { key: MsgKey; vars?: Vars } | null {
  switch (route?.kind) {
    case 'device':
      return { key: 'auth.reasonDevice' };
    case 'mcpConsent':
      return { key: 'auth.reasonMcp' };
    case 'invite':
      return { key: 'auth.reasonInvite' };
    case 'repository':
      return repositoryUnavailable ? { key: 'auth.reasonRepository', vars: { owner: route.username, repository: route.slug } } : null;
    default:
      return null;
  }
}
