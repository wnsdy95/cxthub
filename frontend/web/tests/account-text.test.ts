import assert from 'node:assert/strict';
import { ApiError, ApiTransportError } from '../src/api';
import { AUDIT_ACTIONS, auditActionKey, auditActionLabel, errorText, formatDate, formatDateTime, repositoryRoleLabel, spaceRoleLabel } from '../src/accountText';
import { translate, type MsgKey, type Vars } from '../src/i18n';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';
import { organizationTabAddress, organizationTabFromSearch } from '../src/accountText';
import { enterpriseTabFromSearch } from '../src/accountText';
import { canCreateInOrganization, newRepositoryVisibility, requestedOwner } from '../src/accountText';
import { leaveEnterpriseTab, leaveOrganizationTab } from '../src/accountText';
import { invitedSomeoneElse } from '../src/accountText';

const tEn = (key: MsgKey, vars?: Vars) => translate('en', key, vars);
const tKo = (key: MsgKey, vars?: Vars) => translate('ko', key, vars);

// Dates carry the minute, never the second, and missing or zero times stay empty.
const recorded = new Date(Date.UTC(2026, 11, 4, 18, 0, 0)).toISOString();
assert.doesNotMatch(formatDateTime(recorded, 'en'), /:\d\d:\d\d/);
assert.match(formatDateTime(recorded, 'en'), /2026/);
assert.doesNotMatch(formatDate(recorded, 'en'), /:/);
for (const value of [undefined, '', 'not a time', '0001-01-01T00:00:00Z']) {
  assert.equal(formatDateTime(value, 'en'), '');
  assert.equal(formatDate(value, 'ko'), '');
}

// Errors: a reason the reader can act on, in the reader's language.
assert.equal(errorText(tEn, new ApiTransportError('Failed to fetch')), en.accountErrors.offline);
assert.equal(errorText(tKo, new ApiTransportError('Failed to fetch')), ko.accountErrors.offline);
assert.equal(errorText(tEn, new ApiError('Cannot load organizations', 'forbidden', 403)), en.accountErrors.forbidden);
assert.equal(errorText(tEn, new ApiError('nope', '', 401)), en.accountErrors.signedOut);
assert.equal(errorText(tEn, new ApiError('nope', '', 404)), en.accountErrors.notFound);
assert.equal(errorText(tKo, new ApiError('500 Internal Server Error', '', 500)), ko.accountErrors.generic);
assert.equal(errorText(tEn, new Error('boom')), en.accountErrors.generic);
// A fault in the page is not a lost connection: only a failed fetch says to check the network.
assert.equal(errorText(tEn, new TypeError("Cannot read properties of undefined (reading 'id')")), en.accountErrors.generic);
// The server's own words are never the sentence, in either language: they stand folded away under it.
assert.equal(errorText(tEn, new ApiError('Repository name already taken', 'conflict', 409)), en.accountErrors.conflict);
assert.equal(errorText(tKo, new ApiError('name must be shorter', 'invalid', 400)), ko.accountErrors.rejected);
assert.equal(errorText(tEn, new ApiError('rate limited', '', 429)), en.accountErrors.tooMany);

// Roles are words, in both languages; an unknown value is shown as it is.
assert.equal(spaceRoleLabel(tEn, 'owner'), 'Owner');
assert.equal(spaceRoleLabel(tKo, 'admin'), ko.accountRoles.admin);
assert.equal(spaceRoleLabel(tEn, 'custom'), 'custom');
assert.equal(repositoryRoleLabel(tEn, 'maintainer'), 'Maintainer');
assert.equal(repositoryRoleLabel(tKo, 'viewer'), ko.accountRoles.repository_viewer);
assert.equal(repositoryRoleLabel(tEn, undefined), '');

// Every recorded audit action has a sentence in both languages; an unknown one stays as recorded.
for (const action of AUDIT_ACTIONS) {
  const key = auditActionKey(action)!.split('.')[1] as keyof typeof en.auditLog;
  assert.ok(en.auditLog[key], `en audit label for ${action}`);
  assert.ok(ko.auditLog[key], `ko audit label for ${action}`);
}
assert.equal(auditActionLabel(tEn, 'organization.member.removed'), en.auditLog.organization_member_removed);
assert.equal(auditActionLabel(tEn, 'organization.unknown_event'), 'organization.unknown_event');

// Organization and enterprise tabs are kept in the address.
assert.equal(organizationTabFromSearch(''), 'repositories');
assert.equal(organizationTabFromSearch('?tab=people'), 'people');
assert.equal(organizationTabFromSearch('?tab=nonsense'), 'repositories');
assert.equal(organizationTabAddress('/acme', '', 'settings'), '/acme?tab=settings');
assert.equal(organizationTabAddress('/acme', '?tab=settings&x=1', 'repositories'), '/acme?x=1');
assert.equal(organizationTabAddress('/acme', '?tab=people', 'repositories'), '/acme');
assert.equal(enterpriseTabFromSearch('?tab=identity'), 'identity');
assert.equal(enterpriseTabFromSearch('?tab=audit'), 'audit');
assert.equal(enterpriseTabFromSearch('?tab=other'), 'organizations');

// A shared `?tab=` link survives loading, and a viewer who may not open the tab lands on repositories.
const member = { signedIn: true, organizationsLoaded: true, joined: true, roleLoaded: true, canAdmin: false };
assert.equal(leaveOrganizationTab('repositories', { ...member, signedIn: false }), false);
assert.equal(leaveOrganizationTab('people', { ...member, signedIn: false, organizationsLoaded: false, joined: false, roleLoaded: false }), false, 'signed out: the tab is there after signing in');
assert.equal(leaveOrganizationTab('people', { ...member, organizationsLoaded: false, joined: false, roleLoaded: false }), false, 'signed in: wait for the organizations');
assert.equal(leaveOrganizationTab('people', { ...member, joined: false, roleLoaded: false }), true, 'not a member');
assert.equal(leaveOrganizationTab('people', member), false);
assert.equal(leaveOrganizationTab('settings', { ...member, roleLoaded: false }), false, 'wait for the role');
assert.equal(leaveOrganizationTab('settings', member), true);
assert.equal(leaveOrganizationTab('audit', { ...member, canAdmin: true }), false);
assert.equal(leaveEnterpriseTab('audit', { roleLoaded: false, canAdmin: false }), false);
assert.equal(leaveEnterpriseTab('settings', { roleLoaded: true, canAdmin: false }), true);
assert.equal(leaveEnterpriseTab('settings', { roleLoaded: true, canAdmin: true }), false);
assert.equal(leaveEnterpriseTab('identity', { roleLoaded: true, canAdmin: false }), false);

// A new repository's owner: the person, or an organization the address names and they belong to.
assert.equal(requestedOwner('?owner=acme', 'alice', [{ slug: 'acme' }]), 'acme');
assert.equal(requestedOwner('?owner=elsewhere', 'alice', [{ slug: 'acme' }]), 'alice');
assert.equal(requestedOwner('', 'alice', [{ slug: 'acme' }]), 'alice');
assert.equal(canCreateInOrganization('owner', undefined), true);
assert.equal(canCreateInOrganization('admin', { repository_creation: 'admins' }), true);
assert.equal(canCreateInOrganization('member', { repository_creation: 'admins' }), false);
assert.equal(canCreateInOrganization('member', { repository_creation: 'members' }), true);
assert.equal(canCreateInOrganization('member', undefined), false);
// What a new repository will be follows the effective policy the server applies.
assert.equal(newRepositoryVisibility(undefined), 'private');
assert.equal(newRepositoryVisibility({ default_repository_visibility: 'public', allow_public_repositories: true }), 'public');
assert.equal(newRepositoryVisibility({ default_repository_visibility: 'private', allow_public_repositories: true }), 'private');
assert.equal(newRepositoryVisibility({ default_repository_visibility: 'private', allow_public_repositories: false }), 'privateOnly');

// An invitation names another account only when it plainly does.
const me = { id: 'u1', email: 'Alice@Example.com', username: 'alice' };
assert.equal(invitedSomeoneElse({ email: 'alice@example.com' }, me), false);
assert.equal(invitedSomeoneElse({ email: '@alice' }, me), false);
assert.equal(invitedSomeoneElse({ email: 'bob@example.com' }, me), true);
assert.equal(invitedSomeoneElse({ email: 'bob@example.com', recipient_id: 'u1' }, me), false);
assert.equal(invitedSomeoneElse({ email: 'alice@example.com', recipient_id: 'u2' }, me), true);
assert.equal(invitedSomeoneElse({ email: '' }, me), false);
