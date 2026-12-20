// The PostHog SDK and its configuration. Only analytics.ts imports this file, and only when the build has a key and a
// host: keep every `posthog-js` import in here, or a build without them would bundle the SDK.
import posthog from 'posthog-js';
// The web-vitals observers, bundled with the SDK's chunk: posthog-js uses them when they are present and would otherwise
// fetch them from PostHog, which disable_external_dependency_loading forbids. Importing them registers them only.
import 'posthog-js/dist/web-vitals';
import type { AnalyticsConfig } from './analytics';
import { scrubCapture } from './analyticsScrub';

/**
 * Where the SDK keeps its anonymous identity. Without the visitor's consent (consent.ts) it is page memory only, for
 * one page load. With it, localStorage, so that a funnel can span visits; never a cookie.
 */
function persistenceFor(storesId: boolean): 'localStorage' | 'memory' {
  return storesId ? 'localStorage' : 'memory';
}

/**
 * Starts the SDK with everything that stores, records, loads or captures on its own turned off. Page views and the
 * product events of events.ts are sent by hand, never identified, and cut down by scrubCapture before they leave.
 * `webVitals` turns on the page-load timings (collectionStart.ts says from when), for every visitor: without
 * attribution, so no element is named, and without network timing.
 */
export function initPostHog(config: AnalyticsConfig, storesId: boolean, webVitals: boolean): void {
  posthog.init(config.key, {
    api_host: config.host,
    // Cookieless without a project setting. Memory until the visitor consents; then localStorage, never a cookie.
    persistence: persistenceFor(storesId),
    person_profiles: 'identified_only', // and identify() is never called
    respect_dnt: true,
    autocapture: false,
    capture_pageview: false, // sent by hand, by route template
    capture_pageleave: false,
    rageclick: false,
    capture_dead_clicks: false,
    capture_heatmaps: false,
    capture_exceptions: false,
    capture_performance: webVitals ? { web_vitals: true, network_timing: false, web_vitals_attribution: false } : false,
    disable_session_recording: true,
    disable_surveys: true,
    disable_product_tours: true,
    disable_conversations: true,
    disable_web_experiments: true,
    // Loads no script from PostHog (no recorder, surveys or site apps), and asks for no feature flags or remote config.
    disable_external_dependency_loading: true,
    advanced_disable_flags: true,
    advanced_disable_toolbar_metrics: true,
    disable_scroll_properties: true,
    disable_capture_url_hashes: true,
    save_referrer: false,
    save_campaign_params: false,
    before_send: (result) => scrubCapture(result),
  });
}

/**
 * Follows a change of the visitor's choice in this page. posthog-js 1.458 migrates its stored properties when
 * `persistence` changes through set_config (PostHogPersistence.update_config): memory to localStorage keeps the
 * current anonymous ID and writes it; localStorage to memory clears the stored entry and its sessionStorage companion.
 * Withdrawing also starts a new anonymous ID (reset) and removes any key the SDK left behind.
 */
export function setStoresId(storesId: boolean): void {
  posthog.set_config({ persistence: persistenceFor(storesId) });
  if (storesId) return;
  posthog.reset(true);
  removeStoredIds();
}

/** Removes every key posthog-js writes to localStorage or sessionStorage ("ph_<key>_…", "__ph_opt_in_out_<key>"). */
export function removeStoredIds(): void {
  for (const store of [globalThis.localStorage, globalThis.sessionStorage]) {
    try {
      if (!store) continue;
      const keys: string[] = [];
      for (let i = 0; i < store.length; i++) {
        const key = store.key(i);
        if (key && (key.startsWith('ph_') || key.startsWith('__ph_'))) keys.push(key);
      }
      for (const key of keys) store.removeItem(key);
    } catch {
      // Storage blocked: nothing was stored in it either.
    }
  }
}

/** Sends a product event (events.ts); scrubCapture keeps only its listed properties. */
export function captureEvent(event: string, properties: Record<string, string | boolean>): void {
  posthog.capture(event, properties);
}

/** Sends a page view for the route template of the page, with its language and, on a repository page, its tab. */
export function capturePageView(template: string, properties: { locale: string; tab?: string }): void {
  const base = typeof location === 'undefined' ? '' : location.origin;
  posthog.capture('$pageview', { $current_url: `${base}${template}`, $pathname: template, ...properties });
}
