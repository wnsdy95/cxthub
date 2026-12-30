// AnchoredView — the sessions tab. On the left the caller's own work that is
// not pushed yet, the caller's worktrees, the branches and the pull requests;
// in the middle the commit graph as the
// server read it from the hosting provider, with the commits only a report
// names; on the right what the selected one holds: the segments of the
// caller's own sessions and of teammates' sessions as far as they are pushed,
// and the notes written where no session explains it.
// A session opens as its whole conversation with a divider where each
// segment begins.
import { useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import type { AnchoredNote, AnchoredSearchHit, AnchoredSessionSummary, PushCollector, Repo, RestShareState } from '../types';
import {
  useAnchoredNotes, useAnchoredSearch, useAnchoredSessions, useBranchLifetimes, useFollowViewRevision, useForgetClosed, useGitHubConnection, usePushOrigins, useRemoteGit, useReportedWorktrees, useRestShare,
} from '../hooks';
import {
  ANCHORED_PROVIDERS, anchoredBranchCommits, anchoredCompare, anchoredHeldClock, anchoredKey, anchoredNotesFor, anchoredShortId, anchoredShortSha, anchoredSnippet, buildAnchoredIndex,
  type AnchoredBefore, type AnchoredBranchUse, type AnchoredHeldEntry, type AnchoredHeldGroup, type AnchoredIndex, type AnchoredRemote,
} from '../anchoredSessions';
import { layoutGitGraph } from '../anchoredGraph';
import type { BranchFold } from '../branchFolds';
import { computerText, hiddenComputerText } from '../computerName';
import { collectorLabel, commitOrigin, ownFailingCollectors, pushOriginsByHead, waitingPushes, type CommitOrigin } from '../pushOrigins';
import { anyShown, commitMark, listedMark, sessionMark, withoutTeammates, type RestShareOffer } from '../restShare';
import { closedHit, shownNow } from '../shownAnswers';
import { showsPage } from '../onDemand';
import { gitWebUrl } from '../urls';
import { when } from '../timeFormat';
import { NARROW_REPOSITORY, useMediaQuery } from '../mediaQuery';
import { Rich, useT } from '../i18n';
import { useReading } from '../reading';
import { track, type SESSIONS_VIEWS } from '../telemetry/events';
import { AnchoredCommitPane } from './AnchoredCommitPane';
import { AnchoredCommits } from './AnchoredGraph';
import { ProviderMark } from './ProviderMark';
import { AnchoredMenu } from './AnchoredMenu';
import { CommitRefs, Member, Notes, OriginNote, PullLink, SessionCard, SessionLinks, SessionName, Reading, SessionsKnown, type AnchoredReading, partialTitle, restTitle, sessionTitle, type AnchoredHref } from './AnchoredParts';
import { AnchoredSessionView } from './AnchoredSessionView';
import { AppLink } from './AppLink';
import { CollectorNaming, WaitingSection, type CollectorContext } from './CollectorWaiting';
import { Failure } from './Failure';
import { KeepPlace } from './KeepPlace';
import { RestShare, ShareBadge } from './RestShare';
import { SetupSteps } from './SetupSteps';
import { WithSideMenu } from './SideMenu';
import { CommitShape, CommitsShape, PageShape, Part, ReadNoteShape, RefsShape, SessionsShape } from './RepositoryShapes';
import { Line } from './Skeleton';
import { SplitPanes } from './SplitPanes';

/** How many commits the list draws at first, and how many more each time they are asked for. */
const COMMIT_STEP = 100;
export function AnchoredView({ repo, title, member = true, manage = false, archived = false, onlyReader = false, offer, selection, href, setupAddress, strip, details }: {
  /** The repository's name, for the page's heading. */
  title: string;
  /** Notices that stand above everything on the page. */
  strip?: ReactNode;
  /** What the repository is about, as a view of its own. */
  details?: ReactNode;
  /** Not given while it is read: the page stands, and its parts wait. */
  repo?: Repo;
  selection?: AnchoredSelection; href: AnchoredHref;
  /** The address `cxt setup` connects a clone of the code repository with, shown to a member when nothing is uploaded yet. */
  setupAddress?: string;
  /** False for a reader who only views the repository: a viewer, or a visitor who is not signed in. Such a reader is shown what is pushed. */
  member?: boolean;
  /** True for a reader who manages the repository: such a reader archives and restores any member's session. */
  manage?: boolean;
  /** True for an archived repository, which takes no writes. */
  archived?: boolean;
  /** True once nobody else is known to have access: then nobody is told what others cannot read. */
  onlyReader?: boolean;
  /** Set where the reader may show teammates what is not pushed, once it is known whether there are any. */
  offer?: RestShareOffer;
}) {
  const t = useT();
  const repoId = repo?.id ?? null;
  useFollowViewRevision(repoId);
  const sessionsQ = useAnchoredSessions(repoId);
  useForgetClosed(repoId, sessionsQ.data);
  const sessions = useMemo(() => { const read = sessionsQ.data ?? []; return onlyReader ? withoutTeammates(read) : read; }, [sessionsQ.data, onlyReader]);
  const lifetimesQ = useBranchLifetimes(repoId);
  const worktreesQ = useReportedWorktrees(repoId);
  const notesQ = useAnchoredNotes(repoId);
  const remoteQ = useRemoteGit(repoId);
  // Where the pushes came from. Without an answer the commits carry no label.
  const originsQ = usePushOrigins(repoId);
  const origins = useMemo(() => pushOriginsByHead(originsQ.data), [originsQ.data]);
  const waitingCount = useMemo(() => waitingPushes(originsQ.data).pushes.length, [originsQ.data]);
  // Whether the server reads the repository on GitHub through the GitHub App. A member is told when it does not.
  const githubQ = useGitHubConnection(member ? repoId : null);
  const remote = useMemo<AnchoredRemote | undefined>(() => {
    const pages = remoteQ.data?.pages;
    if (!pages?.length) return undefined;
    return { read: Boolean(pages[0].synced_at), defaultBranch: pages[0].default_branch ?? '', branches: pages[0].branches ?? [], pulls: pages[0].pulls ?? [], commits: pages.flatMap(page => page.commits),
      complete: pages[0].complete, pushes: originsQ.data?.pushes };
  }, [remoteQ.data, originsQ.data]);
  // The time the list of work before a push is classed at. A part counts once its last record is an hour old, also
  // while the page stays open and nothing new is read: the clock moves on when time alone changes the list, at most
  // once a minute.
  const [heldNow, setHeldNow] = useState(() => Date.now());
  // What was known when the server had read everything: a push it is still reading takes none of it back.
  const settledIndex = useRef<AnchoredBefore>();
  const index = useMemo(() => buildAnchoredIndex(sessions, lifetimesQ.data ?? [], { worktrees: worktreesQ.data, remote, now: heldNow, before: settledIndex.current }),
    [sessions, lifetimesQ.data, worktreesQ.data, remote, heldNow]);
  useEffect(() => { if (remote?.complete) settledIndex.current = index.before; }, [remote, index]);
  // A collector in a cloud session is named by its session's title, as the list of sessions shows it.
  const naming = useMemo<CollectorContext>(() => ({
    repoId: repoId ?? '', title: (provider, sessionId) => sessionTitle(index, index.sessions.get(anchoredKey(provider, sessionId)), t),
    write: member && !archived, manage: manage && member && !archived,
  }), [repoId, index, t, member, manage, archived]);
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

  // What is picked, without what a reader changes inside it: how the conversation is shown, which message or segment of
  // it is open. Another pick starts at its top; a change inside it does not move the page.
  const picked = selection?.kind === 'session' ? { ...selection, event: undefined, view: undefined } : selection?.kind === 'commit' ? { kind: selection.kind, sha: selection.sha } : selection;
  const selectionKey = JSON.stringify(picked ?? null);
  // A conversation is counted once each time it is opened, not again when a message inside it is picked.
  const conversation = selection?.kind === 'session' ? selection : undefined;
  const conversationKey = conversation ? `${conversation.provider}:${conversation.id}` : '';
  const countedConversation = useRef('');
  useEffect(() => {
    if (!conversation || countedConversation.current === conversationKey) return;
    countedConversation.current = conversationKey;
    track('conversation_opened', { provider: conversation.provider, to_event: conversation.event !== undefined });
  }, [conversationKey, conversation]);
  // A change of list or commit, never the first one shown: the page view counts that. A session, a search or the repository's details is not a view.
  const view = sessionsView(!selection || (selection.kind === 'held' && !member) ? undefined : selection);
  const viewFor = useRef(view);
  useEffect(() => {
    if (viewFor.current === view) return;
    viewFor.current = view;
    if (view) track('sessions_view_changed', { selection: view });
  }, [view]);

  // The list of work before a push is a member's own; anyone else is shown every session instead.
  const asked: AnchoredSelection | undefined = selection?.kind === 'held' && !member ? { kind: 'all' } : selection;
  const [limit, setLimit] = useState(COMMIT_STEP);
  // Commits that come in between the drawn ones push none of these out of the list, nor the open one of a fold that is gone.
  const [before, setBefore] = useState(index);
  if (before !== index) {
    const place = new Map(index.listed.map((commit, at) => [commit.sha, at]));
    const drawn = before.listed.slice(0, limit), inFold = asked?.kind === 'commit' ? before.foldOf.get(asked.sha) : undefined;
    const at = Math.max(drawn.reverse().map(commit => place.get(commit.sha)).find(row => row !== undefined) ?? -1,
      asked?.kind === 'commit' && drawn.some(commit => commit.sha === inFold) ? place.get(asked.sha) ?? -1 : -1);
    if (at >= limit) setLimit(at + 1);
    setBefore(index);
  }
  const head = index.branches.find(branch => branch.name === index.defaultBranch)?.head;
  const layout = useMemo(() => layoutGitGraph(index.listed.slice(0, limit), head), [index.listed, limit, head]);
  const lanes = useMemo(() => new Map(layout.rows.map(row => [row.node.sha, row.lane])), [layout]);
  const narrow = useMediaQuery(NARROW_REPOSITORY);
  // Without a selection the newest commit is open beside the list; on a narrow screen there is only the list. A
  // repository whose commits are not known shows its sessions instead.
  // It is decided once, when the sessions and the pushed commits have both answered or failed, so that the same page opens
  // the same commit whichever comes first; it stays open when a newer commit comes in, until another view is opened.
  const [first, setFirst] = useState<string>();
  // Reading a failed answer again does not take back what was decided.
  const kept = first !== undefined && index.commitBySha.has(first);
  const settled = kept || (!sessionsQ.isPending && !remoteQ.isPending);
  const newest = kept ? first : index.listed[0]?.sha;
  const decided = asked || !settled ? undefined : newest;
  if (first !== decided) setFirst(decided);
  // Whether the sessions are known: until then no commit is said to have none.
  const known = Boolean(sessionsQ.data);
  const reading = useMemo<AnchoredReading>(() => ({ sessions: sessionsQ.isPending, authors: sessionsQ.isPending && sessionsQ.errorUpdateCount === 0, remote: remoteQ.isPending, lifetimes: lifetimesQ.isPending, worktrees: worktreesQ.isPending, origins: originsQ.isPending }),
    [sessionsQ.isPending, sessionsQ.errorUpdateCount, remoteQ.isPending, lifetimesQ.isPending, worktreesQ.isPending, originsQ.isPending]);
  useReading(Object.values(reading).some(Boolean), t('anchored.loading'));
  const share = useRestShare(repoId, asked?.kind === 'held' && offer !== undefined).data;
  const nothing = known && index.sessions.size === 0 && index.archived.size === 0;
  const shown: AnchoredSelection | undefined = asked ?? (nothing ? undefined : !settled ? undefined : newest ? narrow ? undefined : { kind: 'commit', sha: newest } : { kind: 'all' });
  // Coming back from a commit to the list on a narrow screen, the row that was open is in view again.
  const lastCommit = useRef<string>();
  const stage = useRef<HTMLDivElement>(null);
  const opened = asked?.kind === 'commit' ? asked.sha : undefined;
  const listOnly = narrow && !asked;
  // The folds a reader opened, by the commits in them, so that one stays open when a new push gives it another place or
  // more versions. The commit that is open is seen in the list: its fold opens. Only the reader closes one, and what had
  // left the fold by then does not open it when it comes back.
  const [unfolded, setUnfolded] = useState<ReadonlySet<string>>(new Set());
  const pickedInFold = shown?.kind === 'commit' && index.foldOf.has(shown.sha) ? shown.sha : undefined;
  const [lastInFold, setLastInFold] = useState<string>();
  if (lastInFold !== pickedInFold) {
    setLastInFold(pickedInFold);
    if (pickedInFold) setUnfolded(new Set([...unfolded, ...index.folds.get(index.foldOf.get(pickedInFold)!)!.shas]));
  }
  const openFolds = useMemo(() => new Set([...index.folds.values()].filter(fold => fold.shas.some(sha => unfolded.has(sha))).map(fold => fold.at)), [index.folds, unfolded]);
  const setFold = (fold: BranchFold, open: boolean) => setUnfolded(before => {
    if (fold.shas.some(sha => before.has(sha)) === open) return before;
    return new Set(open ? [...before, ...fold.shas] : [...before].filter(sha => index.foldOf.has(sha) && !fold.shas.includes(sha)));
  });
  useEffect(() => {
    if (opened) lastCommit.current = opened;
    else if (listOnly && lastCommit.current) stage.current?.querySelector(`[data-commit="${CSS.escape(lastCommit.current)}"]`)?.scrollIntoView({ block: 'center' });
  }, [opened, listOnly]);

  const notes = notesQ.data ?? [];
  const synced = remoteQ.data?.pages[0]?.synced_at;
  // The commit another one is compared with stays chosen while other commits are opened.
  const base = shown?.kind === 'commit' ? shown.base : undefined;
  // The commits of the selected branch or pull request, or those between two compared commits, are marked in the graph.
  const marked = shown?.kind === 'branch' ? anchoredBranchCommits(index, shown.name).shas
    : shown?.kind === 'pull' ? index.pulls.find(pull => pull.number === shown.number)?.commits ?? []
    : shown?.kind === 'commit' && base && base !== shown.sha ? anchoredCompare(index, base, shown.sha).shas : [];
  const refresh = () => {
    void sessionsQ.refetch(); void lifetimesQ.refetch(); void worktreesQ.refetch(); void notesQ.refetch(); void remoteQ.refetch(); void originsQ.refetch();
  };
  const hidden = index.listed.length - limit;
  // A page of older commits that all went into folds adds no row: the next one is read until a row comes.
  // Two reads of the list end each other, so it waits for one that is running. A row counts when it stands under all that
  // were read before: a push in between brings its rows in above. A commit only a session names tells nothing.
  const { hasNextPage, isFetching, fetchNextPage, errorUpdateCount: failures } = remoteQ;
  const pages = remoteQ.data?.pages.length ?? 0;
  const [wanted, setWanted] = useState<{ rows: ReadonlySet<string>; pages: number; failures: number }>();
  const readOlder = () => setWanted({ rows: new Set(index.listed.filter(commit => commit.remote).map(commit => commit.sha)), pages, failures });
  useEffect(() => {
    if (!wanted || isFetching) return;
    const older = !wanted.rows.has(index.listed.filter(commit => commit.remote).at(-1)?.sha ?? '');
    if ((pages > wanted.pages && older) || !hasNextPage || failures > wanted.failures) setWanted(undefined);
    else void fetchNextPage({ cancelRefetch: false });
  }, [wanted, index.listed, pages, isFetching, hasNextPage, fetchNextPage, failures]);
  const pill = shown?.kind === 'branch' ? shown.name : shown?.kind === 'pull' ? t('anchored.pullTitle', { number: shown.number }) : shown?.kind === 'worktree' ? shown.name : undefined;
  const setup = nothing && (member ? (
    <div className="ds-stack anchor-setup">
      <h2 className="ds-h1">{t('anchored.emptyTitle')}</h2>
      <p>{t('anchored.lead')}</p>
      <p>{t('anchored.emptySetupLead')}</p>
      <SetupSteps address={setupAddress ?? '<address>'} place="setup_guide" />
      <p><Rich>{t('anchored.emptyPushHint')}</Rich></p>
      <p><AppLink href="/guide">{t('anchored.emptyGuide')}</AppLink></p>
    </div>
  ) : <p className="anchor-empty">{t('anchored.emptyOpen')}</p>);
  const ofSessions = shown?.kind === 'all' || shown?.kind === 'held' || shown?.kind === 'archived';
  const inPanes = shown?.kind === 'commit' || shown?.kind === 'branch' || shown?.kind === 'worktree' || shown?.kind === 'pull';
  // While the list could not be read, the failure above says so: an empty list under its heading would not.
  const page = !shown ? undefined
    : !repo && !ofSessions ? shown.kind === 'session' ? <Part shape={<PageShape selection={shown} />} /> : inPanes ? undefined : <Part shape={<RefsShape rows={8} />} />
    : shown.kind === 'session' ? repo && (
      <AnchoredSessionView key={anchoredKey(shown.provider, shown.id)} repo={repo} provider={shown.provider} sessionId={shown.id}
        segment={shown.segment} rest={shown.rest} event={shown.event} view={shown.view} index={index} href={href} manage={manage} writes={member && !archived} onlyReader={onlyReader} offer={offer} />
    ) : ofSessions && !known ? sessionsQ.error ? <></> : <Part shape={<PageShape selection={shown} />} />
    : shown.kind === 'all' ? nothing ? setup : <AllSessions index={index} href={href} member={member} />
    : shown.kind === 'held' ? <HeldDetail index={index} href={href} share={share}
      control={repo && offer && <RestShare repoId={repo.id} offer={offer} state={share} onlyReader={onlyReader} collectors={originsQ.data?.collectors} />} />
    : shown.kind === 'waiting' ? (
      <div className="ds-stack anchor-waiting-tab">
        {waitingCount === 0 && <h2 className="ds-h1">{t('anchored.waitingTitle')}</h2>}
        {originsQ.error ? <Failure message={t('anchored.waitingFailed')} error={originsQ.error} retry={() => void originsQ.refetch()} />
          : originsQ.isLoading ? <Part shape={<RefsShape rows={8} />} />
          : <WaitingSection view={originsQ.data} commitHref={sha => href({ kind: 'commit', sha })} />}
      </div>
    ) : shown.kind === 'archived' ? <ArchivedDetail index={index} href={href} />
    : shown.kind === 'search' ? repo && <SearchResults key={shown.query} repo={repo} query={shown.query} href={href} index={index} />
    : shown.kind === 'details' ? details : undefined;
  const pageKey = shown?.kind === 'session' ? `session:${shown.provider}:${shown.id}` : shown?.kind ?? '';
  const open = !narrow || Boolean(asked);
  // Each part shows as it comes in; until then its shape stands there.
  const shows = repo !== undefined && !(ofSessions && reading.sessions) && (page ? shown?.kind === 'waiting' ? !originsQ.isPending : shown?.kind !== 'session' && shown?.kind !== 'search' : nothing || index.commits.length > 0);
  useEffect(() => (shows ? showsPage() : undefined), [shows]);
  return (
    <Member.Provider value={member}>
    <SessionsKnown.Provider value={known}>
    <Reading.Provider value={reading}>
    <CollectorNaming.Provider value={naming}>
    <div className="app-strip">
      {strip}
      {githubQ.data?.state === 'not_connected' && (
        <div role="alert" className="ds-note ds-note-warn" data-github-connection="not_connected">
          <div>
            <p>{t('anchored.githubNotConnected')}</p>
            {/* Only one who manages the repository can connect it; anyone else is told whom to ask. */}
            {manage && githubQ.data.connect_url
              ? <a className="ds-btn ds-btn-s" href={githubQ.data.connect_url}>{t('anchored.githubConnect')}</a>
              : <p>{t('anchored.githubAskMaintainer')}</p>}
          </div>
        </div>
      )}
      {ownFailingCollectors(originsQ.data).map(collector => (
        <div key={collector.machine ?? ''} role="alert" className="ds-note ds-note-warn" data-own-collector={collector.machine ?? ''}>
          <div>
            <p>{t('anchored.ownCollectorFailing', { machine: collectorText(collector) || t('anchored.originThisComputer') })}</p>
            {collector.run_error && <pre aria-label={t('anchored.ownCollectorSaid')}><code>{collector.run_error}</code></pre>}
            <p><Rich>{t('anchored.ownCollectorHint')}</Rich></p>
          </div>
        </div>
      ))}
      {sessionsQ.error && <Failure message={t('anchored.loadFailed')} error={sessionsQ.error} retry={() => void sessionsQ.refetch()} />}
      {lifetimesQ.error && <Failure message={t('anchored.lifetimesFailed')} error={lifetimesQ.error} retry={() => void lifetimesQ.refetch()} />}
      {base && (
        <p role="status" className="anchor-compare-bar">
          <span className="ds-b ds-b-mark">{t('anchored.compareBase')}</span> <code>{anchoredShortSha(base)}</code> <span>{t('anchored.compareBanner')}</span>
          <AppLink className="ds-btn ds-btn-s" href={href(shown?.kind === 'commit' ? { kind: 'commit', sha: shown.sha } : undefined)}>{t('anchored.compareClear')}</AppLink>
        </p>
      )}
    </div>
    <WithSideMenu label={t('anchored.navAria')} menu={(
      <AnchoredMenu index={index} shown={shown} href={href} member={member} waiting={originsQ.data ? waitingCount : undefined} countSessions={known} reading={reading}
        lanes={lanes} setupAddress={setupAddress} details={Boolean(details) || !repo} />
    )}>
      <main className="app-stage" ref={stage}>
        <h1 className="ds-vh">{t('anchored.pageTitle', { name: title })}</h1>
        <KeepPlace within={stage} of={index} chosen={opened} folded={index.foldOf} />
        {page ? <div className="app-page anchor-page" key={pageKey} data-view={shown?.kind}>{page}</div>
          : nothing && index.commits.length === 0 && !reading.remote && !shown ? (
            <div className="app-page anchor-page">
              {setup}
              <p className="ds-small anchor-empty-commits">{t(synced ? 'anchored.noCommits' : 'anchored.commitsNotRead')}</p>
            </div>
          ) : (
            <SplitPanes open={Boolean(asked)} list={(
              <>
              {/* Nothing was uploaded yet: how to begin stands beside the commits, or above them where there is one column. */}
              {narrow && !asked && setup && <div className="anchor-detail">{setup}</div>}
              <AnchoredCommits index={index} layout={layout} openFolds={openFolds} onFold={setFold} origins={origins} selected={shown?.kind === 'commit' ? shown.sha : ''} base={base} highlighted={highlighted} marked={marked} href={href}
                pill={pill === undefined ? undefined : { label: pill, clear: href() }}
                more={hidden > 0 || hasNextPage ? () => { setLimit(limit + COMMIT_STEP); if (hidden <= COMMIT_STEP && hasNextPage) readOlder(); } : undefined}
                moreLabel={hidden > 0 ? t('anchored.showMore', { count: hidden }) : t('anchored.showOlder')} loading={wanted !== undefined} shape={reading.sessions || reading.remote ? <Part shape={<CommitsShape />} /> : undefined} read={Boolean(synced)} counted={!reading.sessions && !reading.remote}
                readNote={remoteQ.error ? t('anchored.remoteError') : synced ? <>{t('anchored.remoteReadAt')} <time dateTime={synced}>{when(synced, true)}</time></> : reading.remote ? <ReadNoteShape /> : t('anchored.remoteNotRead')}
                onRefresh={refresh} refreshing={sessionsQ.isFetching || reading.sessions} sessionsRead={known} sessionsPending={reading.sessions} />
              </>
            )} detail={!narrow && !shown && setup ? <div className="anchor-detail">{setup}</div> : !narrow && !shown && (reading.sessions || reading.remote) ? <Part shape={<CommitShape />} /> : open && shown && (
              <>
                {asked && <AppLink className="app-back" href={href()}>← {t('anchored.backToCommits')}</AppLink>}
                {!repo ? shown.kind === 'commit' ? <Part shape={<CommitShape />} /> : <div className="anchor-detail"><Part shape={<RefsShape />} /></div> : <>
                {shown.kind === 'commit' && <AnchoredCommitPane key={shown.sha} repo={repo} index={index} notes={notes} sha={shown.sha} lane={lanes.get(shown.sha)} base={base} segment={shown.segment} view={shown.view} href={href}
                  onHighlight={setHighlighted} origin={commitOrigin(origins, index.commitBySha.get(shown.sha)?.pushHead)} />}
                {shown.kind === 'branch' && <div className="anchor-detail"><BranchDetail key={shown.name} repo={repo} index={index} notes={notes} name={shown.name} href={href} /></div>}
                {shown.kind === 'worktree' && <div className="anchor-detail"><WorktreeDetail key={`${shown.machine ?? ''}\n${shown.name}`} repo={repo} index={index} notes={notes} name={shown.name} machine={shown.machine ?? ''} href={href} /></div>}
                {shown.kind === 'pull' && <div className="anchor-detail"><PullDetail repo={repo} index={index} number={shown.number} href={href} origins={origins} /></div>}</>}
              </>
            )} detailKey={selectionKey} label={t('anchored.detailAria')} />
          )}
      </main>
    </WithSideMenu>
    </CollectorNaming.Provider>
    </Reading.Provider>
    </SessionsKnown.Provider>
    </Member.Provider>
  );
}

/** The kind of list a selection shows, for counting; a commit with a base is a comparison. */
function sessionsView(selection?: AnchoredSelection): (typeof SESSIONS_VIEWS)[number] | null {
  if (!selection) return 'all';
  if (selection.kind === 'session' || selection.kind === 'search' || selection.kind === 'details') return null;
  if (selection.kind === 'commit') return selection.base ? 'compare' : 'commit';
  return selection.kind;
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
  const known = useContext(SessionsKnown);
  const { sessions, archived } = index;
  const now = useMemo(() => shownNow([...sessions.values(), ...archived.values()]), [sessions, archived]);
  // What its author stopped showing since the search was made is not drawn.
  const hits = (searchQ.data?.hits ?? []).filter(hit => !known || !closedHit(hit, now));
  return (
    <section className="ds-stack" aria-label={t('anchored.searchResults', { query })}>
      <h2 className="ds-h1">{t('anchored.searchResults', { query })}</h2>
      {query.trim().length < 2 && <p className="ds-soft anchor-empty">{t('anchored.searchShort')}</p>}
      {searchQ.isLoading && <Part shape={<RefsShape rows={8} />} />}
      {searchQ.error && <Failure message={t('anchored.searchFailed')} error={searchQ.error} retry={() => void searchQ.refetch()} />}
      {searchQ.data && hits.length === 0 && <p className="ds-soft anchor-empty">{t('anchored.searchNone')}</p>}
      {searchQ.data?.match && <p className="anchor-card-meta">{t('anchored.searchWords')}</p>}
      <ul className="anchor-refs anchor-hits">
        {hits.map((hit, at) => {
          const selection = hitSelection(hit);
          // A part of a conversation is named by its session, as the session's report names it, and the part.
          const session = hit.kind === 'segment' && hit.provider && hit.session_id ? index.sessions.get(anchoredKey(hit.provider, hit.session_id)) : undefined;
          // A hit past the last commit of a session that never made one is in its only part: say so, as the session page does.
          const part = hit.segment_no ? t('anchored.segmentNo', { no: hit.segment_no })
            : restTitle(index, session, !session || session.commits.length > 0, t);
          const where = hit.kind === 'pull' ? `#${hit.pull}`
            : hit.kind === 'commit' && hit.commit ? anchoredShortSha(hit.commit)
            : hit.kind === 'segment' && hit.session_id ? `${sessionTitle(index, session, t) ?? anchoredShortId(hit.session_id)} · ${part}`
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
          // The words are part of the link: they are what is read, and what is pressed.
          const words = where && title && <> <span>{title}</span></>;
          return (
            <li key={`${hit.kind}:${at}`} data-hit={hit.kind}>
              <span className={`ds-b hit-${hit.kind}`}>{t(`anchored.hit_${hit.kind}`)}</span>{' '}
              {selection ? <AppLink href={href(selection)} title={hit.session_id}>{label}{words}</AppLink> : <>{label}{words}</>}
              {hit.shown && <>{' '}<ShareBadge mark={hit.kind === 'segment' && !hit.segment_no ? 'notCommitted' : 'notPushed'} /></>}
              {hit.at && <span className="anchor-hit-time"> · <time dateTime={hit.at}>{when(hit.at, true)}</time></span>}
              {hit.snippet && (
                <p className="anchor-card-meta">
                  {anchoredSnippet(hit.snippet, query, searchQ.data?.words).map((piece, at) => (piece.found ? <mark key={at}>{piece.text}</mark> : <span key={at}>{piece.text}</span>))}
                </p>
              )}
            </li>
          );
        })}
      </ul>
      {searchQ.data?.truncated && <p className="anchor-card-meta">{t(hits.length > 0 ? 'anchored.searchTruncated' : 'anchored.searchPartly')}</p>}
    </section>
  );
}

/** The archived sessions: the only place they are listed. Each is opened from here and read as far as the reader may. */
function ArchivedDetail({ index, href }: { index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const sessions = [...index.archived.values()];
  return (
    <section className="ds-stack" aria-label={t('anchored.archivedSessions')}>
      <h2 className="ds-h1">{t('anchored.archivedSessions')}</h2>
      <p className="anchor-card-meta">{t('anchored.archivedLead')}</p>
      {sessions.length === 0 ? <p className="anchor-nav-empty">{t('anchored.archivedEmpty')}</p> : (
        <ul className="anchor-archived">
          {sessions.map(session => (
            <li key={anchoredKey(session.provider, session.session_id)}>
              <ProviderMark provider={session.provider} />{' '}
              <SessionName index={index} summary={session} href={href({ kind: 'session', provider: session.provider, id: session.session_id })} />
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
 * The caller's own work that is not open to everybody yet, one card per root session: the commits the remote lacks, which a push
 * opens, and the parts not committed yet, which open once committed and pushed, with the sub-sessions that open with
 * each. What the server opens without having stored it is said apart, as the server's problem, and what was set aside
 * for two weeks is folded away; neither is counted. What teammates read already, because the caller shows it to them,
 * is marked.
 */
function HeldDetail({ index, href, share, control }: { index: AnchoredIndex; href: AnchoredHref; share?: RestShareState; /** The switch that shows it to teammates. */ control?: ReactNode }) {
  const t = useT();
  const { groups, stale, stuck } = index.held;
  const { remote } = useContext(Reading);
  const shows = share?.on || anyShown(index.sessions.values());
  const items = (list: AnchoredHeldGroup[]) => list.reduce((sum, group) => sum + group.entries.length, 0);
  return (
    <section className="ds-stack" aria-label={t('anchored.held')}>
      <h2 className="ds-h1">{t('anchored.held')}</h2>
      {/* A server from before the marks lists everything that is not pushed, open or not; the lead says only that. */}
      <p className="anchor-card-meta">{t(shows ? 'anchored.heldLeadShown' : index.held.marked ? 'anchored.heldLead' : 'anchored.heldLeadUnmarked')}</p>
      {control}
      {!index.remoteRead && !remote && <p className="anchor-card-meta">{t('anchored.remoteNotRead')}</p>}
      {stuck.length > 0 && (
        <div className="ds-note ds-note-warn anchor-held-stuck" role="status" data-held="stuck">
          <div>
          <p>{t('anchored.heldStuckLead')}</p>
          <details>
            <summary>{t('anchored.heldStuck')} <span className="ds-count">{items(stuck)}</span></summary>
            <HeldGroups groups={stuck} index={index} href={href} stuck />
          </details>
          </div>
        </div>
      )}
      {groups.length === 0 ? <p className="ds-soft anchor-empty">{t('anchored.heldEmpty')}</p> : <HeldGroups groups={groups} index={index} href={href} />}
      {stale.length > 0 && (
        <details className="anchor-held-fold" data-held="stale">
          <summary>{t('anchored.heldStale')} <span className="ds-count">{items(stale)}</span></summary>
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
        <button type="button" className="ds-btn" onClick={() => setShown(shown + HELD_GROUPS_SHOWN)}>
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
          <h3 className="ds-h3">{t(stuck ? 'anchored.heldCommitsStuck' : 'anchored.heldCommits')} <span className="ds-count">{commits.length}</span></h3>
          <ul className="anchor-refs">
            {listed.map(entry => <HeldCommit key={`${entry.class}:${entry.partial ? 'in-part:' : ''}${entry.sha}`} entry={entry} index={index} href={href} />)}
          </ul>
          {listed.length < commits.length && (
            <button type="button" className="ds-btn ds-btn-s" onClick={() => setAllCommits(true)}>{t('anchored.showMore', { count: commits.length - listed.length })}</button>
          )}
        </section>
      )}
      {parts.length > 0 && (
        <section className="anchor-held-items">
          <h3 className="ds-h3">{t('anchored.heldUncommitted')} <span className="ds-count">{parts.length}</span></h3>
          <ul className="anchor-refs">
            {listedParts.map(entry => <HeldPart key={entry.key} entry={entry} index={index} href={href} root={entry.key === group.root} />)}
          </ul>
          {listedParts.length < parts.length && (
            <button type="button" className="ds-btn ds-btn-s" onClick={() => setAllParts(true)}>{t('anchored.showMore', { count: parts.length - listedParts.length })}</button>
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
  const mark = commitMark(entry.links.map(link => { const summary = index.sessions.get(link.key); return summary && listedMark(summary, link.segment); }));
  return (
    <li data-held-commit={sha} data-held-class={entry.class}>
      <AppLink href={href({ kind: 'commit', sha })}><code>{anchoredShortSha(sha)}</code></AppLink>{' '}
      <span>{index.commitBySha.get(sha)?.subject}</span>{' '}
      {entry.links.map(link => {
        const summary = index.sessions.get(link.key);
        return summary && (
          <AppLink key={`${link.key}#${link.segment}`} className="ds-b" title={[sessionTitle(index, summary, t), summary.session_id].filter(Boolean).join(' · ')}
            href={href({ kind: 'session', provider: summary.provider, id: summary.session_id, segment: link.segment })}>
            {ANCHORED_PROVIDERS[summary.provider]?.name ?? summary.provider} {anchoredShortId(summary.session_id)} · {t('anchored.segmentNo', { no: link.segment })}
          </AppLink>
        );
      })}
      <ShareBadge mark={mark} />
      {entry.partial && !mark && <p className="anchor-card-meta" data-held-partial="">{t('anchored.heldPartialSome')}</p>}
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
  const mark = listedMark(summary);
  // How far everybody reads it, and what opens the rest: not said of a part whose end teammates read already.
  const partial = mark ? undefined : entry.partial;
  const rest = href({ kind: 'session', provider: summary.provider, id: summary.session_id, rest: true });
  const working = entry.class === 'in-progress' && <span className="ds-b ds-b-info">{t('anchored.heldStillWorking')}</span>;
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
        <><AppLink href={rest}>{t('anchored.afterLastCommit')}</AppLink> · {extent} {working} <ShareBadge mark={mark} /></>
      ) : (
        <>
          <div className="anchor-card-head">
            <ProviderMark provider={summary.provider} />
            <SessionName index={index} summary={summary} href={rest} />
            {summary.sub && <span className="ds-b">{t('anchored.subSession')}</span>}
            {working}
            <ShareBadge mark={mark} />
          </div>
          <p className="anchor-card-meta">{t('anchored.afterLastCommit')} · {extent}</p>
        </>
      )}
      {part.places.length > 0 && (
        <p className="anchor-card-meta">
          {part.places.map((place, at) => (
            <span key={at}>
              {place.worktree && <>{t('anchored.worktreeTitle')} <code>{place.worktree}</code> </>}
              {place.branch && <AppLink className="ds-tag" href={href({ kind: 'branch', name: place.branch })}>{place.branch}</AppLink>}{' '}
            </span>
          ))}
        </p>
      )}
      {partial && (
        <p className="anchor-card-meta" data-held-partial={partial.unstored ? 'unstored' : ''}>
          {partialTitle(partial, t)}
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
      <SessionLinks sessions={sessions} index={index} href={href} markOf={sessionMark} />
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
                  {t('anchored.afterLastCommit')}{/* Of a part whose beginning is not shown the commands are not counted. */ !(part.members_only && part.commands === 0) && <> · {t('anchored.commandCount', { count: part.commands })}</>}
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
  const known = useContext(SessionsKnown);
  const { remote, lifetimes } = useContext(Reading);
  const lifetime = use.lifetime;
  const none = use.sessions.length === 0 && !explained;
  return (
    <section className="anchor-use">
      <h3 className="ds-h3">
        {earlier ? t('anchored.earlierUse') : t('anchored.currentUse')}{' '}
        {lifetime ? (
          <span className="anchor-card-meta">
            <time dateTime={lifetime.opened_at}>{when(lifetime.opened_at)}</time>
            {lifetime.closed_at && <> – <time dateTime={lifetime.closed_at}>{when(lifetime.closed_at)}</time></>}
          </span>
        ) : onRemote || remote || lifetimes ? null : (
          <span className="anchor-card-meta">{t('anchored.notOnRemote')}</span>
        )}
      </h3>
      {none && known && <p className="ds-soft anchor-empty">{t('anchored.noContext')}</p>}
      {use.sessions.length > 0 && <p className="anchor-card-meta">{t('anchored.branchLead')}</p>}
      <UncommittedCards keys={use.sessions} index={index} href={href} />
      <Notes repo={repo} notes={notes} target={{ kind: 'branch', branch: name, ...(lifetime ? { ledger_id: lifetime.ledger_id } : {}) }} canAdd={none} />
    </section>
  );
}

function BranchDetail({ repo, index, notes, name, href }: { repo: Repo; index: AnchoredIndex; notes: AnchoredNote[]; name: string; href: AnchoredHref }) {
  const t = useT();
  const known = useContext(SessionsKnown);
  const { sessions, remote, lifetimes } = useContext(Reading);
  const reading = sessions || remote || lifetimes;
  const branch = index.branches.find(row => row.name === name);
  const commits = anchoredBranchCommits(index, name);
  const explained = commits.shas.some(sha => (index.commitBySha.get(sha)?.links.length ?? 0) > 0);
  // The name as it is now is left out when it holds nothing of its own: a branch merged and deleted, or one on GitHub
  // whose commits above already say what explains them. Its earlier uses still show.
  const current = branch && (branch.current.lifetime || (branch.head && !explained) || branch.current.sessions.length > 0
    || anchoredNotesFor(notes, { kind: 'branch', branch: name }).length > 0 || branch.earlier.length === 0);
  return (
    <>
      <h2 className="ds-h1">
        {t('anchored.branchTitle')} <code>{name}</code> {branch?.pulls.map(pull => <PullLink key={pull.number} pull={pull} href={href} />)}
      </h2>
      {commits.shas.length > 0 && (
        <section className="anchor-use">
          <h3 className="ds-h3">{commits.pull ? t('anchored.pullCommits', { number: commits.pull.number }) : t('anchored.branchCommits', { base: index.defaultBranch })}</h3>
          <CommitRefs shas={commits.shas} index={index} href={href} />
          {!commits.complete && <p className="anchor-card-meta">{t('anchored.commitsIncomplete')}</p>}
        </section>
      )}
      {known && !reading && (!branch || (!current && branch.earlier.length === 0)) && <p className="ds-soft anchor-empty">{t('anchored.noContext')}</p>}
      {branch && current && <BranchUse repo={repo} name={name} use={branch.current} index={index} notes={notes} href={href} earlier={false} explained={explained} onRemote={Boolean(branch.head)} />}
      {branch?.earlier.map(use => <BranchUse key={use.lifetime!.ledger_id} repo={repo} name={name} use={use} index={index} notes={notes} href={href} earlier explained={false} />)}
      {reading && <Part shape={<RefsShape />} />}
    </>
  );
}

function WorktreeDetail({ repo, index, notes, name, machine, href }: {
  repo: Repo; index: AnchoredIndex; notes: AnchoredNote[]; name: string; machine: string; href: AnchoredHref;
}) {
  const t = useT();
  const known = useContext(SessionsKnown);
  const reading = useContext(Reading);
  const worktree = index.worktrees.find(row => row.name === name && row.machine === machine);
  const sessions = worktree?.sessions ?? [];
  return (
    <>
      <h2 className="ds-h1">
        {t('anchored.worktreeTitle')} <code>{name}</code> {machine && <em>{computerText(machine, undefined, t('anchored.aMember'), t)}</em>}{' '}
        {worktree?.removed && <span className="ds-b ds-b-dash">{t('anchored.removedWorktree')}</span>}
      </h2>
      {worktree?.current && (
        <p className="anchor-card-meta">
          {t('anchored.checkedOut')} <AppLink className="ds-tag" href={href({ kind: 'branch', name: worktree.current })}>{worktree.current}</AppLink>
        </p>
      )}
      <p className="anchor-card-meta">{t('anchored.worktreeLead')}</p>
      {worktree && worktree.branches.length > 0 && (
        <p className="anchor-card-meta">
          {t('anchored.branches')}:{' '}
          {worktree.branches.map(branch => (
            <AppLink key={branch} className="ds-tag" href={href({ kind: 'branch', name: branch })}>{branch}</AppLink>
          ))}
        </p>
      )}
      {reading.sessions && <Part shape={<SessionsShape rows={1} />} />}
      {known && sessions.length === 0 && <p className="ds-soft anchor-empty">{t('anchored.noContext')}</p>}
      <UncommittedCards keys={sessions} index={index} href={href} />
      <Notes repo={repo} notes={notes} target={{ kind: 'worktree', worktree: name, ...(machine ? { machine } : {}) }} canAdd={sessions.length === 0} />
    </>
  );
}

function PullDetail({ repo, index, number, href, origins }: { repo: Repo; index: AnchoredIndex; number: number; href: AnchoredHref; origins: Map<string, CommitOrigin> }) {
  const t = useT();
  const known = useContext(SessionsKnown);
  const reading = useContext(Reading);
  const pull = index.pulls.find(candidate => candidate.number === number);
  if (!pull) return reading.remote ? <>
    <h2 className="ds-h1">{t('anchored.pullTitle', { number })}</h2>
    <Part shape={<div className="ds-stack"><p className="anchor-card-meta"><Line>Make retries safe to repeat · retry-queue → main</Line></p><section className="anchor-use"><h3 className="ds-h3">{t('anchored.pullCommits', { number })}</h3><RefsShape /></section></div>} />
  </> : <p className="ds-soft anchor-empty">{t('anchored.pullUnknown', { number })}</p>;
  const web = gitWebUrl(repo.git_remote_url);
  // A pull request no session explains says where its newest commit was pushed from, as the graph does.
  const explained = pull.commits.some(sha => (index.commitBySha.get(sha)?.links.length ?? 0) > 0);
  const origin = explained ? undefined : commitOrigin(origins, index.commitBySha.get(pull.head_sha)?.pushHead);
  return (
    <>
      <h2 className="ds-h1">
        {t('anchored.pullTitle', { number })} <span className="ds-b">{t(`anchored.pullState_${pull.state}`)}</span>
      </h2>
      <p className="anchor-card-meta">
        {pull.title} ·{' '}
        {pull.fork ? <code>{pull.head_ref}</code> : <AppLink className="ds-tag" href={href({ kind: 'branch', name: pull.head_ref })}>{pull.head_ref}</AppLink>}
        {' → '}
        <AppLink className="ds-tag" href={href({ kind: 'branch', name: pull.base_ref })}>{pull.base_ref}</AppLink>
        {pull.merge_sha && <> · {t('anchored.mergedAs')} <AppLink href={href({ kind: 'commit', sha: pull.merge_sha })}><code>{anchoredShortSha(pull.merge_sha)}</code></AppLink></>}
        {web && <> · <a className="anchor-external" href={`${web}/pull/${pull.number}`} target="_blank" rel="noreferrer">{t('anchored.openOnGitHub')}</a></>}
      </p>
      {known && !explained && pull.commits.length > 0 && (
        <>
          <p className="ds-soft anchor-empty">{t('anchored.pullNoSessions')}</p>
          {origin && <OriginNote origin={origin} />}
        </>
      )}
      <section className="anchor-use">
        <h3 className="ds-h3">{t('anchored.pullCommits', { number })}</h3>
        {pull.commits.length === 0 && <p className="ds-soft anchor-empty">{t('anchored.noCommits')}</p>}
        <CommitRefs shas={[...pull.commits].reverse()} index={index} href={href} />
        {pull.truncated && <p className="anchor-card-meta">{t('anchored.commitsIncomplete')}</p>}
      </section>
    </>
  );
}

function AllSessions({ index, href, member }: { index: AnchoredIndex; href: AnchoredHref; member: boolean }) {
  const t = useT();
  const shown = anyShown(index.sessions.values(), true);
  return (
    <section className="ds-stack" aria-label={t('anchored.allSessions')}>
      <h2 className="ds-h1">{t('anchored.allSessions')}</h2>
      <p className="ds-small ds-read">{t('anchored.lead')} {t(member ? shown ? 'anchored.ownOnlyShown' : 'anchored.ownOnly' : shown ? 'anchored.openOnlyShown' : 'anchored.openOnly')} {t('anchored.allLead')}</p>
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
    </section>
  );
}
