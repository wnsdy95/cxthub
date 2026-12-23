// A page that runs the app's own PostHog setup (src/telemetry/posthog.ts) and nothing else, for analytics-payload.spec.ts:
// the spec bundles this file, serves it next to a page full of private-looking text, and reads every request the SDK
// sends to a stand-in PostHog host.
import { captureEvent, initPostHog, setInteractions, setSending, setStoresId } from '../../src/telemetry/posthog';

declare global {
  interface Window {
    analyticsHarness: { start: (clicks: boolean) => void; setInteractions: (on: boolean) => void; capture: () => void; decline: () => void; resume: () => void };
  }
}

window.analyticsHarness = {
  start: (clicks) => initPostHog({ key: 'phc_e2e', host: 'https://ph.e2e.invalid' }, clicks, true, clicks),
  setInteractions,
  capture: () => captureEvent('auth_opened', { mode: 'signup', source: 'gate', locale: 'en' }),
  // What analytics.ts does when the visitor declines, and when they change their mind.
  decline: () => { setInteractions(false); setStoresId(false); setSending(false); },
  resume: () => setSending(true),
};
