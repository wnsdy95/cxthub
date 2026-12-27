import { leave } from '../leaving';
import { useEffect, useRef, useState } from 'react';
import { GitHubRepositoryPicker } from './GitHubRepositoryPicker';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { connectionsPollInterval, githubInstalled, githubResultKey, watchConnectionsPage, installationSettingsURL, repositoriesToAdd, suggestedPairings, type GitHubOwner, type GitHubEdit, type GitHubOverview } from '../github';
import { navigate } from '../route';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { EntryCard } from './EntryCard';
import { Check, Field, Note, Section, Select } from './Form';
import { useAsk } from './Sheet';
import { useMe } from '../hooks';
import { copiedSetup, errorCategory, track, type ErrorCategory } from '../telemetry/events';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape } from './Shapes';
import { Line, Read } from './Skeleton';
import { CopyCommand } from './CopyCommand';
import { OutMark } from './OutMark';
import { useGitHubConnection } from '../hooks';
import type { Repo, Repository } from '../types';
import { sanitizeRemoteUrl } from '../urls';

function statusKey(status: string) {
 const keys = { connected: 'github.connected', pending: 'github.pending', retrying: 'github.retrying', access_removed: 'github.accessRemoved', disconnected: 'github.disconnected', team_access_required: 'github.teamAccessRequired', not_connected: 'github.notConnected' } as const;
 return keys[status as keyof typeof keys] ?? 'github.pending';
}
/** How a connection's state is colored: the word is always beside it. */
const STATUS_LEVEL: Record<string, string> = { connected: ' ds-b-ok', pending: ' ds-b-info', retrying: ' ds-b-warn', team_access_required: ' ds-b-warn', access_removed: ' ds-b-bad' };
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
 return <div className="ds-stack ds-stack-s ds-wide"><h3>{t('github.stepsTitle')}</h3>
  {repository && <p className="ds-small">{t('github.stepsJustCreated', { name: repository })}</p>}
  <ol className="ds-steps">
   <li><p>{t('github.stepClone')}</p></li>
   <li><div className="ds-stack ds-stack-s"><p>{t('github.stepSetup')}</p><CopyCommand text={`cxt setup ${address}`} onCopy={copiedSetup('github_setup')} /></div></li>
   <li><p>{t('github.stepPair')}</p></li>
   <li><div className="ds-stack ds-stack-s"><p>{t('github.stepAgain')}</p><CopyCommand text="cxt setup" onCopy={copiedSetup('github_setup_again')} /></div></li>
   <li><p>{t('github.stepPublic')}</p></li>
  </ol>
 </div>;
}
export function GitHubConnectionsLink({ namespace }: { namespace?: string }) {
 const t = useT();
 return <button type="button" className="ds-btn ds-btn-s" onClick={() => leave(() => navigate(githubConnectionsPath({ namespace })))}>{t('github.title')}</button>;
}
/** The category of a failed GitHub callback, by the reason the server gave (github.ts names them). */
export function githubFailureCategory(result: string, reason: string | null): ErrorCategory {
 if (result === 'cancelled' || reason === 'cancelled') return 'cancelled';
 if (reason === 'code_refused' || reason === 'app_auth' || reason === 'installation' || reason === 'permission' || reason === 'account_taken' || reason === 'another_account') return 'refused';
 if (reason === 'github_unavailable') return 'server';
 if (reason === 'state' || reason === 'changed') return 'client';
 return 'unknown';
}
export function GitHubConnections() {
 const t = useT();
 const me = useMe().data;
 const params = new URLSearchParams(location.search), selected = params.get('namespace'), result = params.get('result'), reason = params.get('reason'), resultKey = githubResultKey(result, reason);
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
 // GitHub sends the browser back here with the result of a connection: counted once per return.
 const counted = useRef(false);
 useEffect(() => {
  if (counted.current || !result || !resultKey) return;
  counted.current = true;
  if (result === 'updated') return; // A change of the installation's repositories is not a connection.
  if (result === 'connected') track('github_connected', { result: 'success' });
  else if (result === 'approval-required') track('github_connected', { result: 'pending' });
  else track('github_connected', { result: 'failure', error_category: githubFailureCategory(result, reason) });
 }, [result, resultKey, reason]);
 // The repository whose steps are shown: "owner/slug", as Settings and a new repository send it here.
 const repository = /^[^/\s]+\/[^/\s]+$/.test(params.get('repository') ?? '') ? params.get('repository') : null;
 const personal = query.data?.owners.find(o => o.namespace.kind === 'user') ?? null;
 // A CXTHub repository is paired in at most one connection: what any connection pairs is not offered again.
 const paired = new Set(query.data?.owners.flatMap(o => o.connection?.bindings.map(b => b.context_repo_id) ?? []) ?? []);
 // Right after the GitHub account is verified there may be no installation yet, and nothing to choose: whether the
 // next step is to install the App is told once the connections are read.
 const shownResult = result === 'connected' && !query.error ? (query.data ? githubResultKey(result, null, githubInstalled(query.data)) : null) : resultKey;
 // One message names the verified account, which the connections say; without it, only that connecting failed.
 const login = query.data?.identity?.login;
 const resultText = shownResult === 'github.failedAnother' ? (login ? t(shownResult, { login }) : query.isPending ? null : t('github.callbackFailed')) : shownResult && t(shownResult);
 return <main><header className="acct-head"><h1>{t('github.title')}</h1><p className="ds-soft ds-read">{t('github.intro')}</p></header>
   <div className="ds-stack ds-wide">
    {resultText && (result === 'failed' || result === 'cancelled'
     ? <Note level="bad" word={t('common.errorWord')} role="status"><p>{resultText}</p></Note>
     : <Note level={result === 'approval-required' ? 'warn' : 'info'} word={t('common.noteWord')} role="status"><p>{resultText}</p></Note>)}
    <ErrorText error={query.error} />
    {query.data && !query.data.enabled && <Note word={t('common.noteWord')} role="status"><p>{t('github.notConfigured')}</p></Note>}
   </div>
   {query.isPending && <><Section title={t('github.identity')} lead={t('github.identityHint')}><Read pending shape={<div className="ds-row"><p className="ds-name"><Line>@alex-park</Line></p><ButtonShape>{t('github.identityUnlink')}</ButtonShape></div>} /></Section>
    <Read pending className="" shape={<section className="ds-sec ds-sec-2">
     <header><h2 className="ds-any">{selected || !me ? <Line>/acme-labs</Line> : `/${me.username}`}</h2><p><span className="ds-b">{t('github.connected')}</span></p><p className="ds-meta ds-any"><Line>{`GitHub: acme-labs · ${t('github.checked')} Dec 22, 2026`}</Line></p></header>
     <div className="ds-row"><button type="button" className="ds-btn">{t('github.refresh')}</button><button type="button" className="ds-btn">{t('github.disconnect')}</button></div>
    </section>} /></>}
   {query.data?.enabled && <GitHubIdentitySection overview={query.data} />}
   {query.data?.owners.filter(o => !selected || o.namespace.id === selected).map(owner => <OwnerConnection key={owner.namespace.id} owner={owner} personal={personal} repository={repository} me={me?.username} paired={paired} onOpenGitHub={onOpenGitHub} />)}
   {selected && <p><button type="button" className="ds-btn" onClick={() => navigate('/connect/github')}>{t('github.allOwners')}</button></p>}
  </main>;
}
/**
 * The GitHub account a person verified with the App: what it is for, what its teams may give, and the way out. A
 * server from before unlinking sends no `identity_teams`; there the account is only verified, as before.
 */
function GitHubIdentitySection({ overview }: { overview: GitHubOverview }) {
 const t = useT(), qc = useQueryClient();
 const [ask, sheet] = useAsk();
 const done = useRef<HTMLParagraphElement>(null);
 const { identity, identity_teams: teams } = overview;
 const refresh = () => qc.invalidateQueries({ queryKey: ['github-connections'] });
 const verify = useMutation({ mutationFn: () => teams ? api.githubVerify() : api.githubStart(), onSuccess: v => { track('github_connect_started', { surface: 'identity' }); location.assign(v.url); } });
 const agree = useMutation({ mutationFn: api.githubAllowTeamAccess, onSuccess: refresh });
 const unlink = useMutation({ mutationFn: api.githubUnlink, onSuccess: refresh });
 // The button that was pressed is gone with what it did: the words that say so take the focus.
 const said = unlink.isSuccess && !identity ? t('github.identityUnlinked') : agree.isSuccess && identity?.team_access_at ? t('github.identityAgreed') : '';
 useEffect(() => { if (said) done.current?.focus(); }, [said]);
 const busy = verify.isPending || agree.isPending || unlink.isPending;
 const leaving = teams?.map(team => `${team.team_name} (${team.organization_name})`).join(', ');
 return <Section title={t('github.identity')} lead={t('github.identityHint')}>
  <div className="ds-stack">
   {said && <p ref={done} tabIndex={-1} className="ds-small ds-focus-quiet" role="status">{said}</p>}
   {identity && <div className="ds-row"><p className="ds-name">@{identity.login}</p>{teams && <button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => ask({
     text: `${t('github.identityUnlinkConfirm', { login: identity.login })} ${leaving ? t('github.identityUnlinkTeams', { teams: leaving }) : t('github.identityUnlinkNoTeams')} ${t('github.identityUnlinkKeeps')}`,
     action: t('github.identityUnlink'), keep: t('github.keepConnected'), run: () => unlink.mutate() })}>{t('github.identityUnlink')}<span className="ds-vh"> @{identity.login}</span></button>}</div>}
   {teams && !identity?.team_access_at && <p className="ds-read">{t(identity ? 'github.identityAgreeLater' : 'github.identityTeams')}</p>}
   {!identity && <button type="button" className="ds-btn" disabled={busy} onClick={() => verify.mutate()}>{t('github.verifyIdentity')}</button>}
   {teams && identity && !identity.team_access_at && <button type="button" className="ds-btn" disabled={busy} onClick={() => agree.mutate()}>{t('github.identityAgree')}</button>}
   <ErrorText error={verify.error ?? agree.error ?? unlink.error} />
  </div>
  {sheet}
 </Section>;
}
/**
 * The page GitHub sends a tab to after the App's installation settings were saved there ("Redirect on update"). That
 * tab was opened from the connections page, which reads the new repositories itself once it is seen again, so this
 * one only says it can be closed. Someone who changed the App from GitHub's own settings opens the connections page
 * from here; signed out, they sign in first.
 */
export function GitHubSettingsSaved() {
 const t = useT();
 return <EntryCard title={t('github.savedTitle')}>
  <p role="status">{t('github.savedClose')}</p>
  <p className="ds-small ds-soft">{t('github.savedElsewhere')}</p>
  <button type="button" className="ds-btn" onClick={() => navigate('/connect/github')}>{t('github.openConnections')}</button>
 </EntryCard>;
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
 const [ask, sheet] = useAsk();
 const pairedText = (github: string, own: string) => <span className="ds-mono ds-any">{github} <span aria-hidden="true">→</span><span className="ds-vh">{t('github.pairedWith')}</span> {own}</span>;
 const status = c?.status ?? 'not_connected';
 const missing = !c?.enabled || c.status === 'access_removed';
 return <section className="ds-sec ds-sec-2" aria-label={owner.namespace.slug}>
  <header><h2 className="ds-any">/{owner.namespace.slug}</h2>
   <p><span className={`ds-b${organizationWithout ? '' : STATUS_LEVEL[status] ?? ''}`}>{organizationWithout ? t('github.orgNotInstalled') : t(statusKey(status))}</span></p>
   {c && <p className="ds-meta ds-any">GitHub: {c.installation.login}{c.checked_at && !c.checked_at.startsWith('0001') && <> · {t('github.checked')} {dateTime(c.checked_at)}</>}</p>}
  </header>
  <div className="ds-stack ds-stack-l ds-wide">
  <div className="ds-stack">
  {organizationWithout && <p className="ds-read">{t('github.orgPersonalHint', { org: owner.namespace.slug })}</p>}
  <div className="ds-row">
   {organizationWithout && personal && personalConnected && <button type="button" className="ds-btn ds-btn-1" onClick={() => navigate(githubConnectionsPath({ namespace: personal.namespace.id, repository: repository ?? undefined }))}>{t('github.orgPersonalLink', { me: me ?? personal.namespace.slug })}</button>}
   {missing && <button type="button" className={`ds-btn${organizationWithout && personalConnected ? '' : ' ds-btn-1'}`} disabled={busy} onClick={() => connect.mutate()}>{organizationWithout ? t('github.connectOrganization') : t('github.connect')}</button>}
   {c?.enabled && <><button type="button" className="ds-btn" disabled={busy} onClick={() => edit.mutate({ action: 'refresh' })}>{t('github.refresh')}</button><button type="button" className="ds-btn" disabled={busy} onClick={() => ask({ text: t(owner.namespace.kind === 'organization' ? 'github.disconnectConfirm' : 'github.disconnectConfirmPersonal', { github: c.installation.login, own: owner.namespace.slug }), action: t('github.disconnect'), keep: t('github.keepConnected'), run: () => edit.mutate({ action: 'disconnect' }) })}>{t('github.disconnect')}<span className="ds-vh"> {owner.namespace.slug}</span></button></>}
  </div>
  {missing && <p className="ds-meta ds-read">{t('github.installChoiceHint')}</p>}
  </div>
  <ErrorText error={connect.error || edit.error} />
  {c?.enabled && c.status === 'pending' && <p className="ds-soft ds-read" role="status">{t('github.pendingLists')}</p>}
  {c?.enabled && <>
   <div className="ds-stack ds-wide">
   <h3>{t('github.repositories')}</h3><p className="ds-meta ds-read">{t('github.repositoriesHint')}</p>
   {c.bindings.length > 0 && <ul className="ds-rows">{c.bindings.map(b => { const github = c.repositories.find(r => r.id === b.external_id)?.full_name ?? `GitHub #${b.external_id}`, own = repositoryPath(owner.repositories.find(r => r.id === b.repository_id)) ?? b.repository_id; return <li key={b.context_repo_id}><p>{pairedText(github, own)}</p><div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => ask({ text: t('github.unbindConfirm', { github, own }), action: t('github.unlink'), keep: t('github.keepConnected'), run: () => edit.mutate({ action: 'unbind', binding: b }, { onSuccess: () => track('github_repository_paired', { result: 'success', action: 'unpaired' }), onError: (error) => track('github_repository_paired', { result: 'failure', action: 'unpaired', error_category: errorCategory(error) }) }) })}>{t('github.unlink')}<span className="ds-vh"> {github}</span></button></div></li>; })}</ul>}
   {available && <div className="ds-form">
    <GitHubRepositoryPicker label={t('github.remoteRepository')} value={external} placeholder={t('github.choose')} empty={t('github.pickerEmpty')}
     options={remaining.map(r => ({ value: String(r.id), label: r.full_name }))} onChange={chooseRemote}
     add={installationSettings ? { label: t('github.addRepository'), href: installationSettings, onOpen: onOpenGitHub } : null} />
    <Field label={t('github.localRepository')}>{control => <Select {...control} value={local} onChange={e => setLocal(e.target.value)}><option value="">{t('github.choose')}</option>{owner.context_repos.filter(r => !c.bindings.some(b => b.context_repo_id === r.id)).map(r => <option key={r.id} value={r.id}>{repositoryPath(owner.repositories.find(local => local.id === r.repository_id))} · {r.git_remote_url}</option>)}</Select>}</Field>
    <button type="button" className="ds-btn ds-btn-1" disabled={busy || !external || !repo?.repository_id} onClick={() => repo?.repository_id && pair({ repository_id: repo.repository_id, context_repo_id: repo.id, external_id: Number(external) })}>{t('github.bind')}</button>
   </div>}
   {available && installationSettings && remaining.length > 0 && <p className="ds-small"><a href={installationSettings} target="_blank" rel="noreferrer" onClick={onOpenGitHub}>{t('github.missingRepository')} <OutMark /></a></p>}
   {available && remaining.length === 0 && <p className="ds-small ds-read">{t('github.noRemoteRepositories')} {installationSettings && <a href={installationSettings} target="_blank" rel="noreferrer" onClick={onOpenGitHub}>{t('github.installationSettings')} <OutMark /></a>}</p>}
   </div>
   {available && suggestions.length > 0 && <div className="ds-stack ds-stack-s ds-wide"><h3>{t('github.suggestedTitle')}</h3><p className="ds-meta ds-read">{t('github.suggestedHint')}</p>
    <ul className="ds-rows">{suggestions.map(({ remote, repo: local }) => <li key={remote.id}><p>{pairedText(remote.full_name, repositoryPath(owner.repositories.find(r => r.id === local.repository_id)) ?? sanitizeRemoteUrl(local.git_remote_url))}</p><div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" aria-label={t('github.pairOne', { github: remote.full_name })} disabled={busy || !local.repository_id} onClick={() => pair({ repository_id: local.repository_id, context_repo_id: local.id, external_id: remote.id })}>{t('github.pair')}</button></div></li>)}</ul>
   </div>}
   {available && toAdd.length > 0 && installationSettings && <div className="ds-box ds-box-dash"><h3>{t('github.toAddTitle')}</h3><p className="ds-small ds-read">{t('github.toAddHint', { account: c.installation.login })}</p>
    <ul className="ds-stack ds-stack-s">{toAdd.map(r => <li key={r.id} className="ds-mono ds-any">{repositoryPath(owner.repositories.find(local => local.id === r.repository_id)) ?? r.id} · {sanitizeRemoteUrl(r.git_remote_url) || r.git_remote_url}</li>)}</ul>
    <a className="ds-btn" href={installationSettings} target="_blank" rel="noreferrer" onClick={onOpenGitHub}>{t('github.addOnGitHub')} <OutMark /></a>
   </div>}
   {available && !owner.context_repos.some(r => !c.bindings.some(b => b.context_repo_id === r.id)) && <div className="ds-stack ds-wide"><p className="ds-small ds-read">{t('github.noLocalRepositories')}</p><GitHubPairingSteps repository={repository} /></div>}
   {owner.namespace.kind === 'organization' && <div className="ds-stack ds-wide">
    <h3>{t('github.teams')}</h3><p className="ds-meta ds-read">{t('github.teamsHint')}</p>
    {c.unresolved_members > 0 && <p className="ds-small ds-read">{t('github.unresolved', { count: c.unresolved_members })}</p>}
    {c.mappings.length > 0 && <ul className="ds-rows">{c.mappings.map(m => { const github = c.teams.find(team => team.id === m.external_id)?.name ?? `GitHub #${m.external_id}`, own = owner.teams.find(team => team.id === m.team_id)?.name ?? m.team_id; return <li key={m.team_id}><div><p>{pairedText(github, own)}</p><p className="ds-meta">{t(m.sync_members ? 'github.syncOn' : 'github.syncOff')}</p></div><div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => ask({ text: t(m.sync_members ? 'github.unmapSyncedConfirm' : 'github.unmapConfirm', { github, own }), action: t('github.unlink'), keep: t('github.keepConnected'), run: () => edit.mutate({ action: 'unmap-team', mapping: m }) })}>{t('github.unlink')}<span className="ds-vh"> {github}</span></button></div></li>; })}</ul>}
    {available && <div className="ds-form">
     <Field label={t('github.remoteTeam')}>{control => <Select {...control} value={remoteTeam} onChange={e => setRemoteTeam(e.target.value)}><option value="">{t('github.choose')}</option>{c.teams.map(team => <option key={team.id} value={team.id}>{team.name}</option>)}</Select>}</Field>
     <Field label={t('github.localTeam')}>{control => <Select {...control} value={team} onChange={e => setTeam(e.target.value)}><option value="">{t('github.choose')}</option>{owner.teams.map(team => <option key={team.id} value={team.id}>{team.name}</option>)}</Select>}</Field>
     <Check label={t('github.syncMembers')} checked={sync} onChange={e => setSync(e.target.checked)} />
     <button type="button" className="ds-btn" disabled={busy || !team || !remoteTeam} onClick={() => edit.mutate({ action: 'map-team', mapping: { team_id: team, external_id: Number(remoteTeam), sync_members: sync } })}>{t('github.bind')}</button>
    </div>}
   </div>}
  </>}
  </div>{sheet}
 </section>;
}
export function EnterpriseGitHubConnections({ id }: { id: string }) {
 const t = useT();
 const q = useQuery({ queryKey: ['enterprise-github', id], queryFn: () => api.githubEnterprise(id), retry: false });
 return <details className="ds-stack-details"><summary>{t('github.title')}</summary><p className="ds-meta ds-read">{t('github.enterpriseHint')}</p>
  <ErrorText error={q.error} />
  {Boolean(q.data?.length) && <ul className="ds-rows">{q.data!.map(o => <li key={o.organization_id}><p className="ds-row"><span className="ds-mono ds-any">/{o.slug}</span><span className={`ds-b${STATUS_LEVEL[o.status] ?? ''}`}>{t(statusKey(o.status))}</span></p>{o.can_manage && <div className="ds-acts"><GitHubConnectionsLink namespace={o.namespace_id} /></div>}</li>)}</ul>}
 </details>;
}

/**
 * The GitHub section of a repository's Settings: for each clone connected with cxt setup, the GitHub repository it is
 * paired with and through whose connection, or the steps to pair it.
 */
export function RepositoryGitHub({ repository, repos }: { repository: Repository; repos: Repo[] }) {
 const t = useT();
 const address = repository.owner_username && repository.slug ? `${repository.owner_username}/${repository.slug}` : null;
 return <div className="ds-stack ds-wide">
  <p className="ds-soft ds-read">{t('github.settingsHint')}</p>
  {repos.length === 0
   ? <><p>{t('github.settingsNoClone')}</p><GitHubPairingSteps repository={address} /><GitHubPageLink repository={address} /></>
   : repos.map(r => <RepositoryGitHubRow key={r.id} repo={r} label={repos.length > 1 ? sanitizeRemoteUrl(r.git_remote_url) || sanitizeRemoteUrl(r.remote_url) || r.id : null} address={address} />)}
 </div>;
}
function GitHubPageLink({ repository }: { repository: string | null }) {
 const t = useT();
 return <p><AppLink className="ds-btn" href={githubConnectionsPath({ repository: repository ?? undefined })}>{t('github.openConnections')}</AppLink></p>;
}
function RepositoryGitHubRow({ repo, label, address }: { repo: Repo; label: string | null; address: string | null }) {
 const t = useT();
 const q = useGitHubConnection(repo.id);
 return <div className="ds-stack ds-wide">
  {label && <p className="ds-mono ds-any">{label}</p>}
  {q.isPending && <Read pending shape={<p><Line>{t('github.settingsPaired', { github: 'acme-labs/ledger-core' })}</Line></p>} />}
  <ErrorText error={q.error} />
  {q.data?.state === 'not_configured' && <p>{t('github.settingsNotConfigured')}</p>}
  {q.data?.state === 'connected' && <p>
   {q.data.github_repository ? t('github.settingsPaired', { github: q.data.github_repository }) : t('github.settingsPairedUnnamed')}
   {q.data.connected_through && <> · {t('github.settingsPairedThrough', { who: q.data.connected_through })}</>}
  </p>}
  {q.data?.state === 'not_connected' && <><p>{t('github.settingsNotPaired')}</p><GitHubPairingSteps repository={address} /><GitHubPageLink repository={address} /></>}
 </div>;
}
