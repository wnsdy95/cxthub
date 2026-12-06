import assert from 'node:assert/strict';
import type { CaptureResult } from 'posthog-js';
import { PAGE_VIEW, scrubCapture, scrubPageAddress } from '../src/telemetry/analyticsScrub';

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

// The only event is a page view.
for (const event of ['$autocapture', '$pageleave', '$web_vitals', '$exception', '$identify', '$set', '$feature_flag_called', '$snapshot', 'signed_up', '$opt_in']) {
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
console.log('analytics scrub: ok');
