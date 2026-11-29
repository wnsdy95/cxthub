import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { ApiError } from '../src/api.ts';
import { copyOrSelect } from '../src/copyText.ts';
import { entryErrorMessage, isGone } from '../src/entryErrors.ts';
import { loginReason, markSignIn, signInEntry } from '../src/signIn.ts';
import { parseRoute } from '../src/route.ts';
import { Login } from '../src/components/Login.tsx';
import { DeviceApprove } from '../src/components/DeviceApprove.tsx';
import { MCPConsent } from '../src/components/MCPConsent.tsx';
import { LocaleSwitcher } from '../src/components/LocaleSwitcher.tsx';

const alice = { id: 'alice-id', username: 'alice', name: 'Alice', email: 'alice@example.com' };

function render(element: ReactElement, me: typeof alice | null = null): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['me'], me);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}
const text = (html: string) => html.replace(/<[^>]+>/g, ' ').replace(/&#x27;/g, "'").replace(/&quot;/g, '"').replace(/&amp;/g, '&').replace(/\s+/g, ' ');
const t = (key: Parameters<typeof translate>[1], vars?: Parameters<typeof translate>[2]) => translate('en', key, vars);

test('Copy uses the clipboard when allowed and otherwise selects the text for the keyboard', async () => {
  assert.equal(await copyOrSelect('cmd', null, { writeText: async () => {} }), 'copied');
  assert.equal(await copyOrSelect('cmd', null, { writeText: async () => { throw new Error('denied'); } }), 'selected');
  assert.equal(await copyOrSelect('cmd', null, undefined), 'selected', 'no clipboard (plain http) still answers');
});

// --- Errors on the entry pages: a gone code, request or invitation is said in the UI's language.
assert.equal(isGone(new ApiError('This code has expired. Run cxt login again.', 'not_found', 404)), true);
assert.equal(isGone(new ApiError('gone', '', 410)), true);
assert.equal(isGone(new ApiError('internal server error', 'internal', 500)), false);
assert.equal(isGone(new Error('offline')), false);
assert.equal(entryErrorMessage(new ApiError('x', 'not_found', 404), 'device', t), en.device.expired);
assert.equal(entryErrorMessage(new ApiError('x', '', 404), 'oauth', t), en.oauth.requestExpired);
assert.equal(entryErrorMessage(new ApiError('x', '', 410), 'invitation', t), en.invitations.notFound);
assert.equal(entryErrorMessage(new ApiError('Rate limited', 'rate_limited', 429), 'device', t), 'Rate limited', 'other errors keep the server message');
assert.equal(entryErrorMessage(new ApiError('x', 'not_found', 404), 'device', (key) => translate('ko', key)), ko.device.expired);

// --- Sign-in history: an opened card is an entry Back can close; an unavailable page replaces its entry.
{
  const calls: string[] = [];
  const history = { pushState: (state: unknown) => calls.push(`push:${signInEntry(state)}`), replaceState: (state: unknown) => calls.push(`replace:${signInEntry(state)}`) };
  markSignIn('pushed', history, '/');
  markSignIn('replaced', history, '/alice/private');
  assert.deepEqual(calls, ['push:pushed', 'replace:replaced']);
  assert.equal(signInEntry(null), null);
  assert.equal(signInEntry({ other: true }), null);
  assert.equal(signInEntry({ cxtSignIn: 'nonsense' }), null);
}

// --- Why sign-in appeared.
assert.deepEqual(loginReason(parseRoute('/login/device', '?code=WDJB-MJHT'), false), { key: 'auth.reasonDevice' });
assert.deepEqual(loginReason(parseRoute('/connect/mcp', '?request=req_1'), false), { key: 'auth.reasonMcp' });
assert.deepEqual(loginReason(parseRoute('/invite/ci_northwind', ''), false), { key: 'auth.reasonInvite' });
assert.deepEqual(loginReason(parseRoute('/alice/secret-repo', ''), true), { key: 'auth.reasonRepository', vars: { owner: 'alice', repository: 'secret-repo' } });
assert.equal(loginReason(parseRoute('/alice/secret-repo', ''), false), null, 'pressing Sign in on a public repository needs no reason');
assert.equal(loginReason(parseRoute('/settings/account', ''), false), null);

// --- Sign-in card: says why it appeared, offers a way back and a language choice.
{
  const html = render(createElement(Login, { reason: t('auth.reasonRepository', { owner: 'alice', repository: 'secret-repo' }), onBack: () => {} }));
  const page = text(html);
  assert.match(page, /alice\/secret-repo is private or does not exist/);
  assert.match(page, new RegExp(en.auth.back));
  assert.match(html, /class="locale-switch in-form"/);
  assert.match(page, new RegExp(en.auth.tagline));
  assert.match(html, /<span class="mode-chip">DEV<\/span>/, 'the mode chip shows only in dev mode');
  assert.doesNotMatch(html, />FIREBASE</);
  const plain = render(createElement(Login));
  assert.doesNotMatch(plain, /auth-reason/);
  assert.doesNotMatch(plain, /auth-back/);
}

// --- Device approval: no code gives a next step, and the account is named.
{
  const noneHtml = render(createElement(DeviceApprove, { code: '' }), alice);
  const none = text(noneHtml);
  assert.ok(none.includes(en.device.noCodeHelp));
  assert.ok(!noneHtml.includes(`>${en.device.approve}</button>`), 'nothing to approve without a code');
  assert.ok(!noneHtml.includes('device-code'), 'no empty code box');
  assert.match(none, /Signed in as alice@example\.com/);
  const withCode = render(createElement(DeviceApprove, { code: 'WDJB-MJHT' }), alice);
  assert.match(withCode, /class="device-code">WDJB-MJHT</);
  assert.ok(withCode.includes(`>${en.device.approve}</button>`));
}

// --- MCP consent: the chip is translated.
assert.match(text(render(createElement(MCPConsent, { requestId: 'req_1' }), alice)), new RegExp(en.oauth.chip));

// --- The language picker names each language in itself and is labelled in the UI's language.
{
  const html = render(createElement(LocaleSwitcher));
  assert.match(html, new RegExp(`<option value="ko" lang="ko">${ko.common.languageName}</option>`));
  assert.match(html, /<option value="en" lang="en"[^>]*>English<\/option>/);
  assert.match(html, new RegExp(`aria-label="${en.common.language}"`));
}

// --- Korean marketing words are Korean.
for (const key of ['navPricing', 'eyebrow', 'storyKicker', 'ctaKicker', 'ctaSignUp'] as const) {
  assert.notEqual(ko.landing[key], en.landing[key], `ko landing.${key} is translated`);
  assert.doesNotMatch(ko.landing[key], /^[A-Za-z]/, `ko landing.${key} does not start in English`);
}
