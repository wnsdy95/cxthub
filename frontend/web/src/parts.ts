// The files of the app that are not in the first one. The first holds what a visitor meets: the landing page, prices, the
// legal pages, signing in, and what is said when the server is down. scripts/check-first-load.mjs keeps it that small.
import { part } from './onDemand';
import { heldByWeb } from './route';

/** Repositories, profiles, settings, organizations and the cards that answer a request: one file, since each leads to the others. */
export const workspace = part(
  (route) => !heldByWeb(route) && route?.kind !== 'notFound' && route?.kind !== 'enterprise' && route?.kind !== 'enterpriseJoin',
  () => import('./workspace'),
);
export const accountEmail = part((route) => route?.kind === 'accountEmail', () => import('./components/AccountEmail'));
export const enterprise = part((route) => route?.kind === 'enterprise', () => import('./components/EnterpriseProfile'));
export const enterpriseJoin = part((route) => route?.kind === 'enterpriseJoin', () => import('./components/EnterpriseJoin'));
