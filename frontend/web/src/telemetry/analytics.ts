// Product analytics for the web app: PostHog, and nothing else, and only if this build was given its key and host.
//
// Without both VITE_POSTHOG_KEY and VITE_POSTHOG_HOST nothing here loads, runs or reaches the network: posthog-js is a
// separate chunk that is imported only when both are set, and a build without them does not contain it. A fork or a
// self-hosted build stays silent by leaving them unset. What is sent is listed in docs/TELEMETRY.md: the page view,
// named by route template, the product events of events.ts and, from the date collectionStart.ts gives, web vitals.
import { newCollectionStarted } from './collectionStart';
import { onConsentChange, storesAnonymousId } from './consent';
import { currentLocale, setAnalyticsSink } from './events';
import { routeTab, routeTemplate } from './routeTemplate';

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
 * visitor is on and for each later change of its path, as its route template.
 */
export function startAnalytics(): void {
  // Written against the variables themselves, so that a build without them removes the import below.
  if (!import.meta.env.VITE_POSTHOG_KEY || !import.meta.env.VITE_POSTHOG_HOST) return;
  const config = analyticsConfig({
    VITE_POSTHOG_KEY: import.meta.env.VITE_POSTHOG_KEY,
    VITE_POSTHOG_HOST: import.meta.env.VITE_POSTHOG_HOST,
  });
  if (!config) return;
  void import('./posthog')
    .then((module) => {
      let stores = storesAnonymousId();
      const started = newCollectionStarted();
      // Clicks and heatmaps need the same consent as the stored ID, and begin on the same date as web vitals.
      module.initPostHog(config, stores, started, started && stores);
      // A choice made in this page takes effect at once: see setStoresId and setInteractions.
      onConsentChange(() => {
        const next = storesAnonymousId();
        if (next === stores) return;
        stores = next;
        if (!next) module.setInteractions(false);
        module.setStoresId(next);
        if (next && started) module.setInteractions(true);
      });
      setAnalyticsSink(module.captureEvent);
      let last = '';
      // The app announces every change of address with a popstate event (route.ts), the browser's own history moves too.
      // A new path is a new page view, and so is another tab of the same repository page.
      const view = () => {
        const path = location.pathname;
        const tab = routeTab(path, location.search);
        const key = `${path}\n${tab ?? ''}`;
        if (key === last) return;
        last = key;
        module.capturePageView(routeTemplate(path), { locale: currentLocale(), ...(tab ? { tab } : {}) });
      };
      view();
      window.addEventListener('popstate', view);
    })
    .catch(() => undefined);
}
