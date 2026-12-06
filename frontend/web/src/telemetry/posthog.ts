// The PostHog SDK and its configuration. Only analytics.ts imports this file, and only when the build has a key and a
// host: keep every `posthog-js` import in here, or a build without them would bundle the SDK.
import posthog from 'posthog-js';
import type { AnalyticsConfig } from './analytics';
import { scrubCapture } from './analyticsScrub';

/**
 * Starts the SDK with everything that stores, records, loads or captures on its own turned off. Page views are sent by
 * hand (capturePageView), never identified, and cut down by scrubCapture before they leave.
 */
export function initPostHog(config: AnalyticsConfig): void {
  posthog.init(config.key, {
    api_host: config.host,
    // Cookieless without a project setting: identity lives in page memory for one page load. No cookie, no localStorage.
    persistence: 'memory',
    person_profiles: 'identified_only', // and identify() is never called
    respect_dnt: true,
    autocapture: false,
    capture_pageview: false, // sent by hand, by route template
    capture_pageleave: false,
    rageclick: false,
    capture_dead_clicks: false,
    capture_heatmaps: false,
    capture_exceptions: false,
    capture_performance: false,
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

/** Sends a page view for the route template of the page. */
export function capturePageView(template: string): void {
  const base = typeof location === 'undefined' ? '' : location.origin;
  posthog.capture('$pageview', { $current_url: `${base}${template}`, $pathname: template });
}
