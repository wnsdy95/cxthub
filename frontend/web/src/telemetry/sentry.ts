// The Sentry SDK and its configuration. Only errorTracking.ts imports this file, and only when the build has a DSN:
// keep every `@sentry/react` import in here, or a build without a DSN would bundle the SDK.
import * as Sentry from '@sentry/react';
import { ApiError, ServerDownError } from '../api';
import type { ErrorTrackingConfig } from './errorTracking';
import { routeTemplate } from './routeTemplate';
import { scrubBreadcrumb, scrubEvent, scrubSpan } from './scrub';

// The integrations the SDK adds on its own that this app does not want: session tracking (release health), the
// locale and time zone of the visitor, and the console, whose output can hold conversation text and would become
// breadcrumbs. Breadcrumbs are added back below without clicks: a click is described by the element's attributes,
// among them its title and its alt text, and the app puts the titles of sessions and documents there.
// (scrub.ts drops console breadcrumbs and strips click descriptions as well, should another integration make them.)
const DROPPED_INTEGRATIONS = new Set(['BrowserSession', 'CultureContext', 'Console', 'Breadcrumbs']);

/**
 * Nothing the SDK could collect on its own is collected. In version 11 these are the only data settings (the
 * older sendDefaultPii is gone): every category is off, and what each event and span still holds is cut down by
 * scrub.ts. One name in the query is let through to it, the mark of a page that is not to be named (UNTOLD in
 * routeTemplate.ts): scrub.ts names the page by it, and sends no query.
 */
const NO_DATA_COLLECTION: NonNullable<Sentry.BrowserOptions['dataCollection']> = {
  userInfo: false,
  cookies: false,
  httpHeaders: false,
  httpBodies: [],
  urlQueryParams: { allow: ['from'] },
  graphQL: { document: false, variables: false },
  genAI: { inputs: false, outputs: false },
  mcp: { inputs: false, outputs: false },
  databaseQueryData: false,
  queues: false,
  stackFrameVariables: false,
  frameContextLines: 0,
};

/** Starts the SDK. Replay, logs, profiling and the feedback widget are not part of it. */
export function initSentry(config: ErrorTrackingConfig): void {
  Sentry.init({
    dsn: config.dsn,
    environment: config.environment,
    release: config.release,
    dataCollection: NO_DATA_COLLECTION,
    initialScope: { tags: { service: 'web' } },
    integrations: (defaults) => [
      ...defaults.filter((integration) => !DROPPED_INTEGRATIONS.has(integration.name)),
      Sentry.breadcrumbsIntegration({ dom: false }),
      Sentry.browserTracingIntegration(),
    ],
    tracesSampleRate: config.tracesSampleRate,
    // The API is not asked to take trace headers yet: it would have to allow sentry-trace and baggage in CORS.
    tracePropagationTargets: [],
    // The app's router has no templates of its own; routeTemplate reads them from its parse of the path. The
    // SDK names page loads, navigations and the scope's transaction after what this returns.
    routeProvider: Sentry.createUrlRouteProvider((url) => routeTemplate(`${url.pathname}${url.search}`)),
    beforeSend: (event, hint) => {
      // The server is known to be down, and this is a request the page itself refused or saw cut off by that.
      if (hint?.originalException instanceof ServerDownError) return null;
      const scrubbed = scrubEvent(event);
      // The text of an error the server answered is the server's own words, and names what it was asked for.
      const original = hint?.originalException;
      if (original instanceof ApiError) {
        for (const value of scrubbed.exception?.values ?? []) value.value = `API error ${original.status} ${original.code}`.trim();
      }
      return scrubbed;
    },
    beforeSendSpan: scrubSpan,
    beforeBreadcrumb: scrubBreadcrumb,
  });
}

/** Reports an error the app's boundary caught while rendering. */
export function captureRenderError(error: unknown, componentStack: string | null | undefined): void {
  Sentry.captureReactException(error, { componentStack: componentStack ?? '' }, { mechanism: { handled: true, type: 'auto.function.react.error_boundary' } });
}
