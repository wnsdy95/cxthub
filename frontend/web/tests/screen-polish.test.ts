// The last round of screen fixes: the Korean words for the two kinds of repository, the visibility block and danger
// zone of repository settings, the copy box, the address change and an accepted invitation, and the MCP address.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider, translate } from '../src/i18n/index.tsx';
import { ko } from '../src/i18n/locales/ko.ts';
import { mcpServerUrl } from '../src/urls.ts';
import { commandBreaks } from '../src/components/CopyCommand.tsx';
import { RenameSpace } from '../src/components/NamespaceAdministration.tsx';
import { InvitationPage } from '../src/components/CollaborationInvitations.tsx';
import { RepositorySettings } from '../src/components/Settings.tsx';
import type { Repository } from '../src/types.ts';

const alice = { id: 'alice-id', username: 'alice', name: 'Alice', email: 'alice@example.com' };

function render(element: ReactElement, data: [unknown[], unknown][] = []): string {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  client.setQueryData(['me'], alice);
  for (const [key, value] of data) client.setQueryData(key, value);
  return renderToStaticMarkup(createElement(I18nProvider, null, createElement(QueryClientProvider, { client }, element)));
}

function flatten(tree: unknown, prefix = '', out: Record<string, string> = {}): Record<string, string> {
  for (const [key, value] of Object.entries(tree as Record<string, unknown>)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (value && typeof value === 'object') flatten(value, path, out);
    else out[path] = String(value);
  }
  return out;
}

// The owner's terms: one word for a CXTHub repository, another for a GitHub (code) repository. Written as escapes,
// because Korean text lives only in ko.ts.
const CXTHUB_REPOSITORY = '\uB808\uD3EC\uC9C0\uD1A0\uB9AC';
const CODE_REPOSITORY = '\uCF54\uB4DC \uC800\uC7A5\uC18C';
const STORE = '\uC800\uC7A5\uC18C';

test('Korean names a CXTHub repository and a code repository with one word each', () => {
  const strings = flatten(ko);
  for (const [key, value] of Object.entries(strings)) {
    // The bare word for a store stood for either of the two, so each one left must be part of the code repository's name.
    for (const found of value.matchAll(new RegExp(STORE, 'g'))) {
      assert.equal(value.slice(Math.max(0, found.index! - 3), found.index), '\uCF54\uB4DC ', `${key}: "${value}"`);
    }
    assert.doesNotMatch(value.replaceAll(CXTHUB_REPOSITORY, ''), /\uB808\uD3EC/, `${key}: a shortened word for repository`);
    // English "repo" inside a Korean sentence (placeholders and commands aside) is a third word for the same thing.
    assert.doesNotMatch(value.replace(/\{[^}]*\}|`[^`]*`/g, ''), /repo/i, `${key}: "${value}"`);
  }
  // The places that mean the one or the other.
  assert.equal(translate('ko', 'repositorySidebar.title'), `${CXTHUB_REPOSITORY} \uC815\uBCF4`);
  assert.equal(translate('ko', 'github.remoteRepository'), `GitHub ${CODE_REPOSITORY}`);
  assert.equal(translate('ko', 'github.localRepository'), `CXTHub ${CXTHUB_REPOSITORY}`);
  assert.match(translate('ko', 'anchored.githubNotConnected'), new RegExp(`${CXTHUB_REPOSITORY}\uC758 GitHub ${CODE_REPOSITORY}`));
  assert.match(translate('ko', 'anchored.sessionMissing'), new RegExp(CXTHUB_REPOSITORY));
  assert.match(translate('ko', 'about.noGitWarn'), new RegExp(CODE_REPOSITORY));
});

test('the hosted service names its own MCP host; a self-hosted server the path beside the web app', () => {
  assert.equal(mcpServerUrl('https://cxthub.io'), 'https://mcp.cxthub.io/mcp');
  assert.equal(mcpServerUrl('https://hub.example.test'), 'https://hub.example.test/mcp');
  assert.equal(mcpServerUrl('http://127.0.0.1:4174/'), 'http://127.0.0.1:4174/mcp');
});

test('a long command may wrap after the slashes of its address, never inside "//"', () => {
  assert.deepEqual(commandBreaks('cxt setup https://cxthub.io/alice/app'), ['cxt setup https://cxthub.io/', 'alice/', 'app']);
  assert.deepEqual(commandBreaks('cxt push'), ['cxt push']);
  assert.equal(commandBreaks('curl -fsSL https://a.test/x/install | sh').join(''), 'curl -fsSL https://a.test/x/install | sh');
  // A host too long for a phone's line may also wrap after its dots, so no name is cut in the middle.
  const install = 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';
  assert.deepEqual(commandBreaks(install), ['curl -fsSL https://raw.', 'githubusercontent.', 'com/', 'wnsdy95/', 'cxthub/', 'main/', 'distrib/', 'install | sh']);
  // A short host, or an address by number, keeps its dots.
  assert.deepEqual(commandBreaks('cxt setup http://127.0.0.1:4174/alice/checkout-service'), ['cxt setup http://127.0.0.1:4174/', 'alice/', 'checkout-service']);
});

test('the Korean line of who updated the team passphrase ends with the name, so no particle has to agree with it', () => {
  for (const name of ['Minji', translate('ko', 'anchored.aMember')]) assert.ok(translate('ko', 'secrets.tpBy', { by: name }).endsWith(` ${name}`));
});

test('the address change asks to confirm only once a new address is typed', () => {
  const html = render(createElement(RenameSpace, { kind: 'organization', id: 'org-1', slug: 'acme' }));
  assert.match(html, /Change organization address/);
  assert.doesNotMatch(html, /Change the address from/, 'no "from acme to acme" before anything is typed');
  assert.doesNotMatch(html, /type="checkbox"/);
  assert.match(html, /<button disabled="">Change organization address<\/button>/);
});

test('an accepted invitation says what it became, not that you are invited', () => {
  const invitation = (status: string) => ({ id: 'ci_1', kind: 'organization', space_id: 'org-1', space_name: 'Acme Payments', space_path: '/acme',
    email: 'alice@example.com', role: 'member', status, expires_at: '2026-12-30T09:00:00Z', created_at: '2026-11-29T09:00:00Z' });
  const accepted = render(createElement(InvitationPage, { id: 'ci_1' }), [[['invitation', 'ci_1'], invitation('accepted')]]);
  assert.match(accepted, /<strong>You joined the organization Acme Payments as Member<\/strong>/);
  assert.doesNotMatch(accepted, /invited to join|>Accepted</);
  assert.match(accepted, /role="status"><span class="hint">Membership confirmed<\/span> <button>Open space<\/button>/);
  const pending = render(createElement(InvitationPage, { id: 'ci_1' }), [[['invitation', 'ci_1'], invitation('pending')]]);
  assert.match(pending, /You’re invited to join the organization Acme Payments as Member/);
  assert.match(pending, /Accept invitation/);
  const expired = render(createElement(InvitationPage, { id: 'ci_1' }), [[['invitation', 'ci_1'], invitation('expired')]]);
  assert.match(expired, /<strong>Invitation to join the organization Acme Payments as Member<\/strong><small>Expired<\/small>/);
});

test('repository settings say what each visibility means, and keep the actions that apply at once under one heading', () => {
  // An organization repository: only there does the server offer to change the primary owner (can_transfer_ownership).
  const repository = (visibility: 'public' | 'private'): Repository => ({ id: 'rp-1', name: 'app', slug: 'app', owner_username: 'acme', owner_id: alice.id,
    owner_namespace_id: 'ns-acme', visibility, created_at: '2026-11-01T09:00:00Z', can_transfer_ownership: true } as Repository);
  const data: [unknown[], unknown][] = [
    [['members', 'rp-1'], [{ user_id: alice.id, role: 'owner', user: alice }, { user_id: 'bob-id', role: 'maintainer', user: { id: 'bob-id', username: 'bob', name: 'Bob Lee', nickname: 'Bob' } }]],
    [['repos', 'rp-1'], [{ id: 'repo-1', remote_url: 'https://hub.example.test/alice/app', default_branch: 'main' }]],
    [['secrets', 'repo-1'], { fingerprint: 'a1b2c3', updated_by: 'bob-id', updated_at: '2026-11-20T09:00:00Z' }],
    [['organizations'], [{ id: 'org-acme', namespace_id: 'ns-acme', name: 'Acme', slug: 'acme', effective_role: 'owner', created_by: alice.id, created_at: '2026-11-01T09:00:00Z' }]],
  ];
  const shown = render(createElement(RepositorySettings, { repositoryMetadata: repository('public') }), data);
  const group = shown.match(/<div class="visibility-options" role="radiogroup" aria-labelledby="([^"]+)">/);
  assert.ok(group, 'the choice is a group of radios');
  assert.match(shown, new RegExp(`<span id="${group![1].replace(/[:]/g, '\\$&')}" class="label">Visibility</span>`), 'named by the Visibility label');
  assert.match(shown, /<input type="radio"[^>]*\/><span><strong>Private<\/strong><small>Only members can open it\.<\/small>/);
  assert.match(shown, /<input type="radio"[^>]*checked=""[^>]*\/><span><strong>Public<\/strong><small>Anyone, signed in or not,/);
  assert.doesNotMatch(shown, /<code>public<\/code>|<code>private<\/code>|role="switch"/, 'no raw value and no unlabelled switch');
  assert.doesNotMatch(shown, /Going public lets anyone/, 'a repository that is already public is not warned about going public');
  assert.match(shown, /Default non-member role/);
  // The team passphrase names who set it, not their account id.
  assert.match(shown, /Set · key a1b2c3 · updated by Bob/);
  assert.doesNotMatch(shown.replace(/<[^>]+>/g, ' '), /bob-id|id a1b2c3/, 'no account id in what is read');
  // One heading over the archive, the address change, the move and the transfer.
  const danger = shown.slice(shown.indexOf('class="settings-danger"'));
  assert.match(danger, /<h3[^>]*class="settings-danger-title">Danger zone<\/h3>/);
  for (const title of ['Archive (read-only)', 'Change URL (slug)', 'Request a repository transfer', 'Change the primary owner']) assert.ok(danger.includes(title), title);
  assert.match(danger, /The organization stays this repository’s creator, and its address does not change/);
  // What to type to confirm the transfer is the label of its field, not a placeholder.
  const confirm = danger.match(/<label class="danger-confirm-label" for="([^"]+)">Type the repository name \(&quot;app&quot;\) to confirm<\/label>/);
  assert.ok(confirm, 'the confirmation field has a visible label');
  assert.match(danger, new RegExp(`<input id="${confirm![1].replace(/[:]/g, '\\$&')}"[^>]*>`));
  assert.doesNotMatch(danger, /placeholder="Type the repository name/);
  assert.doesNotMatch(shown, /Danger Zone —/);
  const privately = render(createElement(RepositorySettings, { repositoryMetadata: repository('private') }), data);
  assert.doesNotMatch(privately, /Default non-member role/, 'a private repository has no non-member role to choose');
  assert.match(privately, /<input type="radio"[^>]*checked=""[^>]*\/><span><strong>Private<\/strong>/);
});
