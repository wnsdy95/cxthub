// The PostHog SDK and its configuration. Only analytics.ts imports this file, and only when the build has a key and a
// host: keep every `posthog-js` import in here, or a build without them would bundle the SDK.
import posthog from 'posthog-js';
// The web-vitals observers, bundled with the SDK's chunk: posthog-js uses them when they are present and would otherwise
// fetch them from PostHog, which disable_external_dependency_loading forbids. Importing them registers them only.
import 'posthog-js/dist/web-vitals';
// The dead-click observer, bundled for the same reason; it runs only when interactions are on (see interactionOptions).
import 'posthog-js/dist/dead-clicks-autocapture';
import type { AnalyticsConfig } from './analytics';
import { recordedAtSource, scrubCapture } from './analyticsScrub';

/**
 * Whether clicks, heatmaps, rage clicks and dead clicks may leave: the visitor consented (consent.ts) and the new
 * collection has begun (collectionStart.ts). Read by every capture, so withdrawing stops them at once.
 */
let interactions = false;

/**
 * The SDK options that observe clicks. Text and attribute names are masked at the source; scrubCapture then keeps only
 * the element's tag and position, the kind of event and the page's route template. No copied text, no field value.
 */
function interactionOptions(on: boolean) {
  return {
    autocapture: on ? { dom_event_allowlist: ['click', 'submit', 'change'] as ('click' | 'submit' | 'change')[], capture_copied_text: false, capture_value_css_selector_allowlist: [] } : false,
    rageclick: on,
    capture_dead_clicks: on,
    capture_heatmaps: on,
  };
}

/**
 * Where the SDK keeps its anonymous identity. Without the visitor's consent (consent.ts) it is page memory only, for
 * one page load. With it, localStorage, so that a funnel can span visits; never a cookie.
 */
/**
 * The masked session recording (PR 5b): every text and input masked, every attribute masked except the few that lay
 * a page out and the app's own style sheets (recordedAtSource), no network, console, canvas or fonts, and events left
 * uncompressed so that scrubCapture can read and rebuild them. It starts only with interactions, and the recorder is
 * fetched from this site's own bundle only then.
 */
const RECORDING_OPTIONS = {
  maskAllInputs: true,
  maskTextSelector: '*',
  maskAttributeFn: (name: string, value: string, element?: Element) => (recordedAtSource(name, value, element) ? value : '*'),
  recordHeaders: false,
  recordBody: false,
  recordCrossOriginIframes: false,
  collectFonts: false,
  captureJsonLd: false,
  compress_events: false,
};

/**
 * What PostHog's remote configuration would say, given here because the page asks for none: recording may run (it runs
 * only when started), autocapture, dead clicks and heatmaps follow the options passed to init, and what is sent is
 * packed with gzip, as everywhere else: a recording holds the page's style sheets. Read at init.
 */
function preloadRemoteConfig(token: string): void {
  const holder = window as unknown as { _POSTHOG_REMOTE_CONFIG?: Record<string, { config: Record<string, unknown> }> };
  holder._POSTHOG_REMOTE_CONFIG = {
    ...holder._POSTHOG_REMOTE_CONFIG,
    [token]: { config: { supportedCompression: ['gzip-js'], sessionRecording: { endpoint: '/s/' }, autocapture_opt_out: false, captureDeadClicks: true, heatmaps: true } },
  };
}

let recorder: Promise<unknown> | null = null;

/** Starts the masked recording, once the recorder has loaded, if interactions are still on by then. */
function startRecording(): void {
  recorder ??= import('posthog-js/dist/posthog-recorder');
  void recorder.then(() => {
    if (!interactions) return;
    // Not startSessionRecording(true): it overrides sampling, flags and triggers, of which this site sets none, and
    // takes the whole page once more for each.
    posthog.set_config({ disable_session_recording: false });
  }).catch(() => undefined);
}

function stopRecording(): void {
  posthog.stopSessionRecording();
  posthog.set_config({ disable_session_recording: true });
}

function persistenceFor(storesId: boolean): 'localStorage' | 'memory' {
  return storesId ? 'localStorage' : 'memory';
}

/**
 * Starts the SDK with everything that stores, records, loads or captures on its own turned off. Page views and the
 * product events of events.ts are sent by hand, never identified, and cut down by scrubCapture before they leave.
 * `webVitals` turns on the page-load timings (collectionStart.ts says from when), for every visitor: without
 * attribution, so no element is named, and without network timing. `clicks` turns on the interactions above, for a
 * visitor who consented, from the same date.
 */
export function initPostHog(config: AnalyticsConfig, storesId: boolean, webVitals: boolean, clicks: boolean): void {
  interactions = clicks;
  if (typeof window !== 'undefined') preloadRemoteConfig(config.key);
  posthog.init(config.key, {
    api_host: config.host,
    // Cookieless without a project setting. Memory until the visitor consents; then localStorage, never a cookie.
    persistence: persistenceFor(storesId),
    person_profiles: 'identified_only', // and identify() is never called
    respect_dnt: true,
    ...interactionOptions(clicks),
    mask_all_text: true,
    mask_all_element_attributes: true,
    capture_pageview: false, // sent by hand, by route template
    capture_pageleave: false,
    capture_exceptions: false,
    capture_performance: webVitals ? { web_vitals: true, network_timing: false, web_vitals_attribution: false } : false,
    disable_session_recording: true, // until startRecording
    session_recording: RECORDING_OPTIONS,
    enable_recording_console_log: false,
    disable_surveys: true,
    disable_product_tours: true,
    disable_conversations: true,
    disable_web_experiments: true,
    // Loads no script from PostHog (the recorder and observers come from this site), and asks for no feature flags or
    // remote configuration (preloadRemoteConfig stands in for it).
    disable_external_dependency_loading: true,
    advanced_disable_flags: true,
    advanced_disable_toolbar_metrics: true,
    disable_scroll_properties: true,
    disable_capture_url_hashes: true,
    save_referrer: false,
    save_campaign_params: false,
    before_send: (result) => scrubCapture(result, undefined, interactions),
  });
  if (clicks) startRecording();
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

/**
 * Turns the interactions (and the masked recording) on or off in this page. Off takes effect at the next capture
 * whatever the SDK does, since scrubCapture drops them; the SDK's own observers and the recorder are stopped too.
 */
export function setInteractions(on: boolean): void {
  interactions = on;
  posthog.set_config(interactionOptions(on));
  if (on) startRecording();
  else stopRecording();
}

/**
 * Lets the SDK send, or not. The SDK sends events in batches and tries failed ones again, and every request, also the
 * last ones of a page that is left, is dropped where it would go out while `__loaded` is false. It has no option for
 * that: opt_out_capturing still sends what is waiting. analytics-payload.spec.ts checks it in a browser.
 */
export function setSending(on: boolean): void {
  posthog.__loaded = on;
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
