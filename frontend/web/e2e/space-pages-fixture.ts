// The signed-in pages that are not a repository's (account, GitHub connections, profile, organization, enterprise,
// invitations and requests), filled with invented people and long names, so that every state on them can be looked at.
import type { BillingOverview, BillingSpace } from '../src/billing';
import { daysBefore, tokenActivityAnswer, type ApiRequest, type ApiResponse } from './api-fixture';

export const NOW = '2026-12-22T12:00:00Z';
const at = (days: number, hour = 9) => `${daysBefore('2026-12-22', -days)}T${String(hour).padStart(2, '0')}:12:00Z`;
const G = 2 ** 30;
const person = (id: string, name: string, nickname = '') => ({ id, username: id, name, nickname, email: `${id}@example.test`, created_at: at(-300) });
export const alex = { ...person('alex', 'Alex Park'), show_token_activity: true, show_computer_name: false };
const mina = person('mina', 'Mina Lee');
const sam = person('sam-with-a-very-long-user-name-indeed', 'Sam With A Very Long Display Name Indeed', '\ud604\uc7a5 \uae30\ub85d \ub2f4\ub2f9\uc790');
const org = { id: 'org-acme', namespace_id: 'ns-acme', name: 'Acme Labs', slug: 'acme-labs', created_by: 'alex', effective_role: 'owner', created_at: at(-200) };
const field = { id: 'org-field', namespace_id: 'ns-field', name: '\ud604\uc7a5 \uae30\ub85d \uc5f0\uad6c\uc18c', slug: 'field-notes', created_by: 'mina', effective_role: 'member', created_at: at(-90) };
const enterprise = { id: 'ent-group', name: 'Acme Group', slug: 'acme-group', created_by: 'alex', created_at: at(-120), can_delete: true, policy: { repository_creation: 'admins', allow_public_repositories: true, allow_break_glass: false } };
const repository = (id: string, owner: string, visibility = 'private', role = 'owner') => ({ id, name: id, slug: id, owner_username: owner, owner_id: 'alex', owner_namespace_id: owner === 'alex' ? 'ns-alex' : 'ns-acme', visibility, effective_role: role, created_at: at(-60) });
const repositories = [repository('notes', 'alex'), repository('ledger-core', 'acme-labs'), repository('mobile-app-with-a-long-repository-name-that-wraps', 'acme-labs', 'public')];
const invitation = (o: object = {}) => ({ id: 'ci_1', kind: 'organization', space_id: field.id, space_name: 'Harbor Tools', space_path: '/harbor-tools', email: alex.email, role: 'member', status: 'pending', created_at: at(-1), updated_at: at(-1), expires_at: at(6), ...o });
const transfer = { id: 'tr_1', repository_id: 'x', repository_name: 'field-survey', source_namespace_id: 'ns-mina', source_slug: 'mina', repository_slug: 'field-survey', destination_namespace_id: 'ns-alex', destination_slug: 'alex', destination_kind: 'user', status: 'pending', created_by: 'mina', created_at: at(-1), updated_at: at(-1), expires_at: at(6), can_answer: true, can_cancel: false, repository_bytes: 0.2 * G };
const join = { id: 'jr_1', enterprise_id: enterprise.id, enterprise_slug: enterprise.slug, enterprise_name: enterprise.name, organization_id: field.id, organization_slug: field.slug, organization_name: field.name, asked_by: 'organization', status: 'pending', created_by: 'mina', created_at: at(-1), expires_at: at(6), updated_at: at(-1), can_answer: true, can_cancel: false };
const installation = { id: 17, account_id: 21, login: 'acme-labs', kind: 'Organization', suspended: false };
const connection = { namespace_id: 'ns-acme', generation: 4, enabled: true, status: 'connected', checked_at: at(0, 11), next_sync: '2099-01-01T00:00:00Z', installation,
  repositories: [{ id: 25, account_id: 21, full_name: 'acme-labs/ledger-core', private: true }, { id: 26, account_id: 21, full_name: 'acme-labs/website', private: false }],
  bindings: [{ repository_id: 'ledger-core', context_repo_id: 'cr-ledger', external_id: 25 }], teams: [{ id: 8, slug: 'backend', name: 'Backend' }], mappings: [{ team_id: 'team-1', external_id: 8, sync_members: true }], unresolved_members: 2 };
const remote = (id: string, repo: string) => ({ id: `cr-${id}`, repository_id: repo, git_remote_url: `https://github.com/acme-labs/${id}` });
const team = (id: string, name: string, description = '') => ({ id, organization_id: org.id, name, slug: name.toLowerCase(), description, created_at: at(-50), can_manage: true, can_delete: true });
const event = (id: number, action: string, target_id: string) => ({ id: `ev${id}`, correlation_id: `req_${id}`, organization_id: org.id, enterprise_id: enterprise.id, actor_id: id % 2 ? 'alex' : 'mina', action, target_type: 'member', target_id, created_at: at(-id) });
const storage = { namespace_id: 'ns-acme', policy: { plan: 'pro', included_bytes: 60 * G, pay_as_you_go: true, max_bytes: null, grace_bytes: 0, grace_until: null }, policy_revision: 1, current_bytes: 41 * G, excess_bytes: 0, state: 'active', metered_since: at(-100), period_start: at(-20), period_end: at(8), overage_byte_hours: '0',
  entries: [{ sequence: 2, delta_bytes: 4_200_000, bytes_after: 41 * G, reason: 'session.stored', occurred_at: at(-1) }, { sequence: 1, delta_bytes: -900_000, bytes_after: 40 * G, reason: 'reconcile.stored', occurred_at: at(-3) }] };
const certificate = (fill: string, days: number) => ({ fingerprint: fill.repeat(32), not_before: at(-300), not_after: at(days), status: 'valid' });
const identity = (o: object) => ({ id: 'si1', user_name: 'mina@example.test', display_name: 'Mina Lee', active: true, state: 'linked', updated_at: at(-1), ...o });

/** An enterprise whose plan the operator gave, and an organization that it covers. */
const space: Omit<BillingSpace, 'subject' | 'kind' | 'slug' | 'name' | 'entitlement'> = { subscription: null, next_billing_at: null, ends_at: null, pending_approval: false, payer_left: false,
  promotion_eligible: false, storage: { plan: 'enterprise', current_bytes: 41 * G, limit_bytes: 200 * G, state: 'active' }, people: 3, required_quantity: 1 };
export const plans: BillingOverview = { promotion_until: '2099-12-31T23:59:59Z', spaces: [
  { ...space, subject: { kind: 'namespace', id: 'ns-acme' }, kind: 'organization', slug: org.slug, name: org.name, covered_by: 'enterprise', entitlement: { tier: 'enterprise', quantity: 1, storage_bytes: 0 } },
  { ...space, subject: { kind: 'enterprise', id: enterprise.id }, kind: 'enterprise', slug: enterprise.slug, name: enterprise.name, entitlement: { tier: 'enterprise', quantity: 1, storage_bytes: 200 * G },
    subscription: { provider: 'operator', subscription_id: 'grant-1', subject: { kind: 'enterprise', id: enterprise.id }, created_by: 'operator', tier: 'enterprise', interval: 'monthly', quantity: 1, status: 'ACTIVE',
      current_period_end: null, promo: false, activated_at: at(-20), shortfall_due_at: null, created_at: at(-20), updated_at: at(-20) } }] };

const enterprisePart: Record<string, unknown> = {
  organizations: [org, field], members: [
    { enterprise_id: enterprise.id, user_id: 'alex', role: 'owner', user: alex, created_at: at(-120) },
    { enterprise_id: enterprise.id, user_id: 'mina', role: 'admin', user: mina, created_at: at(-80) },
    { enterprise_id: enterprise.id, user_id: sam.id, role: 'member', user: sam, created_at: at(-10) }],
  'organization-usage': [{ organization_id: org.id, namespace_id: 'ns-acme', slug: org.slug, name: org.name, people: 12, repositories: 9, current_bytes: 41 * G }, { organization_id: field.id, namespace_id: 'ns-field', slug: field.slug, name: field.name, people: 5, repositories: 2, current_bytes: 3.4 * G }],
  assignments: [{ user_id: 'mina', organizations: [{ organization_id: org.id, role: 'member' }, { organization_id: field.id, role: 'owner' }] }, { user_id: sam.id, organizations: [{ organization_id: org.id, role: 'member' }] }],
  'github-connections': [{ organization_id: org.id, namespace_id: 'ns-acme', slug: org.slug, status: 'connected', checked_at: at(0, 11), can_manage: true }, { organization_id: field.id, namespace_id: 'ns-field', slug: field.slug, status: 'disconnected', checked_at: '', can_manage: false }],
  domains: [{ enterprise_id: enterprise.id, domain: 'acme.example', challenge: 'cxthub-verify=5b1f0c7d9a2e4b3c8d6f1a0b9c8d7e6f', revision: 'r1', challenge_expires_at: at(5), verified_at: at(-3), verified_until: at(87), record_name: '_cxthub.acme.example', state: 'verified' },
    { enterprise_id: enterprise.id, domain: 'field.example', challenge: 'cxthub-verify=0a1b2c3d4e5f60718293a4b5c6d7e8f9', revision: 'r2', challenge_expires_at: at(6), verified_at: '', verified_until: '', record_name: '_cxthub.field.example', state: 'pending' }],
  oidc: { available: true, configured: true, linked: true, verified_until: at(0, 20), callback_uri: 'https://hub.example.test/api/v1/auth/enterprise/oidc/callback', connection: { enterprise_id: enterprise.id, domain: 'acme.example', issuer: 'https://id.acme.example/oauth2/default', client_id: 'cxthub', auth_method: 'client_secret_basic', revision: 'c1' } },
  saml: { available: true, configured: true, linked: false, entity_id: 'https://hub.example.test/api/v1/auth/enterprise/ent-group/saml/metadata', acs: 'https://hub.example.test/api/v1/auth/enterprise/ent-group/saml/acs', connection: { enterprise_id: enterprise.id, domain: 'acme.example', issuer: 'https://id.acme.example/saml', revision: 's1', certificate: 'x', rotation: { id: 'rot', state: 'prepared', certificate: 'y', created_at: at(-1) } }, signing_certificate: certificate('a1', 40), alternate_certificate: certificate('b2', 700) },
  'access-policy': { available: true, policy: { enterprise_id: enterprise.id, revision: 'p1', require_sso: true, require_mfa: true, accepted_amr: ['mfa', 'hwk'], accepted_acr: [] }, credential: { state: 'verified', protocol: 'oidc', verified_until: at(0, 20) }, credential_mfa: true, evidence_amr: ['pwd', 'mfa'], recovery_ready: true, recoverable_owners: 1 },
  'ip-allowlist': { available: true, revision: 'i1', enabled: true, entries: [{ cidr: '203.0.113.0/24', label: 'Head office' }, { cidr: '2001:db8::/32', label: 'Head office (IPv6)' }], updated_at: at(-2), current_address: '198.51.100.7', current_allowed: false, address_resolved: true, can_edit: true, recovery_ready: true, max_entries: 100 },
  scim: { available: true, base_url: 'https://hub.example.test/api/v1/scim/ent-group', join_url: 'https://hub.example.test/enterprises/ent-group/join', total: 3,
    tokens: [{ id: 'st1', enterprise_id: enterprise.id, name: 'Okta', created_by: 'alex', created_at: at(-30), last_used_at: at(0, 10) }, { id: 'st2', enterprise_id: enterprise.id, name: 'Trial', created_by: 'alex', created_at: at(-90), revoked_at: at(-60) }],
    identities: [identity({ linked_user: { id: 'mina', username: 'mina' } }), identity({ id: 'si2', user_name: 'sam.with.a.very.long.address@example.test', display_name: sam.nickname, state: 'pending' }), identity({ id: 'si3', user_name: 'left@example.test', display_name: '', active: false, state: 'deactivated', linked_user: { id: 'lee', username: 'lee' }, remaining_access: ['organization:acme-labs:owner'] })] },
  groups: { available: true,
    groups: [{ id: 'g1', display_name: 'Engineering', source: 'scim', updated_at: at(-1), mappings: [{ id: 'gm1', enterprise_id: enterprise.id, group_id: 'g1', organization_id: org.id, team_id: 'team-1', team_name: 'Platform', created_by: 'alex', created_at: at(-20) }, { id: 'gm2', enterprise_id: enterprise.id, group_id: 'g1', organization_id: field.id, created_by: 'mina', created_at: at(-19) }] },
      { id: 'g2', display_name: 'A group with a very long name from the identity provider that wraps', source: 'scim', updated_at: at(-1), mappings: [] },
      { id: 'g8', display_name: 'Backend', source: 'github', updated_at: at(-1), mappings: [{ id: 'gm8', enterprise_id: enterprise.id, group_id: 'g8', organization_id: org.id, created_by: 'alex', created_at: at(-6) }] }],
    sources: [{ organization_id: org.id, read_at: at(0, 11) }],
    leavers: [{ organization_id: org.id, user_id: 'jo', left_at: at(-2), user: { id: 'jo', username: 'jo' } }],
    unprovisioned: [{ user_id: sam.id, organization_ids: [org.id], user: { id: sam.id, username: sam.username } }, { user_id: 'pat', organization_ids: [org.id, field.id], user: { id: 'pat', username: 'pat' } }], unprovisioned_total: 2,
    changes: [{ id: 'gc1', enterprise_id: enterprise.id, group_id: 'g1', group_name: 'Engineering', cause: 'members', actor: 'scim:st1', created_at: at(-1), given: 0, ended: 41, pending: false, undo_total: 0, undo_left: 0 },
      { id: 'gc2', enterprise_id: enterprise.id, group_id: 'g3', group_name: 'Contractors', cause: 'group_deleted', actor: 'scim:st1', created_at: at(-2), given: 0, ended: 900, pending: false, undo_started_at: at(-1), undo_total: 1800, undo_left: 700 },
      { id: 'gc3', enterprise_id: enterprise.id, group_id: 'g1', group_name: 'Engineering', cause: 'mapping_created', actor: 'alex', created_at: at(-20), given: 41, ended: 0, pending: true, undo_total: 0, undo_left: 0 },
      { id: 'gc4', enterprise_id: enterprise.id, group_id: 'g1', group_name: 'Engineering', cause: 'members', actor: 'scim:st1', created_at: at(-21), given: 0, ended: 3, pending: false, undo_started_at: at(-20), undo_total: 3, undo_left: 0, undone_at: at(-20), undone_by: 'alex' }],
    stays: [{ organization_id: org.id, user_id: sam.id, role: 'admin', group_name: 'Engineering', left_at: at(-3), user: { id: sam.id, username: sam.username } }, { organization_id: field.id, user_id: 'mina', role: 'owner', group_name: '', left_at: at(-4), user: { id: 'mina', username: 'mina' } }] },
  'credential-assurances': { available: true, policy: { enterprise_id: enterprise.id, revision: 'a1', max_age_hours: 8 }, browser_proof: { protocol: 'oidc', connection_revision: 'c1', policy_revision: 'a1' }, credentials: [
    { id: 'cli:1', kind: 'cli', label: 'Development laptop', hint: '9f2c', created_at: at(-20), expires_at: at(60), state: 'approved', verified_until: at(0, 19) }, { id: 'mcp:2', kind: 'mcp', label: 'Coding assistant', created_at: at(-5), expires_at: at(80), state: 'unapproved' }] },
  'credential-assessment': { state: 'verified', protocol: 'oidc', authenticated_at: at(0, 10), verified_until: at(0, 20) },
  'owner-recovery': { available: true, revision: 'o1', state: 'ready', ready: true },
  'audit-sink': { available: true, configured: true, revision: 'k1', origin: 'https://logs.acme.example', url_hint: '/in/\u2026', header_name: 'Authorization', state: 'suspended', failures: 40, pending: 214, failing_since: at(-3), last_attempt_at: at(-1), last_status: 401, last_error: 'http_error', last_delivered_at: at(-4) },
  retention: { available: true, configured: true, revision: 't1', days: 365, set_at: at(-40), last_run_at: at(-1), last_run_sessions: 3, last_run_replaced_reports: 8, repositories: [{ id: 'ledger-core', organization: org.slug, slug: 'ledger-core', hold: { repository_id: 'ledger-core', held_by: 'alex', held_at: at(-9) } }, { id: 'mobile', organization: org.slug, slug: 'mobile-app-with-a-long-repository-name-that-wraps' }] },
  invitations: [invitation({ id: 'ci_9', kind: 'enterprise', space_id: enterprise.id, space_name: enterprise.name, space_path: '/enterprises/acme-group', email: 'new.person@example.test', role: 'admin' })],
};

/** Answers for every read of these pages. `empty` is a new account with nothing yet; `role` is the reader's in the organization and the enterprise; `outside` is a reader who is no member of the organization. */
export function spacePagesAnswer({ method, pathname, searchParams }: Pick<ApiRequest, 'method' | 'pathname' | 'searchParams'>, options: { empty?: boolean; signedOut?: boolean; outside?: boolean; role?: 'owner' | 'member' } = {}): ApiResponse | undefined {
  const p = pathname.replace('/api/v1', '');
  const { empty } = options;
  const role = options.role ?? 'owner';
  if (method === 'POST' && p.endsWith('/retention/preview')) return { body: { days: 90, as_of: NOW, cutoff: at(-90), sessions: 41, replaced_reports: 120, repositories: 4, held_sessions: 3, held_repositories: 1, deletes_more: true, first_deletion_at: at(7) } };
  if (method === 'POST' && p.endsWith('/mapping-preview')) return { body: { joining: 12, members: 3, waiting: 2, losing: 0, losing_team: 0, teams_by_hand: 0 } };
  if (method === 'POST' && p.endsWith('/scim/tokens')) return { body: { token: `cxt_scim_${'4'.repeat(40)}`, record: { id: 'st3', enterprise_id: enterprise.id, name: 'Entra', created_by: 'alex', created_at: NOW } } };
  if (method === 'POST' && p.endsWith('/owner-recovery/prepare')) return { body: { revision: 'o2', code: `cxt_recovery_${'7'.repeat(48)}`, pending_until: at(0, 13) } };
  if (method === 'POST' && p === '/me/upload-tokens') return { body: { id: 'upt_9', user_id: 'alex', name: 'CI: main', hint: '0123', created_at: NOW, token: `cxt_up_${'5'.repeat(56)}` } };
  if (method !== 'GET') return undefined;
  if (p === '/me') return options.signedOut ? { status: 401, body: { error: { code: 'unauthorized', message: 'unauthorized' } } } : { body: alex };
  if (p === '/organizations') return { body: empty ? [] : [org, field] };
  if (p === '/enterprises') return { body: empty ? [] : [enterprise] };
  if (p === '/repositories') return { body: empty ? [] : repositories };
  if (p === '/organizations/left') return { body: empty ? [] : [{ id: 'org-harbor', name: 'Harbor Tools', slug: 'harbor-tools', left_at: at(-4) }] };
  if (p === '/billing' && !empty) return { body: plans };
  if (p === '/billing' || p === '/billing/plans') return { status: 503, body: { error: { code: 'billing_unavailable', message: 'off' } } };
  if (p === '/me/cli-tokens') return { body: empty ? [] : [{ suffix: '9f2c', label: 'cxt on Development laptop', created_at: at(-20), expires_at: at(60) }] };
  if (p === '/me/sessions') return { body: [{ suffix: '1a2b', label: 'Chrome on macOS', created_at: at(-2), expires_at: at(28), current: true }, ...(empty ? [] : [{ suffix: '3c4d', label: 'Safari on iPhone', created_at: at(-12), expires_at: at(18), current: false }])] };
  if (p === '/me/mcp-applications') return { body: empty ? [] : [{ client_id: 'client-1', name: 'Coding assistant', scope: 'mcp:read', created_at: at(-5), expires_at: at(80) }] };
  if (p === '/me/audit') return { body: empty ? [] : [{ id: 'aa1', user_id: 'alex', client_id: 'client-1', action: 'mcp.authorized', created_at: at(-5) }] };
  if (p === '/me/upload-tokens') return { body: empty ? [] : [{ id: 'upt_1', user_id: 'alex', name: 'CI: ledger-core', hint: 'cd01', created_at: at(-40), last_used_at: at(0, 8), last_machine: 'runner-7' }, { id: 'upt_2', user_id: 'alex', name: 'Cloud sessions', hint: '77aa', created_at: at(-3) }] };
  if (p === '/me/storage' || p.endsWith('/storage')) return { body: storage };
  if (p === '/me/invitations') return { body: empty ? [] : [invitation(), invitation({ id: 'ci_2', kind: 'enterprise', space_name: enterprise.name, space_path: '/enterprises/acme-group', role: 'admin' })] };
  if (p === '/me/repository-transfers') return { body: { incoming: empty ? [] : [transfer], outgoing: [] } };
  if (p === '/me/enterprise-join-requests') return { body: { incoming: empty ? [] : [join], sent: [] } };
  if (p === '/github/connections') return { body: empty ? { enabled: true, identity: null, owners: [{ namespace: { id: 'ns-alex', slug: 'alex', kind: 'user' }, connection: null, repositories: [], context_repos: [], teams: [] }] }
    : { enabled: true, identity: { external_id: 99, login: 'alex-dev' }, owners: [
      { namespace: { id: 'ns-alex', slug: 'alex', kind: 'user' }, connection: null, repositories: [repositories[0]], context_repos: [], teams: [] },
      { namespace: { id: 'ns-acme', slug: org.slug, kind: 'organization' }, connection, repositories: [repositories[1], repositories[2], { ...repositories[2], id: 'site', slug: 'website', name: 'website' }], context_repos: [remote('ledger-core', 'ledger-core'), remote('website', 'site'), remote('mobile', repositories[2].id)], teams: [team('team-1', 'Platform'), team('team-2', 'Design')] }] } };
  const name = decodeURIComponent(/^\/public\/namespaces\/(.+)$/.exec(p)?.[1] ?? '');
  if (name === 'alex') return { body: { kind: 'user', user: alex, repositories: empty ? [] : [repositories[0]] } };
  if (name === 'mina') return { body: { kind: 'user', user: mina, repositories: [] } };
  if (name === org.slug && options.outside) return { body: { kind: 'organization', name: org.name, slug: org.slug, repositories: [{ ...repositories[2], id: 'site', slug: 'website', name: 'website' }, repositories[2]], viewer_role: '' } };
  if (name === org.slug) return { body: { kind: 'organization', ...org, repositories: [repositories[2]] } };
  if (name) return { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
  if (p.endsWith('/token-activity')) return tokenActivityAnswer({ method, pathname, searchParams } as ApiRequest, { view: 'uploader', days: Array.from({ length: 300 }, (_, i) => ({ date: daysBefore('2026-12-22', i), tokens: i % 7 === 3 || i % 11 === 5 ? 0 : 4000 * ((i * 37) % 97) })) });
  if (p === '/invitations/ci_1') return { body: invitation() };
  if (p === '/invitations/ci_done') return { body: invitation({ id: 'ci_done', status: 'accepted' }) };
  if (p === '/setting-requests/scr_1') return { body: { id: 'scr_1', kind: 'organization', target_id: org.id, target_name: org.slug, target_path: '/acme-labs?tab=policies', setting: 'allow_public_repositories', value: 'true', message: 'We want to publish the docs.\nThank you', requester_username: 'mina', created_at: at(-1) } };
  if (p === '/enterprise-join/acme-group') return { body: { enterprise_id: enterprise.id, name: enterprise.name, slug: enterprise.slug, member: false, oidc: true, saml: true } };
  if (p === `/enterprises/${enterprise.slug}`) return { body: { ...enterprise, can_delete: role === 'owner' } };
  const part = new RegExp(`^/enterprises/${enterprise.id}/(.+)$`).exec(p)?.[1];
  if (part === 'audit/page') return { body: { events: [event(1, 'enterprise.member.updated', 'mina'), event(2, 'enterprise.organization.added', org.id), event(3, 'repository.deleted', 'old-ledger'), event(4, 'enterprise.audit_sink.suspended', 'k1'), event(5, 'enterprise.scim.deprovisioned', sam.id)], next_cursor: 'more' } };
  if (part === 'members' && role !== 'owner') return { body: (enterprisePart.members as { user_id: string }[]).map((entry) => (entry.user_id === 'alex' ? { ...entry, role } : entry)) };
  if (part && part in enterprisePart) return { body: enterprisePart[part] };
  const inside = new RegExp(`^/organizations/${org.id}(?:/(.+))?$`).exec(p);
  if (inside) switch (inside[1]) {
    case undefined: return { body: { ...org, effective_role: role } };
    case 'members': return { body: [{ organization_id: org.id, user_id: 'alex', role, user: alex, created_at: at(-200) }, { organization_id: org.id, user_id: 'mina', role: 'admin', user: mina, created_at: at(-90) }, { organization_id: org.id, user_id: sam.id, role: 'member', user: sam, created_at: at(-9) }] };
    case 'policy': case 'effective-policy': return { body: { organization_id: org.id, repository_creation: 'admins', default_repository_visibility: 'private', default_repository_role: '', allow_public_repositories: true, break_glass_enabled: true, break_glass_max_minutes: 60, updated_at: at(-20) } };
    case 'repositories': return { body: repositories.slice(1) };
    case 'invitations': return { body: [invitation({ id: 'ci_7', space_name: org.name, email: 'new.person@example.test', email_enabled: true, email_status: 'attention', email_reason: 'recipient_rejected' }), invitation({ id: 'ci_8', space_name: org.name, email: 'old.person@example.test', status: 'expired', email_enabled: true, email_status: 'accepted' })] };
    case 'teams': return { body: [team('team-1', 'Platform', 'Owns the ledger and everything it writes.'), team('team-2', 'Design')] };
    case 'teams/team-1/members': return { body: [{ team_id: 'team-1', organization_id: org.id, user_id: 'mina', role: 'maintainer', created_at: at(-20) }, { team_id: 'team-1', organization_id: org.id, user_id: sam.id, role: 'member', source: 'github', created_at: at(-9) }] };
    case 'teams/team-1/repositories': return { body: [{ team_id: 'team-1', organization_id: org.id, repository_id: 'ledger-core', role: 'maintainer', created_at: at(-20) }] };
    case 'audit/page': return { body: { events: [event(1, 'organization.member.updated', 'mina'), event(2, 'repository.transferred', 'ledger-core'), event(3, 'organization.policy.updated', org.id), event(4, 'repository.deleted', 'old-ledger'), event(5, 'anchored_session.reported', 'ledger-core')] } };
    default: return undefined;
  }
  return undefined;
}
