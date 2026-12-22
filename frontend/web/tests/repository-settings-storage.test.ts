import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { I18nProvider, translate, type Locale } from '../src/i18n/index.tsx';
import { RepositoryStorageError, RepositoryStorageNotice, RepositoryStorageView } from '../src/components/RepositoryStorage.tsx';
import { ApiError } from '../src/api.ts';
import { usageLabel, type RepositoryStorage } from '../src/billing.ts';

const GiB = 1024 ** 3;
const LOCALES: Locale[] = ['en', 'ko'];

function render(storage: Partial<RepositoryStorage>, isPublic = false): string {
  const full: RepositoryStorage = { scope: 'repository', plan: 'free', current_bytes: 0, limit_bytes: GiB, state: 'active', repository_bytes: 0,
    space_visible: false, can_upgrade: true, ...storage };
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(RepositoryStorageView, { storage: full, isPublic })));
}

// The rendered text in whichever locale the test environment picked.
function says(shown: string, key: Parameters<typeof translate>[1], vars?: Record<string, string>): boolean {
  return LOCALES.some((locale) => shown.includes(translate(locale, key, vars).replace(/&/g, '&amp;').replace(/'/g, '&#x27;').replace(/"/g, '&quot;')));
}

test('sizes read as a person reads them beside a limit', () => {
  assert.equal(usageLabel(0.4 * GiB), '0.4 GiB');
  assert.equal(usageLabel(GiB), '1 GiB');
  assert.equal(usageLabel(10 * GiB), '10 GiB');
  assert.equal(usageLabel(12.5 * 2 ** 20), '12.5 MiB');
  assert.equal(usageLabel(2048), '2 KiB');
  assert.equal(usageLabel(500), '500 B');
});

test('a Free repository says what it uses of its own 1 GiB, with the plan name', () => {
  const shown = render({ current_bytes: 0.4 * GiB, repository_bytes: 0.4 * GiB });
  assert.ok(says(shown, 'repositoryStorage.used', { used: '0.4 GiB', limit: '1 GiB' }), shown);
  assert.ok(LOCALES.some((locale) => shown.includes(translate(locale, 'repositoryStorage.plan', { plan: translate(locale, 'storage.plan_free') }))), 'names the plan');
  assert.ok(says(shown, 'repositoryStorage.own'), 'the limit is the repository\'s own');
  assert.match(shown, /role="meter"[^>]*aria-valuemax="1073741824"[^>]*aria-valuenow="429496729/);
  assert.ok(says(shown, 'repositoryStorage.moreFree'), 'says how to get more');
});

test('a repository of a space on Pro says the limit is shared, and what the repository holds of it', () => {
  const shown = render({ scope: 'space', plan: 'pro', current_bytes: 12 * GiB, limit_bytes: 30 * GiB, repository_bytes: 2 * GiB, space_visible: true });
  assert.ok(says(shown, 'repositoryStorage.used', { used: '12 GiB', limit: '30 GiB' }), 'the space\'s total against the space\'s limit');
  assert.ok(says(shown, 'repositoryStorage.shared', { repository: '2 GiB' }), 'shared, with the repository\'s part');
  assert.ok(!says(shown, 'repositoryStorage.own'));
  assert.ok(says(shown, 'repositoryStorage.morePro'));
});

test('a repository with no limit says so, and names Enterprise, counted for the organization, when it covers it', () => {
  const enterprise = render({ scope: 'space', plan: 'enterprise', current_bytes: 3 * GiB, limit_bytes: 0, state: 'metering', repository_bytes: GiB, space_visible: true, can_upgrade: false });
  assert.ok(says(enterprise, 'repositoryStorage.usedNoLimit', { used: '3 GiB' }), 'the organization\'s total');
  assert.ok(says(enterprise, 'repositoryStorage.enterprise', { repository: '1 GiB' }), 'with this repository\'s part');
  assert.doesNotMatch(enterprise, /role="meter"/);
  assert.ok(!says(enterprise, 'repositoryStorage.metering'), 'no limit waits for a measurement');
  const none = render({ scope: 'none', plan: '', current_bytes: 5 * 2 ** 20, limit_bytes: 0, state: 'metering', repository_bytes: 5 * 2 ** 20, can_upgrade: false });
  assert.ok(says(none, 'repositoryStorage.usedNoLimit', { used: '5 MiB' }));
  assert.ok(says(none, 'repositoryStorage.none'));
  assert.doesNotMatch(none, /<\/strong><span/, 'no plan is named');
  assert.match(enterprise, /<\/strong><span class="ds-soft"> · Enterprise/, 'Enterprise is named');
});

test('a full repository and a full space say no new upload is taken; a grace says until when', () => {
  assert.ok(says(render({ current_bytes: GiB, state: 'read_only' }), 'repositoryStorage.full'));
  assert.ok(says(render({ scope: 'space', plan: 'pro', current_bytes: 10 * GiB, limit_bytes: 10 * GiB, state: 'read_only', space_visible: true }), 'repositoryStorage.fullSpace'));
  const grace = render({ current_bytes: 3 * GiB, state: 'grace', grace_until: '2026-12-13T00:00:00Z', grace_limit_bytes: 10 * GiB });
  assert.match(grace, /10 GiB/);
  assert.match(grace, /class="ds-note ds-note-warn"/);
  assert.ok(says(render({ state: 'metering', current_bytes: 0 }), 'repositoryStorage.metering'), 'a limit not applied yet says so');
});

function notice(storage: Partial<RepositoryStorage>): string {
  const full: RepositoryStorage = { scope: 'repository', plan: 'free', current_bytes: 0, limit_bytes: GiB, state: 'active', repository_bytes: 0,
    space_visible: false, can_upgrade: true, ...storage };
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(RepositoryStorageNotice, { storage: full })));
}

test('the repository page tells its owners about a grace, and after it that no upload is taken', () => {
  const grace = notice({ current_bytes: 3 * GiB, state: 'grace', grace_until: '2026-12-13T00:00:00Z', grace_limit_bytes: 10 * GiB });
  assert.match(grace, /class="ds-note ds-note-warn storage-notice" role="status"><b>Past the limit/);
  assert.match(grace, /3 GiB/);
  assert.match(grace, /10 GiB/);
  assert.ok(says(grace, 'repositoryStorage.noticeKept'), 'nothing is deleted');
  assert.match(grace, /href="\/settings\/billing"/);
  const space = notice({ scope: 'space', plan: 'pro', current_bytes: 31 * GiB, limit_bytes: 30 * GiB, state: 'grace', grace_until: '2026-12-13T00:00:00Z', grace_limit_bytes: 300 * GiB, space_visible: true });
  assert.ok(LOCALES.some((locale) => space.includes(translate(locale, 'repositoryStorage.noticeGraceSpace', { used: '31 GiB', limit: '30 GiB', plan: translate(locale, 'storage.plan_pro'), grace: '300 GiB', date: '' }).split(' ').slice(0, 4).join(' ').replace(/'/g, '&#x27;'))), 'says the space is past its limit');
  const full = notice({ current_bytes: GiB, state: 'read_only' });
  assert.match(full, /class="ds-note ds-note-warn storage-notice" role="status"><b>Full/);
  assert.ok(LOCALES.some((locale) => full.includes(translate(locale, 'repositoryStorage.noticeFull', { used: '1 GiB', limit: '1 GiB', plan: translate(locale, 'storage.plan_free') }).replace(/'/g, '&#x27;'))));
  for (const state of ['active', 'warning', 'metering'] as const) assert.equal(notice({ current_bytes: GiB / 2, state }), '', `nothing while ${state}`);
  // An owner who may not read the space learns that it is past its limit,
  // not its numbers, and is not offered what only the space's owners buy.
  const hidden = notice({ scope: 'space', plan: 'pro', current_bytes: 0, limit_bytes: 0, state: 'grace', repository_bytes: GiB, space_visible: false, can_upgrade: false });
  assert.ok(says(hidden, 'repositoryStorage.noticeGraceSpaceHidden'));
  assert.ok(says(hidden, 'repositoryStorage.noticeKeptAsk'));
  assert.doesNotMatch(hidden, /GiB|href="\/settings\/billing"/);
  assert.ok(says(notice({ scope: 'space', plan: 'pro', state: 'read_only', limit_bytes: 0, space_visible: false, can_upgrade: false }), 'repositoryStorage.noticeFullSpaceHidden'));
  assert.equal(translate('ko', 'repositoryStorage.noticeFull', { used: '1 GiB', limit: '1 GiB', plan: translate('ko', 'storage.plan_free') }).includes('\uD50C\uB79C'), false, 'Korean names the plan once');
});

test('an owner who may not read the space sees that the limit is shared, the plan and what the repository holds, and no numbers of the space', () => {
  const hidden = render({ scope: 'space', plan: 'pro', current_bytes: 0, limit_bytes: 0, state: 'active', repository_bytes: 4 * 2 ** 20, space_visible: false, can_upgrade: false });
  assert.ok(says(hidden, 'repositoryStorage.holds', { repository: '4 MiB' }));
  assert.ok(says(hidden, 'repositoryStorage.sharedHidden'));
  assert.doesNotMatch(hidden, /role="meter"/, 'no bar: the space\'s limit is not known');
  assert.ok(!says(hidden, 'repositoryStorage.morePro'), 'no advice to someone who cannot buy it');
  assert.doesNotMatch(hidden, /href="\/settings\/billing"/);
  assert.ok(says(render({ scope: 'space', plan: 'pro', current_bytes: 0, limit_bytes: 0, state: 'grace', repository_bytes: 1, space_visible: false, can_upgrade: false }), 'repositoryStorage.graceHidden'));
  assert.ok(says(render({ scope: 'space', plan: 'pro', current_bytes: 0, limit_bytes: 0, state: 'read_only', repository_bytes: 1, space_visible: false, can_upgrade: false }), 'repositoryStorage.fullSpace'));
  assert.ok(says(render({ scope: 'space', plan: 'enterprise', current_bytes: 0, limit_bytes: 0, state: 'metering', repository_bytes: 1, space_visible: false, can_upgrade: false }), 'repositoryStorage.enterpriseHidden'));
  // How to get more only to those who may buy it.
  assert.ok(!says(render({ current_bytes: GiB / 2, can_upgrade: false }), 'repositoryStorage.moreFree'));
});

test('a server that reports no storage says so; any other failure can be tried again', () => {
  const markup = (error: unknown) => renderToStaticMarkup(createElement(I18nProvider, null, createElement(RepositoryStorageError, { error, retry: () => {} })));
  const unavailable = markup(new ApiError('Storage reporting unavailable', 'usage_unavailable', 503));
  assert.ok(says(unavailable, 'repositoryStorage.unavailable'));
  assert.doesNotMatch(unavailable, /<button/);
  for (const error of [new ApiError('internal', 'internal', 500), new ApiError('forbidden', 'forbidden', 403), new Error('network')]) {
    const failed = markup(error);
    assert.ok(says(failed, 'repositoryStorage.failed'), String(error));
    assert.ok(!says(failed, 'repositoryStorage.unavailable'), String(error));
    assert.match(failed, /<button[^>]*>/);
  }
});

test('Korean names the plan once and reads the line as a person would', () => {
  assert.equal(translate('ko', 'repositoryStorage.plan', { plan: translate('ko', 'storage.plan_free') }), '\uBB34\uB8CC \uC694\uAE08\uC81C');
  assert.equal(translate('ko', 'repositoryStorage.plan', { plan: translate('ko', 'storage.plan_pro') }), 'Pro \uC694\uAE08\uC81C');
  assert.equal(translate('ko', 'repositoryStorage.used', { used: '0.4 GiB', limit: '1 GiB' }), '1 GiB \uC911 0.4 GiB \uC0AC\uC6A9');
  assert.equal(translate('en', 'repositoryStorage.plan', { plan: translate('en', 'storage.plan_free') }), 'Free plan');
  assert.doesNotMatch(translate('ko', 'repositoryStorage.none'), /\uD50C\uB79C/);
  assert.doesNotMatch(translate('ko', 'repositoryStorage.enterprise'), /\uD50C\uB79C/);
});

test('a public repository says it is free, with unlimited storage, and that making it private brings its limit back', () => {
  const shown = render({ scope: 'none', plan: '', limit_bytes: 0, current_bytes: 3 * GiB, repository_bytes: 3 * GiB, can_upgrade: false }, true);
  assert.ok(says(shown, 'repositoryStorage.publicFree'), shown);
  assert.ok(!says(shown, 'repositoryStorage.none'));
  assert.doesNotMatch(shown, /role="meter"/);
  // In a space on Pro too: the server answers it with no limit of the
  // space's (migration 0204), and nothing says it counts there.
  assert.ok(!says(shown, 'repositoryStorage.shared'), shown);
  assert.ok(!says(render({ scope: 'none', plan: '', limit_bytes: 0 }), 'repositoryStorage.publicFree'), 'a private repository says nothing of it');
});
