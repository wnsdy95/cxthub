import type { Repo, Repository, Team } from './types';
interface GitHubRepository { id: number; account_id: number; full_name: string; private: boolean }
interface GitHubBinding { repository_id: string; context_repo_id: string; external_id: number }
interface GitHubTeamMapping { team_id: string; external_id: number; sync_members: boolean }
interface GitHubConnection {
 namespace_id: string; generation: number; enabled: boolean; status: string; checked_at: string; next_sync: string;
 installation: { id: number; account_id: number; login: string; kind: string; suspended: boolean };
 repositories: GitHubRepository[]; bindings: GitHubBinding[]; teams: { id: number; slug: string; name: string }[];
 mappings: GitHubTeamMapping[]; unresolved_members: number;
}
export interface GitHubOwner { namespace: { id: string; slug: string; kind: 'user' | 'organization' }; connection: GitHubConnection | null; repositories: Repository[]; context_repos: (Repo & { repository_id: string })[]; teams: Team[] }
export interface GitHubOverview { enabled: boolean; identity: { external_id: number; login: string } | null; owners: GitHubOwner[] }
export interface GitHubEdit { generation: number; action: 'refresh' | 'disconnect' | 'bind' | 'unbind' | 'map-team' | 'unmap-team'; binding?: GitHubBinding; mapping?: GitHubTeamMapping }
/** Why a connection did not complete, as the server sends the browser back with it (`reason=`). */
const failureKeys = {
 state: 'github.failedState', cancelled: 'github.failedCancelled', code_refused: 'github.failedCode',
 app_auth: 'github.failedAppAuth', github_unavailable: 'github.failedUnavailable', installation: 'github.failedInstallation',
 permission: 'github.failedPermission', changed: 'github.failedChanged', other: 'github.callbackFailed',
} as const;
/** The message key of the result the connections page was sent back with, or null when there is none. */
export function githubResultKey(result: string | null, reason: string | null) {
 if (!result) return null;
 if (result === 'connected') return 'github.callbackSuccess' as const;
 if (result === 'approval-required') return 'github.approvalRequired' as const;
 if (result === 'cancelled') return failureKeys.cancelled;
 return failureKeys[reason as keyof typeof failureKeys] ?? 'github.callbackFailed';
}
export interface EnterpriseGitHubConnection { organization_id: string; namespace_id: string; slug: string; status: string; checked_at: string; can_manage: boolean }
/**
 * The page on GitHub where an installation of the GitHub App chooses the repositories it reaches ("Only select
 * repositories" → add one). GitHub keeps it under the account the App is installed on: the person's settings for a
 * personal account, the organization's settings for an organization. An installation whose kind is not known is sent
 * to the person's list of installations, from which either is opened.
 */
export function installationSettingsURL(installation: { id: number; login: string; kind: string }) {
 const id = encodeURIComponent(String(installation.id));
 if (installation.kind === 'Organization' && installation.login) return `https://github.com/organizations/${encodeURIComponent(installation.login)}/settings/installations/${id}`;
 if (installation.kind === 'User') return `https://github.com/settings/installations/${id}`;
 return 'https://github.com/settings/installations';
}
