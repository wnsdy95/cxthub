// A person who may not change a setting asks the people who may: the form offers exactly the settings and values
// the server accepts, an admin is offered only the owner's setting, and the server's refusals read as words.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { ApiError } from '../src/api.ts';
import { organizationSettingChoices, repositorySettingChoices, SettingChangeRequest, settingChangeErrorText } from '../src/components/SettingChangeRequest.tsx';

// What the server accepts (backend/internal/domain/setting_change_request.go).
const server = {
  repository: { visibility: ['private', 'public'], public_role: ['viewer', 'puller'], secrets_policy: ['members', 'owner'], settings_policy: ['members', 'owner'], gh_visibility_sync: ['on', 'off'] },
  organization: { repository_creation: ['admins', 'members'], default_repository_visibility: ['private', 'public'], allow_public_repositories: ['true', 'false'], default_repository_role: ['none', 'viewer', 'puller', 'member', 'maintainer', 'owner'] },
};
const t = ((key: string) => key) as Parameters<typeof repositorySettingChoices>[0];
const shape = (choices: ReturnType<typeof repositorySettingChoices>) => Object.fromEntries(choices.map((choice) => [choice.setting, choice.values.map((entry) => entry.value)]));

test('the form offers the settings and values the server accepts', () => {
  assert.deepEqual(shape(repositorySettingChoices(t)), server.repository);
  assert.deepEqual(shape(organizationSettingChoices(t, false)), server.organization);
});

test('an admin may change every organization setting but the default repository role, and is offered that one only', () => {
  assert.deepEqual(shape(organizationSettingChoices(t, true)), { default_repository_role: server.organization.default_repository_role });
});

test('a refusal reads as words', () => {
  assert.equal(settingChangeErrorText(t, new ApiError('Too many requests', 'rate_limited', 429)), 'settingRequest.rateLimited');
  assert.equal(settingChangeErrorText(t, new ApiError('no e-mail', 'email_unavailable', 503)), 'settingRequest.emailUnavailable');
  assert.equal(settingChangeErrorText(t, new ApiError('you can change this setting yourself', 'conflict', 409)), 'you can change this setting yourself');
});

test('the form names what is sent and how long the note may be', () => {
  const client = new QueryClient();
  const html = renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client },
    createElement(SettingChangeRequest, { kind: 'repository', targetId: 'ws_1', choices: repositorySettingChoices(t) }))));
  assert.ok(html.includes(en.settingRequest.title) || html.includes(ko.settingRequest.title), html);
  assert.match(html, /<textarea/);
  assert.match(html, /500/);
});
