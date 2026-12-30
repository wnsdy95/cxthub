// What may reach Sentry from the page is listed here, never what may not: whatever an event or a span holds
// that is not on a list is dropped. Owner names, repository names, session identifiers and tokens are in
// addresses, queries, referrers, the title of the document, the text of the page and the text of errors, so
// none of those is on a list, and the text that stays is redacted.
import type { BrowserOptions, Breadcrumb, ErrorEvent } from '@sentry/react';
import { redactText } from './redactText';
import { isUntold, routeTemplate, UNMATCHED_ROUTE } from './routeTemplate';

/** The span the SDK hands to beforeSendSpan. */
export type StreamedSpanJSON = Parameters<NonNullable<BrowserOptions['beforeSendSpan']>>[0];

/** Tags an event may carry. Their values are the app's own. */
const ALLOWED_TAGS = new Set(['service', 'route']);
/** Contexts an event may carry: the browser and the system it ran in, and the trace it belongs to. */
const ALLOWED_CONTEXTS = new Set(['browser', 'os', 'trace']);
/** Request headers an event may carry. The referrer is not one. */
const ALLOWED_HEADERS = new Set(['user-agent']);
/** The data of a breadcrumb that stays. Addresses in it are reduced to route templates. */
const ALLOWED_BREADCRUMB_DATA = new Set(['method', 'status_code', 'from', 'to', 'url']);
/** Breadcrumb categories that are dropped whole. Console output can hold conversation text. */
const DROPPED_BREADCRUMBS = new Set(['console']);
/** Span attributes that stay, by name or by prefix. */
const ALLOWED_ATTRIBUTES = new Set([
  'sentry.op', 'sentry.origin', 'sentry.source', 'sentry.sample_rate', 'sentry.kind', 'sentry.release', 'sentry.environment',
  'sentry.segment.id', 'sentry.segment.name', 'sentry.segment.name.source', 'sentry.sdk.name', 'sentry.sdk.version',
  'sentry.idle_span_finish_reason', 'sentry.browser.name', 'sentry.browser.version',
  'http.request.method', 'http.response.status_code', 'http.response_content_length', 'http.response_transfer_size',
  'http.response_body_size', 'http.decoded_response_content_length', 'url.template', 'network.protocol.version',
  'server.address', 'browser.name', 'browser.version', 'os.name', 'os.version', 'performance.timeOrigin',
  'performance.activationStart', 'performance.navigationType', 'effectiveConnectionType', 'deviceMemory', 'hardwareConcurrency',
  'lcp.size', 'cls.source', 'inp.interaction_id',
]);
const ALLOWED_ATTRIBUTE_PREFIXES = ['ui.', 'resource.render_blocking_status'];
/** What a web vital measured, and how. Its other words describe an element by its id and its texts, so only numbers stay beside these. */
const WEB_VITAL = 'browser.web_vital.';
const WEB_VITAL_WORDS = new Set(['browser.web_vital.inp.interaction_type', 'browser.web_vital.lcp.report_event', 'browser.web_vital.cls.report_event']);
/** Attributes whose value is an address: it is reduced to a route template. */
const ADDRESS_ATTRIBUTES = new Set(['url.full', 'http.url', 'url.path', 'url.template']);

function origin(address: string): string {
  try { return new URL(address).origin; } catch { return ''; }
}

/** An address as it may be reported: the origin it was on, and the route template of its path. */
export function scrubAddress(address: string): string {
  const template = routeTemplate(address);
  const base = origin(address);
  return base ? `${base}${template}` : template;
}

/**
 * The name of a route as it may be reported. A span or a transaction named after a path is renamed to the
 * path's template; anything that is not a path is text.
 */
function scrubName(name: string): string {
  return name.startsWith('/') || /^[a-z][a-z0-9+.-]*:\/\//i.test(name) ? routeTemplate(name) : redactText(name);
}

function scrubException(value: NonNullable<ErrorEvent['exception']>['values'] extends (infer V)[] | undefined ? V : never): void {
  if (typeof value.value === 'string') value.value = redactText(value.value);
  if (typeof value.type === 'string') value.type = redactText(value.type);
  for (const frame of value.stacktrace?.frames ?? []) {
    // The files the app was built from are named by content, not by what they hold. The query and the hash of a
    // location are not part of a file's name.
    for (const key of ['filename', 'abs_path'] as const) {
      const file = frame[key];
      if (typeof file === 'string') frame[key] = isUntold(file) ? scrubAddress(file) : file.split(/[?#]/, 1)[0];
    }
    delete frame.vars;
    delete frame.pre_context;
    delete frame.context_line;
    delete frame.post_context;
  }
}

/** An error event reduced to what is on the lists. */
export function scrubEvent<E extends ErrorEvent>(event: E): E {
  // The SDK names the transaction after the path alone, without the mark of a page that is not to be named.
  const address = event.request?.url ?? '';
  if (event.transaction) event.transaction = isUntold(address) ? routeTemplate(address) : scrubName(event.transaction);
  if (event.request) {
    const request: NonNullable<E['request']> = {};
    if (event.request.url) request.url = scrubAddress(event.request.url);
    if (event.request.method) request.method = event.request.method;
    const headers: Record<string, string> = {};
    for (const [name, value] of Object.entries(event.request.headers ?? {})) {
      if (ALLOWED_HEADERS.has(name.toLowerCase())) headers[name] = value;
    }
    if (Object.keys(headers).length > 0) request.headers = headers;
    event.request = request;
  }
  delete event.user;
  delete event.extra;
  delete event.server_name;
  delete event.modules;
  delete event.fingerprint;
  if (event.message) event.message = redactText(event.message);
  if (event.logentry) event.logentry = { message: redactText(event.logentry.message ?? '') };
  for (const value of event.exception?.values ?? []) scrubException(value);
  if (event.tags) {
    event.tags = Object.fromEntries(Object.entries(event.tags).filter(([name]) => ALLOWED_TAGS.has(name)));
  }
  if (event.contexts) {
    event.contexts = Object.fromEntries(Object.entries(event.contexts).filter(([name]) => ALLOWED_CONTEXTS.has(name)));
  }
  if (event.breadcrumbs) {
    event.breadcrumbs = event.breadcrumbs.flatMap((breadcrumb) => scrubBreadcrumb(breadcrumb) ?? []);
  }
  return event;
}

/**
 * A breadcrumb reduced to what is on the lists, or null when it is dropped. The addresses of fetch and XHR
 * requests and of navigations become route templates; the console is dropped; the text of the rest is redacted.
 */
export function scrubBreadcrumb(breadcrumb: Breadcrumb): Breadcrumb | null {
  if (breadcrumb.category && DROPPED_BREADCRUMBS.has(breadcrumb.category)) return null;
  const kept: Breadcrumb = { ...breadcrumb, data: undefined, message: undefined };
  const category = breadcrumb.category ?? '';
  if (breadcrumb.message !== undefined) {
    if (category === 'fetch' || category === 'xhr' || category === 'navigation') kept.message = '[request]';
    // A click is described by the element, with its attributes ([title="..."], [alt="..."]) and its id: only the tags
    // and the classes stay.
    else if (category.startsWith('ui.')) kept.message = redactText(breadcrumb.message.replace(/\[[^\]]*\]/g, '').replace(/#[\w-]+/g, ''));
    else kept.message = redactText(breadcrumb.message);
  }
  const data: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(breadcrumb.data ?? {})) {
    if (!ALLOWED_BREADCRUMB_DATA.has(key)) continue;
    data[key] = typeof value === 'string' && (key === 'url' || key === 'from' || key === 'to') ? routeTemplate(value) : value;
  }
  if (Object.keys(data).length > 0) kept.data = data;
  return kept;
}

function attributeValue(attribute: unknown): unknown {
  return attribute !== null && typeof attribute === 'object' && 'value' in attribute ? (attribute as { value: unknown }).value : attribute;
}

function attributeText(attribute: unknown): string | undefined {
  const value = attributeValue(attribute);
  return typeof value === 'string' ? value : undefined;
}

function allowedAttribute(name: string, attribute: unknown): boolean {
  if (name.startsWith(WEB_VITAL)) return typeof attributeValue(attribute) === 'number' || WEB_VITAL_WORDS.has(name);
  return ALLOWED_ATTRIBUTES.has(name) || ALLOWED_ATTRIBUTE_PREFIXES.some((prefix) => name.startsWith(prefix));
}

/**
 * A span reduced to what is on the lists. A page load or a navigation is named by the route template of the page,
 * and a request by its method and the template of its path; the attributes that carry an address are reduced to a
 * template too, and every attribute that is not listed goes.
 */
export function scrubSpan(span: StreamedSpanJSON): StreamedSpanJSON {
  const attributes: StreamedSpanJSON['attributes'] = {};
  let template: string | undefined;
  // Only the whole address has the mark of a page that is not to be named: with it, the path is read from there too.
  const whole = attributeText(span.attributes?.['url.full']);
  const untold = isUntold(whole) ? whole : undefined;
  for (const [name, attribute] of Object.entries(span.attributes ?? {})) {
    if (ADDRESS_ATTRIBUTES.has(name)) {
      const address = untold ?? attributeText(attribute);
      if (address === undefined) continue;
      const reduced = routeTemplate(address);
      attributes[name] = name === 'url.full' ? scrubAddress(address) : reduced;
      if (name === 'url.path' || (name === 'url.full' && template === undefined)) template = reduced;
      continue;
    }
    if (allowedAttribute(name, attribute)) attributes[name] = attribute;
  }
  const op = attributeText(attributes['sentry.op']);
  const method = attributeText(attributes['http.request.method']);
  if (span.is_segment && template !== undefined) {
    // The SDK names these after a fallback ("Pageload", "Navigation") when the router has no names of its own.
    span.name = template;
    attributes['sentry.segment.name'] = template;
    attributes['sentry.segment.name.source'] = 'route';
  } else if (op === 'http.client' && method && template !== undefined) {
    span.name = `${method} ${template}`;
    attributes['url.template'] = template;
  } else {
    span.name = span.name ? scrubName(span.name) : UNMATCHED_ROUTE;
  }
  span.attributes = attributes;
  delete span.links;
  return span;
}
