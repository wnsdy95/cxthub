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
 if (result === 'updated') return 'github.updated' as const;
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
/**
 * The "owner/name" of a Git remote on GitHub.com, lowercased, or null for any other remote. HTTPS, SSH and scp-style
 * remotes are read; credentials in the address are ignored.
 */
export function githubRemoteName(remote: string | null | undefined) {
 const value = (remote ?? '').trim();
 const match = /^(?:(?:https?|ssh|git):\/\/(?:[^@/]*@)?github\.com(?::\d+)?\/|(?:[^@/\s]+@)?github\.com:)([^/\s]+)\/([^/\s]+?)(?:\.git)?\/?$/i.exec(value);
 return match ? `${match[1]}/${match[2]}`.toLowerCase() : null;
}
interface ContextRepoLike { id: string; git_remote_url?: string | null }
/**
 * The CXTHub repositories whose GitHub remote lies in the installation's account but that the installation does not
 * reach yet: they appear once they are added in the installation's settings on GitHub. Repositories already paired
 * (in any connection) are left out, as are remotes in other accounts, which this installation cannot be given.
 */
export function repositoriesToAdd<T extends ContextRepoLike>(connection: { installation: { login: string }; repositories: { full_name: string }[] }, repos: T[], paired: Set<string>) {
 const account = connection.installation.login.toLowerCase();
 if (!account) return [];
 const reached = new Set(connection.repositories.map(r => r.full_name.toLowerCase()));
 return repos.filter(r => {
  const name = githubRemoteName(r.git_remote_url);
  return !paired.has(r.id) && name !== null && name.split('/')[0] === account && !reached.has(name);
 });
}
/**
 * The pairings to offer with one click: each GitHub repository of the installation not paired yet, with the one
 * unpaired CXTHub repository whose Git remote is that GitHub repository. Nothing is paired until the person confirms.
 */
export function suggestedPairings<R extends { id: number; full_name: string }, T extends ContextRepoLike>(remaining: R[], repos: T[], paired: Set<string>) {
 const out: { remote: R; repo: T }[] = [];
 for (const remote of remaining) {
  const matches = repos.filter(r => !paired.has(r.id) && githubRemoteName(r.git_remote_url) === remote.full_name.toLowerCase());
  if (matches.length === 1) out.push({ remote, repo: matches[0] });
 }
 return out;
}
/** How often the connections page reads again: every 5 seconds for 2 minutes after GitHub sent the person back. */
export const updatedPollMs = 5_000, updatedPollFor = 120_000;
export function connectionsPollInterval(updatedAt: number | null, now: number, due: boolean) {
 if (updatedAt !== null && now - updatedAt < updatedPollFor) return updatedPollMs;
 return due ? 30_000 : false;
}
