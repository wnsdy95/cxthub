// Product analytics for the web app: PostHog, and nothing else, and only if this build was given its key and host.
//
// Without both VITE_POSTHOG_KEY and VITE_POSTHOG_HOST nothing here loads, runs or reaches the network: posthog-js is a
// separate chunk that is imported only when both are set, and a build without them does not contain it. A fork or a
// self-hosted build stays silent by leaving them unset. What is sent is listed in docs/TELEMETRY.md: one event, the page
// view, named by route template.
import { routeTemplate } from './routeTemplate';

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
      module.initPostHog(config);
      let last = '';
      // The app announces every change of address with a popstate event (route.ts), the browser's own history moves too.
      const view = () => {
        const path = location.pathname;
        if (path === last) return;
        last = path;
        module.capturePageView(routeTemplate(path));
      };
      view();
      window.addEventListener('popstate', view);
    })
    .catch(() => undefined);
}
