// AnchoredView — the sessions tab. On the left the caller's own work that is
// not pushed yet, the caller's worktrees, the branches and the pull requests;
// in the middle the commit graph as the
// server read it from the hosting provider, with the commits only a report
// names; on the right what the selected one holds: the segments of the
// caller's own sessions and of teammates' sessions as far as they are pushed,
// and the notes written where no session explains it.
// A session opens as its whole conversation with a divider where each
// segment begins.
import { createContext, Fragment, useContext, useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { navigate, type AnchoredSelection } from '../route';
import type { AnchoredNote, AnchoredNoteTarget, AnchoredSearchHit, AnchoredSessionSummary, AnchoredSummary, PushCollector, RemotePull, Repo } from '../types';
import {
  useAnchoredCommit, useAnchoredCommitSummaries, useAnchoredSearch, useAnchoredNotes, useAnchoredSessions, useBranchLifetimes, useDeleteAnchoredNote, useFollowViewRevision,
  useGitHubConnection, useMe, usePushOrigins, useRemoteGit, useReportedWorktrees, useSaveAnchoredNote,
} from '../hooks';
import {
  ANCHORED_PROVIDERS, anchoredBranchCommits, anchoredCommitWorkedIn, anchoredCompare, anchoredHeldClock, anchoredKey, anchoredNotesFor, anchoredSegmentCommits, anchoredSessionName, anchoredShortId, anchoredSnippet,
  anchoredShortSha, buildAnchoredIndex,
  type AnchoredBranchUse, type AnchoredCommitRow, type AnchoredHeldEntry, type AnchoredHeldGroup, type AnchoredIndex, type AnchoredRemote,
} from '../anchoredSessions';
import { layoutGitGraph, type GitRow } from '../anchoredGraph';
import { GRAPH_STYLE } from '../anchoredGraphStyle';
import { computerText, hiddenComputerText } from '../computerName';
import { collectorLabel, commitOrigin, mayRename, originNoteState, waitingPushes, ownFailingCollectors, pushOriginsByHead, type CommitOrigin } from '../pushOrigins';
import { CollectorName, CollectorNaming, useCollectorText, WaitingSection, type CollectorContext } from './CollectorWaiting';
import { gitWebUrl } from '../urls';
import { when } from '../timeFormat';
import { networkRefusal } from '../enterpriseIPAllowlist';
import { NARROW_REPOSITORY } from '../store';
import { Rich, useT } from '../i18n';
import { AppLink } from './AppLink';
import { MadeBySession, WorkedIn } from './WorkedIn';
import { CopyCommand } from './CopyCommand';
import { copiedCommand, copiedSetup, track, type SESSIONS_VIEWS } from '../telemetry/events';
import { AnchoredSessionView } from './AnchoredSessionView';
import { Markdown } from './Markdown';

type AnchoredHref = (selection?: AnchoredSelection) => string;
/** Whether the reader is a member: one who has sessions and worktrees of their own and may write notes. */
const Member = createContext(true);
const COMMIT_STEP = 100;
/** How cxt is installed, as the README and the landing page give it. */
const CXT_INSTALL = 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';
/** The same on Windows, in PowerShell. */
const CXT_INSTALL_WINDOWS = 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex';

export function AnchoredView({ repo, member = true, manage = false, archived = false, selection, href, setupAddress }: {
  repo: Repo; selection?: AnchoredSelection; href: AnchoredHref;
  /** The address `cxt setup` connects a clone of the code repository with, shown to a member when nothing is uploaded yet. */
  setupAddress?: string;
  /** False for a reader who only views the repository: a viewer, or a visitor who is not signed in. Such a reader is shown what is pushed. */
  member?: boolean;
  /** True for a reader who manages the repository: such a reader archives and restores any member's session. */
  manage?: boolean;
  /** True for an archived repository, which takes no writes. */
  archived?: boolean;
}) {
  const t = useT();
  useFollowViewRevision(repo.id);
  const sessionsQ = useAnchoredSessions(repo.id);
  const lifetimesQ = useBranchLifetimes(repo.id);
  const worktreesQ = useReportedWorktrees(repo.id);
  const notesQ = useAnchoredNotes(repo.id);
  const remoteQ = useRemoteGit(repo.id);
  // Where the pushes came from. Without an answer the commits carry no label.
  const originsQ = usePushOrigins(repo.id);
  const origins = useMemo(() => pushOriginsByHead(originsQ.data), [originsQ.data]);
  const waitingCount = useMemo(() => waitingPushes(originsQ.data).pushes.length, [originsQ.data]);
  // Whether the server reads the repository on GitHub through the GitHub App. A member is told when it does not.
  const githubQ = useGitHubConnection(member ? repo.id : null);
  const remote = useMemo<AnchoredRemote | undefined>(() => {
    const pages = remoteQ.data?.pages;
    if (!pages?.length) return undefined;
    return { read: Boolean(pages[0].synced_at), defaultBranch: pages[0].default_branch ?? '', branches: pages[0].branches ?? [], pulls: pages[0].pulls ?? [], commits: pages.flatMap(page => page.commits) };
  }, [remoteQ.data]);
  // The time the list of work before a push is classed at. A part counts once its last record is an hour old, also
  // while the page stays open and nothing new is read: the clock moves on when time alone changes the list, at most
  // once a minute.
  const [heldNow, setHeldNow] = useState(() => Date.now());
  const index = useMemo(() => buildAnchoredIndex(sessionsQ.data ?? [], lifetimesQ.data ?? [], { worktrees: worktreesQ.data, remote, now: heldNow }),
    [sessionsQ.data, lifetimesQ.data, worktreesQ.data, remote, heldNow]);
  // A collector in a cloud session is named by its session's title, as the list of sessions shows it.
  const naming = useMemo<CollectorContext>(() => ({
    repoId: repo.id, title: (provider, sessionId) => sessionTitle(index.sessions.get(anchoredKey(provider, sessionId)), t),
    write: member && !archived, manage: manage && member && !archived,
  }), [repo.id, index, t, member, manage, archived]);
  const collectorText = (collector: PushCollector) => {
    const label = collectorLabel(collector, naming.title);
    if (label.kind === 'cloud') return t('anchored.cloudCollector', { id: label.id });
    if (label.kind === 'computer') return hiddenComputerText(label.by || t('anchored.aMember'), label.number, t);
    return label.kind === 'none' ? '' : label.text;
  };
  const heldChangesAt = index.held.changesAt;
  useEffect(() => anchoredHeldClock(heldChangesAt, heldNow, setHeldNow), [heldChangesAt, heldNow]);
  // Commits that share the segment under the pointer are marked together.
  const [highlighted, setHighlighted] = useState<string[]>([]);

  // On a narrow screen the lists fold away above the content, and what was picked is brought into view: below the
  // lists and the commit graph it would otherwise open out of sight.
  const [navOpen, setNavOpen] = useState(false);
  const navId = useId();
  const body = useRef<HTMLDivElement>(null);
  // A message to open at (event) and how the conversation is shown (view) belong to the conversation, not to the
  // pick: changing them inside the open session is not a new pick. A link to a message is brought into view by the
  // conversation itself, which this must not undo by scrolling to the top of the content after it.
  const picked = selection?.kind === 'session' ? { ...selection, event: undefined, view: undefined } : selection;
  const selectionKey = JSON.stringify(picked ?? null);
  const aimed = selection?.kind === 'session' && selection.event !== undefined;
  const shownFor = useRef(selection ? '' : selectionKey);
  useEffect(() => {
    if (sessionsQ.isLoading || shownFor.current === selectionKey) return;
    shownFor.current = selectionKey;
    if (aimed || !window.matchMedia?.(NARROW_REPOSITORY).matches) return;
    const target = selection?.kind === 'session' ? body.current : body.current?.querySelector('.anchor-detail') ?? body.current;
    target?.scrollIntoView({ block: 'start' });
  }, [selectionKey, sessionsQ.isLoading, selection?.kind, aimed]);
  // A conversation is counted once each time it is opened, not again when a message inside it is picked.
  const conversation = selection?.kind === 'session' ? selection : undefined;
  const conversationKey = conversation ? `${conversation.provider}:${conversation.id}` : '';
  const countedConversation = useRef('');
  useEffect(() => {
    if (!conversation || countedConversation.current === conversationKey) return;
    countedConversation.current = conversationKey;
    track('conversation_opened', { provider: conversation.provider, to_event: conversation.event !== undefined });
  }, [conversationKey, conversation]);
  // A change of list or commit, never the first one shown: the page view counts that. A session or search is not a view.
  const view = sessionsView(!selection || (selection.kind === 'held' && !member) ? undefined : selection);
  const viewFor = useRef(view);
  useEffect(() => {
    if (viewFor.current === view) return;
    viewFor.current = view;
    if (view) track('sessions_view_changed', { selection: view });
  }, [view]);

  if (sessionsQ.isLoading) return <div className="skel" role="status" aria-label={t('anchored.loading')} style={{ height: 120 }} />;
  // The list of work before a push is a member's own; anyone else is shown every session instead.
  const shown = !selection || (selection.kind === 'held' && !member) ? { kind: 'all' as const } : selection;
  const notes = notesQ.data ?? [];
  const synced = remoteQ.data?.pages[0]?.synced_at;
  // The commit another one is compared with stays chosen while other commits are opened.
  const base = shown.kind === 'commit' ? shown.base : undefined;
  // The commits of the selected branch or pull request, or those between two compared commits, are marked in the graph.
  const marked = shown.kind === 'branch' ? anchoredBranchCommits(index, shown.name).shas
    : shown.kind === 'pull' ? index.pulls.find(pull => pull.number === shown.number)?.commits ?? []
    : shown.kind === 'commit' && base && base !== shown.sha ? anchoredCompare(index, base, shown.sha).shas : [];
  const machines = new Set(index.worktrees.map(worktree => worktree.machine)).size;
  const refresh = () => {
    void sessionsQ.refetch(); void lifetimesQ.refetch(); void worktreesQ.refetch(); void notesQ.refetch(); void remoteQ.refetch(); void originsQ.refetch();
  };
  return (
    <Member.Provider value={member}>
    <CollectorNaming.Provider value={naming}>
    <div className="anchor">
      <button type="button" className="ghost anchor-nav-toggle" aria-expanded={navOpen} aria-controls={navId} onClick={() => setNavOpen(!navOpen)}>
        <span>{t('anchored.navToggle')}</span>
        {navCurrent(shown, t) && <em>{navCurrent(shown, t)}</em>}
        <span className="anchor-nav-chevron" aria-hidden="true">{navOpen ? '▴' : '▾'}</span>
      </button>
      <nav id={navId} className={`anchor-nav${navOpen ? ' open' : ''}`} aria-label={t('anchored.navAria')}
        onClick={event => { if ((event.target as Element).closest('a')) setNavOpen(false); }}>
        <AppLink className={`anchor-nav-item${shown.kind === 'all' ? ' on' : ''}`} href={href({ kind: 'all' })} aria-current={shown.kind === 'all' ? 'page' : undefined}>
          {/* While the sessions could not be read, no count is given: it would say there are none. */}
          {t('anchored.allSessions')} {!sessionsQ.error && <span className="count-badge">{index.roots.length}</span>}
        </AppLink>
        {member && (
          <AppLink className={`anchor-nav-item${shown.kind === 'held' ? ' on' : ''}`} href={href({ kind: 'held' })} aria-current={shown.kind === 'held' ? 'page' : undefined}>
            {/* Only what the caller can open counts, a commit by a push and a part by a commit and a push: what is still being worked on, set aside or not yet stored as open by the server does not. */}
            {t('anchored.held')} {!sessionsQ.error && <span className="count-badge">{index.held.counted}</span>}
            <span className="ref-badge pending">{t('anchored.heldOnlyYou')}</span>
          </AppLink>
        )}
        {/* The pushes without a session that still wait for a computer with cxt to report them; counted once they were read. */}
        <AppLink className={`anchor-nav-item${shown.kind === 'waiting' ? ' on' : ''}`} href={href({ kind: 'waiting' })} aria-current={shown.kind === 'waiting' ? 'page' : undefined}
          data-nav="waiting">
          {t('anchored.waitingTitle')} {originsQ.data && <span className="count-badge" aria-label={t('anchored.waitingCount', { count: waitingCount })}>{waitingCount}</span>}
        </AppLink>
        {index.archived.size > 0 && (
          <AppLink className={`anchor-nav-item${shown.kind === 'archived' ? ' on' : ''}`} href={href({ kind: 'archived' })} aria-current={shown.kind === 'archived' ? 'page' : undefined}>
            {t('anchored.archivedSessions')} <span className="count-badge">{index.archived.size}</span>
          </AppLink>
        )}
        {member && <h5 className="label">{t('anchored.worktrees')}</h5>}
        {member && index.worktrees.length === 0 && <p className="anchor-nav-empty">{t('anchored.noWorktrees')}</p>}
        <ul>
          {index.worktrees.map(worktree => {
            const on = shown.kind === 'worktree' && shown.name === worktree.name && (shown.machine ?? '') === worktree.machine;
            // The machine tells worktrees apart only when there is more than one.
            const machine = machines > 1 ? computerText(worktree.machine, undefined, t('anchored.aMember'), t) : '';
            return (
              <li key={worktree.key}>
                <AppLink className={`anchor-nav-item${on ? ' on' : ''}`} aria-current={on ? 'page' : undefined} title={[worktree.name, computerText(worktree.machine, undefined, t('anchored.aMember'), t)].filter(Boolean).join(' · ')}
                  href={href({ kind: 'worktree', name: worktree.name, ...(worktree.machine ? { machine: worktree.machine } : {}) })}>
                  <span className="anchor-nav-name">{worktree.name}</span>
                  {(machine || worktree.removed) && (
                    <span className="anchor-nav-sub">
                      {machine && <em>{machine}</em>}
                      {worktree.removed && <span className="ref-badge archived">{t('anchored.removedWorktree')}</span>}
                    </span>
                  )}
                </AppLink>
              </li>
            );
          })}
        </ul>
        <h5 className="label">{t('anchored.branches')}</h5>
        {index.branches.length === 0 && <p className="anchor-nav-empty">{t('anchored.noBranches')}</p>}
        <ul>
          {index.branches.map(branch => {
            const on = shown.kind === 'branch' && shown.name === branch.name;
            return (
              <li key={branch.name}>
                <AppLink className={`anchor-nav-item${on ? ' on' : ''}`} aria-current={on ? 'page' : undefined} href={href({ kind: 'branch', name: branch.name })} title={branch.name}>
                  <span className="anchor-nav-name">{branch.name}</span>
                  {branch.earlier.length > 0 && <span className="anchor-nav-sub"><span className="ref-badge archived">{t('anchored.earlierUses', { count: branch.earlier.length })}</span></span>}
                </AppLink>
              </li>
            );
          })}
        </ul>
        {index.pulls.length > 0 && (
          <>
            <h5 className="label">{t('anchored.pulls')}</h5>
            <ul>
              {index.pulls.map(pull => {
                const on = shown.kind === 'pull' && shown.number === pull.number;
                return (
                  <li key={pull.number}>
                    <AppLink className={`anchor-nav-item${on ? ' on' : ''}`} aria-current={on ? 'page' : undefined} href={href({ kind: 'pull', number: pull.number })} title={pull.title}>
                      <code>#{pull.number}</code>
                      <span className="anchor-nav-name">{pull.title}</span>
                      {pull.state !== 'open' && <span className="anchor-nav-sub"><em>{t(`anchored.pullState_${pull.state}`)}</em></span>}
                    </AppLink>
                  </li>
                );
              })}
            </ul>
          </>
        )}
      </nav>
      <div className="anchor-body" ref={body}>
        {githubQ.data?.state === 'not_connected' && (
          <div role="alert" className="anchor-notice" data-github-connection="not_connected">
            <p>{t('anchored.githubNotConnected')}</p>
            {/* Only one who manages the repository can connect it; anyone else is told whom to ask. */}
            <p>
              {manage && githubQ.data.connect_url
                ? <a className="button-link mini" href={githubQ.data.connect_url}>{t('anchored.githubConnect')}</a>
                : t('anchored.githubAskMaintainer')}
            </p>
          </div>
        )}
        {ownFailingCollectors(originsQ.data).map(collector => (
          <div key={collector.machine ?? ''} role="alert" className="anchor-notice" data-own-collector={collector.machine ?? ''}>
            <p>{t('anchored.ownCollectorFailing', { machine: collectorText(collector) || t('anchored.originThisComputer') })}</p>
            {collector.run_error && <pre aria-label={t('anchored.ownCollectorSaid')}><code>{collector.run_error}</code></pre>}
            <p><Rich>{t('anchored.ownCollectorHint')}</Rich></p>
          </div>
        ))}
        {sessionsQ.error && <Failure message={t('anchored.loadFailed')} error={sessionsQ.error} retry={() => void sessionsQ.refetch()} />}
        <div className="anchor-bar">
          <span>
            {t('anchored.lead')}{' '}
            {t(member ? 'anchored.ownOnly' : 'anchored.openOnly')}{' '}
            {remoteQ.error ? t('anchored.remoteError') : synced ? <>{t('anchored.remoteReadAt')} <time dateTime={synced}>{when(synced, true)}</time></> : remoteQ.isLoading ? null : t('anchored.remoteNotRead')}
          </span>
          <form className="anchor-search" role="search" onSubmit={event => {
            event.preventDefault();
            const asked = String(new FormData(event.currentTarget).get('q') ?? '').trim();
            navigate(href(asked ? { kind: 'search', query: asked } : undefined));
          }}>
            <input key={shown.kind === 'search' ? shown.query : ''} type="search" name="q" defaultValue={shown.kind === 'search' ? shown.query : ''} maxLength={256}
              placeholder={t('anchored.searchPlaceholder')} aria-label={t('anchored.search')} />
            <button className="ghost" type="submit">{t('anchored.search')}</button>
          </form>
          <button className="ghost" onClick={refresh} disabled={sessionsQ.isFetching}>
            {sessionsQ.isFetching ? t('anchored.refreshing') : t('anchored.refresh')}
          </button>
        </div>
        {lifetimesQ.error && <Failure message={t('anchored.lifetimesFailed')} error={lifetimesQ.error} retry={() => void lifetimesQ.refetch()} />}
        {!sessionsQ.error && index.sessions.size === 0 && index.archived.size === 0 && (member ? (
          <div className="empty-box anchor-setup">
            <p>{t('anchored.emptySetupLead')}</p>
            <ol>
              <li>
                {t('anchored.emptySetupInstall')} <CopyCommand text={CXT_INSTALL} onCopy={copiedCommand('install_unix')} />{' '}
                {t('anchored.emptySetupInstallWindows')} <CopyCommand text={CXT_INSTALL_WINDOWS} onCopy={copiedCommand('install_windows')} />
              </li>
              <li>{t('anchored.emptySetupRun')} <CopyCommand text={`cxt setup ${setupAddress ?? '<address>'}`} onCopy={copiedSetup('setup_guide')} /></li>
            </ol>
            <p><Rich>{t('anchored.emptyPushHint')}</Rich></p>
          </div>
        ) : (
          <div className="empty-box">{t('anchored.emptyOpen')}</div>
        ))}
        {shown.kind === 'session' ? (
          <AnchoredSessionView key={anchoredKey(shown.provider, shown.id)} repo={repo} provider={shown.provider} sessionId={shown.id}
            segment={shown.segment} rest={shown.rest} event={shown.event} view={shown.view} index={index} href={href} manage={manage} />
        ) : shown.kind === 'held' ? (
          <HeldDetail index={index} href={href} />
        ) : shown.kind === 'waiting' ? (
          <div className="anchor-waiting-tab">
            {originsQ.error ? <Failure message={t('anchored.waitingFailed')} error={originsQ.error} retry={() => void originsQ.refetch()} />
              : originsQ.isLoading ? <div className="skel" role="status" aria-label={t('anchored.loading')} style={{ height: 46 }} />
              : <WaitingSection view={originsQ.data} commitHref={sha => href({ kind: 'commit', sha })} />}
          </div>
        ) : shown.kind === 'archived' ? (
          <ArchivedDetail index={index} href={href} />
        ) : shown.kind === 'search' ? (
          <SearchResults key={shown.query} repo={repo} query={shown.query} href={href} index={index} />
        ) : (
          <div className="anchor-split">
            <AnchoredCommits index={index} origins={origins} selected={shown.kind === 'commit' ? shown.sha : ''} base={base} highlighted={highlighted} marked={marked} href={href}
              more={remoteQ.hasNextPage ? () => void remoteQ.fetchNextPage() : undefined} loading={remoteQ.isFetchingNextPage} reading={remoteQ.isLoading} read={Boolean(synced)}
              sessionsRead={!sessionsQ.error} />
            <section className="anchor-detail" aria-label={t('anchored.detailAria')}>
              {shown.kind === 'commit' && <CommitDetail key={shown.sha} repo={repo} index={index} notes={notes} sha={shown.sha} base={base} href={href} onHighlight={setHighlighted}
                origin={commitOrigin(origins, index.commitBySha.get(shown.sha)?.pushHead)} />}
              {shown.kind === 'branch' && <BranchDetail key={shown.name} repo={repo} index={index} notes={notes} name={shown.name} href={href} />}
              {shown.kind === 'worktree' && <WorktreeDetail key={`${shown.machine ?? ''}\n${shown.name}`} repo={repo} index={index} notes={notes} name={shown.name} machine={shown.machine ?? ''} href={href} />}
              {shown.kind === 'pull' && <PullDetail repo={repo} index={index} number={shown.number} href={href} origins={origins} />}
              {/* While the list could not be read, the failure above says so: an empty list under its heading would not. */}
              {shown.kind === 'all' && !sessionsQ.error && <AllSessions index={index} href={href} />}
            </section>
          </div>
        )}
      </div>
    </div>
    </CollectorNaming.Provider>
    </Member.Provider>
  );
}

/** What the lists on the left have open, named on the button that unfolds them on a narrow screen. */
function navCurrent(shown: AnchoredSelection, t: ReturnType<typeof useT>): string {
  switch (shown.kind) {
    case 'all': return t('anchored.allSessions');
    case 'held': return t('anchored.held');
    case 'waiting': return t('anchored.waitingTitle');
    case 'archived': return t('anchored.archivedSessions');
    case 'worktree': return `${t('anchored.worktreeTitle')} ${shown.name}`;
    case 'branch': return `${t('anchored.branchTitle')} ${shown.name}`;
    case 'pull': return t('anchored.pullTitle', { number: shown.number });
    default: return '';
  }
}

/**
 * A read or a write that failed: what that means for the reader, in a sentence, and the server's own words folded
 * away under it for whoever needs them.
 */
function Failure({ message, error, retry }: { message: string; error: Error; retry?: () => void }) {
  const t = useT();
  // A refusal by the enterprise's IP allowlist will not pass on a retry from the same network: say why instead.
  const refused = networkRefusal(error);
  return (
    <div role="alert" className="anchor-failure">
      <p>
        {refused ? t('accountErrors.networkNotAllowed', { address: refused.address || t('accountErrors.addressUnknown') }) : message}
        {retry && <> <button type="button" className="ghost mini" onClick={retry}>{t('context.retryRead')}</button></>}
      </p>
      {error.message && (
        <details>
          <summary>{t('anchored.failureDetails')}</summary>
          <code>{error.message}</code>
        </details>
      )}
    </div>
  );
}

const { lane: LANE, row: ROW } = GRAPH_STYLE;
const laneX = (lane: number) => lane * LANE + LANE / 2;
const laneColor = (lane: number) => GRAPH_STYLE.laneColors[lane % GRAPH_STYLE.laneColors.length];

const dash = (soft: boolean | undefined) => (soft ? GRAPH_STYLE.joinDash : undefined);

/** The node of a commit: a dot; a ring around a dot where lines merge, with a small mark for a squash or rebase merge; hollow where the remote lacks it. */
function CommitNode({ x, y, color, missing, merge, squash }: { x: number; y: number; color: string; missing: boolean; merge: boolean; squash: boolean }) {
  const { node, squashMark } = GRAPH_STYLE;
  if (missing) return <circle cx={x} cy={y} r={node.missingRadius} fill="var(--bg)" stroke={color} strokeWidth={node.missingWidth} strokeDasharray={node.missingDash} />;
  if (!merge) return <circle cx={x} cy={y} r={node.radius} fill={color} />;
  const mx = x + squashMark.dx, my = y + squashMark.dy, size = squashMark.size;
  return (
    <g data-node={squash ? 'squash' : 'merge'}>
      <circle cx={x} cy={y} r={node.mergeRadius - node.mergeRing / 2} fill="var(--bg)" stroke={color} strokeWidth={node.mergeRing} />
      <circle cx={x} cy={y} r={node.mergeDot} fill={color} />
      {squash && <path d={`M ${mx} ${my - size} L ${mx + size} ${my} L ${mx} ${my + size} L ${mx - size} ${my} Z`} fill={color} />}
    </g>
  );
}

/**
 * The lanes of one row: the lines passing by, those meeting at the commit, and
 * those leaving it. A pull request merged by squash or rebase leaves on a solid
 * line, as a merged branch does. A dotted line is no Git parent: it leads from
 * a commit to an earlier version of it, which a rebase or a force-push left, or
 * to the commit it was cherry-picked from. The row's text says each of these.
 */
function Lanes({ row, width, missing, height = ROW }: { row: GitRow<AnchoredCommitRow>; width: number; missing: boolean; height?: number }) {
  // The node stays level with the subject and meta line; a taller row only draws its lines on below.
  const mid = ROW / 2, x = laneX(row.lane);
  const lines: ReactNode[] = [];
  row.incoming.forEach((waiting, lane) => {
    if (waiting === null) return;
    const top = row.incomingSoft[lane];
    if (waiting !== row.node.sha) {
      // A line passing by can turn solid here, where a commit of this row reaches the same commit by a parent of its own.
      const bottom = row.outgoingSoft[lane] ?? top;
      if (top === bottom) lines.push(<line key={`pass${lane}`} x1={laneX(lane)} y1={0} x2={laneX(lane)} y2={height} stroke={laneColor(lane)} strokeDasharray={dash(top)} />);
      else {
        lines.push(<line key={`pass${lane}`} x1={laneX(lane)} y1={0} x2={laneX(lane)} y2={mid} stroke={laneColor(lane)} strokeDasharray={dash(top)} />);
        lines.push(<line key={`pass${lane}b`} x1={laneX(lane)} y1={mid} x2={laneX(lane)} y2={height} stroke={laneColor(lane)} strokeDasharray={dash(bottom)} />);
      }
    } else if (lane === row.lane) lines.push(<line key="in" x1={x} y1={0} x2={x} y2={mid} stroke={laneColor(lane)} strokeDasharray={dash(top)} />);
    else lines.push(<path key={`join${lane}`} d={`M ${laneX(lane)} 0 C ${laneX(lane)} ${mid} ${x} ${mid * 0.4} ${x} ${mid}`} stroke={laneColor(lane)} fill="none" strokeDasharray={dash(top)} />);
  });
  if (row.outgoing[row.lane] != null) lines.push(<line key="out" x1={x} y1={mid} x2={x} y2={height} stroke={laneColor(row.lane)} strokeDasharray={dash(row.outgoingSoft[row.lane])} />);
  else if (row.cut) lines.push(<line key="cut" x1={x} y1={mid} x2={x} y2={height} stroke={laneColor(row.lane)} strokeDasharray={GRAPH_STYLE.cutDash} />);
  for (const lane of row.branchesOut) {
    const soft = row.softOut.includes(lane);
    lines.push(<path key={`fork${lane}`} d={`M ${x} ${mid} C ${laneX(lane)} ${mid * 1.6} ${laneX(lane)} ${mid} ${laneX(lane)} ${height}`} stroke={laneColor(lane)} fill="none"
      strokeDasharray={dash(soft)} data-joined={soft || undefined} data-merged={(!soft && row.mergedOut.includes(lane)) || undefined} />);
  }
  const commit = row.node;
  const squash = Boolean(commit.mergedFrom?.length);
  return (
    <svg className="anchor-lanes" width={width} height={height} aria-hidden="true" strokeWidth={GRAPH_STYLE.lineWidth}>
      {lines}
      <CommitNode x={x} y={mid} color={laneColor(row.lane)} missing={missing} merge={squash || commit.parents.length > 1} squash={squash} />
    </svg>
  );
}

/** What a rebase, a force-push or a cherry-pick made of a commit, in words, each other commit linked. */
function CopyRelations({ commit, href, detail = false }: { commit: AnchoredCommitRow; href: AnchoredHref; detail?: boolean }) {
  const t = useT();
  const link = (sha: string) => <AppLink key={sha} href={href({ kind: 'commit', sha })} data-relation-to={sha}><code>{anchoredShortSha(sha)}</code></AppLink>;
  // A row also carries a shorter label, shown in its place when the row is too narrow for the whole one.
  const parts: [string, string, string[], string?][] = [];
  if (commit.rebasedAs) parts.push(['rebased', t('anchored.rebasedAs'), [commit.rebasedAs]]);
  if (commit.pickedAs?.length) parts.push(['picked-as', t('anchored.pickedAs'), commit.pickedAs, t('anchored.pickedAsShort')]);
  if (commit.pickedFrom) parts.push(['picked-from', t('anchored.pickedFrom'), [commit.pickedFrom], t('anchored.pickedFromShort')]);
  // The commit that stands for earlier versions says so where it is opened.
  if (detail && commit.earlier?.length) parts.push(['earlier', t('anchored.earlierVersion'), commit.earlier]);
  if (parts.length === 0) return null;
  return (
    <>
      {parts.map(([kind, label, shas, short]) => (
        <span key={kind} className="anchor-relation" data-relation={kind}>
          {detail || !short || short === label ? label : <><span className="anchor-relation-long">{label}</span><span className="anchor-relation-short">{short}</span></>}{' '}{shas.map((sha, index) => <Fragment key={sha}>{index > 0 && ', '}{link(sha)}</Fragment>)}
        </span>
      ))}
    </>
  );
}

function AnchoredCommits({ index, origins, selected, base, highlighted, marked, href, more, loading, reading = false, read = false, sessionsRead = true }: {
  index: AnchoredIndex; selected: string; highlighted: string[]; marked: string[]; href: AnchoredHref; more?: () => void; loading: boolean;
  /** The commit list is being read from the provider for the first time, and whether it has been read at all. */
  reading?: boolean; read?: boolean;
  /** False when the sessions could not be read: a commit is then not said to have none. */
  sessionsRead?: boolean;
  /** Where each push came from, by its newest commit. */
  origins: Map<string, CommitOrigin>;
  /** The commit chosen to compare with: every commit opened from the list is compared with it. */
  base?: string;
}) {
  const t = useT();
  const [limit, setLimit] = useState(COMMIT_STEP);
  const head = index.branches.find(branch => branch.name === index.defaultBranch)?.head;
  const { rows, laneCount } = useMemo(() => layoutGitGraph(index.commits.slice(0, limit), head), [index.commits, limit, head]);
  const width = Math.max(laneCount, 1) * LANE;
  const hidden = index.commits.length - limit;
  return (
    <section className="anchor-commits" aria-label={t('anchored.commits')}>
      <h5 className="label">
        {t('anchored.commits')} <span className="count-badge">{index.commits.length}</span>
      </h5>
      {index.commits.length === 0 && (reading
        ? <div className="skel" role="status" aria-label={t('anchored.loading')} style={{ height: 46 }} />
        : <p className="empty-box">{t(read ? 'anchored.noCommits' : 'anchored.commitsNotRead')}</p>)}
      <ol className="anchor-commit-list">
        {rows.map(row => {
          const commit = row.node;
          const on = commit.sha === selected;
          // Only once the remote was read can a commit be said to be missing there.
          const missing = index.remoteRead && !commit.remote;
          // A commit a pull request was merged as is named with the other sessions of that pull request's commits, after its own.
          const through = commit.mergedSessions?.length ?? 0;
          const none = commit.links.length === 0 && through === 0;
          // A commit without a session says where it was pushed from, when that is known.
          const origin = none && sessionsRead ? commitOrigin(origins, commit.pushHead) : undefined;
          // Where its segments were worked, kind by kind; the row is a link, so the session's address is on the commit's page.
          const worked = anchoredCommitWorkedIn(commit.links);
          // What a rebase or a cherry-pick made of the commit is said on a line of its own below the meta line, so that
          // neither cuts the other: the row grows by that line, and its lanes with it.
          const related = Boolean(commit.rebasedAs || commit.pickedAs?.length || commit.pickedFrom);
          return (
            <li key={commit.sha} className="anchor-commit-row">
              <AppLink className={`anchor-commit${related ? ' has-rel' : ''}${on ? ' on' : ''}${highlighted.includes(commit.sha) ? ' hl' : ''}${marked.includes(commit.sha) ? ' in' : ''}`}
                href={href({ kind: 'commit', sha: commit.sha, ...(base ? { base } : {}) })} aria-current={on ? 'true' : undefined} data-commit={commit.sha} data-lane={row.lane}
                style={related ? { height: ROW + GRAPH_STYLE.relationLine } : undefined}>
                <Lanes row={row} width={width} missing={missing} height={related ? ROW + GRAPH_STYLE.relationLine : ROW} />
                <span className="anchor-commit-text">
                  <span className="anchor-commit-subject">
                    {commit.heads.map(name => <span key={name} className="ref-badge branch">{name}</span>)}
                    {/* A pull request merged by squash or rebase says so in words where the graph draws it merged. */}
                    {commit.merged !== undefined && (commit.mergeKind
                      ? <span className="ref-badge" data-merge={commit.mergeKind}>{t(commit.mergeKind === 'rebase' ? 'anchored.mergedRebase' : 'anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}</span>
                      : <span className="ref-badge">#{commit.merged}</span>)}
                    {commit.sha === base && <span className="ref-badge pending">{t('anchored.compareBase')}</span>}
                    {commit.subject || t('anchored.noSubject')}
                  </span>
                  <span className="anchor-commit-meta">
                    <code>{anchoredShortSha(commit.sha)}</code>
                    {commit.at && <time dateTime={commit.at}>{when(commit.at, true)}</time>}
                    {commit.links.length > 0 && <span className="count-badge">{t('anchored.segmentCount', { count: commit.links.length })}</span>}
                    {worked.kinds.map(kind => <WorkedIn key={kind} origin={{ kind }} link={false} />)}
                    {through > 0 && commit.merged !== undefined && (
                      <span className="count-badge anchor-through" data-through={commit.merged} title={t('anchored.throughPullHint', { number: commit.merged })}>
                        <span className="anchor-through-count">{t('anchored.throughCount', { count: through })}</span>{' '}
                        <span className="anchor-through-pull">{t('anchored.throughPull', { number: commit.merged })}</span>
                      </span>
                    )}
                    {none && sessionsRead && <span className="anchor-none">{t('anchored.noContext')}</span>}
                    {origin && <span className="anchor-none" data-origin={originNoteState(origin)}>{t(`anchored.origin_${originNoteState(origin)}`)}</span>}
                    {missing && <span className="anchor-none">{t('anchored.notPushed')}</span>}
                  </span>
                </span>
              </AppLink>
              {/* Below the row's text, but beside the row's own link in the markup: a link holds no other link. */}
              {related && <span className="anchor-commit-rel" style={{ left: width + 14, top: ROW - 2, height: GRAPH_STYLE.relationLine, lineHeight: `${GRAPH_STYLE.relationLine}px` }}><CopyRelations commit={commit} href={href} /></span>}
            </li>
          );
        })}
      </ol>
      {(hidden > 0 || more) && (
        <button className="ghost" disabled={loading} onClick={() => { setLimit(limit + COMMIT_STEP); if (hidden <= COMMIT_STEP) more?.(); }}>
          {hidden > 0 ? t('anchored.showMore', { count: hidden }) : t('anchored.showOlder')}
        </button>
      )}
    </section>
  );
}

/** A session's name in a list: what it is about, as its report says, when it says anything. */
function sessionTitle(summary: AnchoredSessionSummary | undefined, t: ReturnType<typeof useT>): string | undefined {
  return anchoredSessionName(summary, place => t('anchored.notCommittedYet', { place }));
}

/** A link to a session named by what it is about, with its short identifier beside it; the identifier alone when nothing names it. */
function SessionName({ summary, href }: { summary: AnchoredSessionSummary; href: string }) {
  const t = useT();
  const title = sessionTitle(summary, t);
  const id = anchoredShortId(summary.session_id);
  return title ? (
    <>
      <AppLink className="anchor-session-link" href={href} title={title}>{title}</AppLink>{' '}
      <code className="anchor-session-id" title={summary.session_id}>{id}</code>
    </>
  ) : (
    <AppLink href={href} title={summary.session_id}><code>{id}</code></AppLink>
  );
}

function ProviderMark({ provider }: { provider: AnchoredSessionSummary['provider'] }) {
  return <span className="anchor-provider" style={{ color: ANCHORED_PROVIDERS[provider]?.ink }}>{ANCHORED_PROVIDERS[provider]?.name ?? provider}</span>;
}

/** One session in a list: who it is, how large, and where to open it. */
/** The kind of list a selection shows, for counting; a commit with a base is a comparison. */
function sessionsView(selection?: AnchoredSelection): (typeof SESSIONS_VIEWS)[number] | null {
  if (!selection) return 'all';
  if (selection.kind === 'session' || selection.kind === 'search') return null;
  if (selection.kind === 'commit') return selection.base ? 'compare' : 'commit';
  return selection.kind;
}

function SessionCard({ summary, selection, index, href, children }: {
  summary: AnchoredSessionSummary; selection: AnchoredSelection; index: AnchoredIndex; href: AnchoredHref; children?: ReactNode;
}) {
  const t = useT();
  const spawned = index.children.get(anchoredKey(summary.provider, summary.session_id))?.length ?? 0;
  return (
    <>
      <div className="anchor-card-head">
        <ProviderMark provider={summary.provider} />
        <SessionName summary={summary} href={href(selection)} />
        {summary.shared && <span className="ref-badge joined">{summary.uploader_name || t('anchored.aMember')}</span>}
        {summary.sub && <span className="ref-badge">{t('anchored.subSession')}</span>}
        {summary.uncommitted?.unplaced && <span className="ref-badge pending">{t('anchored.unplaced')}</span>}
        {!summary.content && <span className="ref-badge archived">{t('anchored.noContentBadge')}</span>}
        {summary.machine && <em>{computerText(summary.machine, summary.uploader_display_name || summary.uploader_name, t('anchored.aMember'), t)}</em>}
        {summary.started_at && <time dateTime={summary.started_at}>{when(summary.started_at, true)}</time>}
      </div>
      {/* What a record and a command are is said on hover, as on the session's own page. */}
      <p className="anchor-card-meta" title={t('anchored.sessionCountsHint', { records: summary.records })}>
        {[t('anchored.recordCount', { count: summary.records }), t('anchored.commandCount', { count: summary.commands }), t('anchored.segmentCount', { count: summary.segments })].join(' · ')}
        {spawned > 0 && <> · {t('anchored.spawnedCount', { count: spawned })}</>}
      </p>
      {children}
    </>
  );
}

/** How many sub-sessions a list shows before the rest are asked for. */
const SUB_SESSIONS_SHOWN = 10;

function SessionLinks({ sessions, index, href }: { sessions: AnchoredSessionSummary[]; index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const [all, setAll] = useState(false);
  // A long list shows first the sub-sessions that made commits, then the largest.
  const ordered = sessions.length <= SUB_SESSIONS_SHOWN ? sessions
    : [...sessions].sort((a, b) => b.commits.length - a.commits.length || b.records - a.records);
  const shown = all ? ordered : ordered.slice(0, SUB_SESSIONS_SHOWN);
  return (
    <ul className="anchor-sub">
      {shown.length < ordered.length && (
        <li className="anchor-sub-more">
          {t('anchored.subSessionsShown', { shown: shown.length, count: ordered.length })}{' '}
          <button type="button" className="ghost mini" onClick={() => setAll(true)}>{t('anchored.showAllCount', { count: ordered.length })}</button>
        </li>
      )}
      {shown.map(child => (
        <li key={anchoredKey(child.provider, child.session_id)}>
          <SessionCard summary={child} index={index} href={href} selection={{ kind: 'session', provider: child.provider, id: child.session_id }} />
        </li>
      ))}
    </ul>
  );
}

/** The notes written about one target, and the form to write one where no session explains it. */
function Notes({ repo, notes, target, canAdd: nothingExplains }: { repo: Repo; notes: AnchoredNote[]; target: AnchoredNoteTarget; canAdd: boolean }) {
  const t = useT();
  const me = useMe().data;
  // A note is written by a member, where no session explains the target.
  const canAdd = useContext(Member) && nothingExplains;
  const save = useSaveAnchoredNote();
  const remove = useDeleteAnchoredNote();
  const [editing, setEditing] = useState<string | null>(null);
  const [text, setText] = useState('');
  const own = anchoredNotesFor(notes, target);
  if (own.length === 0 && !canAdd) return null;
  const open = (id: string, body: string) => { save.reset(); remove.reset(); setEditing(id); setText(body); };
  const form = (noteId?: string) => (
    <form className="anchor-note-form" onSubmit={event => {
      event.preventDefault();
      save.mutate({ repoId: repo.id, noteId, target, body: text }, { onSuccess: () => setEditing(null) });
    }}>
      <label className="anchor-note-label">
        {t('anchored.noteText')}
        <textarea value={text} onChange={event => setText(event.target.value)} rows={4} maxLength={16000} required />
      </label>
      <p className="anchor-card-meta">{t('anchored.noteMasked')}</p>
      <div className="anchor-note-actions">
        <button type="submit" disabled={save.isPending || !text.trim()}>{save.isPending ? t('common.saving') : t('common.save')}</button>
        <button type="button" className="ghost" disabled={save.isPending} onClick={() => setEditing(null)}>{t('common.cancel')}</button>
      </div>
      {save.error && <Failure message={t('anchored.noteSaveFailed')} error={save.error} />}
    </form>
  );
  return (
    <section className="anchor-notes" aria-label={t('anchored.notes')}>
      {own.map(note => (
        <article key={note.id} className="anchor-note" data-note={note.id}>
          <header className="anchor-card-head">
            <span className="ref-badge joined">{t('anchored.manualNote')}</span>
            <em>{note.author === me?.id ? t('anchored.you') : note.author_name || t('anchored.aMember')}</em>
            <time dateTime={note.updated_at}>{when(note.updated_at)}</time>
          </header>
          {editing === note.id ? form(note.id) : (
            <>
              <p className="anchor-note-body">{note.body}</p>
              {/* Only its author changes or removes a note. */}
              {note.author === me?.id && (
                <div className="anchor-note-actions">
                  <button className="ghost mini" onClick={() => open(note.id, note.body)}>{t('common.edit')}</button>
                  <button className="ghost mini" disabled={remove.isPending} onClick={() => remove.mutate({ repoId: repo.id, noteId: note.id })}>{t('common.delete')}</button>
                </div>
              )}
            </>
          )}
        </article>
      ))}
      {remove.error && <Failure message={t('anchored.noteDeleteFailed')} error={remove.error} />}
      {canAdd && editing !== 'new' && (
        <p className="anchor-note-hint">
          {t('anchored.noteHint')} <button className="ghost mini" onClick={() => open('new', '')}>{t('anchored.writeNote')}</button>
        </p>
      )}
      {editing === 'new' && form()}
    </section>
  );
}

/** Commits in a detail pane: each with the segments that end at it, or that it has none. */
function CommitRefs({ shas, index, href }: { shas: string[]; index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  return (
    <ul className="anchor-refs">
      {shas.map(sha => {
        const commit = index.commitBySha.get(sha);
        return (
          <li key={sha}>
            <AppLink href={href({ kind: 'commit', sha })}><code>{anchoredShortSha(sha)}</code></AppLink>{' '}
            <span>{commit?.subject}</span>{' '}
            {commit?.links.length
              ? commit.links.map(link => (
                <AppLink key={`${link.provider}:${link.session_id}#${link.segment_no}`} className="ref-badge"
                  title={[sessionTitle(index.sessions.get(anchoredKey(link.provider, link.session_id)), t), link.session_id].filter(Boolean).join(' · ')}
                  href={href({ kind: 'session', provider: link.provider, id: link.session_id, segment: link.segment_no })}>
                  {ANCHORED_PROVIDERS[link.provider]?.name ?? link.provider} {anchoredShortId(link.session_id)} · {t('anchored.segmentNo', { no: link.segment_no })}
                </AppLink>
              ))
              : <span className="anchor-none">{t('anchored.noContext')}</span>}
          </li>
        );
      })}
    </ul>
  );
}

function PullLink({ pull, href }: { pull: RemotePull; href: AnchoredHref }) {
  return <AppLink className="ref-badge" href={href({ kind: 'pull', number: pull.number })} title={pull.title}>#{pull.number}</AppLink>;
}

/** What lies between the commit chosen to compare with and the opened one: its commits, newest first, each with the segments that explain it. */
function Compare({ index, base, sha, href }: { index: AnchoredIndex; base: string; sha: string; href: AnchoredHref }) {
  const t = useT();
  if (base === sha) return <p className="anchor-card-meta anchor-compare-pick">{t('anchored.comparePick')}</p>;
  const range = anchoredCompare(index, base, sha);
  return (
    <section className="anchor-use anchor-compare" aria-label={t('anchored.compare')}>
      <h6>
        {t('anchored.compare')}: <AppLink href={href({ kind: 'commit', sha: base, base })}><code>{anchoredShortSha(base)}</code></AppLink> → <code>{anchoredShortSha(sha)}</code>
        {range.comparable && <span className="anchor-card-meta"> · {t('anchored.compareCount', { count: range.shas.length })}</span>}
      </h6>
      {!range.comparable ? <p className="anchor-card-meta">{t('anchored.compareUnknown')}</p>
        : range.shas.length === 0 ? <p className="anchor-card-meta">{t('anchored.compareNone')}</p>
          : <CommitRefs shas={range.shas} index={index} href={href} />}
      {range.comparable && !range.complete && <p className="anchor-card-meta">{t('anchored.compareIncomplete')}</p>}
    </section>
  );
}

/** Why a commit has no session: where it was pushed from, in a sentence. The reader's own computers it names can be renamed. */
function OriginNote({ origin }: { origin: CommitOrigin }) {
  const t = useT();
  const text = useCollectorText();
  const state = originNoteState(origin);
  const named = state === 'unknown' ? origin.waiting : state === 'no_cxt_silent' ? origin.silent : origin.collector ? [origin.collector] : [];
  const who = (collector: PushCollector | undefined) => [collector?.by, text(collector)].filter(Boolean).join(' · ');
  const { write } = useContext(CollectorNaming);
  const own = named.filter(collector => mayRename(collector, write));
  return (
    <div className="anchor-origin-note">
      <p className="anchor-card-meta" data-origin-note={state}>
        {t(`anchored.originDetail_${state}`, {
          who: state === 'unknown' || state === 'no_cxt_silent' ? named.map(who).join(', ') : who(origin.collector),
          until: when(origin.push.wait_until, true),
        })}
        {origin.push.claimed_at && <> {t('anchored.originTimes')} <time dateTime={origin.push.at}>{when(origin.push.at, true)}</time> → <time dateTime={origin.push.claimed_at}>{when(origin.push.claimed_at, true)}</time></>}
        {state === 'cxt_error' && origin.collector?.run_error ? <> {origin.collector.run_error}</> : null}
      </p>
      {own.length > 0 && (
        <ul className="anchor-origin-own">
          {own.map(collector => <li key={collector.id}><CollectorName collector={collector} /></li>)}
        </ul>
      )}
    </div>
  );
}

function CommitDetail({ repo, index, notes, sha, base, href, onHighlight, origin }: {
  repo: Repo; index: AnchoredIndex; notes: AnchoredNote[]; sha: string; href: AnchoredHref; onHighlight: (shas: string[]) => void;
  /** Where the commit was pushed from, when the server knows. */
  origin?: CommitOrigin;
  /** The commit this one is compared with, when one was chosen. */
  base?: string;
}) {
  const t = useT();
  const commit: AnchoredCommitRow | undefined = index.commitBySha.get(sha);
  // The reports name the commit a session made; a copy on the remote leads back to it.
  const made = [...new Set((commit?.links ?? []).map(link => link.copyOf ?? sha))];
  const revisions = (commit?.links ?? []).map(link => `${anchoredKey(link.provider, link.session_id)}@${index.sessions.get(anchoredKey(link.provider, link.session_id))?.revision ?? 0}`).join(',');
  // A commit no segment ends at has nothing to read.
  const segmentsQ = useAnchoredCommit(repo.id, made[0] ?? null, revisions);
  const summariesQ = useAnchoredCommitSummaries(repo.id, made[0] ?? null, revisions);
  const merged = commit?.merged !== undefined ? index.pulls.find(pull => pull.number === commit.merged) : undefined;
  return (
    <>
      <h5 className="anchor-detail-title">
        {commit?.subject || t('anchored.noSubject')} <code>{anchoredShortSha(sha)}</code>
      </h5>
      {commit && (
        <p className="anchor-card-meta">
          {commit.author && <><em>{commit.author}</em> · </>}
          {commit.at && <time dateTime={commit.at}>{when(commit.at)}</time>}
          {index.remoteRead && !commit.remote && <> · {t('anchored.notPushed')}</>}
          {(commit.heads.length > 0 || commit.pulls.length > 0) && ' · '}
          {commit.heads.map(name => <AppLink key={name} className="ref-badge branch" href={href({ kind: 'branch', name })}>{name}</AppLink>)}
          {commit.pulls.map(number => index.pulls.find(pull => pull.number === number)).map(pull => pull && <PullLink key={pull.number} pull={pull} href={href} />)}
        </p>
      )}
      {commit?.mergeKind && commit.merged !== undefined && (
        <p className="anchor-card-meta" data-merge={commit.mergeKind}>
          {t(commit.mergeKind === 'rebase' ? 'anchored.mergedRebase' : 'anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}
        </p>
      )}
      {commit && (commit.rebasedAs || commit.pickedAs?.length || commit.pickedFrom || commit.earlier?.length) && (
        <p className="anchor-card-meta anchor-relations"><CopyRelations commit={commit} href={href} detail /></p>
      )}
      <div className="anchor-compare-bar">
        {base
          ? <AppLink className="ghost mini" href={href({ kind: 'commit', sha })}>{t('anchored.compareClear')}</AppLink>
          : <AppLink className="ghost mini" href={href({ kind: 'commit', sha, base: sha })}>{t('anchored.compareSet')}</AppLink>}
        <ForkBox sha={sha} sessions={(commit?.links ?? []).map(link => ({ provider: link.provider, id: link.session_id, at: link.copyOf ?? sha }))} />
      </div>
      {base && <Compare index={index} base={base} sha={sha} href={href} />}
      {(commit?.links.length ?? 0) === 0 && <p className="empty-box">{t(merged ? 'anchored.mergeSessionsBelow' : 'anchored.noContext')}</p>}
      {(commit?.links.length ?? 0) === 0 && !merged && origin && <OriginNote origin={origin} />}
      <ul className="anchor-cards">
        {(commit?.links ?? []).map(link => {
          const key = anchoredKey(link.provider, link.session_id);
          const summary = index.sessions.get(key);
          if (!summary) return null;
          const range = link.copyOf && link.copyOf !== made[0] ? undefined
            : segmentsQ.data?.find(entry => entry.provider === link.provider && entry.session_id === link.session_id)?.segment;
          const shared = anchoredSegmentCommits(summary, link.segment_no);
          const spawned = (index.children.get(key) ?? []).filter(child => child.spawned_in?.segment_no === link.segment_no);
          return (
            <li key={`${key}#${link.segment_no}`} className="anchor-card" tabIndex={0} data-segment={`${key}#${link.segment_no}`}
              onMouseEnter={() => onHighlight(shared)} onMouseLeave={() => onHighlight([])} onFocus={() => onHighlight(shared)} onBlur={() => onHighlight([])}>
              <SessionCard summary={summary} index={index} href={href} selection={{ kind: 'session', provider: link.provider, id: link.session_id, segment: link.segment_no }}>
                <p className="anchor-card-meta">
                  <span title={t(`anchored.rule_${link.rule}`)}>{t('anchored.segmentOf', { no: link.segment_no, total: summary.segments })}</span>
                  {link.copyOf && <> · {t('anchored.copyOf')} <code>{anchoredShortSha(link.copyOf)}</code></>}
                  {range && <> · {t('anchored.commandCount', { count: range.commands })}</>}
                  {range?.started_at && <> · <time dateTime={range.started_at}>{when(range.started_at, true)}</time></>}
                  {range?.ended_at && <> – <time dateTime={range.ended_at}>{when(range.ended_at, true)}</time></>}
                  {link.origin && <> · <WorkedIn origin={link.origin} /></>}
                </p>
                {link.madeBy && link.madeBy !== link.origin?.session && <p className="anchor-card-meta"><MadeBySession session={link.madeBy} /></p>}
                {shared.length > 1 && (
                  <p className="anchor-card-meta">
                    {t('anchored.sharedCommits')}{' '}
                    {shared.filter(other => other !== (link.copyOf ?? sha)).map(other => (
                      <AppLink key={other} href={href({ kind: 'commit', sha: other })}><code>{anchoredShortSha(other)}</code></AppLink>
                    ))}
                  </p>
                )}
                {spawned.length > 0 && (
                  <>
                    <p className="anchor-card-meta">{t('anchored.spawnedHere')}</p>
                    <SessionLinks sessions={spawned} index={index} href={href} />
                  </>
                )}
                <SummaryBox summary={summariesQ.data?.find(entry => entry.provider === link.provider && entry.session_id === link.session_id && entry.commit === (link.copyOf ?? sha))} />
              </SessionCard>
            </li>
          );
        })}
      </ul>
      {segmentsQ.error && <Failure message={t('anchored.segmentsFailed')} error={segmentsQ.error} retry={() => void segmentsQ.refetch()} />}
      {merged && (
        <section className="anchor-use">
          <h6>{t('anchored.mergedPull')} <PullLink pull={merged} href={href} /> <span className="anchor-card-meta">{merged.title}</span></h6>
          <CommitRefs shas={[...merged.commits].reverse()} index={index} href={href} />
        </section>
      )}
      {/* A merge commit is explained by the commits it merged. */}
      <Notes repo={repo} notes={notes} target={{ kind: 'commit', commit: sha }} canAdd={(commit?.links.length ?? 0) === 0 && !merged} />
    </>
  );
}

/**
 * Starting new work from a commit. A browser cannot make a branch or write a session file on the reader's computer, so
 * this shows the two commands that do: a Git branch at the commit, and, for each session a segment of which ends
 * here, a new session of the tool that continues that conversation up to the commit. A session is named with the commit
 * its own report names, which for a copy on the remote is the commit it was copied from.
 */
function ForkBox({ sha, sessions }: { sha: string; sessions: { provider: string; id: string; at: string }[] }) {
  const t = useT();
  const seen = new Set<string>();
  const continued = sessions.filter(session => {
    const key = `${session.provider}:${session.id}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  return (
    <details className="anchor-fork" data-fork={sha}
      onToggle={(event) => { if (event.currentTarget.open) track('fork_started', { has_conversations: continued.length > 0 }); }}>
      <summary className="ghost mini">{t('anchored.fork')}</summary>
      <p className="anchor-card-meta">{t('anchored.forkLead')}</p>
      <p className="anchor-card-meta">{t('anchored.forkBranch')}</p>
      <pre className="anchor-fork-command" onCopy={() => track('fork_completed', { fork_kind: 'branch' })}><code>{`cxt segments fork --at ${sha} --branch <name>`}</code></pre>
      {continued.length > 0 && <p className="anchor-card-meta">{t('anchored.forkConversation')}</p>}
      {continued.map(session => (
        <pre key={`${session.provider}:${session.id}`} className="anchor-fork-command" onCopy={() => track('fork_completed', { fork_kind: 'conversation' })}><code>{`cxt segments fork ${session.provider} ${session.id} --at ${session.at}`}</code></pre>
      ))}
    </details>
  );
}

/** What the session's CLI wrote down when the commit was made: what was done, what is worth keeping, what is left. */
function SummaryBox({ summary }: { summary?: AnchoredSummary }) {
  const t = useT();
  if (!summary) return null;
  const { summary: text, key_facts: facts, open_tasks: tasks } = summary.body;
  return (
    <details className="memory-box anchor-summary" data-summary={`${summary.provider}:${summary.session_id}`}>
      <summary className="label">◆ {t('anchored.summary')}</summary>
      {text.trim() && <section className="memory-section"><Markdown text={text} /></section>}
      {facts.length > 0 && (
        <section className="memory-section">
          <h4 className="memory-section-label">{t('anchored.summaryFacts')}</h4>
          <ul>{facts.map((fact, at) => <li key={at}>{fact}</li>)}</ul>
        </section>
      )}
      {tasks.length > 0 && (
        <section className="memory-section">
          <h4 className="memory-section-label">{t('anchored.summaryTasks')}</h4>
          <ul className="tasks">{tasks.map((task, at) => <li key={at}>{task}</li>)}</ul>
        </section>
      )}
    </details>
  );
}

/** Where a hit leads: the pull request, branch, commit, part of a session, or what a note was written about. */
function hitSelection(hit: AnchoredSearchHit): AnchoredSelection | undefined {
  if (hit.kind === 'pull' && hit.pull) return { kind: 'pull', number: hit.pull };
  if (hit.kind === 'branch' && hit.branch) return { kind: 'branch', name: hit.branch };
  if (hit.kind === 'commit' && hit.commit) return { kind: 'commit', sha: hit.commit };
  if (hit.kind === 'segment' && hit.provider && hit.session_id) {
    return { kind: 'session', provider: hit.provider, id: hit.session_id, ...(hit.segment_no ? { segment: hit.segment_no } : hit.rest ? { rest: true as const } : {}),
      ...(hit.event !== undefined ? { event: hit.event } : {}) };
  }
  const target = hit.kind === 'note' ? hit.target : undefined;
  if (target?.kind === 'commit') return { kind: 'commit', sha: target.commit };
  if (target?.kind === 'branch') return { kind: 'branch', name: target.branch };
  if (target?.kind === 'worktree') return { kind: 'worktree', name: target.worktree, ...(target.machine ? { machine: target.machine } : {}) };
  return undefined;
}

/** What the query was found in. Every hit begins with what it is: a pull request, a branch, a commit, a segment or a note. */
function SearchResults({ repo, query, href, index }: { repo: Repo; query: string; href: AnchoredHref; index: AnchoredIndex }) {
  const t = useT();
  const searchQ = useAnchoredSearch(repo.id, query);
  const hits = searchQ.data?.hits ?? [];
  return (
    <section className="anchor-detail" aria-label={t('anchored.searchResults', { query })}>
      <h5 className="anchor-detail-title">{t('anchored.searchResults', { query })}</h5>
      {query.trim().length < 2 && <p className="empty-box">{t('anchored.searchShort')}</p>}
      {searchQ.isLoading && <div className="skel" role="status" aria-label={t('anchored.loading')} style={{ height: 60 }} />}
      {searchQ.error && <Failure message={t('anchored.searchFailed')} error={searchQ.error} retry={() => void searchQ.refetch()} />}
      {searchQ.data && hits.length === 0 && <p className="empty-box">{t('anchored.searchNone')}</p>}
      <ul className="anchor-refs anchor-hits">
        {hits.map((hit, at) => {
          const selection = hitSelection(hit);
          // A part of a conversation is named by its session, as the session's report names it, and the part.
          const session = hit.kind === 'segment' && hit.provider && hit.session_id ? index.sessions.get(anchoredKey(hit.provider, hit.session_id)) : undefined;
          // A hit past the last commit of a session that never made one is in its only part: say so, as the session page does.
          const part = hit.segment_no ? t('anchored.segmentNo', { no: hit.segment_no })
            : session && session.commits.length === 0 ? t('anchored.noCommitYet') : t('anchored.afterLastCommit');
          const where = hit.kind === 'pull' ? `#${hit.pull}`
            : hit.kind === 'commit' && hit.commit ? anchoredShortSha(hit.commit)
            : hit.kind === 'segment' && hit.session_id ? `${sessionTitle(session, t) ?? anchoredShortId(hit.session_id)} · ${part}`
            : hit.kind === 'note' && hit.target ? hit.target.kind === 'commit' ? anchoredShortSha(hit.target.commit) : hit.target.kind === 'branch' ? hit.target.branch : hit.target.worktree
            : '';
          // A part of a conversation is titled by who said it, in the words its rows use: the person is 'user', the
          // agent's own answer is the coding tool's name, and another agent's message is 'agent'. The server also names
          // the coding tool's notice and a summary of an earlier context (a compaction summary, or a summary cxt seeded),
          // and an older server calls a notice by its role.
          const title = hit.kind !== 'segment' ? hit.title
            : hit.title === 'assistant' ? ANCHORED_PROVIDERS[hit.provider as keyof typeof ANCHORED_PROVIDERS]?.name ?? t('anchored.roleAssistant')
            : hit.title === 'agent' ? t('anchored.agentRole')
            : ['notice', 'system', 'developer'].includes(hit.title) ? t('anchored.noticeRole')
            : hit.title === 'summary' ? t('anchored.summaryRole') : hit.title === 'user' ? t('anchored.roleUser') : hit.title;
          // A part of a session is named in words; a pull request, commit, branch or worktree by its code name.
          const label = hit.kind === 'segment' && session ? <span className="anchor-hit-name">{where}</span> : <code>{where || title}</code>;
          return (
            <li key={`${hit.kind}:${at}`} data-hit={hit.kind}>
              <span className={`ref-badge hit-${hit.kind}`}>{t(`anchored.hit_${hit.kind}`)}</span>{' '}
              {selection ? <AppLink href={href(selection)} title={hit.session_id}>{label}</AppLink> : label}{' '}
              {where && title && <span>{title}</span>}
              {hit.at && <span className="anchor-hit-time"> · <time dateTime={hit.at}>{when(hit.at, true)}</time></span>}
              {hit.snippet && (
                <p className="anchor-card-meta">
                  {anchoredSnippet(hit.snippet, query).map((piece, at) => (piece.found ? <mark key={at}>{piece.text}</mark> : <span key={at}>{piece.text}</span>))}
                </p>
              )}
            </li>
          );
        })}
      </ul>
      {searchQ.data?.truncated && <p className="anchor-card-meta">{t('anchored.searchTruncated')}</p>}
    </section>
  );
}

/** The archived sessions: the only place they are listed. Each is opened from here and read as far as the reader may. */
function ArchivedDetail({ index, href }: { index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const sessions = [...index.archived.values()];
  return (
    <section className="anchor-detail" aria-label={t('anchored.archivedSessions')}>
      <h5 className="anchor-detail-title">{t('anchored.archivedSessions')}</h5>
      <p className="anchor-card-meta">{t('anchored.archivedLead')}</p>
      {sessions.length === 0 ? <p className="anchor-nav-empty">{t('anchored.archivedEmpty')}</p> : (
        <ul className="anchor-archived">
          {sessions.map(session => (
            <li key={anchoredKey(session.provider, session.session_id)}>
              <ProviderMark provider={session.provider} />{' '}
              <SessionName summary={session} href={href({ kind: 'session', provider: session.provider, id: session.session_id })} />
              <span className="anchor-card-meta">
                {session.shared && <> · {session.uploader_name || t('anchored.aMember')}</>}
                {session.archived_at && <> · {t('anchored.archivedOn')} <time dateTime={session.archived_at}>{when(session.archived_at)}</time></>}
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** How many root sessions' work the list of work before a push shows before the rest are asked for. */
const HELD_GROUPS_SHOWN = 20;
/** How many of one root session's commits, and of its parts not committed yet, the list shows before the rest are asked for. */
const HELD_COMMITS_SHOWN = 5;
const HELD_PARTS_SHOWN = 10;

/**
 * The caller's own work the team cannot read yet, one card per root session: the commits the remote lacks, which a push
 * opens, and the parts not committed yet, which open once committed and pushed, with the sub-sessions that open with
 * each. What the server opens without having stored it is said apart, as the server's problem, and what was set aside
 * for two weeks is folded away; neither is counted.
 */
function HeldDetail({ index, href }: { index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const { groups, stale, stuck } = index.held;
  const items = (list: AnchoredHeldGroup[]) => list.reduce((sum, group) => sum + group.entries.length, 0);
  return (
    <section className="anchor-detail" aria-label={t('anchored.held')}>
      <h5 className="anchor-detail-title">{t('anchored.held')}</h5>
      {/* A server from before the marks lists everything that is not pushed, open or not; the lead says only that. */}
      <p className="anchor-card-meta">{t(index.held.marked ? 'anchored.heldLead' : 'anchored.heldLeadUnmarked')}</p>
      {!index.remoteRead && <p className="anchor-card-meta">{t('anchored.remoteNotRead')}</p>}
      {stuck.length > 0 && (
        <div className="anchor-notice anchor-held-stuck" role="status" data-held="stuck">
          <p>{t('anchored.heldStuckLead')}</p>
          <details>
            <summary>{t('anchored.heldStuck')} <span className="count-badge">{items(stuck)}</span></summary>
            <HeldGroups groups={stuck} index={index} href={href} stuck />
          </details>
        </div>
      )}
      {groups.length === 0 ? <p className="empty-box">{t('anchored.heldEmpty')}</p> : <HeldGroups groups={groups} index={index} href={href} />}
      {stale.length > 0 && (
        <details className="anchor-held-fold" data-held="stale">
          <summary>{t('anchored.heldStale')} <span className="count-badge">{items(stale)}</span></summary>
          <p className="anchor-card-meta">{t('anchored.heldStaleLead')}</p>
          <HeldGroups groups={stale} index={index} href={href} />
        </details>
      )}
    </section>
  );
}

function HeldGroups({ groups, index, href, stuck = false }: {
  groups: AnchoredHeldGroup[]; index: AnchoredIndex; href: AnchoredHref;
  /** The list of what the server opens without having stored it, whose commits can be on GitHub. */
  stuck?: boolean;
}) {
  const t = useT();
  const [shown, setShown] = useState(HELD_GROUPS_SHOWN);
  return (
    <>
      <ul className="anchor-cards anchor-held">
        {groups.slice(0, shown).map(group => <HeldGroupCard key={group.root} group={group} index={index} href={href} stuck={stuck} />)}
      </ul>
      {groups.length > shown && (
        <button type="button" className="ghost" onClick={() => setShown(shown + HELD_GROUPS_SHOWN)}>
          {t('anchored.showMore', { count: Math.min(HELD_GROUPS_SHOWN, groups.length - shown) })}
        </button>
      )}
    </>
  );
}

/** One root session's work in the list: its commits the remote lacks, then its parts not committed yet. */
function HeldGroupCard({ group, index, href, stuck }: { group: AnchoredHeldGroup; index: AnchoredIndex; href: AnchoredHref; stuck: boolean }) {
  const t = useT();
  const [allCommits, setAllCommits] = useState(false);
  const [allParts, setAllParts] = useState(false);
  const root = index.sessions.get(group.root);
  const commits = group.entries.filter(entry => entry.kind === 'commit');
  const parts = group.entries.filter(entry => entry.kind === 'part');
  const listed = allCommits ? commits : commits.slice(0, HELD_COMMITS_SHOWN);
  // What is still being worked on comes first, so it stays in sight.
  const listedParts = allParts ? parts : parts.slice(0, HELD_PARTS_SHOWN);
  const items = (
    <>
      {commits.length > 0 && (
        <section className="anchor-held-items">
          <h6>{t(stuck ? 'anchored.heldCommitsStuck' : 'anchored.heldCommits')} <span className="count-badge">{commits.length}</span></h6>
          <ul className="anchor-refs">
            {listed.map(entry => <HeldCommit key={`${entry.class}:${entry.partial ? 'in-part:' : ''}${entry.sha}`} entry={entry} index={index} href={href} />)}
          </ul>
          {listed.length < commits.length && (
            <button type="button" className="ghost mini" onClick={() => setAllCommits(true)}>{t('anchored.showMore', { count: commits.length - listed.length })}</button>
          )}
        </section>
      )}
      {parts.length > 0 && (
        <section className="anchor-held-items">
          <h6>{t('anchored.heldUncommitted')} <span className="count-badge">{parts.length}</span></h6>
          <ul className="anchor-refs">
            {listedParts.map(entry => <HeldPart key={entry.key} entry={entry} index={index} href={href} root={entry.key === group.root} />)}
          </ul>
          {listedParts.length < parts.length && (
            <button type="button" className="ghost mini" onClick={() => setAllParts(true)}>{t('anchored.showMore', { count: parts.length - listedParts.length })}</button>
          )}
        </section>
      )}
    </>
  );
  return (
    <li className="anchor-card" data-held-root={group.root}>
      {root ? <SessionCard summary={root} index={index} href={href} selection={{ kind: 'session', provider: root.provider, id: root.session_id }}>{items}</SessionCard> : items}
    </li>
  );
}

function HeldCommit({ entry, index, href }: { entry: AnchoredHeldEntry; index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const sha = entry.sha!;
  return (
    <li data-held-commit={sha} data-held-class={entry.class}>
      <AppLink href={href({ kind: 'commit', sha })}><code>{anchoredShortSha(sha)}</code></AppLink>{' '}
      <span>{index.commitBySha.get(sha)?.subject}</span>{' '}
      {entry.links.map(link => {
        const summary = index.sessions.get(link.key);
        return summary && (
          <AppLink key={`${link.key}#${link.segment}`} className="ref-badge" title={[sessionTitle(summary, t), summary.session_id].filter(Boolean).join(' · ')}
            href={href({ kind: 'session', provider: summary.provider, id: summary.session_id, segment: link.segment })}>
            {ANCHORED_PROVIDERS[summary.provider]?.name ?? summary.provider} {anchoredShortId(summary.session_id)} · {t('anchored.segmentNo', { no: link.segment })}
          </AppLink>
        );
      })}
      {entry.partial && <p className="anchor-card-meta" data-held-partial="">{t('anchored.heldPartialSome')}</p>}
      <HeldSubs keys={entry.subs} index={index} href={href} />
    </li>
  );
}

/** A part after the last commit in the list. The root session's own part is named by the card it is on. */
function HeldPart({ entry, index, href, root }: { entry: AnchoredHeldEntry; index: AnchoredIndex; href: AnchoredHref; root: boolean }) {
  const t = useT();
  const summary = index.sessions.get(entry.key);
  const part = summary?.uncommitted;
  if (!summary || !part) return null;
  const partial = entry.partial;
  const rest = href({ kind: 'session', provider: summary.provider, id: summary.session_id, rest: true });
  const working = entry.class === 'in-progress' && <span className="ref-badge pending">{t('anchored.heldStillWorking')}</span>;
  const extent = (
    <>
      {t('anchored.commandCount', { count: part.commands })}
      {part.started_at && <> · <time dateTime={part.started_at}>{when(part.started_at, true)}</time></>}
      {part.ended_at && <> – <time dateTime={part.ended_at}>{when(part.ended_at, true)}</time></>}
    </>
  );
  return (
    <li data-held-part={entry.key} data-held-class={entry.class}>
      {root ? (
        <><AppLink href={rest}>{t('anchored.afterLastCommit')}</AppLink> · {extent} {working}</>
      ) : (
        <>
          <ProviderMark provider={summary.provider} />{' '}
          <SessionName summary={summary} href={rest} />
          {summary.sub && <span className="ref-badge">{t('anchored.subSession')}</span>}
          {working}
          <p className="anchor-card-meta">{t('anchored.afterLastCommit')} · {extent}</p>
        </>
      )}
      {part.places.length > 0 && (
        <p className="anchor-card-meta">
          {part.places.map((place, at) => (
            <span key={at}>
              {place.worktree && <>{t('anchored.worktreeTitle')} <code>{place.worktree}</code> </>}
              {place.branch && <AppLink className="ref-badge branch" href={href({ kind: 'branch', name: place.branch })}>{place.branch}</AppLink>}{' '}
            </span>
          ))}
        </p>
      )}
      {partial && (
        <p className="anchor-card-meta" data-held-partial={partial.unstored ? 'unstored' : ''}>
          {partial.unstored ? (partial.turns ? t('anchored.heldPartialUnstored', { count: partial.turns }) : t('anchored.heldPartialUnstoredRest'))
            : partial.turns ? t('anchored.heldPartial', { count: partial.turns }) : t('anchored.heldPartialSome')}
        </p>
      )}
      <HeldSubs keys={entry.subs} index={index} href={href} />
    </li>
  );
}

/** The sub-sessions that open with one item of the list, folded away. */
function HeldSubs({ keys, index, href }: { keys: string[]; index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const sessions = keys.map(key => index.sessions.get(key)).filter((summary): summary is AnchoredSessionSummary => Boolean(summary));
  if (sessions.length === 0) return null;
  return (
    <details className="anchor-held-subs" data-held-subs={sessions.length}>
      <summary>{t('anchored.heldWithParent', { count: sessions.length })}</summary>
      <SessionLinks sessions={sessions} index={index} href={href} />
    </details>
  );
}

function UncommittedCards({ keys, index, href }: { keys: string[]; index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  return (
    <ul className="anchor-cards">
      {keys.map(key => {
        const summary = index.sessions.get(key);
        if (!summary) return null;
        const part = summary.uncommitted;
        return (
          <li key={key} className="anchor-card">
            <SessionCard summary={summary} index={index} href={href} selection={{ kind: 'session', provider: summary.provider, id: summary.session_id, rest: true }}>
              {part && (
                <p className="anchor-card-meta">
                  {t('anchored.afterLastCommit')} · {t('anchored.commandCount', { count: part.commands })}
                  {part.started_at && <> · <time dateTime={part.started_at}>{when(part.started_at, true)}</time></>}
                  {part.ended_at && <> – <time dateTime={part.ended_at}>{when(part.ended_at, true)}</time></>}
                </p>
              )}
            </SessionCard>
          </li>
        );
      })}
    </ul>
  );
}

function BranchUse({ repo, name, use, index, notes, href, earlier, explained, onRemote = false }: {
  repo: Repo; name: string; use: AnchoredBranchUse; index: AnchoredIndex; notes: AnchoredNote[]; href: AnchoredHref; earlier: boolean; explained: boolean;
  /** GitHub lists the branch now, though the ledger holds no lifetime of it yet. */
  onRemote?: boolean;
}) {
  const t = useT();
  const lifetime = use.lifetime;
  const none = use.sessions.length === 0 && !explained;
  return (
    <section className="anchor-use">
      <h6>
        {earlier ? t('anchored.earlierUse') : t('anchored.currentUse')}{' '}
        {lifetime ? (
          <span className="anchor-card-meta">
            <time dateTime={lifetime.opened_at}>{when(lifetime.opened_at)}</time>
            {lifetime.closed_at && <> – <time dateTime={lifetime.closed_at}>{when(lifetime.closed_at)}</time></>}
          </span>
        ) : onRemote ? null : (
          <span className="anchor-card-meta">{t('anchored.notOnRemote')}</span>
        )}
      </h6>
      {none && <p className="empty-box">{t('anchored.noContext')}</p>}
      {use.sessions.length > 0 && <p className="anchor-card-meta">{t('anchored.branchLead')}</p>}
      <UncommittedCards keys={use.sessions} index={index} href={href} />
      <Notes repo={repo} notes={notes} target={{ kind: 'branch', branch: name, ...(lifetime ? { ledger_id: lifetime.ledger_id } : {}) }} canAdd={none} />
    </section>
  );
}

function BranchDetail({ repo, index, notes, name, href }: { repo: Repo; index: AnchoredIndex; notes: AnchoredNote[]; name: string; href: AnchoredHref }) {
  const t = useT();
  const branch = index.branches.find(row => row.name === name);
  const commits = anchoredBranchCommits(index, name);
  const explained = commits.shas.some(sha => (index.commitBySha.get(sha)?.links.length ?? 0) > 0);
  // The name as it is now is left out when it holds nothing of its own: a branch merged and deleted, or one on GitHub
  // whose commits above already say what explains them. Its earlier uses still show.
  const current = branch && (branch.current.lifetime || (branch.head && !explained) || branch.current.sessions.length > 0
    || anchoredNotesFor(notes, { kind: 'branch', branch: name }).length > 0 || branch.earlier.length === 0);
  return (
    <>
      <h5 className="anchor-detail-title">
        {t('anchored.branchTitle')} <code>{name}</code> {branch?.pulls.map(pull => <PullLink key={pull.number} pull={pull} href={href} />)}
      </h5>
      {commits.shas.length > 0 && (
        <section className="anchor-use">
          <h6>{commits.pull ? t('anchored.pullCommits', { number: commits.pull.number }) : t('anchored.branchCommits', { base: index.defaultBranch })}</h6>
          <CommitRefs shas={commits.shas} index={index} href={href} />
          {!commits.complete && <p className="anchor-card-meta">{t('anchored.commitsIncomplete')}</p>}
        </section>
      )}
      {(!branch || (!current && branch.earlier.length === 0)) && <p className="empty-box">{t('anchored.noContext')}</p>}
      {branch && current && <BranchUse repo={repo} name={name} use={branch.current} index={index} notes={notes} href={href} earlier={false} explained={explained} onRemote={Boolean(branch.head)} />}
      {branch?.earlier.map(use => <BranchUse key={use.lifetime!.ledger_id} repo={repo} name={name} use={use} index={index} notes={notes} href={href} earlier explained={false} />)}
    </>
  );
}

function WorktreeDetail({ repo, index, notes, name, machine, href }: {
  repo: Repo; index: AnchoredIndex; notes: AnchoredNote[]; name: string; machine: string; href: AnchoredHref;
}) {
  const t = useT();
  const worktree = index.worktrees.find(row => row.name === name && row.machine === machine);
  const sessions = worktree?.sessions ?? [];
  return (
    <>
      <h5 className="anchor-detail-title">
        {t('anchored.worktreeTitle')} <code>{name}</code> {machine && <em>{computerText(machine, undefined, t('anchored.aMember'), t)}</em>}{' '}
        {worktree?.removed && <span className="ref-badge archived">{t('anchored.removedWorktree')}</span>}
      </h5>
      {worktree?.current && (
        <p className="anchor-card-meta">
          {t('anchored.checkedOut')} <AppLink className="ref-badge branch" href={href({ kind: 'branch', name: worktree.current })}>{worktree.current}</AppLink>
        </p>
      )}
      <p className="anchor-card-meta">{t('anchored.worktreeLead')}</p>
      {worktree && worktree.branches.length > 0 && (
        <p className="anchor-card-meta">
          {t('anchored.branches')}:{' '}
          {worktree.branches.map(branch => (
            <AppLink key={branch} className="ref-badge branch" href={href({ kind: 'branch', name: branch })}>{branch}</AppLink>
          ))}
        </p>
      )}
      {sessions.length === 0 && <p className="empty-box">{t('anchored.noContext')}</p>}
      <UncommittedCards keys={sessions} index={index} href={href} />
      <Notes repo={repo} notes={notes} target={{ kind: 'worktree', worktree: name, ...(machine ? { machine } : {}) }} canAdd={sessions.length === 0} />
    </>
  );
}

function PullDetail({ repo, index, number, href, origins }: { repo: Repo; index: AnchoredIndex; number: number; href: AnchoredHref; origins: Map<string, CommitOrigin> }) {
  const t = useT();
  const pull = index.pulls.find(candidate => candidate.number === number);
  if (!pull) return <p className="empty-box">{t('anchored.pullUnknown', { number })}</p>;
  const web = gitWebUrl(repo.git_remote_url);
  // A pull request no session explains says where its newest commit was pushed from, as the graph does.
  const explained = pull.commits.some(sha => (index.commitBySha.get(sha)?.links.length ?? 0) > 0);
  const origin = explained ? undefined : commitOrigin(origins, index.commitBySha.get(pull.head_sha)?.pushHead);
  return (
    <>
      <h5 className="anchor-detail-title">
        {t('anchored.pullTitle', { number })} <span className="ref-badge">{t(`anchored.pullState_${pull.state}`)}</span>
      </h5>
      <p className="anchor-card-meta">
        {pull.title} ·{' '}
        {pull.fork ? <code>{pull.head_ref}</code> : <AppLink className="ref-badge branch" href={href({ kind: 'branch', name: pull.head_ref })}>{pull.head_ref}</AppLink>}
        {' → '}
        <AppLink className="ref-badge branch" href={href({ kind: 'branch', name: pull.base_ref })}>{pull.base_ref}</AppLink>
        {pull.merge_sha && <> · {t('anchored.mergedAs')} <AppLink href={href({ kind: 'commit', sha: pull.merge_sha })}><code>{anchoredShortSha(pull.merge_sha)}</code></AppLink></>}
        {web && <> · <a className="anchor-external" href={`${web}/pull/${pull.number}`} target="_blank" rel="noreferrer">{t('anchored.openOnGitHub')}</a></>}
      </p>
      {!explained && pull.commits.length > 0 && (
        <>
          <p className="empty-box">{t('anchored.pullNoSessions')}</p>
          {origin && <OriginNote origin={origin} />}
        </>
      )}
      <section className="anchor-use">
        <h6>{t('anchored.pullCommits', { number })}</h6>
        {pull.commits.length === 0 && <p className="empty-box">{t('anchored.noCommits')}</p>}
        <CommitRefs shas={[...pull.commits].reverse()} index={index} href={href} />
        {pull.truncated && <p className="anchor-card-meta">{t('anchored.commitsIncomplete')}</p>}
      </section>
    </>
  );
}

function AllSessions({ index, href }: { index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  return (
    <>
      <h5 className="anchor-detail-title">{t('anchored.allSessions')}</h5>
      <p className="anchor-card-meta">{t('anchored.allLead')}</p>
      <ul className="anchor-cards">
        {index.roots.map(root => {
          const key = anchoredKey(root.provider, root.session_id);
          const children = index.children.get(key) ?? [];
          return (
            <li key={key} className="anchor-card">
              <SessionCard summary={root} index={index} href={href} selection={{ kind: 'session', provider: root.provider, id: root.session_id }}>
                {children.length > 0 && (
                  <details>
                    <summary>{t('anchored.spawnedCount', { count: children.length })}</summary>
                    <SessionLinks sessions={children} index={index} href={href} />
                  </details>
                )}
              </SessionCard>
            </li>
          );
        })}
      </ul>
    </>
  );
}
