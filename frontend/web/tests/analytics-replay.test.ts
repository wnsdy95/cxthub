import assert from 'node:assert/strict';
import type { CaptureResult } from 'posthog-js';
import { recordedAtSource, recordedAttribute, scrubCapture, SNAPSHOT } from '../src/telemetry/analyticsScrub';

const origin = 'https://cxthub.io';
const page = `${origin}/alice/private-repo?tab=sessions&token=abc123secret#fragment-secret`;
const CANARIES = ['alice', 'private-repo', 'abc123secret', 'fragment-secret', 'Secret Title', 'typed-value', 'bob@example.com', 'console', 'phc_example.invalid'];
const leaked = (payload: unknown) => CANARIES.filter((c) => JSON.stringify(payload).includes(c));

// A recording batch as rrweb and posthog-js write it, with the SDK's masking bypassed: every text, attribute and address
// still in it, and the kinds of event a recording must not carry.
const batch: CaptureResult = {
  uuid: 'u', event: SNAPSHOT,
  properties: {
    $snapshot_bytes: 1234, $session_id: 's', $window_id: 'w', $lib: 'web', $lib_version: '1.458.3', token: 'phc_example',
    distinct_id: 'd', $snapshot_host: 'alice.example', $current_url: page,
    $snapshot_data: [
      { type: 4, data: { href: page, width: 1280, height: 720 }, timestamp: 1 },
      {
        type: 2, timestamp: 2, data: {
          initialOffset: { top: 0, left: 0 },
          node: {
            type: 0, id: 1, childNodes: [
              { type: 1, id: 2, name: 'html', publicId: 'alice', systemId: '' },
              { type: 2, id: 3, tagName: 'html', attributes: { lang: 'en', 'data-theme': 'dark' }, childNodes: [
                { type: 2, id: 4, tagName: 'title', attributes: {}, childNodes: [{ type: 3, id: 5, textContent: 'Secret Title alice/private-repo' }] },
                { type: 2, id: 6, tagName: 'style', attributes: {}, childNodes: [{ type: 3, id: 7, textContent: '.repo-link{color:red}', isStyle: true }] },
                { type: 2, id: 8, tagName: 'link', attributes: { rel: 'stylesheet', href: '/assets/app.css', _cssText: '.chip{margin:0}' }, childNodes: [] },
                { type: 2, id: 9, tagName: 'a', attributes: { href: '/alice/private-repo', class: 'repo-link on', title: 'alice', 'data-owner': 'alice', style: 'background:url(/alice.png)' }, childNodes: [
                  { type: 3, id: 10, textContent: 'alice / private-repo' },
                ] },
                { type: 2, id: 11, tagName: 'img', attributes: { src: 'https://avatars.example/alice.png', alt: 'alice', width: '40', height: '40' }, childNodes: [] },
                { type: 2, id: 12, tagName: 'input', attributes: { type: 'email', value: 'bob@example.com', placeholder: 'alice' }, childNodes: [] },
                { type: 2, id: 13, tagName: 'svg', isSVG: true, attributes: { viewBox: '0 0 24 24' }, childNodes: [
                  { type: 2, id: 14, tagName: 'path', isSVG: true, attributes: { d: 'M12 2L2 7l10 5 10-5-10-5z', fill: 'none' }, childNodes: [] },
                ] },
                { type: 2, id: 17, tagName: 'input', attributes: { type: 'radio', name: '_r_1_', value: 'dark', checked: true }, childNodes: [] },
                { type: 2, id: 18, tagName: 'input', attributes: { type: 'text', name: 'alice' }, childNodes: [] },
                { type: 2, id: 19, tagName: 'text', isSVG: true, attributes: { 'text-anchor': 'end' }, childNodes: [] },
                { type: 5, id: 15, textContent: 'alice comment' },
              ] },
            ],
          },
        },
      },
      { type: 3, timestamp: 3, data: { source: 0, texts: [{ id: 10, value: 'alice renamed' }], attributes: [{ id: 9, attributes: { href: '/alice/x', class: 'repo-link' } }], removes: [{ parentId: 3, id: 11 }], adds: [{ parentId: 3, nextId: null, node: { type: 3, id: 16, textContent: 'bob@example.com' } }] } },
      { type: 3, timestamp: 4, data: { source: 5, id: 12, text: 'typed-value', isChecked: false, userTriggered: true } },
      { type: 3, timestamp: 5, data: { source: 1, positions: [{ x: 1, y: 2, id: 9, timeOffset: 0, label: 'alice' }] } },
      { type: 3, timestamp: 6, data: { source: 2, type: 2, id: 9, x: 3, y: 4 } },
      { type: 3, timestamp: 7, data: { source: 11, level: 'log', payload: ['console alice'] } },
      { type: 3, timestamp: 8, data: { source: 8, id: 7, adds: [{ rule: '.x{background:url(/alice.png)}' }] } },
      { type: 5, timestamp: 9, data: { tag: '$url_changed', payload: { href: `${origin}/alice/private-repo/settings?token=abc123secret` } } },
      { type: 5, timestamp: 10, data: { tag: '$posthog_config', payload: { api_host: 'https://phc_example.invalid' } } },
      { type: 6, timestamp: 11, data: { plugin: 'rrweb/network@1', payload: { requests: [{ name: `${origin}/api/v1/alice` }] } } },
    ],
  },
};

assert.equal(scrubCapture(batch, origin), null, 'no recording without consent');

const kept = scrubCapture(batch, origin, true)!;
assert.deepEqual(leaked(kept), []);
const events = kept.properties.$snapshot_data as { type: number; data: Record<string, unknown> }[];
assert.deepEqual(events.map((e) => e.type), [4, 2, 3, 3, 3, 3, 5], 'console, style-sheet edits, other custom events and plugins are dropped');
assert.deepEqual(events[0].data, { href: `${origin}/:owner/:repo`, width: 1280, height: 720 });
assert.equal(kept.properties.$snapshot_host, 'cxthub.io');
assert.equal(kept.properties.$current_url, undefined);

const html = JSON.stringify(events[1].data);
assert.ok(html.includes('"textContent":"****** ***** ******************"'), 'text keeps its shape as asterisks');
assert.ok(html.includes('.repo-link{color:red}'), "the app's own CSS stays");
assert.ok(html.includes('"_cssText":".chip{margin:0}"'));
assert.ok(html.includes('"class":"repo-link on"'), 'classes lay the page out');
assert.ok(html.includes('"style":"*"'), 'a style with an address is masked');
assert.ok(html.includes('"d":"M12 2L2 7l10 5 10-5-10-5z"'), 'SVG drawing stays');
assert.ok(html.includes('"width":"40"'));
assert.ok(html.includes('"data-theme":"dark"'), 'the theme a visitor chose');
assert.ok(html.includes('"text-anchor":"end"'));
assert.ok(html.includes('{"type":"radio","name":"_r_1_","value":"*","checked":true}'), 'the groups of radio buttons stay apart');
assert.ok(html.includes('{"type":"text","name":"*"}'), 'the name of any other field is masked');
for (const name of ['href', 'title', 'data-owner', 'src', 'alt', 'value', 'placeholder', 'lang']) {
  assert.ok(!new RegExp(`"${name}":"(?!\\*")`).test(html), `${name} is masked`);
}

const mutation = events[2].data;
assert.deepEqual(mutation.texts, [{ id: 10, value: '***** *******' }]);
assert.deepEqual(mutation.attributes, [{ id: 9, attributes: { href: '*', class: 'repo-link' } }]);
assert.deepEqual(events[3].data, { source: 5, id: 12, text: '***********', isChecked: false, userTriggered: true });
assert.deepEqual(events[4].data, { source: 1, positions: [{ x: 1, y: 2, id: 9, timeOffset: 0 }] });
assert.deepEqual(events[6].data, { tag: '$url_changed', payload: { href: `${origin}/:owner/:repo` } });

// Attributes keep a value only when they lay a page out and say nothing else.
assert.equal(recordedAttribute('class', 'chip on'), true);
assert.equal(recordedAttribute('style', 'width: 40%; margin: 0 auto'), true);
assert.equal(recordedAttribute('style', "font-family: 'alice'"), false);
assert.equal(recordedAttribute('style', 'background: url(x)'), false);
assert.equal(recordedAttribute('href', '/'), false);
assert.equal(recordedAttribute('aria-label', 'Close'), false);
assert.equal(recordedAttribute('width', 'https://x'), false);

// The recorder keeps the style sheets this site links, whatever they hold, and masks the sheet of another origin.
const sheet = '.chip{font-family:"Inter";background:url("https://cxthub.io/assets/a.svg")}';
const link = (href: string) => ({ href }) as unknown as Element;
assert.equal(recordedAtSource('_cssText', sheet, link(`${origin}/assets/app.css`), origin), true);
assert.equal(recordedAtSource('_cssText', sheet, link('chrome-extension://abc/alice.css'), origin), false);
assert.equal(recordedAtSource('_cssText', sheet, link(''), origin), false);
assert.equal(recordedAtSource('_cssText', sheet, undefined, origin), false);
assert.equal(recordedAtSource('class', 'chip on', link('/'), origin), true);
assert.equal(recordedAtSource('title', 'alice', link(`${origin}/`), origin), false);
const field = (type: string) => ({ getAttribute: (name: string) => (name === 'type' ? type : null) }) as unknown as Element;
assert.equal(recordedAtSource('name', 'billing-interval', field('radio'), origin), true);
assert.equal(recordedAtSource('name', 'https://x/alice', field('radio'), origin), false);
assert.equal(recordedAtSource('name', 'alice', field('text'), origin), false);
assert.equal(recordedAtSource('name', 'alice', undefined, origin), false);
