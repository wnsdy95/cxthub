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
/** The GitHub account a person verified with the App; `team_access_at` is when they agreed to what its teams may give. */
export interface GitHubIdentity { external_id: number; login: string; team_access_at?: string }
export interface GitHubGivenTeam { organization_id: string; organization_name: string; team_id: string; team_name: string }
export interface GitHubOverview { enabled: boolean; identity: GitHubIdentity | null; /** The teams the person is in only through that account; a server from before unlinking sends none. */ identity_teams?: GitHubGivenTeam[]; owners: GitHubOwner[] }
export interface GitHubEdit { generation: number; action: 'refresh' | 'disconnect' | 'bind' | 'unbind' | 'map-team' | 'unmap-team'; binding?: GitHubBinding; mapping?: GitHubTeamMapping }
/** Why a connection did not complete, as the server sends the browser back with it (`reason=`). */
const failureKeys = {
 state: 'github.failedState', cancelled: 'github.failedCancelled', code_refused: 'github.failedCode',
 app_auth: 'github.failedAppAuth', github_unavailable: 'github.failedUnavailable', installation: 'github.failedInstallation',
 permission: 'github.failedPermission', changed: 'github.failedChanged', account_taken: 'github.failedTaken', another_account: 'github.failedAnother', other: 'github.callbackFailed',
} as const;
/**
 * The message key of the result the connections page was sent back with, or null when there is none. `installed`
 * says whether any owner has an installation of the App yet: right after the person verified their GitHub account
 * there is none, and nothing can be chosen until the App is installed, so the message says that is the next step.
 */
export function githubResultKey(result: string | null, reason: string | null, installed = true) {
 if (!result) return null;
 if (result === 'connected') return installed ? 'github.callbackSuccess' as const : 'github.callbackInstallNext' as const;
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
/** Whether any owner on the connections page has an installation of the GitHub App. */
export function githubInstalled(overview: Pick<GitHubOverview, 'owners'>) {
 return overview.owners.some(o => o.connection !== null);
}
/**
 * How often the connections page reads again: every 5 seconds for 2 minutes after a link to GitHub was clicked, or
 * after this page was seen again since.
 */
export const updatedPollMs = 5_000, updatedPollFor = 120_000;
export function connectionsPollInterval(updatedAt: number | null, now: number, due: boolean) {
 if (updatedAt !== null && now - updatedAt < updatedPollFor) return updatedPollMs;
 return due ? 30_000 : false;
}
/**
 * Reads the connections again when the page is seen again: when its tab is shown, or its window takes the focus. A
 * tab opened in the background, or a window side by side, never hides the page, so a window's focus counts too. The
 * returned `openedGitHub` is called when a link to GitHub is clicked: it starts the 5-second reads at once, and they
 * start again when the page is next seen. The returned function removes the listeners.
 */
export function watchConnectionsPage(on: { doc: Pick<Document, 'visibilityState' | 'addEventListener' | 'removeEventListener'>; win: Pick<Window, 'addEventListener' | 'removeEventListener'> },
 refetch: () => unknown, startPolling: (at: number) => void, now: () => number = Date.now) {
 let opened = false;
 const seen = () => {
  if (on.doc.visibilityState !== 'visible') return;
  if (opened) { opened = false; startPolling(now()); }
  void refetch();
 };
 on.doc.addEventListener('visibilitychange', seen);
 on.win.addEventListener('focus', seen);
 return {
  openedGitHub: () => { opened = true; startPolling(now()); },
  stop: () => { on.doc.removeEventListener('visibilitychange', seen); on.win.removeEventListener('focus', seen); },
 };
}
