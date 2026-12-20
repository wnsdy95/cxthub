import assert from 'node:assert/strict';
import type { CaptureResult } from 'posthog-js';
import { scrubCapture } from '../src/telemetry/analyticsScrub';

const origin = 'https://cxthub.io';
const page = `${origin}/alice/private-repo?tab=sessions&token=abc123secret#fragment-secret`;
const CANARIES = ['alice', 'private-repo', 'abc123secret', 'fragment-secret', 'Delete', 'danger', 'invite-token', 'typed-value'];
const leaked = (payload: unknown) => CANARIES.filter((c) => JSON.stringify(payload).includes(c));

const base = {
  $os: 'Linux', $browser: 'Chrome', $current_url: page, $pathname: '/alice/private-repo', $host: 'cxthub.io',
  $session_id: 's', $window_id: 'w', distinct_id: 'd', token: 'phc_example', $viewport_width: 1280, $viewport_height: 720,
  $recording_status: 'disabled', $sdk_debug_extensions_init_method: 'deferred', title: 'alice/private-repo',
};

// What autocapture reports for a click when the SDK's masking is off or misses something: text, classes, ids, links.
const click: CaptureResult = {
  uuid: 'u1', event: '$autocapture',
  properties: {
    ...base, $event_type: 'click', $ce_version: 1, $el_text: 'Delete alice/private-repo',
    $external_click_url: 'https://cxthub.io/alice/private-repo/invitations/invite-token',
    $elements: [
      { tag_name: 'button', nth_child: 2, nth_of_type: 1, $el_text: 'Delete', classes: ['danger'], attr__id: 'delete-alice', attr__href: '/alice/private-repo' },
      { tag_name: 'section', nth_child: 1, nth_of_type: 1, attr__class: 'danger-zone' },
      { tag_name: '<script>alice', nth_child: 1 },
    ],
    $elements_chain: 'button.danger:attr__id="delete-alice"text="Delete alice/private-repo"',
  },
};

// Without consent (or before collection begins), clicks, heatmaps, rage and dead clicks are dropped.
for (const event of ['$autocapture', '$rageclick', '$dead_click', '$$heatmap']) {
  assert.equal(scrubCapture({ ...click, event }, origin), null, `${event} needs consent`);
}

const kept = scrubCapture(click, origin, true)!;
assert.deepEqual(leaked(kept), []);
assert.deepEqual(kept.properties.$elements, [
  { tag_name: 'button', nth_child: 2, nth_of_type: 1 },
  { tag_name: 'section', nth_child: 1, nth_of_type: 1 },
]);
assert.equal(kept.properties.$elements_chain, 'button:nth-child="2"nth-of-type="1";section:nth-child="1"nth-of-type="1"');
assert.equal(kept.properties.$current_url, `${origin}/:owner/:repo`);
assert.equal(kept.properties.$event_type, 'click');
assert.equal(kept.properties.$viewport_width, 1280);
assert.equal(kept.properties.$recording_status, undefined);
assert.equal(scrubCapture({ ...click, properties: { ...click.properties, $event_type: 'copy' } }, origin, true)!.properties.$event_type, undefined);
assert.equal(scrubCapture({ ...click, properties: { ...base, $event_type: 'click' } }, origin, true), null, 'a click with no element says nothing');

// A dead click keeps its timings, which are numbers and booleans, and nothing else of its own.
const dead = scrubCapture({ ...click, event: '$dead_click', properties: { ...click.properties, $dead_click_scroll_timeout: false, $dead_click_absolute_delay_ms: 3000, $dead_click_reason: 'alice' } }, origin, true)!;
assert.equal(dead.properties.$dead_click_scroll_timeout, false);
assert.equal(dead.properties.$dead_click_absolute_delay_ms, 3000);
assert.equal(dead.properties.$dead_click_reason, undefined);
assert.deepEqual(leaked(dead), []);

// A heatmap is keyed by the page's address: each key becomes its route template, another site's points are dropped,
// and points keep only what they are.
const heatmap = scrubCapture({
  uuid: 'u2', event: '$$heatmap',
  properties: {
    ...base,
    $heatmap_data: {
      [page]: [{ x: 88, y: 36, target_fixed: false, type: 'click' }, { x: 1, y: 2, target_fixed: true, type: 'rageclick', label: 'alice' }],
      [`${origin}/alice/private-repo?tab=settings`]: [{ x: 5, y: 6, target_fixed: false, type: 'deadclick' }],
      'https://other.example/alice/private-repo': [{ x: 7, y: 8, target_fixed: false, type: 'click' }],
      [`${origin}/bob/x`]: [{ x: 'alice', y: 1, type: 'click' }, { x: 1, y: 1, type: 'alice' }],
    },
  },
}, origin, true)!;
assert.deepEqual(heatmap.properties.$heatmap_data, {
  [`${origin}/:owner/:repo`]: [
    { x: 88, y: 36, target_fixed: false, type: 'click' },
    { x: 1, y: 2, target_fixed: true, type: 'rageclick' },
    { x: 5, y: 6, target_fixed: false, type: 'deadclick' },
  ],
});
assert.deepEqual(leaked(heatmap), []);
assert.equal(scrubCapture({ uuid: 'u3', event: '$$heatmap', properties: { ...base, $heatmap_data: {} } }, origin, true), null);
