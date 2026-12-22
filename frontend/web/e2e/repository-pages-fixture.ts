// A repository with something in every part of its pages: people, invitations, storage, notifications, a paired clone,
// team defaults and secrets. The names are long on purpose: a Hangul title and an address that has to wrap.
import type { ApiRequest, ApiResponse } from './api-fixture';

const GiB = 1024 ** 3;
export const alex = { id: 'u-alex', username: 'alex', name: 'Alex', nickname: '', email: 'alex@example.com', locale: 'en' };
const people = [
  { user: alex, role: 'owner' },
  { user: { id: 'u-mina', username: 'mina', name: 'Mina', email: 'mina@example.com' }, role: 'maintainer' },
  { user: { id: 'u-long', username: 'long', name: 'A person whose display name is much longer than any column', email: 'a.person.with.a.very.long.address@engineering.example.com' }, role: 'viewer' },
];
export const repository = {
  id: 'r1', name: 'checkout-service', slug: 'checkout-service', owner_username: 'acme-labs', owner_namespace_id: 'ns-acme', owner_id: alex.id,
  visibility: 'private', effective_role: 'owner', public_role: 'viewer', webhook_url: '', replaced_report_retention_days: 0,
  secrets_policy: 'members', settings_policy: 'members', gh_visibility_sync: false, archived: false, can_transfer_ownership: true, can_delete: true,
};
const invite = (token: string, more: object) => ({ token, repository_id: 'r1', email: '', role: 'member', status: 'pending', created_at: '2026-12-18T10:20:00Z', ...more });
const job = (id: string, more: object) => ({
  id, repository_id: 'r1', kind: 'webhook', text: 'mina joined checkout-service as maintainer', attempts: 1, version: 1,
  created_at: '2026-12-18T10:20:00Z', updated_at: '2026-12-18T10:20:00Z', next_attempt: '2026-12-18T10:30:00Z', lease_until: '', ...more,
});

export interface PagesOptions { role?: string; repository?: object; storage?: object; empty?: boolean; organizations?: object[] }

export function repositoryPagesApi({ method, pathname }: Pick<ApiRequest, 'method' | 'pathname'>, options: PagesOptions = {}): ApiResponse | undefined {
  if (method !== 'GET') return undefined;
  const path = pathname.replace('/api/v1', '');
  const role = options.role ?? 'owner';
  const shown = { ...repository, effective_role: role, ...(role === 'owner' ? {} : { owner_id: 'u-mina' }), ...options.repository };
  if (path === '/me') return { body: alex };
  if (path === '/repositories') return { body: [shown, { ...repository, id: 'r2', name: 'notes', slug: 'notes', owner_username: 'alex' }] };
  if (path === '/organizations') return { body: options.organizations ?? [{ id: 'org1', name: 'Acme Labs', slug: 'acme-labs', namespace_id: 'ns-acme', effective_role: 'owner' }] };
  if (/^\/organizations\/[^/]+\/effective-policy$/.test(path)) return { body: { repository_creation: 'admins', default_repository_visibility: 'private', allow_public_repositories: true } };
  if (path.endsWith('/members')) return { body: options.empty ? [{ repository_id: 'r1', user_id: alex.id, role: 'owner', user: alex }] : people.map((entry) => ({ repository_id: 'r1', user_id: entry.user.id, role: entry.user === alex ? role : entry.role, user: entry.user })) };
  if (path.endsWith('/invites')) return { body: options.empty ? [] : [
    invite('open', { expires_at: '2027-12-25T00:00:00Z' }), invite('used', { email: 'mina@example.com', role: 'maintainer', status: 'accepted' }),
    invite('old', { role: 'viewer', expires_at: '2026-12-19T00:00:00Z' }), invite('gone', { status: 'revoked' })] };
  if (path === '/repos') return { body: options.empty ? [] : [{
    id: 'repo', default_branch: 'main', remote_url: 'http://127.0.0.1:4174/acme-labs/checkout-service', git_remote_url: 'https://github.com/acme-labs/checkout-service.git',
    description: '\uacb0\uc81c\uc640 \uc6f9\ud6c5, \uc7ac\uc2dc\ub3c4. Payments, webhooks and retries.', website: 'https://example.com', topics: ['payments', 'webhooks'] }] };
  if (path.endsWith('/storage')) return { body: { scope: 'space', plan: 'pro', current_bytes: 21.4 * GiB, limit_bytes: 60 * GiB, state: 'active', repository_bytes: 6.2 * GiB, space_visible: true, can_upgrade: true, ...options.storage } };
  if (path.endsWith('/notifications')) return { body: options.empty ? [] : [
    job('n1', { state: 'attention', attempts: 5, reason: 'attempts_exhausted', http_status: 503 }), job('n2', { state: 'retrying', attempts: 2, reason: 'http_retryable', http_status: 502 }), job('n3', { state: 'delivered', http_status: 200 })] };
  if (path.endsWith('/transfer-request')) return { body: { repository_bytes: 6.2 * GiB, request: null } };
  if (path.endsWith('/github-connection')) return { body: { state: 'connected', github_repository: 'acme-labs/checkout-service', connected_through: 'acme-labs' } };
  if (/\/settings\/claude$/.test(path)) return { body: { kind: 'claude', files: [{ path: 'commands/review.md', content_b64: 'aGk=' }], updated_by: 'u-mina' } };
  if (/\/settings\/(agents|codex)$/.test(path)) return { body: null };
  if (path.endsWith('/secrets')) return { body: options.empty ? null : { revision: 'r-1', fingerprint: 'a1b2c3', updated_at: '2026-12-18T10:20:00Z', updated_by: 'u-mina' } };
  return undefined;
}
