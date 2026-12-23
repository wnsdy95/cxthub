// Apart from parts.ts: Settings shows it, and Settings is in one of the files that parts.ts names.
import { part } from './onDemand';

export const billing = part((route) => route?.kind === 'account' && route.section === 'billing', () => import('./components/BillingSettings'));
