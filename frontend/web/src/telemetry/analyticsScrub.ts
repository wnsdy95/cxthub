// What may reach PostHog from the page is listed here, never what may not. The events are the page view, the
// product events of events.ts and web vitals (page-load timings). Each carries the route template of the page, never its address: owner names,
// repository names, session and invitation identifiers and tokens are in paths, queries, fragments, the referrer and
// the document title. A product event keeps only the properties events.ts lists for it, each with a listed value.
import type { CaptureResult } from 'posthog-js';
import { allowedPageViewValue, allowedValue, isProductEvent } from './events';
import { routeTemplate } from './routeTemplate';

/** What PostHog calls a visit with no referrer. */
const DIRECT = '$direct';

/** The page view, which this app sends by hand. */
export const PAGE_VIEW = '$pageview';

/** The page-load timings posthog-js sends (capture_performance.web_vitals). */
export const WEB_VITALS = '$web_vitals';

/** The metrics web vitals report; each is `$web_vitals_<name>_value` (a number) and `$web_vitals_<name>_event`. */
const WEB_VITAL_NAMES = ['LCP', 'CLS', 'FCP', 'INP', 'TTFB'] as const;

/** What a metric's own record may say, each a number or one of the listed words. */
const METRIC_WORDS: Record<string, readonly string[]> = {
  name: WEB_VITAL_NAMES,
  rating: ['good', 'needs-improvement', 'poor'],
  navigationType: ['navigate', 'reload', 'back-forward', 'back-forward-cache', 'prerender', 'restore', 'soft-navigation'],
};
const METRIC_NUMBERS = new Set(['value', 'delta', 'timestamp']);
const METRIC_IDS = new Set(['$session_id', '$window_id']);

/** Properties of an event that carry an address. Each is reduced to a route template (or, for another site, to its origin). */
const ADDRESS_PROPERTIES = new Set([
  '$current_url', '$pathname', '$referrer', '$session_entry_url', '$session_entry_pathname', '$session_entry_referrer',
  '$prev_pageview_pathname',
]);

/** Properties of an event that stay as they are: the library, the browser, and the identifiers of a visit that has no person. */
const ALLOWED_PROPERTIES = new Set([
  'token', 'distinct_id', '$device_id', '$session_id', '$window_id', '$is_identified', '$process_person_profile', '$lib',
  '$lib_version', '$insert_id', '$time', '$browser', '$browser_version', '$os', '$os_version', '$device_type', '$host',
  '$referring_domain', '$session_entry_host', '$session_entry_referring_domain', '$config_defaults', '$sent_at',
  '$lib_rate_limit_remaining_tokens', '$pageview_id', '$prev_pageview_id', '$prev_pageview_duration',
]);

function origin(address: string): string {
  try { return new URL(address).origin; } catch { return ''; }
}

function appOrigin(): string {
  return typeof location === 'undefined' ? '' : location.origin;
}

/**
 * An address as it may be reported. One of the app's own is its route template (with its origin, when it was
 * written with one); an address on another site is only that site's origin, since its path is not ours to name.
 */
export function scrubPageAddress(address: string, ownOrigin: string = appOrigin()): string {
  if (!address) return '';
  // PostHog writes "$direct" for a visit that came from nowhere. Anything else that is not an address says nothing we know.
  if (address === DIRECT) return address;
  if (!address.startsWith('/') && !/^[a-z][a-z0-9+.-]*:\/\//i.test(address)) return '';
  const base = origin(address);
  if (base !== '' && ownOrigin !== '' && base !== ownOrigin) return `${base}/`;
  const template = routeTemplate(address);
  return base ? `${base}${template}` : template;
}

/**
 * A page view or a product event reduced to what is listed, or null for any other event. Addresses become route
 * templates; the title of the document, query strings, fragments and anything the library adds that is not listed are
 * dropped, and so is everything set on a person. A product event's own properties stay only when events.ts lists
 * them for that event with that value; a page view keeps only its language and tab (PAGE_VIEW_PROPERTIES).
 */
export function scrubCapture(result: CaptureResult | null, ownOrigin: string = appOrigin()): CaptureResult | null {
  if (result?.event === WEB_VITALS) return scrubWebVitals(result, ownOrigin);
  if (!result || (result.event !== PAGE_VIEW && !isProductEvent(result.event))) return null;
  const product = result.event !== PAGE_VIEW;
  const properties: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(result.properties ?? {})) {
    if (ADDRESS_PROPERTIES.has(name)) {
      if (typeof value !== 'string' || value === '') continue;
      const reduced = name.endsWith('pathname') ? routeTemplate(value) : scrubPageAddress(value, ownOrigin);
      if (reduced !== '') properties[name] = reduced;
    } else if (ALLOWED_PROPERTIES.has(name)) {
      properties[name] = value;
    } else if (product ? allowedValue(result.event, name, value) : allowedPageViewValue(name, value)) {
      properties[name] = value;
    }
  }
  return { uuid: result.uuid, event: result.event, properties, ...(result.timestamp ? { timestamp: result.timestamp } : {}) };
}

function finiteNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value);
}

/** One metric's record reduced to its name, numbers, rating and navigation type, with its address a route template. */
function scrubMetric(metric: unknown, name: string, ownOrigin: string): Record<string, unknown> | null {
  if (!metric || typeof metric !== 'object') return null;
  const record = metric as Record<string, unknown>;
  if (record.name !== name) return null;
  const out: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(record)) {
    if (METRIC_NUMBERS.has(key)) {
      if (finiteNumber(value)) out[key] = value;
    } else if (Object.prototype.hasOwnProperty.call(METRIC_WORDS, key)) {
      if (typeof value === 'string' && METRIC_WORDS[key].includes(value)) out[key] = value;
    } else if (METRIC_IDS.has(key)) {
      if (typeof value === 'string') out[key] = value;
    } else if (key === '$current_url') {
      const reduced = typeof value === 'string' ? scrubPageAddress(value, ownOrigin) : '';
      if (reduced !== '') out[key] = reduced;
    }
    // Anything else (the metric's own id, the navigation URL and id, attribution, entries) is dropped.
  }
  return out;
}

/**
 * A web-vitals event reduced to the listed SDK properties, the page's route template and, for each metric, its value
 * and the record scrubMetric keeps. Attribution, which would name page elements, is turned off and dropped here too.
 */
function scrubWebVitals(result: CaptureResult, ownOrigin: string): CaptureResult | null {
  const properties: Record<string, unknown> = {};
  let metrics = 0;
  for (const [name, value] of Object.entries(result.properties ?? {})) {
    if (ADDRESS_PROPERTIES.has(name)) {
      if (typeof value !== 'string' || value === '') continue;
      const reduced = name.endsWith('pathname') ? routeTemplate(value) : scrubPageAddress(value, ownOrigin);
      if (reduced !== '') properties[name] = reduced;
    } else if (ALLOWED_PROPERTIES.has(name)) {
      properties[name] = value;
    }
  }
  for (const metric of WEB_VITAL_NAMES) {
    const value = result.properties?.[`$web_vitals_${metric}_value`];
    const record = scrubMetric(result.properties?.[`$web_vitals_${metric}_event`], metric, ownOrigin);
    if (!finiteNumber(value) || !record) continue;
    properties[`$web_vitals_${metric}_value`] = value;
    properties[`$web_vitals_${metric}_event`] = record;
    metrics++;
  }
  if (metrics === 0) return null;
  return { uuid: result.uuid, event: result.event, properties, ...(result.timestamp ? { timestamp: result.timestamp } : {}) };
}
