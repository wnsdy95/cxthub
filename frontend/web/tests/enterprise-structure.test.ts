import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate, type Locale } from '../src/i18n/index.tsx';
import { JoinRequests } from '../src/components/EnterpriseJoins.tsx';
import { EnterpriseUsage, MemberAssignment } from '../src/components/EnterpriseStructure.tsx';
import type { EnterpriseJoinRequest, Organization, User } from '../src/types.ts';

const alice = { id: 'u_alice', username: 'alice', name: 'Alice', email: 'alice@example.test' } as User;

function render(element: ReactElement, data: [unknown[], unknown][] = []): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], alice);
  for (const [key, value] of data) client.setQueryData(key, value);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

function request(over: Partial<EnterpriseJoinRequest>): EnterpriseJoinRequest {
  return { id: 'ej_1', enterprise_id: 'ep_1', enterprise_slug: 'group', enterprise_name: 'Group', organization_id: 'ent_1', organization_slug: 'acme',
    organization_name: 'Acme', asked_by: 'organization', status: 'pending', created_by: 'u_alice', created_at: '2026-12-01T00:00:00Z',
    expires_at: '2026-12-08T00:00:00Z', updated_at: '2026-12-01T00:00:00Z', can_answer: false, can_cancel: false, ...over };
}

const said = (html: string, key: Parameters<typeof translate>[1], vars?: Record<string, string | number>) =>
  (['en', 'ko'] as Locale[]).some((locale) => html.includes(translate(locale, key, vars).replace(/&/g, '&amp;').replace(/'/g, '&#x27;')));

test('an enterprise answers the requests organizations sent it, and withdraws its own', () => {
  const html = render(createElement(JoinRequests, { enterpriseId: 'ep_1' }), [[['enterpriseJoins'], {
    incoming: [request({ id: 'ej_in', can_answer: true })],
    sent: [request({ id: 'ej_out', asked_by: 'enterprise', organization_id: 'ent_2', organization_name: 'Beta', can_cancel: true }),
      request({ id: 'ej_other', enterprise_id: 'ep_2', can_cancel: true })],
  }]]);
  assert.ok(said(html, 'enterprise.fromOrganization', { name: 'Acme' }), 'the organization that asked');
  assert.ok(said(html, 'enterprise.toOrganization', { name: 'Beta' }), 'the organization it asked');
  assert.ok(said(html, 'enterprise.accept') && said(html, 'enterprise.decline') && said(html, 'enterprise.cancelRequest'));
  assert.equal((html.match(/<li>/g) ?? []).length, 2, 'only this enterprise’s requests');
});

test('an answered request shows its outcome and offers nothing', () => {
  const html = render(createElement(JoinRequests, { organizationId: 'ent_1' }), [[['enterpriseJoins'], { incoming: [], sent: [request({ status: 'declined' })] }]]);
  assert.ok(said(html, 'enterprise.toEnterprise', { name: 'Group' }));
  assert.ok(said(html, 'enterprise.requestStatus_declined'));
  assert.doesNotMatch(html, /<button/);
});

test('usage names every organization but links only those the viewer belongs to', () => {
  const html = render(createElement(EnterpriseUsage, { enterpriseId: 'ep_1', memberOf: new Set(['ent_1']) }), [[['enterpriseOrganizationUsage', 'ep_1'], [
    { organization_id: 'ent_1', namespace_id: 'ns_1', slug: 'acme', name: 'Acme', people: 3, repositories: 2, current_bytes: 1024 ** 3 },
    { organization_id: 'ent_2', namespace_id: 'ns_2', slug: 'hidden', name: 'Hidden', people: 1, repositories: 0, current_bytes: 0 },
  ]]]);
  assert.match(html, /href="\/acme"/);
  assert.doesNotMatch(html, /href="\/hidden"/, 'an organization the viewer is not in is named, not linked');
  assert.ok(html.includes('Hidden'));
  assert.ok(said(html, 'enterprise.usagePeople', { count: 3 }));
});

test('an assigned member can be taken out of an organization only as an ordinary member', () => {
  const organizations = [{ id: 'ent_1', name: 'Acme' }, { id: 'ent_2', name: 'Beta' }, { id: 'ent_3', name: 'Gamma' }] as Organization[];
  const html = render(createElement(MemberAssignment, { enterpriseId: 'ep_1', userId: 'u_bob', organizations, label: 'Bob', assignable: true,
    assignment: { user_id: 'u_bob', organizations: [{ organization_id: 'ent_1', role: 'member' }, { organization_id: 'ent_2', role: 'owner' }] } }));
  assert.equal((html.match(/<span class="ds-b ds-b-name">/g) ?? []).length, 2);
  assert.equal((html.match(/aria-label="[^"]*Acme"/g) ?? []).length, 1, 'a member can be taken out');
  assert.doesNotMatch(html, /aria-label="[^"]*Beta"/, 'an organization’s owner stays the organization’s');
  assert.match(html, /<option value="ent_3">Gamma<\/option>/, 'an organization they are not in can be assigned');
});

test('an owner or admin of the enterprise is shown where they are, with nothing to change', () => {
  const organizations = [{ id: 'ent_1', name: 'Acme' }, { id: 'ent_2', name: 'Beta' }] as Organization[];
  const html = render(createElement(MemberAssignment, { enterpriseId: 'ep_1', userId: 'u_head', organizations, label: 'Head', assignable: false,
    assignment: { user_id: 'u_head', organizations: [{ organization_id: 'ent_1', role: 'member' }] } }));
  assert.ok(html.includes('Acme'));
  assert.doesNotMatch(html, /<button|<select/, 'nothing to assign or take out');
});
