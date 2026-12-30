// The parts of the pages that ask for an answer or show what follows from one, beside the app's own analytics
// (src/telemetry/analytics.ts) and error reports (src/telemetry/sentry.ts), for analytics-trial.spec.ts: the spec bundles
// this file, uses them, and reads every request to a stand-in host.
import { createElement, useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import type { BillingSpace } from '../../src/billing';
import { WhereToBegin } from '../../src/components/BillingTrial';
import { guideIn } from '../../src/components/Guide';
import { MarketingPreference } from '../../src/components/Settings';
import { TrialSheet } from '../../src/components/TrialSheet';
import { I18nProvider } from '../../src/i18n';
import { addMessages } from '../../src/i18n/messages';
import { en } from '../../src/i18n/locales/en';
import { enTrial } from '../../src/i18n/locales/en.trial';
import { guide, story } from '../../src/i18n/locales/guide.en';
import { list } from '../../src/i18n/locales/guideList.en';
import { TRIAL_TEXTS, useTrialT } from '../../src/i18n/trial';
import { parseRoute } from '../../src/route';
import { runAnalytics } from '../../src/telemetry/analytics';
import { setConsent } from '../../src/telemetry/consent';
import { initSentry } from '../../src/telemetry/sentry';
import type { User } from '../../src/types';

/** The form of a trial, "Where to begin", and the switch of the account settings. */
type Part = 'form' | 'begin' | 'switch';

declare global {
  interface Window {
    /** `load` lets the SDK arrive, which may come after the form was opened. */
    trialHarness: { start: () => void; load: () => void; /** Reports errors and timings, of every page. */ errors: () => void; open: (part?: Part) => void; consent: typeof setConsent };
  }
}

addMessages('en', en);
TRIAL_TEXTS.en.now = enTrial;
const space = { subject: { kind: 'namespace', id: 'ns-acme' }, kind: 'organization', slug: 'acme-labs', name: 'Acme Labs' } as BillingSpace;
const client = new QueryClient();
const Guide = guideIn({ guide, story, list });
const me: User = { id: 'u', username: 'mina', name: 'Mina', email: 'mina@example.test', marketing_consent: { consented: false, at: '2027-02-01T00:00:00Z' } };
client.setQueryData(['me'], me);

let load = () => {};
const loaded = new Promise<void>((resolve) => { load = resolve; });
window.trialHarness = {
  start: () => runAnalytics({ key: 'phc_e2e', host: 'https://ph.e2e.invalid' }, async () => { await loaded; return import('../../src/telemetry/posthog'); }),
  load: () => load(),
  errors: () => initSentry({ dsn: 'https://e2e@errors.e2e.invalid/1', environment: 'e2e', release: undefined, tracesSampleRate: 1 }),
  open: () => {},
  consent: setConsent,
};

function Page() {
  const [open, setOpen] = useState<Part>();
  const [, moves] = useState(0);
  const route = parseRoute(location.pathname);
  useEffect(() => {
    const moved = () => { moves((n) => n + 1); setOpen(undefined); };
    window.addEventListener('popstate', moved);
    return () => window.removeEventListener('popstate', moved);
  }, []);
  window.trialHarness.open = setOpen;
  const tt = useTrialT(true)!;
  const user = useQuery({ queryKey: ['me'], queryFn: async () => me, staleTime: Infinity }).data ?? me;
  const close = () => setOpen(undefined);
  return createElement('main', null,
    createElement('button', { type: 'button', id: 'beside' }, 'Beside the form'),
    route?.kind === 'guide' && createElement(Guide, { page: route.page }),
    open === 'begin' && createElement(WhereToBegin, { answers: { name: 'Mina', job_level: 'lead', role: 'security', company_size: 's51_200', purposes: ['review'] } }),
    open === 'switch' && createElement(MarketingPreference, { consent: user.marketing_consent! }),
    open === 'form' && createElement(TrialSheet, { tt, spaces: [space], tier: 'pro', days: 14, paysBelow: () => false, basicBelow: () => false, onStarted: close, onReload: close, onClose: close }));
}
createRoot(document.getElementById('root')!).render(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, createElement(Page))));
