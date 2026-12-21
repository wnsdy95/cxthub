import { useEffect, useRef, useState } from 'react';
import { GitHubRepositoryPicker } from './GitHubRepositoryPicker';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { connectionsPollInterval, githubInstalled, githubResultKey, watchConnectionsPage, installationSettingsURL, repositoriesToAdd, suggestedPairings, type GitHubOwner, type GitHubEdit } from '../github';
import { navigate } from '../route';
import { useT } from '../i18n';
import { Logo } from './Logo';
import { HeaderActions } from './HeaderActions';
import { useMe } from '../hooks';
import { AppLink } from './AppLink';
import { copiedSetup, errorCategory, track, type ErrorCategory } from '../telemetry/events';
import { ErrorText, LoadingNote, useDateFormat } from './SpaceParts';
import { CopyCommand } from './CopyCommand';
import { useGitHubConnection } from '../hooks';
import type { Repo, Repository } from '../types';
import { sanitizeRemoteUrl } from '../urls';

function statusKey(status: string) {
 const keys = { connected: 'github.connected', pending: 'github.pending', retrying: 'github.retrying', access_removed: 'github.accessRemoved', disconnected: 'github.disconnected', team_access_required: 'github.teamAccessRequired', not_connected: 'github.notConnected' } as const;
 return keys[status as keyof typeof keys] ?? 'github.pending';
}
/** The address of the connections page, for one creator or with the repository whose steps it shows. */
export function githubConnectionsPath(options: { namespace?: string; repository?: string } = {}) {
 const params = new URLSearchParams();
 if (options.namespace) params.set('namespace', options.namespace);
 if (options.repository) params.set('repository', options.repository);
 const query = params.toString();
 return '/connect/github' + (query ? '?' + query : '');
}
/**
 * The order in which a new repository is paired with GitHub. `repository` is "owner/slug" when it is known, so the
 * first cxt setup can be copied with its address.
 */
export function GitHubPairingSteps({ repository }: { repository?: string | null }) {
 const t = useT();
 const address = repository ? `${location.origin}/${repository}` : '<address>';
 return <div className="github-steps"><h3>{t('github.stepsTitle')}</h3>
  {repository && <p className="hint">{t('github.stepsJustCreated', { name: repository })}</p>}
  <ol>
   <li>{t('github.stepClone')}</li>
   <li>{t('github.stepSetup')} <CopyCommand text={`cxt setup ${address}`} onCopy={copiedSetup('github_setup')} /></li>
   <li>{t('github.stepPair')}</li>
   <li>{t('github.stepAgain')} <CopyCommand text="cxt setup" onCopy={copiedSetup('github_setup_again')} /></li>
   <li>{t('github.stepPublic')}</li>
  </ol>
 </div>;
}
export function GitHubConnectionsLink({ namespace }: { namespace?: string }) {
 const t = useT();
 return <button type="button" className="ghost" onClick={() => navigate(githubConnectionsPath({ namespace }))}>{t('github.title')}</button>;
}
/** The category of a failed GitHub callback, by the reason the server gave (github.ts names them). */
export function githubFailureCategory(result: string, reason: string | null): ErrorCategory {
 if (result === 'cancelled' || reason === 'cancelled') return 'cancelled';
 if (reason === 'code_refused' || reason === 'app_auth' || reason === 'installation' || reason === 'permission') return 'refused';
 if (reason === 'github_unavailable') return 'server';
 if (reason === 'state' || reason === 'changed') return 'client';
 return 'unknown';
}
export function GitHubConnectionsPage() {
 const t = useT();
 const me = useMe().data;
 const params = new URLSearchParams(location.search), selected = params.get('namespace'), result = params.get('result'), resultKey = githubResultKey(result, params.get('reason'));
 // The installation's settings on GitHub open in a new tab. A click on a link to them starts reading the connections
 // every 5 seconds for 2 minutes: the repositories added there arrive with a webhook and a worker pass (about 20
 // seconds). A tab opened in the background, or a window side by side, never hides this page, so the polling does not
 // wait for it to be seen again. When this tab is seen again, or its window takes the focus, the page reads at once,
 // and, if GitHub was opened from here, starts the 2 minutes again. Then every 30 seconds while one is due.
 const [returnedAt, setReturnedAt] = useState<number | null>(null);
 const query = useQuery({ queryKey: ['github-connections'], queryFn: api.githubOverview,
  refetchInterval: q => connectionsPollInterval(returnedAt, Date.now(), Boolean(q.state.data?.owners.some(o => o.connection?.enabled && (o.connection.status === 'pending' || Date.parse(o.connection.next_sync) <= Date.now() + 30_000)))) });
 const { refetch } = query;
 const watch = useRef<ReturnType<typeof watchConnectionsPage> | null>(null);
 useEffect(() => {
  const watching = watchConnectionsPage({ doc: document, win: window }, refetch, setReturnedAt);
  watch.current = watching;
  return () => { watching.stop(); if (watch.current === watching) watch.current = null; };
 }, [refetch]);
 const onOpenGitHub = () => watch.current?.openedGitHub();
 const identity = useMutation({ mutationFn: () => api.githubStart(), onSuccess: v => { track('github_connect_started', { surface: 'identity' }); location.assign(v.url); } });
 // GitHub sends the browser back here with the result of a connection: counted once per return.
 const counted = useRef(false);
 useEffect(() => {
  if (counted.current || !result || !resultKey) return;
  counted.current = true;
  if (result === 'updated') return; // A change of the installation's repositories is not a connection.
  if (result === 'connected') track('github_connected', { result: 'success' });
  else if (result === 'approval-required') track('github_connected', { result: 'pending' });
  else track('github_connected', { result: 'failure', error_category: githubFailureCategory(result, params.get('reason')) });
 }, [result, resultKey, params]);
 // The repository whose steps are shown: "owner/slug", as Settings and a new repository send it here.
 const repository = /^[^/\s]+\/[^/\s]+$/.test(params.get('repository') ?? '') ? params.get('repository') : null;
 const personal = query.data?.owners.find(o => o.namespace.kind === 'user') ?? null;
 // A CXTHub repository is paired in at most one connection: what any connection pairs is not offered again.
 const paired = new Set(query.data?.owners.flatMap(o => o.connection?.bindings.map(b => b.context_repo_id) ?? []) ?? []);
 // Right after the GitHub account is verified there may be no installation yet, and nothing to choose: whether the
 // next step is to install the App is told once the connections are read.
 const shownResult = result === 'connected' && !query.error ? (query.data ? githubResultKey(result, null, githubInstalled(query.data)) : null) : resultKey;
 return <div className="page github-connections"><header className="topbar"><AppLink className="linkish-logo" aria-label={t('common.home')} href={me ? `/${encodeURIComponent(me.username)}` : '/'}><span className="brand sm"><Logo /></span></AppLink><div className="who">{me && <HeaderActions user={me} />}</div></header>
  <main className="github-connections-body"><h1>{t('github.title')}</h1><p className="hint">{t('github.intro')}</p>
   {shownResult && <p role="status" className={result === 'failed' ? 'err' : 'hint'}>{t(shownResult)}</p>}
   {query.isPending && <LoadingNote />}
   <ErrorText error={query.error} />
   {query.data && !query.data.enabled && <p role="status">{t('github.notConfigured')}</p>}
   {query.data?.enabled && <section className="github-identity"><h2>{t('github.identity')}</h2><p className="hint">{t('github.identityHint')}</p>
    {query.data.identity ? <strong>@{query.data.identity.login}</strong> : <button type="button" disabled={identity.isPending} onClick={() => identity.mutate()}>{t('github.verifyIdentity')}</button>}
    <ErrorText error={identity.error} />
   </section>}
   {query.data?.owners.filter(o => !selected || o.namespace.id === selected).map(owner => <OwnerConnection key={owner.namespace.id} owner={owner} personal={personal} repository={repository} me={me?.username} paired={paired} onOpenGitHub={onOpenGitHub} />)}
   {selected && <button className="ghost" onClick={() => navigate('/connect/github')}>{t('github.allOwners')}</button>}
  </main>
 </div>;
}
/**
 * The page GitHub sends a tab to after the App's installation settings were saved there ("Redirect on update"). That
 * tab was opened from the connections page, which reads the new repositories itself once it is seen again, so this
 * one only says it can be closed. Someone who changed the App from GitHub's own settings opens the connections page
 * from here; signed out, they sign in first.
 */
export function GitHubSettingsSaved() {
 const t = useT();
 return <div className="page github-connections"><header className="topbar"><span className="brand sm"><Logo /></span></header>
  <main className="github-connections-body github-saved"><h1>{t('github.savedTitle')}</h1>
   <p role="status">{t('github.savedClose')}</p>
   <p className="hint">{t('github.savedElsewhere')}</p>
   <button type="button" className="ghost" onClick={() => navigate('/connect/github')}>{t('github.openConnections')}</button>
  </main>
 </div>;
}
// A repository is offered by where it is: it can lie in another owner space
// than the installation it is connected through.
function repositoryPath(repository?: { slug: string; owner_username?: string }) {
 return repository && (repository.owner_username ? repository.owner_username + '/' + repository.slug : repository.slug);
}
function OwnerConnection({ owner, personal, repository, me, paired, onOpenGitHub }: { owner: GitHubOwner; personal: GitHubOwner | null; repository: string | null; me?: string; paired: Set<string>; onOpenGitHub: () => void }) {
 const t = useT(), qc = useQueryClient(), c = owner.connection; const { dateTime } = useDateFormat();
 const [external, setExternal] = useState(''), [local, setLocal] = useState('');
 const [team, setTeam] = useState(''), [remoteTeam, setRemoteTeam] = useState(''), [sync, setSync] = useState(false);
 const refresh = () => qc.invalidateQueries({ queryKey: ['github-connections'] });
 const edit = useMutation({ mutationFn: (patch: Omit<GitHubEdit, 'generation'>) => api.githubEdit(owner.namespace.id, { ...patch, generation: c?.generation ?? 0 }), onSuccess: refresh, onError: refresh });
 const connect = useMutation({ mutationFn: () => api.githubStart(owner.namespace.id, c?.installation.id ?? 0), onSuccess: v => { track('github_connect_started', { surface: 'owner' }); location.assign(v.url); } });
 const busy = edit.isPending || connect.isPending;
 const repo = owner.context_repos.find(r => r.id === local);
 const available = c?.enabled && (c.status === 'connected' || c.status === 'team_access_required');
 // The GitHub repositories still to pair. An installation on selected repositories only reaches none that was
 // created, or left out, after it was set up: GitHub's settings of the installation add it.
 const remaining = c ? c.repositories.filter(r => !c.bindings.some(b => b.external_id === r.id)) : [];
 const installationSettings = c && installationSettingsURL(c.installation);
 // Repositories with a GitHub remote in the installation's account that it does not reach yet, and the pairings now
 // possible by Git remote: each is offered, none is made without a click.
 const toAdd = c ? repositoriesToAdd(c, owner.context_repos, paired) : [];
 const suggestions = c ? suggestedPairings(remaining, owner.context_repos, paired) : [];
 const pair = (binding: { repository_id: string; context_repo_id: string; external_id: number }) => edit.mutate({ action: 'bind', binding }, { onSuccess: () => track('github_repository_paired', { result: 'success', action: 'paired' }), onError: (error) => track('github_repository_paired', { result: 'failure', action: 'paired', error_category: errorCategory(error) }) });
 const chooseRemote = (value: string) => {
  setExternal(value);
  // The CXTHub repository with the same Git remote is chosen with it, when there is exactly one.
  const remote = remaining.find(r => String(r.id) === value);
  const match = remote && suggestedPairings([remote], owner.context_repos.filter(r => !c?.bindings.some(b => b.context_repo_id === r.id)), paired)[0];
  if (match && !local) setLocal(match.repo.id);
 };
 // An organization is paired through each person's own connection: one without an installation of its own is not
 // something to fix, so its row points to the person's connection instead of asking to install the App again.
 const organizationWithout = owner.namespace.kind === 'organization' && !c?.enabled;
 const personalConnected = Boolean(personal?.connection?.enabled);
 return <section className="github-owner" aria-label={owner.namespace.slug}>
  <div className="github-owner-heading"><h2>/{owner.namespace.slug}</h2><span className="ref-badge">{organizationWithout ? t('github.orgNotInstalled') : t(statusKey(c?.status ?? 'not_connected'))}</span></div>
  {organizationWithout && <p className="hint">{t('github.orgPersonalHint', { org: owner.namespace.slug })}</p>}
  {c && <p className="hint">GitHub: {c.installation.login}{c.checked_at && !c.checked_at.startsWith('0001') && <> · {t('github.checked')} {dateTime(c.checked_at)}</>}</p>}
  <div className="github-actions">
   {organizationWithout && personal && personalConnected && <button type="button" onClick={() => navigate(githubConnectionsPath({ namespace: personal.namespace.id, repository: repository ?? undefined }))}>{t('github.orgPersonalLink', { me: me ?? personal.namespace.slug })}</button>}
   {(!c?.enabled || c.status === 'access_removed') && <button type="button" className={organizationWithout && personalConnected ? 'ghost' : undefined} disabled={busy} onClick={() => connect.mutate()}>{organizationWithout ? t('github.connectOrganization') : t('github.connect')}</button>}
   {c?.enabled && <><button type="button" className="ghost" disabled={busy} onClick={() => edit.mutate({ action: 'refresh' })}>{t('github.refresh')}</button><button type="button" className="ghost" disabled={busy} onClick={() => { if (confirm(t('github.disconnectConfirm'))) edit.mutate({ action: 'disconnect' }); }}>{t('github.disconnect')}</button></>}
  </div>
  {(!c?.enabled || c.status === 'access_removed') && <p className="hint github-install-choice">{t('github.installChoiceHint')}</p>}
  <ErrorText error={connect.error || edit.error} />
  {c?.enabled && <>
   <h3>{t('github.repositories')}</h3><p className="hint">{t('github.repositoriesHint')}</p>
   <ul className="github-binding-list">{c.bindings.map(b => <li key={b.context_repo_id}><span>{c.repositories.find(r => r.id === b.external_id)?.full_name ?? `GitHub #${b.external_id}`} → {repositoryPath(owner.repositories.find(r => r.id === b.repository_id)) ?? b.repository_id}</span><button type="button" className="ghost mini" disabled={busy} onClick={() => { if (confirm(t('github.unbindConfirm'))) edit.mutate({ action: 'unbind', binding: b }, { onSuccess: () => track('github_repository_paired', { result: 'success', action: 'unpaired' }), onError: (error) => track('github_repository_paired', { result: 'failure', action: 'unpaired', error_category: errorCategory(error) }) }); }}>{t('github.unlink')}</button></li>)}</ul>
   {available && <div className="github-controls">
    <GitHubRepositoryPicker label={t('github.remoteRepository')} value={external} placeholder={t('github.choose')} empty={t('github.pickerEmpty')}
     options={remaining.map(r => ({ value: String(r.id), label: r.full_name }))} onChange={chooseRemote}
     add={installationSettings ? { label: t('github.addRepository'), href: installationSettings, onOpen: onOpenGitHub } : null} />
    <label>{t('github.localRepository')}<select value={local} onChange={e => setLocal(e.target.value)}><option value="">{t('github.choose')}</option>{owner.context_repos.filter(r => !c.bindings.some(b => b.context_repo_id === r.id)).map(r => <option key={r.id} value={r.id}>{repositoryPath(owner.repositories.find(local => local.id === r.repository_id))} · {r.git_remote_url}</option>)}</select></label>
    <button type="button" disabled={busy || !external || !repo?.repository_id} onClick={() => repo?.repository_id && pair({ repository_id: repo.repository_id, context_repo_id: repo.id, external_id: Number(external) })}>{t('github.bind')}</button>
   </div>}
   {available && suggestions.length > 0 && <div className="github-suggestions"><h4>{t('github.suggestedTitle')}</h4><p className="hint">{t('github.suggestedHint')}</p>
    <ul className="github-binding-list">{suggestions.map(({ remote, repo: local }) => <li key={remote.id}><span>{remote.full_name} → {repositoryPath(owner.repositories.find(r => r.id === local.repository_id)) ?? sanitizeRemoteUrl(local.git_remote_url)}</span><button type="button" className="mini" aria-label={t('github.pairOne', { github: remote.full_name })} disabled={busy || !local.repository_id} onClick={() => pair({ repository_id: local.repository_id, context_repo_id: local.id, external_id: remote.id })}>{t('github.pair')}</button></li>)}</ul>
   </div>}
   {available && toAdd.length > 0 && installationSettings && <div className="github-to-add"><h4>{t('github.toAddTitle')}</h4><p className="hint">{t('github.toAddHint', { account: c.installation.login })}</p>
    <ul className="github-binding-list">{toAdd.map(r => <li key={r.id}><span>{repositoryPath(owner.repositories.find(local => local.id === r.repository_id)) ?? r.id} · {sanitizeRemoteUrl(r.git_remote_url) || r.git_remote_url}</span></li>)}</ul>
    <a className="button-link" href={installationSettings} target="_blank" rel="noreferrer" onClick={onOpenGitHub}>{t('github.addOnGitHub')}</a>
   </div>}
   {available && installationSettings && <p className="github-missing"><a href={installationSettings} target="_blank" rel="noreferrer" onClick={onOpenGitHub}>{t('github.missingRepository')}</a></p>}
   {c.enabled && c.status === 'pending' && <p className="hint" role="status">{t('github.pendingLists')}</p>}
   {available && remaining.length === 0 && <p className="hint github-no-remote">{t('github.noRemoteRepositories')} {installationSettings && <a href={installationSettings} target="_blank" rel="noreferrer" onClick={onOpenGitHub}>{t('github.installationSettings')}</a>}</p>}
   {available && !owner.context_repos.some(r => !c.bindings.some(b => b.context_repo_id === r.id)) && <><p className="hint">{t('github.noLocalRepositories')}</p><GitHubPairingSteps repository={repository} /></>}
   {owner.namespace.kind === 'organization' && <>
    <h3>{t('github.teams')}</h3><p className="hint">{t('github.teamsHint')}</p>
    {c.unresolved_members > 0 && <p className="hint">{t('github.unresolved', { count: c.unresolved_members })}</p>}
    <ul className="github-binding-list">{c.mappings.map(m => <li key={m.team_id}><span>{c.teams.find(team => team.id === m.external_id)?.name ?? `GitHub #${m.external_id}`} → {owner.teams.find(team => team.id === m.team_id)?.name} · {t(m.sync_members ? 'github.syncOn' : 'github.syncOff')}</span><button type="button" className="ghost mini" disabled={busy} onClick={() => edit.mutate({ action: 'unmap-team', mapping: m })}>{t('github.unlink')}</button></li>)}</ul>
    {available && <div className="github-controls">
     <label>{t('github.remoteTeam')}<select value={remoteTeam} onChange={e => setRemoteTeam(e.target.value)}><option value="">{t('github.choose')}</option>{c.teams.map(team => <option key={team.id} value={team.id}>{team.name}</option>)}</select></label>
     <label>{t('github.localTeam')}<select value={team} onChange={e => setTeam(e.target.value)}><option value="">{t('github.choose')}</option>{owner.teams.map(team => <option key={team.id} value={team.id}>{team.name}</option>)}</select></label>
     <label className="github-sync-choice"><input type="checkbox" checked={sync} onChange={e => setSync(e.target.checked)} />{t('github.syncMembers')}</label>
     <button type="button" disabled={busy || !team || !remoteTeam} onClick={() => edit.mutate({ action: 'map-team', mapping: { team_id: team, external_id: Number(remoteTeam), sync_members: sync } })}>{t('github.bind')}</button>
    </div>}
   </>}
  </>}
 </section>;
}
export function EnterpriseGitHubConnections({ id }: { id: string }) {
 const t = useT();
 const q = useQuery({ queryKey: ['enterprise-github', id], queryFn: () => api.githubEnterprise(id), retry: false });
 return <details className="github-enterprise"><summary>{t('github.title')}</summary><p className="hint">{t('github.enterpriseHint')}</p>
  <ErrorText error={q.error} />
  {q.data?.map(o => <div className="github-owner-heading" key={o.organization_id}><span>/{o.slug} · {t(statusKey(o.status))}</span>{o.can_manage && <GitHubConnectionsLink namespace={o.namespace_id} />}</div>)}
 </details>;
}

/**
 * The GitHub section of a repository's Settings: for each clone connected with cxt setup, the GitHub repository it is
 * paired with and through whose connection, or the steps to pair it.
 */
export function RepositoryGitHub({ repository, repos }: { repository: Repository; repos: Repo[] }) {
 const t = useT();
 const address = repository.owner_username && repository.slug ? `${repository.owner_username}/${repository.slug}` : null;
 return <div className="settings-upload repository-github">
  <span className="label">{t('github.settingsTitle')}</span>
  <p className="hint">{t('github.settingsHint')}</p>
  {repos.length === 0
   ? <><p className="hint">{t('github.settingsNoClone')}</p><GitHubPairingSteps repository={address} /><GitHubPageLink repository={address} /></>
   : repos.map(r => <RepositoryGitHubRow key={r.id} repo={r} label={repos.length > 1 ? sanitizeRemoteUrl(r.git_remote_url) || sanitizeRemoteUrl(r.remote_url) || r.id : null} address={address} />)}
 </div>;
}
function GitHubPageLink({ repository }: { repository: string | null }) {
 const t = useT();
 return <p><button type="button" className="ghost mini" onClick={() => navigate(githubConnectionsPath({ repository: repository ?? undefined }))}>{t('github.openConnections')}</button></p>;
}
function RepositoryGitHubRow({ repo, label, address }: { repo: Repo; label: string | null; address: string | null }) {
 const t = useT();
 const q = useGitHubConnection(repo.id);
 return <div className="repository-github-row">
  {label && <code>{label}</code>}
  {q.isPending && <LoadingNote />}
  <ErrorText error={q.error} />
  {q.data?.state === 'not_configured' && <p className="hint">{t('github.settingsNotConfigured')}</p>}
  {q.data?.state === 'connected' && <p className="ok-msg">
   {q.data.github_repository ? t('github.settingsPaired', { github: q.data.github_repository }) : t('github.settingsPairedUnnamed')}
   {q.data.connected_through && <> · {t('github.settingsPairedThrough', { who: q.data.connected_through })}</>}
  </p>}
  {q.data?.state === 'not_connected' && <><p className="hint">{t('github.settingsNotPaired')}</p><GitHubPairingSteps repository={address} /><GitHubPageLink repository={address} /></>}
 </div>;
}
