import assert from 'node:assert/strict';
import type { CaptureResult } from 'posthog-js';
import { PAGE_VIEW, scrubCapture, scrubPageAddress } from '../src/telemetry/analyticsScrub';
import { ANALYTICS_EVENTS, allowedValue, errorCategory, setAnalyticsSink, track } from '../src/telemetry/events';
import { UNTOLD, isUntold, routeTab } from '../src/telemetry/routeTemplate';

const origin = 'https://cxthub.io';
const CANARIES = ['alice', 'private-repo', 'sess-4f3a9c', 'abc123secret', 'fragment-secret', 'Secret Document Title', 'cookievalue123', 'Mozilla', 'bob@example.com'];
function leaked(payload: unknown): string[] {
  const text = JSON.stringify(payload);
  return CANARIES.filter((canary) => text.includes(canary));
}

const page = 'https://cxthub.io/alice/private-repo?tab=sessions&session=claude:sess-4f3a9c&token=abc123secret#fragment-secret';

// What posthog-js adds to a page view, with what it holds that must not leave.
function dirty(overrides: Partial<CaptureResult> = {}): CaptureResult {
  return {
    uuid: '01a24aed-3dfe-74a2-a596-ea6d22f4cefa',
    event: PAGE_VIEW,
    properties: {
      $os: 'Linux', $browser: 'Chrome', $browser_version: 158, $device_type: 'Desktop', $timezone: 'Asia/Seoul',
      $current_url: page, $host: 'cxthub.io', $pathname: '/alice/private-repo',
      $raw_user_agent: 'Mozilla/5.0 (X11; Linux x86_64)', $browser_language: 'ko-KR', $screen_width: 1920, $viewport_width: 1280,
      $lib: 'web', $lib_version: '1.457.11', $insert_id: 'abc', $time: 1796553391.63,
      distinct_id: '01a24aed-3dfb-797a-bce7-793752b38b70', $device_id: '01a24aed-3dfb-797a-bce7-793752b38b70', token: 'phc_example',
      $session_id: 's', $window_id: 'w',
      $referrer: 'https://www.google.com/search?q=alice+private-repo', $referring_domain: 'www.google.com',
      $session_entry_url: page, $session_entry_pathname: '/alice/private-repo', $session_entry_referrer: 'https://cxthub.io/bob/other?x=sess-4f3a9c', $session_entry_host: 'cxthub.io',
      $prev_pageview_pathname: '/alice/private-repo', $prev_pageview_id: 'p', $prev_pageview_duration: 0.98, $pageview_id: 'q',
      title: 'Secret Document Title alice/private-repo', $title: 'Secret Document Title',
      $initial_current_url: page, $external_click_url: 'https://example.com/alice', email: 'bob@example.com', $set_cookie: 'cookievalue123',
      $is_identified: false, $process_person_profile: false,
    },
    $set: { email: 'bob@example.com', $current_url: page },
    $set_once: { $initial_current_url: page, $initial_referrer: 'https://www.google.com/search?q=alice' },
    $unset: ['x'],
    timestamp: new Date('2026-12-06T10:36:31.614Z'),
    ...overrides,
  } as CaptureResult;
}

const kept = scrubCapture(dirty(), origin);
assert.ok(kept, 'a page view is kept');
assert.deepEqual(leaked(kept), [], `the page view still holds ${JSON.stringify(leaked(kept))}\n${JSON.stringify(kept, null, 1)}`);

// Addresses are templates.
const properties = kept!.properties;
assert.equal(properties.$current_url, 'https://cxthub.io/:owner/:repo');
assert.equal(properties.$pathname, '/:owner/:repo');
assert.equal(properties.$session_entry_url, 'https://cxthub.io/:owner/:repo');
assert.equal(properties.$session_entry_pathname, '/:owner/:repo');
assert.equal(properties.$session_entry_referrer, 'https://cxthub.io/:owner/:repo');
assert.equal(properties.$prev_pageview_pathname, '/:owner/:repo');
// A referrer on another site is that site's origin: its path and query are not ours to name.
assert.equal(properties.$referrer, 'https://www.google.com/');
assert.equal(properties.$referring_domain, 'www.google.com');
// The document title is gone, however it is named, and so is whatever was not listed.
for (const dropped of ['title', '$title', '$raw_user_agent', '$timezone', '$browser_language', '$screen_width', '$viewport_width', '$initial_current_url', '$external_click_url', 'email', '$set_cookie']) {
  assert.equal(dropped in properties, false, `${dropped} must not be sent`);
}
// What a visit needs stays.
for (const stays of ['$browser', '$os', '$device_type', '$lib', '$session_id', '$pageview_id', '$prev_pageview_duration', 'distinct_id', 'token', '$process_person_profile']) {
  assert.ok(stays in properties, `${stays} stays`);
}
// Nothing is set on a person.
assert.equal('$set' in kept!, false);
assert.equal('$set_once' in kept!, false);
assert.equal('$unset' in kept!, false);
assert.equal(kept!.uuid, '01a24aed-3dfe-74a2-a596-ea6d22f4cefa');
assert.deepEqual(kept!.timestamp, new Date('2026-12-06T10:36:31.614Z'));

// A page view and the product events of events.ts are the only events.
for (const event of ['$autocapture', '$pageleave', '$web_vitals', '$exception', '$identify', '$set', '$feature_flag_called', '$snapshot', 'signed_up', '$opt_in', 'constructor', '__proto__', 'toString']) {
  assert.equal(scrubCapture(dirty({ event }), origin), null, `${event} must not be sent`);
}
assert.equal(scrubCapture(null, origin), null);

// A visit from nowhere stays "$direct"; text that is not an address is dropped.
const direct = scrubCapture(dirty({ properties: { ...dirty().properties, $referrer: '$direct', $session_entry_referrer: 'alice private-repo' } }), origin)!;
assert.equal(direct.properties.$referrer, '$direct');
assert.equal('$session_entry_referrer' in direct.properties, false);

// Addresses.
assert.equal(scrubPageAddress(page, origin), 'https://cxthub.io/:owner/:repo');
assert.equal(scrubPageAddress('/alice/private-repo?x=1#y', origin), '/:owner/:repo');
assert.equal(scrubPageAddress('https://cxthub.io/invite/ci_0123456789abcdef0123456789abcdef', origin), 'https://cxthub.io/invite/:token');
assert.equal(scrubPageAddress('https://git.example.com/alice/private-repo.git', origin), 'https://git.example.com/');
assert.equal(scrubPageAddress('$direct', origin), '$direct');
assert.equal(scrubPageAddress('', origin), '');
assert.equal(scrubPageAddress('alice private-repo', origin), '');
assert.equal(scrubPageAddress('mailto:bob@example.com', origin), '');

// An event of any shape survives.
assert.doesNotThrow(() => scrubCapture({ uuid: 'u', event: PAGE_VIEW, properties: {} } as CaptureResult, origin));
assert.doesNotThrow(() => scrubCapture({ uuid: 'u', event: PAGE_VIEW } as CaptureResult, origin));
// A product event keeps the page's template, what a visit needs, and only the properties events.ts lists for it, each
// with a listed value.
function productEvent(event: string, own: Record<string, unknown>): CaptureResult {
  return dirty({ event, properties: { ...dirty().properties, ...own } });
}
const checkout = scrubCapture(productEvent('checkout_started', {
  plan: 'pro', billing_period: 'annual', subject_type: 'space', locale: 'ko',
  // Not listed for this event, or not a property of any: each is dropped.
  repository: 'alice/private-repo', email: 'bob@example.com', query: 'Secret Document Title', subscription_id: 'abc123secret',
  error_category: 'server', has_results: true, owner_type: 'personal',
}), origin)!;
assert.ok(checkout, 'a product event is kept');
assert.deepEqual(leaked(checkout), [], `the product event still holds ${JSON.stringify(leaked(checkout))}`);
assert.equal(checkout.event, 'checkout_started');
assert.equal(checkout.properties.plan, 'pro');
assert.equal(checkout.properties.billing_period, 'annual');
assert.equal(checkout.properties.subject_type, 'space');
assert.equal(checkout.properties.locale, 'ko');
assert.equal(checkout.properties.$pathname, '/:owner/:repo');
for (const dropped of ['repository', 'email', 'query', 'subscription_id', 'error_category', 'has_results', 'owner_type', 'title', '$title']) {
  assert.equal(dropped in checkout.properties, false, `${dropped} must not be sent with checkout_started`);
}
assert.equal('$set' in checkout, false);

// A listed property with a value that is not listed is dropped: a name, a path or free text never passes as a plan.
const odd = scrubCapture(productEvent('checkout_completed', { plan: 'alice/private-repo', billing_period: 'weekly', locale: 'fr' }), origin)!;
for (const dropped of ['plan', 'billing_period', 'locale']) assert.equal(dropped in odd.properties, false, `${dropped} with an unlisted value must not be sent`);
const typed = scrubCapture(productEvent('search_performed', { result: 'success', has_results: 'true', text: 'Secret Document Title' }), origin)!;
assert.equal(typed.properties.result, 'success');
assert.equal('has_results' in typed.properties, false, 'a boolean property takes only a boolean');
assert.equal('text' in typed.properties, false);
assert.deepEqual(leaked(typed), []);

// A property inherited from Object is not a listed one.
const inherited = scrubCapture(productEvent('fork_started', { has_conversations: false, constructor: 'x', toString: 'y', __proto__: 'z' }), origin)!;
assert.equal(inherited.properties.has_conversations, false);
for (const dropped of ['constructor', 'toString']) assert.equal(Object.prototype.hasOwnProperty.call(inherited.properties, dropped), false);

// Every listed event passes with each of its listed values, and every value is a fixed word or a boolean.
for (const [event, schema] of Object.entries(ANALYTICS_EVENTS)) {
  assert.match(event, /^[a-z]+(_[a-z]+)+$/, `${event} is snake_case object_action`);
  for (const [property, values] of Object.entries(schema as Record<string, readonly unknown[]>)) {
    assert.match(property, /^[a-z]+(_[a-z]+)*$/, `${event}.${property} is snake_case`);
    for (const value of values) {
      assert.ok(typeof value === 'boolean' || (typeof value === 'string' && /^[a-z]+(_[a-z]+)*$/.test(value)), `${event}.${property}: ${String(value)}`);
      assert.equal(scrubCapture(productEvent(event, { [property]: value }), origin)!.properties[property], value, `${event}.${property}=${String(value)} passes`);
    }
  }
}

// track() sends what the caller passes plus the locale, to the SDK once it is there, and queues a few until then.
const sent: [string, Record<string, unknown>][] = [];
track('signup_completed', { method: 'email' });
setAnalyticsSink((event, properties) => sent.push([event, properties]));
track('fork_completed', { fork_kind: 'branch' });
assert.deepEqual(sent, [['signup_completed', { method: 'email', locale: 'en' }], ['fork_completed', { fork_kind: 'branch', locale: 'en' }]]);
setAnalyticsSink(() => { throw new Error('the SDK failed'); });
assert.doesNotThrow(() => track('fork_started', { has_conversations: true }), 'analytics never breaks the app');
setAnalyticsSink(null);

// Error categories never carry the error's text.
assert.equal(errorCategory({ status: 503, message: 'alice/private-repo' }), 'server');
assert.equal(errorCategory({ status: 403 }), 'refused');
assert.equal(errorCategory({ status: 409 }), 'client');
assert.equal(errorCategory(new TypeError('Failed to fetch')), 'network');
assert.equal(errorCategory(new Error('alice')), 'unknown');
assert.equal(allowedValue('checkout_failed', 'error_category', 'alice'), false);
// A page view keeps its language and a repository page's tab, each only with a listed value, and nothing else of its own.
const tabbed = scrubCapture(dirty({ properties: { ...dirty().properties, locale: 'ko', tab: 'settings' } }), origin)!;
assert.equal(tabbed.properties.locale, 'ko');
assert.equal(tabbed.properties.tab, 'settings');
const oddView = scrubCapture(dirty({ properties: { ...dirty().properties, locale: 'fr', tab: 'alice', plan: 'pro' } }), origin)!;
for (const dropped of ['locale', 'tab', 'plan']) assert.equal(dropped in oddView.properties, false, `page view ${dropped} must be dropped`);
assert.deepEqual(leaked(tabbed), []);

// The tab comes from the router: a repository page without one shows the sessions tab; other pages have none.
assert.equal(routeTab('/alice/private-repo', ''), 'sessions');
assert.equal(routeTab('/alice/private-repo', '?tab=members'), 'members');
assert.equal(routeTab('/alice/private-repo', '?tab=sessions&session=claude:sess-4f3a9c'), 'sessions');
assert.equal(routeTab('/w/abc123', '?tab=connections'), 'connections');
assert.equal(routeTab('/pricing', '?tab=settings'), undefined);
assert.equal(routeTab('/alice', ''), undefined);

// A first Google or GitHub sign-in is a sign-up; every sign-in says whether it created the account.
assert.equal(allowedValue('signup_completed', 'method', 'google'), true);
assert.equal(allowedValue('signup_completed', 'method', 'github'), true);
assert.equal(allowedValue('login_completed', 'new_account', true), true);
assert.equal(allowedValue('login_completed', 'new_account', 'yes'), false);

console.log('analytics scrub: ok');

// A page view, a product event, the page-load timings and a click reduce the properties they share by one rule: an
// address in any of them is the same route template, and one that names nothing is left out of each.
{
  const metric = { name: 'LCP', value: 1, delta: 1, rating: 'good' };
  const shared = { ...dirty().properties, $referrer: '', $prev_pageview_pathname: 7 };
  const events: Record<string, Record<string, unknown>> = {
    [PAGE_VIEW]: {}, conversation_opened: {}, $web_vitals: { $web_vitals_LCP_value: 1, $web_vitals_LCP_event: metric }, $autocapture: { $elements: [{ tag_name: 'button' }] },
  };
  const addresses = (event: string) => {
    const sent = scrubCapture(dirty({ event, properties: { ...shared, ...events[event] } }), origin, true);
    assert.ok(sent, `${event} is sent`);
    assert.deepEqual(leaked(sent), [], event);
    return Object.fromEntries(Object.entries(sent!.properties).filter(([name]) => name in shared && name !== '$viewport_width'));
  };
  const expected = addresses(PAGE_VIEW);
  assert.equal(expected.$current_url, 'https://cxthub.io/:owner/:repo');
  assert.equal(expected.$lib, 'web');
  assert.equal('$referrer' in expected || '$prev_pageview_pathname' in expected, false);
  for (const event of Object.keys(events)) assert.deepEqual(addresses(event), expected, `${event} reduces the shared properties as a page view does`);
}

// A page of the guide that was chosen by an answer ("Where to begin") is in no event: not one that is sent there, nor a
// later one that says where the visit began, where it came from or where a click was.
{
  const chosen = `${origin}/guide/secrets?${UNTOLD}`;
  assert.deepEqual([chosen, `${chosen}#top`, `?a=1&${UNTOLD}&b=2`, `?${UNTOLD}s`, `/guide?x#?${UNTOLD}`, '/guide/secrets', undefined].map(isUntold), [true, true, true, false, false, false, false]);
  const metric = { name: 'LCP', value: 1, delta: 1, rating: 'good', $current_url: chosen };
  const kinds: [string, Record<string, unknown>][] = [[PAGE_VIEW, {}], ['conversation_opened', {}], ['$web_vitals', { $web_vitals_LCP_value: 1, $web_vitals_LCP_event: metric }],
    ['$autocapture', { $elements: [{ tag_name: 'button' }] }], ['$$heatmap', { $heatmap_data: { [chosen]: [{ x: 1, y: 1, type: 'click' }], [`${origin}/pricing`]: [{ x: 1, y: 1, type: 'click' }] } }]];
  for (const [event, own] of kinds) {
    const on = (properties: Record<string, unknown>) => scrubCapture(dirty({ event, properties: { ...dirty().properties, ...own, ...properties } }), origin, true);
    assert.equal(on({ $current_url: chosen, $pathname: '/guide/secrets' }), null, `${event} there`);
    const after = on({ $current_url: `${origin}/pricing`, $pathname: '/pricing', $session_entry_url: chosen, $session_entry_pathname: '/guide/secrets', $referrer: chosen, $session_entry_referrer: `${origin}/settings/billing` });
    assert.ok(after, `${event} later`);
    assert.ok(!JSON.stringify(after).includes('/guide'), `${event} later: ${JSON.stringify(after)}`);
  }
}
