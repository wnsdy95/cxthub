// Deleting a repository, an organization or an enterprise: no control unless the server says can_delete, no name to
// type, because it can be restored, and the request goes to the right path with the name in its body.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../src/i18n/index.tsx';
import { en } from '../src/i18n/locales/en.ts';
import { ko } from '../src/i18n/locales/ko.ts';
import { api } from '../src/api.ts';
import { DeleteBox, DeleteEnterprise, DeleteOrganization, DeleteRepository, EnterpriseLosses, OrganizationLosses, repositoryDeleteName } from '../src/components/DeleteSpace.tsx';
import type { Enterprise, Organization, Repository } from '../src/types.ts';

function render(element: ReactElement, data: [unknown[], unknown][] = []): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  for (const [key, value] of data) client.setQueryData(key, value);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

const repository = { id: 'ws_1', name: 'app', slug: 'app', owner_username: 'acme', owner_id: 'u1', visibility: 'private', created_at: '2026-11-01T09:00:00Z' } as Repository;
const organization = { id: 'ent_1', namespace_id: 'ns_1', name: 'Acme Inc', slug: 'acme', created_by: 'u1', created_at: '2026-11-01T09:00:00Z' } as Organization;
const enterprise = { id: 'ep_1', name: 'Big Co', slug: 'bigco', policy: { repository_creation: 'admins', allow_public_repositories: true, allow_break_glass: false }, created_by: 'u1', created_at: '2026-11-01T09:00:00Z' } as Enterprise;

// What is in the sheet a row of the danger zone opens: static markup cannot press the row's button.
const box = (kind: 'repository' | 'organization' | 'enterprise', name: string, losses?: ReactElement) =>
  createElement(DeleteBox, { kind, name, remove: async () => null, close: () => {} }, losses);

async function withFetch(run: () => Promise<void>): Promise<{ url: string; init: RequestInit }[]> {
  const previous = globalThis.fetch;
  const calls: { url: string; init: RequestInit }[] = [];
  globalThis.fetch = async (input, init) => { calls.push({ url: String(input), init: init ?? {} }); return new Response(null, { status: 204 }); };
  try { await run(); } finally { globalThis.fetch = previous; }
  return calls;
}

test('no delete control unless the server sends can_delete: true', () => {
  for (const can of [undefined, false]) {
    assert.equal(render(createElement(DeleteRepository, { repository: { ...repository, can_delete: can } })), '');
    assert.equal(render(createElement(DeleteOrganization, { organization: { ...organization, can_delete: can } })), '');
    assert.equal(render(createElement(DeleteEnterprise, { enterprise: { ...enterprise, can_delete: can } })), '');
  }
});

test('the repository control is there when allowed, asks for no name, and says what is lost', () => {
  const shown = render(createElement(DeleteRepository, { repository: { ...repository, can_delete: true } }));
  assert.match(shown, /Delete this repository/);
  assert.match(shown, /<button type="button" class="ds-btn" aria-haspopup="dialog">Delete<\/button>/, 'the sheet opens from the row');
  assert.match(shown, /kept for at least three months and can be restored/);
  assert.doesNotMatch(shown, /<input/);
  const opened = render(box('repository', repositoryDeleteName(repository)));
  assert.doesNotMatch(opened, /<input/);
  assert.match(opened, /sessions, notes, members and settings/);
  assert.match(opened, /can be restored under Settings &gt; Deleted until it is deleted for good\./);
  assert.match(opened, /For the first three months it does not count toward storage/);
  assert.match(opened, /kept for at least three months\. After that, whoever could delete it can also delete it for good\. If nobody decides, that happens a year after the deletion/);
  assert.match(opened, /stop at once, without a refund\. If you restore it within the period already paid for, the plan and its automatic renewal go on\./);
  assert.match(opened, /name can be used again right away/);
  assert.match(opened, /<button type="button" class="ds-btn ds-btn-l">I agree<\/button>/);
  assert.equal(repositoryDeleteName(repository), 'acme/app');
});

test('the organization lists its repositories and the enterprise its organizations, and keeps one by advice', () => {
  const repositories = ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map((slug) => ({ ...repository, id: `ws_${slug}`, slug }));
  const org = render(box('organization', organization.slug, createElement(OrganizationLosses, { organization })), [[['organization-repositories', 'ent_1'], repositories]]);
  assert.match(org, /Repositories deleted with it: 7/);
  assert.match(org, /<code>e<\/code>/);
  assert.doesNotMatch(org, /<code>f<\/code>/, 'only the first few are named');
  assert.match(org, /and 2 more/);
  assert.doesNotMatch(org, /remove it from the enterprise first/);

  const ent = render(box('enterprise', enterprise.slug, createElement(EnterpriseLosses, { enterprise })), [
    [['enterpriseOrganizations', 'ep_1'], [organization]],
    [['enterpriseOrganizationUsage', 'ep_1'], [{ organization_id: 'ent_1', slug: 'acme', repositories: 3 }, { organization_id: 'ent_2', slug: 'x', repositories: 4 }]]]);
  assert.match(ent, /Organizations deleted with it: 1/);
  assert.match(ent, /Repositories in them: 7/);
  assert.match(ent, /To keep an organization, remove it from the enterprise first\./);
});

test('the requests are DELETE with the name in a JSON body', async () => {
  const calls = await withFetch(async () => {
    await api.deleteRepository('ws_1', 'acme/app');
    await api.deleteOrganization('ent_1', 'acme');
    await api.deleteEnterprise('ep_1', 'bigco');
  });
  assert.deepEqual(calls.map((call) => [call.init.method, call.url.replace(/^.*\/api\/v1/, '')]), [
    ['DELETE', '/repositories/ws_1'], ['DELETE', '/organizations/ent_1'], ['DELETE', '/enterprises/ep_1']]);
  assert.deepEqual(calls.map((call) => JSON.parse(String(call.init.body))), [{ confirm: 'acme/app' }, { confirm: 'acme' }, { confirm: 'bigco' }]);
  assert.equal((calls[0].init.headers as Record<string, string>)['Content-Type'], 'application/json');
});

test('both languages carry the delete texts', () => {
  const keys = Object.keys(en.namespace).filter((key) => key.startsWith('delete'));
  assert.ok(keys.length >= 15);
  for (const key of keys) assert.ok(key in ko.namespace, key);
});
