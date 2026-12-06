// What may reach PostHog from the page is listed here, never what may not. The only event is a page view, and it
// carries the route template of the page, never its address: owner names, repository names, session and
// invitation identifiers and tokens are in paths, queries, fragments, the referrer and the document title.
import type { CaptureResult } from 'posthog-js';
import { routeTemplate } from './routeTemplate';

/** What PostHog calls a visit with no referrer. */
const DIRECT = '$direct';

/** The one event this app sends. */
export const PAGE_VIEW = '$pageview';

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
 * A page view reduced to what is listed, or null for any other event. Addresses become route templates; the title of
 * the document, query strings, fragments and anything the library adds that is not listed are dropped, and so is
 * everything set on a person.
 */
export function scrubCapture(result: CaptureResult | null, ownOrigin: string = appOrigin()): CaptureResult | null {
  if (!result || result.event !== PAGE_VIEW) return null;
  const properties: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(result.properties ?? {})) {
    if (ADDRESS_PROPERTIES.has(name)) {
      if (typeof value !== 'string' || value === '') continue;
      const reduced = name.endsWith('pathname') ? routeTemplate(value) : scrubPageAddress(value, ownOrigin);
      if (reduced !== '') properties[name] = reduced;
    } else if (ALLOWED_PROPERTIES.has(name)) {
      properties[name] = value;
    }
  }
  return { uuid: result.uuid, event: result.event, properties, ...(result.timestamp ? { timestamp: result.timestamp } : {}) };
}
