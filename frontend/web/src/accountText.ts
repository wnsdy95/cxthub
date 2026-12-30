// Words and formats shared by the account, organization and enterprise pages:
// role names, audit actions, dates and error messages a person can act on.
import { ApiError, ApiTransportError, ServerDownError, enterpriseAccessRefusal } from './api';
import { networkRefusal } from './enterpriseIPAllowlist';
import type { MsgKey, Vars } from './i18n';
import type { CollaborationInvitation, Membership, Organization, OrganizationPolicy, Repository, User } from './types';

type Translate = (key: MsgKey, vars?: Vars) => string;

/** A date and time without seconds, in the reader's language. Empty for a missing or invalid time. */
export function formatDateTime(value: string | undefined, locale: string): string {
  const date = value ? new Date(value) : null;
  if (!date || !Number.isFinite(date.getTime()) || value === '0001-01-01T00:00:00Z') return '';
  return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(date);
}

/** A date alone, in the reader's language. Empty for a missing or invalid time. */
export function formatDate(value: string | undefined, locale: string): string {
  const date = value ? new Date(value) : null;
  if (!date || !Number.isFinite(date.getTime()) || value === '0001-01-01T00:00:00Z') return '';
  return new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(date);
}

/**
 * What to tell a person when a request failed. A lost connection, an expired sign-in, a missing
 * permission, a missing item and a server failure each get a sentence in the reader's language.
 * The server's own words are never the sentence: they stand folded away under it (Failure).
 */
export function errorText(t: Translate, error: unknown): string {
  // api.ts turns a failed fetch into ApiTransportError. Any other TypeError is a fault in the page,
  // not a lost connection, so it must not tell the person to check their network.
  if (error instanceof ApiTransportError) return t('accountErrors.offline');
  if (error instanceof ServerDownError) return error.message;
  if (error instanceof ApiError) {
    const refused = networkRefusal(error);
    if (refused) return t('accountErrors.networkNotAllowed', { address: refused.address || t('accountErrors.addressUnknown') });
    const refusal = enterpriseAccessRefusal(error);
    if (refusal) return t(refusal.reason === 'mfa' ? 'enterpriseAccess.refusedMFA' : 'enterpriseAccess.refusedSSO', { enterprise: refusal.enterprise });
    if (error.status === 401) return t('accountErrors.signedOut');
    if (error.status === 403) return t('accountErrors.forbidden');
    if (error.status === 404) return t('accountErrors.notFound');
    if (error.code === 'managed_by_github_team') return t('accountErrors.managedByGitHubTeam');
    if (error.code === 'managed_by_group') return t('accountErrors.managedByGroup');
    if (error.status === 409 || error.status === 412) return t('accountErrors.conflict');
    if (error.status === 429) return t('accountErrors.tooMany');
    if (error.status >= 400 && error.status < 500) return t('accountErrors.rejected');
    return t('accountErrors.generic');
  }
  return t('accountErrors.generic');
}

/** Whether an enterprise's own rule refused the request: its network or its sign-in. Trying again changes nothing. */
export const refusedByEnterprise = (error: unknown): boolean => Boolean(networkRefusal(error) || enterpriseAccessRefusal(error));

export const ORGANIZATION_ROLES = ['member', 'admin', 'owner'] as const;
export type SpaceRole = (typeof ORGANIZATION_ROLES)[number];

/** An organization or enterprise role as a word, not a value. An unknown value is shown as it is. */
export function spaceRoleLabel(t: Translate, role: string | undefined): string {
  return (ORGANIZATION_ROLES as readonly string[]).includes(role ?? '') ? t(`accountRoles.${role as SpaceRole}`) : role ?? '';
}

const REPOSITORY_ROLES = ['viewer', 'puller', 'member', 'maintainer', 'owner'] as const;

/** A repository role as a short word. An unknown value is shown as it is. */
export function repositoryRoleLabel(t: Translate, role: string | undefined): string {
  return (REPOSITORY_ROLES as readonly string[]).includes(role ?? '') ? t(`accountRoles.repository_${role as (typeof REPOSITORY_ROLES)[number]}`) : role ?? '';
}

/**
 * The label of a repository's primary owner (owner_id: the owner nobody can remove or demote) in its member list. In a
 * personal repository that person is its creator, the account whose name is in the address. In an organization
 * repository the organization is the creator, and the person is only its primary owner.
 */
export function primaryOwnerLabelKey(repository: Pick<Repository, 'owner_username'>, member: Membership): MsgKey {
  return member.user?.username === repository.owner_username ? 'dashboard.ownerCreator' : 'dashboard.ownerPrimary';
}

/** Every audit action the server records for organizations, teams, invitations and enterprises. */
export const AUDIT_ACTIONS = [
  'organization.created', 'organization.profile.updated', 'organization.renamed', 'organization.policy.updated',
  'organization.member.updated', 'organization.member.removed', 'organization.repository.created',
  'organization.break_glass.created', 'organization.break_glass.used', 'repository.transferred',
  'repository.transfer.requested', 'repository.transfer.declined', 'repository.transfer.cancelled',
  'team.created', 'team.deleted', 'team.profile.updated', 'team.member.updated', 'team.member.removed',
  'team.repository.updated', 'team.repository.removed',
  'invitation.created', 'invitation.accept', 'invitation.revoke',
  'enterprise.created', 'enterprise.updated', 'enterprise.renamed', 'enterprise.organization.added', 'enterprise.organization.removed',
  'enterprise.member.updated', 'enterprise.member.removed',
  'enterprise.domain.requested', 'enterprise.domain.verified', 'enterprise.domain.released',
  'enterprise.oidc.configured', 'enterprise.oidc.authenticated', 'enterprise.oidc.disabled',
  'enterprise.saml.configured', 'enterprise.saml.authenticated', 'enterprise.saml.disabled',
  'enterprise.credential.approved', 'enterprise.credential.revoked', 'enterprise.assurance.policy_changed',
  'enterprise.recovery.prepared', 'enterprise.recovery.confirmed', 'enterprise.recovery.redeemed', 'enterprise.recovery.revoked',
  'enterprise.recovery.policy_repaired', 'enterprise.access_policy.sso_enabled', 'enterprise.access_policy.sso_disabled',
  'enterprise.access_policy.updated', 'enterprise.access_policy.sso_denied', 'enterprise.access_policy.mfa_denied',
  'enterprise.contract.recorded', 'enterprise.contract.renewed', 'enterprise.contract.ended',
  'enterprise.contract.invoice_recorded', 'enterprise.contract.invoice_paid', 'enterprise.contract.invoice_voided',
  'enterprise.ip_allowlist.enabled', 'enterprise.ip_allowlist.disabled', 'enterprise.ip_allowlist.changed', 'enterprise.ip_allowlist.allow_all_confirmed',
  'enterprise.ip_allowlist.lockout_confirmed', 'enterprise.ip_allowlist.repaired', 'enterprise.ip_allowlist.denied',
  'enterprise.retention.set', 'enterprise.retention.removed', 'enterprise.retention.hold_placed', 'enterprise.retention.hold_released', 'enterprise.retention.run',
  'enterprise.group.mapping_created', 'enterprise.group.mapping_removed', 'enterprise.group.access_changed', 'enterprise.group.access_restored',
  'enterprise.group.stay_kept', 'enterprise.group.stay_removed', 'enterprise.group.github_team_members_changed', 'enterprise.group.github_team_deleted',
  'enterprise.group.source_lost', 'enterprise.group.source_ended', 'enterprise.group.source_recovered',
  'organization.deleted', 'organization.setting_change.requested', 'organization.enterprise.join.requested',
  'organization.enterprise.join.accepted', 'organization.enterprise.join.declined', 'organization.enterprise.join.cancelled',
  'repository.deleted', 'repository.setting_change.requested', 'repository.access_settings.updated', 'repository.profile.updated',
  'repository.settings.updated', 'repository.secrets.updated', 'repository.replaced_report_retention.updated',
  'repository.ownership.updated', 'repository.member.updated', 'repository.member.removed', 'repository.invitation.accepted',
  'invitation.decline', 'invitation.resend', 'enterprise.deleted', 'enterprise.organization.join.requested',
  'enterprise.organization.join.accepted', 'enterprise.organization.join.declined', 'enterprise.organization.join.cancelled',
  'enterprise.organization.joined_as_owner', 'enterprise.organization.joined_as_member', 'enterprise.member.assigned',
  'enterprise.member.unassigned', 'enterprise.audit_sink.endpoint_changed', 'enterprise.audit_sink.header_changed',
  'enterprise.audit_sink.signing_key_rotated', 'enterprise.audit_sink.removed', 'enterprise.audit_sink.tested',
  'enterprise.audit_sink.event_skipped', 'enterprise.audit_sink.suspended', 'enterprise.scim.token_created',
  'enterprise.scim.token_revoked', 'enterprise.scim.user_provisioned', 'enterprise.scim.user_updated', 'enterprise.scim.user_deactivated',
  'enterprise.scim.user_reactivated', 'enterprise.scim.user_deleted', 'enterprise.scim.user_linked', 'enterprise.scim.member_added',
  'enterprise.scim.deprovisioned', 'enterprise.scim.deprovision_kept', 'enterprise.scim.group_created', 'enterprise.scim.group_updated',
  'enterprise.scim.group_members_changed', 'enterprise.scim.group_deleted', 'enterprise.scim.deleted_repository_moved',
  'enterprise.audit_sink.configured', 'enterprise.saml.signing.prepare', 'enterprise.saml.signing.activate',
  'enterprise.saml.signing.cancel', 'enterprise.saml.signing.rollback', 'enterprise.saml.signing.retire',
  'organization.group_mapping.created', 'organization.group_mapping.removed', 'repository.restored', 'repository.deleted_for_good',
  'repository.holds_released', 'organization.restored', 'organization.deleted_for_good', 'organization.holds_released',
  'enterprise.restored', 'enterprise.deleted_for_good', 'enterprise.holds_released', 'github.disconnect', 'github.refresh', 'github.bind',
  'github.unbind', 'github.map-team', 'github.unmap-team', 'anchored_session.reported', 'anchored_session.archived',
  'anchored_session.restored', 'anchored_session.removed', 'anchored_session.allowed', 'anchored_session.converted',
  'anchored_session.publications_reopened', 'anchored_session.usage_reported', 'anchored_session.usage_refreshed',
  'anchored_session.rest_shown', 'anchored_session.rest_hidden',
  'anchored_summary.stored', 'anchored_note.created', 'anchored_note.updated', 'anchored_note.deleted', 'branch_ledger.registered',
  'worktrees.reported', 'collector.reported', 'collector.renamed', 'collector.waiting_stopped', 'collector.wait_days.updated',
  'context.updated', 'context.chunks.stored', 'context.objects.stored', 'remote_git.refresh_requested',
] as const;

/** The key that names an audit action, or null for an action this page does not know. */
export function auditActionKey(action: string): MsgKey | null {
  return (AUDIT_ACTIONS as readonly string[]).includes(action) ? (`auditLog.${action.replace(/[.-]/g, '_')}` as MsgKey) : null;
}

/** An audit action as a sentence fragment. An action this page does not know is shown as recorded. */
export function auditActionLabel(t: Translate, action: string): string {
  const key = auditActionKey(action);
  return key ? t(key) : action;
}

export type OrganizationTab = 'repositories' | 'teams' | 'people' | 'policies' | 'audit' | 'settings' | 'storage';
export const MEMBER_TABS: OrganizationTab[] = ['teams', 'people', 'policies'];
export const ADMIN_TABS: OrganizationTab[] = ['audit', 'storage', 'settings'];
const ALL_TABS: OrganizationTab[] = ['repositories', ...MEMBER_TABS, ...ADMIN_TABS];

/** The tab an address names with `?tab=`; the repositories tab when it names none or an unknown one. */
export function organizationTabFromSearch(search: string): OrganizationTab {
  const tab = new URLSearchParams(search).get('tab');
  return ALL_TABS.includes(tab as OrganizationTab) ? (tab as OrganizationTab) : 'repositories';
}

/** The address of the current page with this tab in it. The repositories tab is the address without one. */
export function organizationTabAddress(pathname: string, search: string, tab: OrganizationTab): string {
  const params = new URLSearchParams(search);
  if (tab === 'repositories') params.delete('tab'); else params.set('tab', tab);
  const query = params.toString();
  return `${pathname}${query ? `?${query}` : ''}`;
}

/**
 * Whether an organization page should leave this tab for the repositories tab. A viewer who is not a
 * member sees only repositories. Members' and admins' tabs wait until the viewer is signed in and their
 * organizations and role have loaded, so a shared `?tab=` link is lost neither while loading nor by signing in.
 */
export function leaveOrganizationTab(tab: OrganizationTab, viewer: { signedIn: boolean; organizationsLoaded: boolean; joined: boolean; roleLoaded: boolean; canAdmin: boolean }): boolean {
  if (tab === 'repositories' || !viewer.signedIn || !viewer.organizationsLoaded) return false;
  if (!viewer.joined) return true;
  return ADMIN_TABS.includes(tab) && viewer.roleLoaded && !viewer.canAdmin;
}

export const ENTERPRISE_TABS = ['organizations', 'members', 'policies', 'identity', 'audit', 'settings'] as const;
export type EnterpriseTab = (typeof ENTERPRISE_TABS)[number];

/** The tab an address names with `?tab=`; the organizations tab when it names none or an unknown one. */
export function enterpriseTabFromSearch(search: string): EnterpriseTab {
 const tab = new URLSearchParams(search).get('tab');
 return ENTERPRISE_TABS.includes(tab as EnterpriseTab) ? tab as EnterpriseTab : 'organizations';
}

/** Whether an enterprise page should leave an administrators' tab once it knows the viewer is not one. */
export function leaveEnterpriseTab(tab: EnterpriseTab, viewer: { roleLoaded: boolean; canAdmin: boolean }): boolean {
  return (tab === 'audit' || tab === 'settings') && viewer.roleLoaded && !viewer.canAdmin;
}

/**
 * What a new repository will be, as the server decides it from the organization's effective policy
 * (an enterprise can make it stricter): private, public, or private with no way to make it public.
 * A personal repository is private and can be made public later.
 */
export function newRepositoryVisibility(policy: Pick<OrganizationPolicy, 'default_repository_visibility' | 'allow_public_repositories'> | null | undefined): 'private' | 'public' | 'privateOnly' {
  if (!policy) return 'private';
  if (!policy.allow_public_repositories) return 'privateOnly';
  return policy.default_repository_visibility === 'public' ? 'public' : 'private';
}

/** Whether a person with this role may create a repository in an organization with this policy. */
export function canCreateInOrganization(role: Organization['effective_role'], policy: Pick<OrganizationPolicy, 'repository_creation'> | undefined): boolean {
  if (role === 'owner' || role === 'admin') return true;
  return role === 'member' && policy?.repository_creation === 'members';
}

/** The owner an address asks for with `?owner=<slug>`: the person's own account when it names nothing else. */
export function requestedOwner(search: string, username: string, organizations: Pick<Organization, 'slug'>[]): string {
  const asked = new URLSearchParams(search).get('owner');
  return asked && organizations.some((organization) => organization.slug === asked) ? asked : username;
}

/** Whether the signed-in account is plainly not the one the invitation names. */
export function invitedSomeoneElse(invite: Pick<CollaborationInvitation, 'email' | 'recipient_id'>, me: Pick<User, 'id' | 'email' | 'username'>): boolean {
 if (invite.recipient_id) return invite.recipient_id !== me.id;
 const named = invite.email.trim().toLowerCase();
 if (!named) return false;
 return named !== me.email.trim().toLowerCase() && named !== `@${me.username.toLowerCase()}`;
}
