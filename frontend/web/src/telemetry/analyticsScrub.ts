// What may reach PostHog from the page is listed here, never what may not. The events are the page view, the
// product events of events.ts, web vitals (page-load timings) and, with consent, clicks and heatmaps (INTERACTIONS). Each carries the route template of the page, never its address: owner names,
// repository names, session and invitation identifiers and tokens are in paths, queries, fragments, the referrer and
// the document title. A product event keeps only the properties events.ts lists for it, each with a listed value.
import type { CaptureResult } from 'posthog-js';
import { allowedPageViewValue, allowedValue, isProductEvent } from './events';
import { isUntold, routeTemplate } from './routeTemplate';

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

/** The masked session recording's batches of rrweb events: sent only with consent, and rebuilt by scrubSnapshot. */
export const SNAPSHOT = '$snapshot';

/** Clicks (autocapture), rage clicks, dead clicks and heatmaps: sent only with consent, and reduced by scrubInteraction. */
export const INTERACTIONS = new Set(['$autocapture', '$rageclick', '$dead_click', '$$heatmap']);

/** The kinds of DOM event autocapture reports (posthog.ts asks for these only). */
const INTERACTION_EVENT_TYPES = ['click', 'submit', 'change'];

/** The kinds of point a heatmap holds. */
const HEATMAP_POINT_TYPES = ['click', 'rageclick', 'deadclick', 'mousemove'];

/** An element's tag: letters, digits and hyphens (custom elements), never more. */
const TAG = /^[a-z][a-z0-9-]{0,63}$/;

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
  if (!address || isUntold(address)) return '';
  // PostHog writes "$direct" for a visit that came from nowhere. Anything else that is not an address says nothing we know.
  if (address === DIRECT) return address;
  if (!address.startsWith('/') && !/^[a-z][a-z0-9+.-]*:\/\//i.test(address)) return '';
  const base = origin(address);
  if (base !== '' && ownOrigin !== '' && base !== ownOrigin) return `${base}/`;
  const template = routeTemplate(address);
  return base ? `${base}${template}` : template;
}

/**
 * Keeps in `properties` one of the SDK's listed properties, an address only as its route template. It says whether the
 * name is one of these: an address that says nothing is dropped, and is not looked at again.
 */
function keepCommon(properties: Record<string, unknown>, name: string, value: unknown, ownOrigin: string): boolean {
  if (ADDRESS_PROPERTIES.has(name)) {
    const reduced = typeof value !== 'string' || value === '' ? '' : name.endsWith('pathname') ? routeTemplate(value) : scrubPageAddress(value, ownOrigin);
    if (reduced !== '') properties[name] = reduced;
    return true;
  }
  if (!ALLOWED_PROPERTIES.has(name)) return false;
  properties[name] = value;
  return true;
}

/**
 * A page view or a product event reduced to what is listed, or null for any other event. Addresses become route
 * templates; the title of the document, query strings, fragments and anything the library adds that is not listed are
 * dropped, and so is everything set on a person. A product event's own properties stay only when events.ts lists
 * them for that event with that value; a page view keeps only its language and tab (PAGE_VIEW_PROPERTIES). Clicks
 * and heatmaps pass only when `interactions` says the visitor consented and their collection has begun.
 */
export function scrubCapture(result: CaptureResult | null, ownOrigin: string = appOrigin(), interactions = false): CaptureResult | null {
  // Nothing is said of a page that was chosen by an answer, and no later event of the visit says that it began there.
  if (isUntold(result?.properties?.$current_url)) return null;
  if (isUntold(result?.properties?.$session_entry_url)) result = { ...result!, properties: { ...result!.properties, $session_entry_pathname: '' } };
  if (result?.event === WEB_VITALS) return scrubWebVitals(result, ownOrigin);
  if (result?.event === SNAPSHOT) return interactions ? scrubSnapshot(result, ownOrigin) : null;
  if (result && INTERACTIONS.has(result.event)) return interactions ? scrubInteraction(result, ownOrigin) : null;
  if (!result || (result.event !== PAGE_VIEW && !isProductEvent(result.event))) return null;
  const product = result.event !== PAGE_VIEW;
  const properties: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(result.properties ?? {})) {
    if (keepCommon(properties, name, value, ownOrigin)) continue;
    if (product ? allowedValue(result.event, name, value) : allowedPageViewValue(name, value)) {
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
    keepCommon(properties, name, value, ownOrigin);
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

/** A whole number at least zero, as a position or a count must be. */
function count(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

/**
 * One element of a click's path, reduced to its tag and its position among its siblings. Its text, classes, id, link,
 * attributes and anything else the SDK may add are dropped, whatever the SDK's own masking did.
 */
function scrubElement(element: unknown): { tag_name: string; nth_child?: number; nth_of_type?: number } | null {
  if (!element || typeof element !== 'object') return null;
  const record = element as Record<string, unknown>;
  const tag = typeof record.tag_name === 'string' ? record.tag_name.toLowerCase() : '';
  if (!TAG.test(tag)) return null;
  return {
    tag_name: tag,
    ...(count(record.nth_child) ? { nth_child: record.nth_child } : {}),
    ...(count(record.nth_of_type) ? { nth_of_type: record.nth_of_type } : {}),
  };
}

/** The SDK's text form of an element path, written again from the reduced elements (never kept from the SDK). */
function elementsChain(elements: { tag_name: string; nth_child?: number; nth_of_type?: number }[]): string {
  return elements.map((e) => `${e.tag_name}:${e.nth_child !== undefined ? `nth-child="${e.nth_child}"` : ''}${e.nth_of_type !== undefined ? `nth-of-type="${e.nth_of_type}"` : ''}`).join(';');
}

/** A heatmap's points, each a position, whether the element was fixed, and its kind; keyed by the page's route template. */
function scrubHeatmap(data: unknown, ownOrigin: string): Record<string, Record<string, unknown>[]> | null {
  if (!data || typeof data !== 'object') return null;
  const out: Record<string, Record<string, unknown>[]> = {};
  for (const [address, points] of Object.entries(data as Record<string, unknown>)) {
    // Only the app's own pages: a point is a place on one of them.
    const page = scrubPageAddress(address, ownOrigin);
    if (!(page.startsWith('/') || (ownOrigin !== '' && page.startsWith(`${ownOrigin}/`))) || !Array.isArray(points)) continue;
    for (const point of points) {
      if (!point || typeof point !== 'object') continue;
      const p = point as Record<string, unknown>;
      if (!finiteNumber(p.x) || !finiteNumber(p.y) || typeof p.type !== 'string' || !HEATMAP_POINT_TYPES.includes(p.type)) continue;
      (out[page] ??= []).push({ x: p.x, y: p.y, target_fixed: p.target_fixed === true, type: p.type });
    }
  }
  return Object.keys(out).length ? out : null;
}

/**
 * A click, rage click, dead click or heatmap reduced to the listed SDK properties, the page's route template, the kind
 * of DOM event, the clicked element's path as tags and positions, a heatmap's points, the viewport's size (which a
 * heatmap is drawn against) and a dead click's timings. Nothing names what the element says, links to or holds.
 */
function scrubInteraction(result: CaptureResult, ownOrigin: string): CaptureResult | null {
  const properties: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(result.properties ?? {})) {
    if (keepCommon(properties, name, value, ownOrigin)) continue;
    if (name === '$event_type') {
      if (typeof value === 'string' && INTERACTION_EVENT_TYPES.includes(value)) properties[name] = value;
    } else if (name === '$ce_version' || name === '$viewport_width' || name === '$viewport_height') {
      if (count(value)) properties[name] = value;
    } else if (name.startsWith('$dead_click_')) {
      // Timings and which of them ran out: numbers and booleans only.
      if (finiteNumber(value) || typeof value === 'boolean') properties[name] = value;
    }
  }
  if (result.event === '$$heatmap') {
    const heatmap = scrubHeatmap(result.properties?.$heatmap_data, ownOrigin);
    if (!heatmap) return null;
    properties.$heatmap_data = heatmap;
  } else {
    const raw = result.properties?.$elements;
    const elements = (Array.isArray(raw) ? raw : []).map(scrubElement).filter((e): e is NonNullable<typeof e> => e !== null);
    if (!elements.length) return null;
    properties.$elements = elements;
    properties.$elements_chain = elementsChain(elements);
  }
  return { uuid: result.uuid, event: result.event, properties, ...(result.timestamp ? { timestamp: result.timestamp } : {}) };
}

// ── The masked session recording ─────────────────────────────────────────────────────────────────────────────────────
// A recording is a list of rrweb events: the page's DOM once (a full snapshot), then its changes, the pointer and
// scrolling. scrubSnapshot rebuilds each event from what is listed below, so a recording shows the page's layout and
// how the visitor moved through it, with every text and input replaced by asterisks of the same length, every attribute
// that is not layout masked, and every address a route template. Anything rrweb or posthog-js adds that is not listed
// (console logs, network requests, canvas, fonts, style-sheet edits, custom and plugin events) is dropped.

/** Attributes that lay a page out and come from the app's own code; any other attribute is masked. */
const LAYOUT_ATTRIBUTES = new Set([
  'class', 'style', 'type', 'rel', 'media', 'role', 'width', 'height', 'viewbox', 'd', 'fill', 'stroke', 'stroke-width',
  'stroke-linecap', 'stroke-linejoin', 'fill-rule', 'clip-rule', 'text-anchor', 'data-theme', 'points', 'x', 'y', 'x1', 'y1', 'x2', 'y2', 'cx', 'cy',
  'r', 'rx', 'ry', 'transform', 'xmlns', 'colspan', 'rowspan', 'disabled', 'checked', 'selected', 'hidden', 'open',
  'aria-hidden', 'aria-expanded', 'aria-selected', 'aria-pressed', 'aria-checked', 'aria-current', 'rr_width', 'rr_height',
]);

/** A layout value: words, numbers and punctuation of CSS and SVG, never a quote, an address or `url(`. */
const LAYOUT_VALUE = /^[A-Za-z0-9 .,%#()+\-:;!_]{0,4000}$/;

/** Whether a recorded attribute keeps its value (posthog.ts masks every other one at the source too). */
export function recordedAttribute(name: string, value: unknown): boolean {
  if (typeof value !== 'string' || !LAYOUT_ATTRIBUTES.has(name.toLowerCase())) return false;
  return LAYOUT_VALUE.test(value) && !/url\(|\/\//i.test(value);
}

/**
 * The name of a radio button, which the app's own code gives it: of the buttons with one name a browser shows one alone
 * as chosen, so the player of a recording needs to tell the groups of a page apart.
 */
function radioName(name: string, value: unknown, type: unknown): boolean {
  return name === 'name' && type === 'radio' && typeof value === 'string' && LAYOUT_VALUE.test(value);
}

/** The attribute the recorder writes a style sheet into, in place of the address of its link. */
const STYLE_SHEET = '_cssText';

/**
 * What the recorder itself keeps of an attribute, before scrubSnapshot sees it: what lays a page out, the groups of its
 * radio buttons, and the style sheets this site links. The sheet of another origin, which only an extension of the
 * visitor's could have added, is not the app's.
 */
export function recordedAtSource(name: string, value: unknown, element?: Element, ownOrigin: string = appOrigin()): boolean {
  if (name !== STYLE_SHEET) return recordedAttribute(name, value) || radioName(name, value, element?.getAttribute?.('type'));
  const href = (element as Partial<HTMLLinkElement> | undefined)?.href;
  return typeof value === 'string' && typeof href === 'string' && ownOrigin !== '' && origin(href) === ownOrigin;
}

/** Text as a recording may show it: each character but white space an asterisk, so the layout keeps its shape. */
function maskText(value: unknown): string {
  return typeof value === 'string' ? value.replace(/\S/g, '*') : '';
}

function attributesOf(value: unknown): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  if (!value || typeof value !== 'object') return out;
  const { type } = value as Record<string, unknown>;
  for (const [name, attribute] of Object.entries(value as Record<string, unknown>)) {
    // A removed attribute is null; the app's own style sheets are inlined (recordedAtSource).
    if (attribute === null || typeof attribute === 'boolean') out[name] = attribute;
    else if (name === STYLE_SHEET && typeof attribute === 'string') out[name] = attribute;
    else if (recordedAttribute(name, attribute) || radioName(name, attribute, type)) out[name] = attribute;
    else if (typeof attribute === 'string' || typeof attribute === 'number') out[name] = '*';
  }
  return out;
}

const NODE_IDS = ['id', 'rootId', 'parentId', 'nextId', 'previousId'] as const;

/** One serialized DOM node and its children, rebuilt: element tags, layout attributes, masked text. */
function scrubNode(node: unknown, depth = 0): Record<string, unknown> | null {
  if (!node || typeof node !== 'object' || depth > 500) return null;
  const n = node as Record<string, unknown>;
  const out: Record<string, unknown> = { type: n.type };
  for (const key of NODE_IDS) if (count(n[key])) out[key] = n[key];
  switch (n.type) {
    case 0: // document
      if (n.compatMode === 'CSS1Compat' || n.compatMode === 'BackCompat') out.compatMode = n.compatMode;
      break;
    case 1: // doctype
      Object.assign(out, { name: 'html', publicId: '', systemId: '' });
      break;
    case 2: { // element
      const tag = typeof n.tagName === 'string' ? n.tagName.toLowerCase() : '';
      if (!TAG.test(tag)) return null;
      out.tagName = tag;
      out.attributes = attributesOf(n.attributes);
      if (n.isSVG === true) out.isSVG = true;
      if (n.needBlock === true) out.needBlock = true;
      break;
    }
    case 3: // text: a style element's text is the app's CSS; any other is masked
      out.textContent = n.isStyle === true ? String(n.textContent ?? '') : maskText(n.textContent);
      if (n.isStyle === true) out.isStyle = true;
      break;
    case 4: // CDATA
    case 5: // comment
      out.textContent = '';
      break;
    default:
      return null;
  }
  if (Array.isArray(n.childNodes)) {
    out.childNodes = n.childNodes.map((child) => scrubNode(child, depth + 1)).filter((child) => child !== null);
  }
  return out;
}

function numbersOf(record: Record<string, unknown>, keys: readonly string[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const key of keys) if (finiteNumber(record[key])) out[key] = record[key] as number;
  return out;
}

function listOf(value: unknown): Record<string, unknown>[] {
  return Array.isArray(value) ? value.filter((v): v is Record<string, unknown> => !!v && typeof v === 'object') : [];
}

/** The rrweb sources an incremental event may have, and what each keeps. */
function scrubIncremental(data: Record<string, unknown>): Record<string, unknown> | null {
  const source = data.source;
  switch (source) {
    case 0: // mutation
      return {
        source,
        texts: listOf(data.texts).map((t) => ({ ...numbersOf(t, ['id']), value: t.value === null ? null : maskText(t.value) })),
        attributes: listOf(data.attributes).map((a) => ({ ...numbersOf(a, ['id']), attributes: attributesOf(a.attributes) })),
        removes: listOf(data.removes).map((r) => ({ ...numbersOf(r, ['parentId', 'id']), ...(r.isShadow === true ? { isShadow: true } : {}) })),
        adds: listOf(data.adds).flatMap((a) => {
          const node = scrubNode(a.node);
          return node ? [{ ...numbersOf(a, ['parentId', 'nextId', 'previousId']), ...(a.nextId === null ? { nextId: null } : {}), node }] : [];
        }),
      };
    case 1: // mouse move
    case 6: // touch move
    case 12: // drag
      return { source, positions: listOf(data.positions).map((p) => numbersOf(p, ['x', 'y', 'id', 'timeOffset'])) };
    case 2: // mouse interaction
      return { source, ...numbersOf(data, ['type', 'id', 'x', 'y', 'pointerType']) };
    case 3: // scroll
      return { source, ...numbersOf(data, ['id', 'x', 'y']) };
    case 4: // viewport resize
      return { source, ...numbersOf(data, ['width', 'height']) };
    case 5: // input: masked, whether checked
      return { source, ...numbersOf(data, ['id']), text: maskText(data.text), ...(typeof data.isChecked === 'boolean' ? { isChecked: data.isChecked } : {}), ...(typeof data.userTriggered === 'boolean' ? { userTriggered: data.userTriggered } : {}) };
    case 7: // media interaction
      return { source, ...numbersOf(data, ['id', 'type', 'currentTime']) };
    default:
      // Style-sheet edits, canvas, fonts, logs, selections and anything newer are not recorded.
      return null;
  }
}

/** One rrweb event rebuilt, or null for a kind that is not recorded. */
function scrubRecordingEvent(event: unknown, ownOrigin: string): Record<string, unknown> | null {
  if (!event || typeof event !== 'object') return null;
  const e = event as Record<string, unknown>;
  const data = e.data && typeof e.data === 'object' ? (e.data as Record<string, unknown>) : {};
  const base = { type: e.type, ...(finiteNumber(e.timestamp) ? { timestamp: e.timestamp } : {}) };
  switch (e.type) {
    case 0: // DOM content loaded
    case 1: // load
      return { ...base, data: {} };
    case 2: { // full snapshot
      const node = scrubNode(data.node);
      if (!node) return null;
      const offset = data.initialOffset && typeof data.initialOffset === 'object' ? numbersOf(data.initialOffset as Record<string, unknown>, ['top', 'left']) : {};
      return { ...base, data: { node, initialOffset: offset } };
    }
    case 3: {
      const incremental = scrubIncremental(data);
      return incremental ? { ...base, data: incremental } : null;
    }
    case 4: { // meta: the page's address, as its route template
      const href = typeof data.href === 'string' ? scrubPageAddress(data.href, ownOrigin) : '';
      return { ...base, data: { href, ...numbersOf(data, ['width', 'height']) } };
    }
    case 5: { // custom: only a change of page, as its route template
      if (data.tag !== '$url_changed') return null;
      const payload = data.payload && typeof data.payload === 'object' ? (data.payload as Record<string, unknown>) : {};
      const href = typeof payload.href === 'string' ? scrubPageAddress(payload.href, ownOrigin) : '';
      return href ? { ...base, data: { tag: '$url_changed', payload: { href } } } : null;
    }
    default:
      return null;
  }
}

/** Properties a recording batch keeps besides its events. */
const SNAPSHOT_PROPERTIES = new Set(['$snapshot_bytes', '$session_id', '$window_id', '$lib', '$lib_version', 'token', 'distinct_id', '$config_defaults']);

/** A batch of the masked recording, rebuilt event by event (see above), or null when nothing in it is recorded. */
function scrubSnapshot(result: CaptureResult, ownOrigin: string): CaptureResult | null {
  const properties: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(result.properties ?? {})) {
    if (SNAPSHOT_PROPERTIES.has(name)) properties[name] = value;
  }
  const raw = result.properties?.$snapshot_data;
  const events = (Array.isArray(raw) ? raw : []).map((event) => scrubRecordingEvent(event, ownOrigin)).filter((e) => e !== null);
  if (!events.length) return null;
  properties.$snapshot_data = events;
  if (ownOrigin !== '') properties.$snapshot_host = new URL(ownOrigin).host;
  return { uuid: result.uuid, event: result.event, properties, ...(result.timestamp ? { timestamp: result.timestamp } : {}) };
}
