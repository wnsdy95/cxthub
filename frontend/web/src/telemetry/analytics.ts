// Product analytics for the web app: PostHog, and nothing else, and only if this build was given its key and host.
//
// Without both VITE_POSTHOG_KEY and VITE_POSTHOG_HOST nothing here loads, runs or reaches the network: posthog-js is a
// separate chunk that is imported only when both are set, and a build without them does not contain it. A fork or a
// self-hosted build stays silent by leaving them unset. What is sent is listed in docs/TELEMETRY.md: the page view,
// named by route template, the product events of events.ts and, from the date collectionStart.ts gives, web vitals.
import { newCollectionStarted } from './collectionStart';
import { analyticsDeclined, followOtherTabs, onConsentChange, storesAnonymousId } from './consent';
import { currentLocale, setAnalyticsSink } from './events';
import { isUntold, routeTab, routeTemplate } from './routeTemplate';

export interface AnalyticsConfig {
  key: string;
  /** The origin of the PostHog host the page sends to. */
  host: string;
}

type Env = Partial<Record<'VITE_POSTHOG_KEY' | 'VITE_POSTHOG_HOST', string>>;

/** An HTTPS origin, or an HTTP one on this machine, which a local PostHog or a test double has; anything else is not one. */
function hostOrigin(raw: string | undefined): string | null {
  const value = raw?.trim();
  if (!value) return null;
  try {
    const url = new URL(value);
    const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
    if (url.protocol !== 'https:' && !(url.protocol === 'http:' && local)) return null;
    if (url.username || url.password || url.pathname !== '/' || url.search || url.hash) return null;
    return url.origin;
  } catch {
    return null;
  }
}

/** The configuration the build was given, or null when analytics is off: both values are needed. */
export function analyticsConfig(env: Env): AnalyticsConfig | null {
  const key = env.VITE_POSTHOG_KEY?.trim();
  const host = hostOrigin(env.VITE_POSTHOG_HOST);
  return key && host ? { key, host } : null;
}

/** Whether this build sends analytics at all; without it, the consent choice is not offered, since nothing would be stored. */
export function analyticsAvailable(): boolean {
  if (!import.meta.env.VITE_POSTHOG_KEY || !import.meta.env.VITE_POSTHOG_HOST) return false;
  return analyticsConfig({ VITE_POSTHOG_KEY: import.meta.env.VITE_POSTHOG_KEY, VITE_POSTHOG_HOST: import.meta.env.VITE_POSTHOG_HOST }) !== null;
}

/**
 * Starts analytics if the build has a key and a host. Call it once, before the app renders. It never throws and never
 * waits: if the chunk cannot load (offline, blocked) the app runs without it. A page view is sent for the page the
 * visitor is on and for each later change of its path, as its route template. Nothing is sent, and the chunk is not
 * loaded, for a visitor who declined.
 */
export function startAnalytics(): void {
  // Written against the variables themselves, so that a build without them removes the import below.
  if (!import.meta.env.VITE_POSTHOG_KEY || !import.meta.env.VITE_POSTHOG_HOST) return;
  const config = analyticsConfig({
    VITE_POSTHOG_KEY: import.meta.env.VITE_POSTHOG_KEY,
    VITE_POSTHOG_HOST: import.meta.env.VITE_POSTHOG_HOST,
  });
  if (!config) return;
  followOtherTabs();
  runAnalytics(config, () => import('./posthog'));
}

let holds = 0;
let onHold = () => {};

/**
 * Holds clicks, heatmaps and the recording off, whatever the visitor chose, until the function it returns is called. For a
 * part of a page about the person: the place of a click in a list says what was answered. Page views and product events go on.
 */
export function holdInteractions(): () => void {
  const count = (by: number) => { holds += by; onHold(); };
  count(1);
  return () => count(-1);
}

/** What analytics needs of posthog.ts, which a test can stand in for. */
export type AnalyticsSdk = Pick<typeof import('./posthog'), 'initPostHog' | 'setInteractions' | 'setStoresId' | 'setSending' | 'captureEvent' | 'capturePageView'>;

/** The address of the page, and how to hear that it changed. */
export interface AnalyticsPage {
  at: () => { pathname: string; search: string };
  onMove: (listener: () => void) => void;
}
const browserPage: AnalyticsPage = {
  at: () => location,
  onMove: (listener) => window.addEventListener('popstate', listener),
};

/**
 * Follows the visitor's choice. While it is Decline, the SDK is not loaded; if it already runs, it stops, and what it
 * and the page hold unsent is dropped. Otherwise the SDK is loaded once and sends, as the choice allows.
 */
export function runAnalytics(config: AnalyticsConfig, load: () => Promise<AnalyticsSdk>, page: AnalyticsPage = browserPage): void {
  let sdk: AnalyticsSdk | null = null;
  let loading = false;
  let sending = false;
  let stores = false;
  // Clicks and heatmaps need the same consent as the stored ID, and begin on the same date as web vitals.
  const started = newCollectionStarted();
  let last = '';
  // The app announces every change of address with a popstate event (route.ts), the browser's own history moves too.
  // A new path is a new page view, and so is another tab of the same repository page.
  const view = () => {
    if (!sdk || !sending) return;
    const { pathname: path, search } = page.at();
    const tab = routeTab(path, search);
    const key = `${path}\n${tab ?? ''}`;
    if (key === last) return;
    last = key;
    if (isUntold(search)) return;
    sdk.capturePageView(routeTemplate(path), { locale: currentLocale(), ...(tab ? { tab } : {}) });
  };
  const begin = (module: AnalyticsSdk) => {
    sending = true;
    setAnalyticsSink(module.captureEvent);
    last = '';
    view();
  };
  const follow = () => {
    if (analyticsDeclined()) {
      // First the queue of the page, then a sink that keeps nothing.
      setAnalyticsSink(() => undefined, true);
      if (sdk && sending) {
        sdk.setInteractions(false);
        sdk.setStoresId(false);
        sdk.setSending(false);
      }
      sending = false;
      stores = false;
      return;
    }
    if (!sdk) {
      if (loading) return;
      loading = true;
      setAnalyticsSink(null); // kept until the SDK has loaded
      load().then((module) => {
        loading = false;
        if (analyticsDeclined()) return;
        sdk = module;
        stores = storesAnonymousId();
        module.initPostHog(config, stores, started, started && stores && !holds);
        page.onMove(view);
        begin(module);
      }).catch(() => undefined);
      return;
    }
    const resumed = !sending;
    if (resumed) sdk.setSending(true);
    // A choice made in this page takes effect at once: see setStoresId and setInteractions.
    const next = storesAnonymousId();
    if (next !== stores) {
      stores = next;
      if (!next) sdk.setInteractions(false);
      sdk.setStoresId(next);
      if (next && started && !holds) sdk.setInteractions(true);
    }
    if (resumed) begin(sdk);
  };
  onHold = () => { if (sending && stores && started) sdk?.setInteractions(!holds); };
  onConsentChange(follow);
  follow();
}
