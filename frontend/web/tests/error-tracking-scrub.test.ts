import assert from 'node:assert/strict';
import type { Breadcrumb, ErrorEvent } from '@sentry/react';
import { scrubAddress, scrubBreadcrumb, scrubEvent, scrubSpan, type StreamedSpanJSON } from '../src/telemetry/scrub';

// What the page must never send: whatever of these appears anywhere in the serialized payload fails the test.
const CANARIES = ['alice', 'private-repo', 'sess-4f3a9c', 'abc123secret', 'cookievalue123', 'fix the login bug', 'Secret Document Title', 'fragment-secret', 'bob@example.com'];
function leaked(payload: unknown): string[] {
  const text = JSON.stringify(payload);
  return CANARIES.filter((canary) => text.includes(canary));
}

const page = 'https://cxthub.io/alice/private-repo?tab=sessions&session=claude:sess-4f3a9c&token=abc123secret#fragment-secret';

function dirtyEvent(): ErrorEvent {
  return {
    type: undefined,
    message: 'failed to load alice/private-repo for bob@example.com',
    transaction: '/alice/private-repo',
    user: { id: '1', email: 'bob@example.com', ip_address: '203.0.113.9', username: 'alice' },
    extra: { title: 'Secret Document Title', prompt: 'fix the login bug' },
    server_name: 'host-alice',
    request: {
      url: page,
      method: 'GET',
      query_string: 'token=abc123secret',
      cookies: { session: 'cookievalue123' },
      headers: { Referer: 'https://cxthub.io/alice/private-repo?x=sess-4f3a9c', 'User-Agent': 'Mozilla/5.0', Cookie: 'session=cookievalue123' },
      data: '{"prompt":"fix the login bug"}',
    },
    tags: { service: 'web', repo: 'alice/private-repo', title: 'Secret Document Title' },
    contexts: {
      trace: { trace_id: '0123456789abcdef0123456789abcdef', span_id: '0123456789abcdef' },
      browser: { name: 'Chrome', version: '158' },
      culture: { locale: 'ko-KR', timezone: 'Asia/Seoul' },
      react: { componentStack: '\n    at Repo (alice/private-repo)' },
      device: { screen_width_pixels: 1920 },
      custom: { document_title: 'Secret Document Title' },
    },
    exception: {
      values: [{
        type: 'Error',
        value: `Request to ${page} failed for alice/private-repo (bob@example.com)`,
        stacktrace: {
          frames: [{
            filename: 'https://cxthub.io/assets/index-abc.js?x=sess-4f3a9c#fragment-secret',
            abs_path: 'https://cxthub.io/assets/index-abc.js?token=abc123secret',
            function: 'render',
            vars: { repo: 'private-repo' },
            context_line: "const repo = 'private-repo'",
            pre_context: ['// alice'],
            post_context: ['// fix the login bug'],
          }],
        },
      }],
    },
    breadcrumbs: [
      { category: 'console', level: 'log', message: 'conversation: fix the login bug', timestamp: 1 },
      { category: 'fetch', type: 'http', data: { url: '/api/v1/repos/0123abc/anchored-sessions/claude/sess-4f3a9c/events?cursor=abc123secret', method: 'GET', status_code: 200, request_body: 'fix the login bug' }, timestamp: 2 },
      { category: 'xhr', type: 'http', data: { url: `https://cxthub.io/api/v1/public/repositories/alice/private-repo?token=abc123secret`, method: 'POST' }, timestamp: 3 },
      { category: 'navigation', data: { from: '/alice/private-repo?tab=sessions', to: '/bob/other?session=sess-4f3a9c' }, timestamp: 4 },
      { category: 'ui.click', message: 'a.row[title="Secret Document Title"]', data: { target: 'alice/private-repo' }, timestamp: 5 },
    ],
  } as unknown as ErrorEvent;
}

const event = scrubEvent(dirtyEvent());
assert.deepEqual(leaked(event), [], `the event still holds: ${JSON.stringify(leaked(event))}\n${JSON.stringify(event, null, 1)}`);

// What stays.
assert.equal(event.request?.url, 'https://cxthub.io/:owner/:repo');
assert.equal(event.request?.method, 'GET');
assert.deepEqual(event.request?.headers, { 'User-Agent': 'Mozilla/5.0' });
assert.equal(event.request && 'query_string' in event.request, false);
assert.equal(event.request && 'cookies' in event.request, false);
assert.equal(event.request && 'data' in event.request, false);
assert.equal(event.transaction, '/:owner/:repo');
assert.deepEqual(event.tags, { service: 'web' });
assert.deepEqual(Object.keys(event.contexts ?? {}).sort(), ['browser', 'trace']);
assert.equal(event.user, undefined);
assert.equal(event.extra, undefined);
assert.equal(event.server_name, undefined);
const frame = event.exception?.values?.[0].stacktrace?.frames?.[0];
assert.equal(frame?.filename, 'https://cxthub.io/assets/index-abc.js');
assert.equal(frame?.abs_path, 'https://cxthub.io/assets/index-abc.js');
assert.equal(frame?.function, 'render');
assert.equal(frame && 'vars' in frame, false);
assert.equal(frame && 'context_line' in frame, false);
assert.ok(event.exception?.values?.[0].value?.startsWith('Request to'), 'the words of an error stay readable');

// Breadcrumbs: no console, addresses as templates, only listed data.
const categories = (event.breadcrumbs ?? []).map((breadcrumb) => breadcrumb.category);
assert.deepEqual(categories, ['fetch', 'xhr', 'navigation', 'ui.click']);
assert.deepEqual(event.breadcrumbs?.[0].data, { url: '/api/v1/repos/*', method: 'GET', status_code: 200 });
assert.deepEqual(event.breadcrumbs?.[1].data, { url: '/api/v1/public/*', method: 'POST' });
assert.deepEqual(event.breadcrumbs?.[2].data, { from: '/:owner/:repo', to: '/:owner/:repo' });
assert.equal(event.breadcrumbs?.[3].message, 'a.row');
assert.equal(scrubBreadcrumb({ category: 'ui.click', message: 'div#row-alice-private-repo > a.row[alt="Secret Document Title"][title="x"]' } as Breadcrumb)?.message, 'div > a.row');
assert.equal(scrubBreadcrumb({ category: 'console', message: 'x' } as Breadcrumb), null);
assert.equal(scrubBreadcrumb({ category: 'console', level: 'error', message: 'conversation text' } as Breadcrumb), null);

// A raw address is reduced to a template with its origin.
assert.equal(scrubAddress(page), 'https://cxthub.io/:owner/:repo');
assert.equal(scrubAddress('/alice/private-repo?x=1'), '/:owner/:repo');

// An event of any shape survives.
for (const bare of [{}, { request: {} }, { exception: { values: [{}] } }, { breadcrumbs: [] }, { contexts: {} }] as unknown as ErrorEvent[]) {
  assert.doesNotThrow(() => scrubEvent(bare));
}

// Spans.
function span(attributes: Record<string, unknown>, extra: Partial<StreamedSpanJSON> = {}): StreamedSpanJSON {
  return {
    trace_id: '0123456789abcdef0123456789abcdef', span_id: '0123456789abcdef', name: 'Pageload', start_timestamp: 1, end_timestamp: 2,
    status: 'ok', is_segment: true, attributes, ...extra,
  } as StreamedSpanJSON;
}
const pageload = scrubSpan(span({
  'sentry.op': 'pageload', 'sentry.origin': 'auto.pageload.browser', 'sentry.segment.name.source': 'url', 'sentry.segment.name': 'Pageload',
  'url.path': '/alice/private-repo', 'url.full': page, 'url.query': 'token=abc123secret', 'http.query': 'token=abc123secret',
  'sentry.previous_trace': 'b2855b21938146f9b7cdd16ec309bff2-8d7c134b1e98708b-1', 'document.title': 'Secret Document Title',
  'browser.web_vital.lcp.value': 812, 'network.connection.rtt': 50, 'sentry.is_localhost': false, 'http.referrer': 'https://cxthub.io/alice/private-repo',
}));
assert.deepEqual(leaked(pageload), []);
assert.equal(pageload.name, '/:owner/:repo');
assert.equal(pageload.attributes['sentry.segment.name'], '/:owner/:repo');
assert.equal(pageload.attributes['sentry.segment.name.source'], 'route');
assert.equal(pageload.attributes['url.path'], '/:owner/:repo');
assert.equal(pageload.attributes['url.full'], 'https://cxthub.io/:owner/:repo');
assert.equal(pageload.attributes['browser.web_vital.lcp.value'], 812);
assert.equal('url.query' in pageload.attributes || 'http.query' in pageload.attributes || 'document.title' in pageload.attributes || 'http.referrer' in pageload.attributes, false);
assert.equal('network.connection.rtt' in pageload.attributes, false);

// Of a web vital the numbers stay, and how it was measured. Its element is described by ids and texts.
const vital = scrubSpan(span({
  'browser.web_vital.lcp.value': 812, 'browser.web_vital.lcp.size': { value: 22104, type: 'integer' }, 'browser.web_vital.lcp.report_event': 'pagehide', 'browser.web_vital.inp.interaction_type': 'click',
  'browser.web_vital.lcp.element': 'h1#private-repo', 'browser.web_vital.lcp.id': 'private-repo', 'browser.web_vital.lcp.url': page, 'browser.web_vital.cls.source.1': { value: 'a[title="Secret Document Title"]', type: 'string' }, 'browser.web_vital.inp.target': 'button#private-repo',
}, { name: 'Largest contentful paint', is_segment: false }));
assert.deepEqual(vital.attributes, {
  'browser.web_vital.lcp.value': 812, 'browser.web_vital.lcp.size': { value: 22104, type: 'integer' }, 'browser.web_vital.lcp.report_event': 'pagehide', 'browser.web_vital.inp.interaction_type': 'click',
});

const request = scrubSpan(span({
  'sentry.op': 'http.client', 'http.request.method': 'GET', 'url.full': 'https://cxthub.io/api/v1/repos/0123abc/anchored-sessions/claude/sess-4f3a9c/events?cursor=abc123secret',
  'url.path': '/api/v1/repos/0123abc/anchored-sessions/claude/sess-4f3a9c/events', 'http.response.status_code': 200,
}, { name: 'GET cxthub.io', is_segment: false }));
assert.deepEqual(leaked(request), []);
assert.equal(request.name, 'GET /api/v1/repos/*');
assert.equal(request.attributes['url.template'], '/api/v1/repos/*');
assert.equal(request.attributes['http.response.status_code'], 200);

// A child span named after text keeps no address.
const child = scrubSpan(span({ 'sentry.op': 'resource.img' }, { name: 'https://cxthub.io/alice/private-repo/avatar?x=abc123secret', is_segment: false }));
assert.deepEqual(leaked(child), []);
// Serialized attributes are read as well as raw ones.
const serialized = scrubSpan(span({ 'url.path': { value: '/alice/private-repo', type: 'string' } }));
assert.deepEqual(leaked(serialized), []);
assert.equal(serialized.name, '/:owner/:repo');
assert.doesNotThrow(() => scrubSpan({ ...span({}), attributes: undefined } as unknown as StreamedSpanJSON));

// A page that was opened from "Where to begin" would tell an answer: with its mark it is only the guide, wherever it is named.
const told = 'https://cxthub.io/guide/secrets?from=trial#rules';
const untold = scrubEvent({
  type: undefined, transaction: '/guide/secrets', request: { url: told },
  exception: { values: [{ type: 'Error', value: 'x', stacktrace: { frames: [{ filename: told, abs_path: told }] } }] },
  breadcrumbs: [{ category: 'navigation', data: { from: '/settings/billing', to: '/guide/secrets?from=trial' } }, { category: 'navigation', data: { from: '/guide/secrets?from=trial#rules', to: '/guide/habits' } }],
} as unknown as ErrorEvent);
assert.equal(untold.transaction, '/guide');
assert.equal(untold.request?.url, 'https://cxthub.io/guide');
assert.equal(untold.exception?.values?.[0].stacktrace?.frames?.[0].filename, 'https://cxthub.io/guide');
assert.deepEqual(untold.breadcrumbs?.map((breadcrumb) => breadcrumb.data), [{ from: '/settings/billing', to: '/guide' }, { from: '/guide', to: '/guide/habits' }]);
// The path of a span comes without the query: the whole address has it, in whatever order they come.
for (const address of [{ 'url.path': '/guide/secrets', 'url.full': told }, { 'url.full': { value: told, type: 'string' }, 'url.path': { value: '/guide/secrets', type: 'string' } }]) {
  const visit = scrubSpan(span({ 'sentry.op': 'navigation', ...address }, { name: 'Navigation' }));
  assert.equal(visit.name, '/guide');
  assert.equal(JSON.stringify([untold, visit]).includes('secrets'), false);
}
assert.equal(scrubSpan(span({ 'url.path': '/guide/secrets', 'url.full': 'https://cxthub.io/guide/secrets' })).name, '/guide/secrets', 'without the mark it has its name');
console.log('error tracking scrub: ok');
