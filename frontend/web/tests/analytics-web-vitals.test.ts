import assert from 'node:assert/strict';
import type { CaptureResult } from 'posthog-js';
import { WEB_VITALS, scrubCapture } from '../src/telemetry/analyticsScrub';
import { collectionStart, newCollectionStarted } from '../src/telemetry/collectionStart';
import { LEGAL_EFFECTIVE_DATE, PRIVACY_EFFECTIVE_DATE, legalDayStart } from '../src/legal';

const origin = 'https://cxthub.io';
const page = 'https://cxthub.io/alice/private-repo?tab=sessions&session=claude:sess-4f3a9c#fragment-secret';
const CANARIES = ['alice', 'private-repo', 'sess-4f3a9c', 'fragment-secret', 'button.secret-class', 'v5-1796553391-123'];

// What posthog-js 1.458 sends for web vitals, with attribution as if it had been left on.
function vitals(extra: Record<string, unknown> = {}): CaptureResult {
  const metric = (name: string, value: number) => ({
    name, value, delta: value, rating: 'good', id: 'v5-1796553391-123', navigationType: 'navigate',
    navigationURL: page, navigationId: 'nav-1', $current_url: page, $session_id: 's', $window_id: 'w', timestamp: 1796553391630,
    attribution: { element: 'button.secret-class', url: page }, entries: [{ name: page }],
  });
  return {
    uuid: 'u', event: WEB_VITALS,
    properties: {
      $current_url: page, $pathname: '/alice/private-repo', $browser: 'Chrome', $session_id: 's', distinct_id: 'd', token: 'phc_example',
      $title: 'alice/private-repo', $referrer: 'https://cxthub.io/alice/private-repo',
      $web_vitals_LCP_value: 812.4, $web_vitals_LCP_event: metric('LCP', 812.4),
      $web_vitals_CLS_value: 0.02, $web_vitals_CLS_event: metric('CLS', 0.02),
      ...extra,
    },
    timestamp: new Date('2027-01-01T00:00:00Z'),
  } as CaptureResult;
}

const out = scrubCapture(vitals(), origin)!;
assert.ok(out, 'a web-vitals event is sent');
const text = JSON.stringify(out);
for (const canary of CANARIES) assert.equal(text.includes(canary), false, `${canary} must not be sent`);
assert.equal(out.properties.$current_url, 'https://cxthub.io/:owner/:repo');
assert.equal(out.properties.$pathname, '/:owner/:repo');
assert.equal(out.properties.$web_vitals_LCP_value, 812.4);
assert.deepEqual(out.properties.$web_vitals_LCP_event, {
  name: 'LCP', value: 812.4, delta: 812.4, rating: 'good', navigationType: 'navigate',
  $current_url: 'https://cxthub.io/:owner/:repo', $session_id: 's', $window_id: 'w', timestamp: 1796553391630,
});
assert.equal('$title' in out.properties, false);

// A metric whose record does not match its name, a value that is not a number, or an unknown metric is dropped.
const odd = scrubCapture(vitals({
  $web_vitals_LCP_event: { name: 'CLS', value: 1 }, $web_vitals_FCP_value: 'alice', $web_vitals_FCP_event: { name: 'FCP', value: 1 },
  $web_vitals_XYZ_value: 1, $web_vitals_XYZ_event: { name: 'XYZ', value: 1 },
}), origin)!;
assert.deepEqual(Object.keys(odd.properties).filter((key) => key.startsWith('$web_vitals')).sort(), ['$web_vitals_CLS_event', '$web_vitals_CLS_value']);
const badRating = scrubCapture(vitals({ $web_vitals_CLS_event: { name: 'CLS', value: 0.02, rating: 'alice' } }), origin)!;
assert.deepEqual(badRating.properties.$web_vitals_CLS_event, { name: 'CLS', value: 0.02 });
assert.equal(scrubCapture({ uuid: 'u', event: WEB_VITALS, properties: { $current_url: page } } as CaptureResult, origin), null, 'no metric, no event');

// The new collection begins when the terms and the privacy policy are both in force, at midnight in Seoul, and never on a date that is not one.
const start = collectionStart('2027-01-01');
assert.equal(new Date(start).toISOString(), '2026-12-31T15:00:00.000Z');
assert.equal(newCollectionStarted(start - 1, '2027-01-01'), false);
assert.equal(newCollectionStarted(start, '2027-01-01'), true);
assert.equal(newCollectionStarted(Date.now(), 'soon'), false);
assert.ok(Number.isFinite(collectionStart()), 'the effective dates are dates');
for (const date of [LEGAL_EFFECTIVE_DATE, PRIVACY_EFFECTIVE_DATE]) {
  assert.equal(newCollectionStarted(legalDayStart(date) - 1), false, 'nothing of it before either document takes effect');
}
console.log('analytics web vitals: ok');
