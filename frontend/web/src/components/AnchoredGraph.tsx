// The commits of a repository with the graph beside them: one row and one link for each commit, its branches, how it
// was merged and what a rebase or a cherry-pick made of it in words, and what explains it.
import { Fragment, useEffect, useMemo, useRef, type CSSProperties, type ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import { anchoredCommitWorkedIn, anchoredEarlier, anchoredKey, anchoredShortSha, type AnchoredCommitRow, type AnchoredIndex } from '../anchoredSessions';
import type { GitRow, layoutGitGraph } from '../anchoredGraph';
import { laneColor, lanesWidth } from '../anchoredGraphStyle';
import { foldLanes, isOldVersion, leftByPush, oldLanes, type BranchFold } from '../branchFolds';
import { commitOrigin, originNoteState, type CommitOrigin } from '../pushOrigins';
import { onlyOwnCommits, shownCommit } from '../restShare';
import { when } from '../timeFormat';
import { useLocale, useT } from '../i18n';
import { AppLink } from './AppLink';
import { FoldLanesBeside, Glyph, Lanes, type RowFolds } from './CommitLanes';
import { Count, Word } from './Skeleton';
import { CommitAuthor, commitMaker, sessionTitle } from './AnchoredParts';
import { ProviderMark } from './ProviderMark';
import { WorkedIn } from './WorkedIn';

type AnchoredHref = (selection?: AnchoredSelection) => string;
export type AnchoredGraphLayout = ReturnType<typeof layoutGitGraph<AnchoredCommitRow>>;

/**
 * What a rebase, a force-push or a cherry-pick made of a commit, in words, each other commit linked. `pushed` says that
 * the branch moved nowhere, so its copy is a newer version and not a rebase. Where the commit is opened it also names
 * its own old versions, by what left each: `leftByPush` tells a force-push from a rebase.
 */
export function CopyRelations({ commit, href, pushed, leftByPush: byPush }: { commit: AnchoredCommitRow; href: AnchoredHref; pushed: boolean; leftByPush?: (old: string) => boolean }) {
  const t = useT();
  const link = (sha: string) => <AppLink href={href({ kind: 'commit', sha })} data-relation-to={sha}><code>{anchoredShortSha(sha)}</code></AppLink>;
  const parts: [string, string, string[]][] = [];
  if (commit.rebasedAs) parts.push(pushed ? ['replaced', t('anchored.replacedBy'), [commit.rebasedAs]] : ['rebased', t('anchored.rebasedAs'), [commit.rebasedAs]]);
  if (commit.replacedBy) parts.push(['replaced', t('anchored.replacedBy'), [commit.replacedBy]]);
  if (commit.pickedAs?.length) parts.push(['picked-as', t('anchored.pickedAs'), commit.pickedAs]);
  if (commit.pickedFrom) parts.push(['picked-from', t('anchored.pickedFrom'), [commit.pickedFrom]]);
  for (const push of byPush ? [false, true] : []) {
    const old = (commit.earlier ?? []).filter(sha => byPush!(sha) === push);
    if (old.length > 0) parts.push(['earlier', t(push ? 'anchored.wasBeforePush' : 'anchored.wasBeforeRebase'), old]);
  }
  return (
    <>
      {/* A box with a dotted edge is a cherry-pick's, as its line is dotted. The way to a newer version stands without one. */}
      {parts.map(([kind, label, shas]) => (
        <span key={label} className={`${kind.startsWith('picked') ? 'ds-cg-rel ds-cg-rel-link' : 'ds-cg-newer'} anchor-relation`} data-relation={kind}>
          {(kind === 'rebased' || kind === 'replaced') && <Glyph of="newer" />}
          {/* The box goes on in a new line where it is wider than the page. A comma stays with the commit before it. */}
          <span>{label}</span>{' '}{shas.map((sha, index) => <span key={sha}>{link(sha)}{index < shas.length - 1 && ', '}</span>)}
        </span>
      ))}
    </>
  );
}

/** A comma no one sees, so that a screen reader pauses between the parts of a row. */
const Comma = () => <span className="ds-vh">, </span>;

/** What the rows of the list have in common. */
interface RowContext {
  index: AnchoredIndex; origins: Map<string, CommitOrigin>; selected: string; base?: string; highlighted: string[]; marked: string[]; href: AnchoredHref;
  /** What the marked commits have in common, in words: the branch, the pull request or the comparison. */
  reason: string;
  sessionsRead: boolean; sessionsPending: boolean;
}

function CommitRow({ commit, rail, width, lane, pending, of }: {
  commit: AnchoredCommitRow; of: RowContext;
  /** The commit's lanes, how wide they are, and the one it stands on; a commit in a fold stands on none. */
  rail: ReactNode; width: number; lane?: number;
  /** One of the commits at the top that are not pushed yet, and whether it is the last of them. */
  pending?: 'more' | 'last';
}) {
  const { index, origins, base, href, sessionsRead, sessionsPending } = of;
  const selected = commit.sha === of.selected, highlighted = of.highlighted.includes(commit.sha), marked = of.marked.includes(commit.sha);
  const t = useT();
  const locale = useLocale();
  // Only once the remote was read can a commit be said to be missing there.
  const missing = index.remoteRead && !commit.remote;
  // A commit a pull request was merged as is named with the other sessions of that pull request's commits, after its own.
  const through = commit.mergedSessions?.length ?? 0;
  // A commit without a session of its own names those of the versions a rebase or a force-push left.
  const earlier = commit.links.length === 0 && through === 0 ? commit.earlierSessions?.length ?? 0 : 0;
  const none = commit.links.length === 0 && through === 0 && earlier === 0;
  const pull = <span className="anchor-through-pull">{t('anchored.throughPull', { number: commit.merged ?? 0 })}</span>;
  // A commit without a session says where it was pushed from, when that is known.
  const origin = none && sessionsRead ? commitOrigin(origins, commit.pushHead) : undefined;
  // Where its segments were worked, kind by kind; the row is a link, so the session's address is on the commit's page.
  const worked = anchoredCommitWorkedIn(commit.links);
  // A cloud session goes by its name when it is the only session here: several names do not fit in the row. A session
  // without a title is often named after its newest commit, and at that commit the row says those words already.
  const [only, ...others] = [...new Set(commit.links.map(link => anchoredKey(link.provider, link.session_id)))];
  const named = only && others.length === 0 && worked.kinds.includes('cloud') ? sessionTitle(index, index.sessions.get(only), t) : undefined;
  // Where the session stands in place of the author already, it is not named a second time.
  const maker = commitMaker(index, commit, t);
  const cloudTitle = maker || named === commit.subject ? undefined : named;
  // Several sessions that the right side of the row counts already are not counted a second time in the author's place.
  const counted = maker !== undefined && maker.session === undefined && through + earlier > 0;
  const providers = worked.kinds.length ? [] : [...new Set(commit.links.map(link => link.provider))];
  const related = Boolean(commit.rebasedAs || commit.replacedBy || commit.pickedAs?.length || commit.pickedFrom);
  const tags = commit.heads.length > 0 || commit.merged !== undefined || commit.pullHead !== undefined || commit.sha === base || missing || highlighted;
  const state = `${selected ? ' on' : ''}${highlighted ? ' hl' : ''}${marked ? ' in' : ''}`;
  // The title of a commit that was merged as another one, or that stands in a fold or has a newer version, stands back behind the others.
  const quiet = lane === undefined || isOldVersion(commit) ? ' old' : commit.partOf !== undefined && lane !== 0 ? ' part' : '';
  return (
    <div className={`anchor-commit-row${state}${quiet}${pending ? ' pending' : ''}${pending === 'last' ? ' last-pending' : ''}`} style={{ '--lanes': `${width}px` } as CSSProperties}>
      {rail}
      <AppLink className={`anchor-commit${state}`}
        href={href({ kind: 'commit', sha: commit.sha, ...(base ? { base } : {}) })} aria-current={selected ? 'true' : undefined} data-commit={commit.sha} data-lane={lane}>
        <span className="anchor-commit-top">
          <span className="anchor-commit-subject">{commit.subject || t('anchored.noSubject')}</span><Comma />
          <code>{anchoredShortSha(commit.sha)}</code><Comma />
        </span>
        {tags && (
          <span className="anchor-commit-tags">
            {commit.heads.map(name => (
              <span key={name} className={`ds-cg-branch${index.before.left.has(name) ? ' left' : ''}`} style={lane === undefined ? undefined : { '--c': laneColor(lane) } as CSSProperties}><span className="ds-vh">{t('anchored.branchTitle')} </span>{name}<Comma /></span>
            ))}
            {/* A pull request merged by squash or rebase says so in words where the graph draws it merged. */}
            {commit.merged !== undefined && (commit.mergeKind
              ? <span className="ds-cg-rel" data-merge={commit.mergeKind}><Glyph of="merged" />{t(commit.mergeKind === 'rebase' ? 'anchored.mergedRebase' : 'anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}</span>
              : <span className="ds-cg-rel">#{commit.merged}</span>)}
            {commit.merged !== undefined && <Comma />}
            {/* A branch that is not merged says why: its pull request is open, or was closed. */}
            {commit.pullHead && <span className="ds-cg-rel" data-pull={commit.pullHead.state}><Glyph of={commit.pullHead.state} />{t(`anchored.pullHead_${commit.pullHead.state}`, { number: commit.pullHead.number })}<Comma /></span>}
            {missing && <span className="ds-b ds-b-warn ds-b-dash anchor-none">{t(shownCommit(commit) ? 'anchored.notPushedBadge' : 'anchored.notPushed')}<Comma /></span>}
            {commit.sha === base && <span className="ds-b ds-b-mark">{t('anchored.compareBase')}</span>}{commit.sha === base && <Comma />}
            {highlighted && <span className="ds-b">{t('anchored.sameSegment')}<Comma /></span>}
          </span>
        )}
        <span className={`anchor-commit-meta${maker && !counted ? ' made' : ''}`}>
          <span>
            {!counted && <><CommitAuthor commit={commit} maker={maker} />{commit.author && commit.at && ' · '}</>}
            {commit.at && <time dateTime={commit.at}>{when(commit.at, true)}</time>}
            {commit.partOf !== undefined && <>{((commit.author && !counted) || commit.at) && ' · '}<span data-part-of={commit.partOf}>{t('anchored.partOfPull', { number: commit.partOf })}</span></>}
          </span><Comma />
          <span className="anchor-commit-held">
            {commit.links.length > 0 && <span>{t('anchored.segmentCount', { count: commit.links.length })}</span>}
            {/* A row says where only when that is known; the commit's own page says that it is not. */}
            {worked.kinds.filter(kind => kind !== 'unknown').map(kind => <WorkedIn key={kind} origin={{ kind }} title={cloudTitle} link={false} />)}
            {providers.map(provider => <ProviderMark key={provider} provider={provider} />)}
            {through > 0 && commit.merged !== undefined && (
              <span className="anchor-through" data-through={commit.merged} title={t('anchored.throughPullHint', { number: commit.merged })}>
                {/* Korean names the pull request before the count. */}
                {locale === 'ko' && <>{pull}{' '}</>}
                <span className="anchor-through-count">{t('anchored.throughCount', { count: through })}</span>
                {locale !== 'ko' && <>{' '}{pull}</>}
              </span>
            )}
            {earlier > 0 && <span className="anchor-through" data-earlier={earlier}>{t(leftByPush(index, anchoredEarlier(index, commit)) ? 'anchored.earlierSessionsPush' : 'anchored.earlierSessions', { count: earlier })}</span>}
            {none && sessionsPending && <Word>{t('anchored.segmentCount', { count: 1 })}</Word>}
            {none && sessionsRead && <span className="anchor-none">{t('anchored.noContext')}</span>}
            {origin && <span className="anchor-none" data-origin={originNoteState(origin)}>{t(`anchored.origin_${originNoteState(origin)}`)}</span>}
          </span>
        </span>
      </AppLink>
      {/* Below the row's text, but beside the row's own link in the markup: a link holds no other link. */}
      {related && <p className="anchor-commit-rel"><CopyRelations commit={commit} href={href} pushed={leftByPush(index, [commit.sha])} /></p>}
    </div>
  );
}

/** A fold of more commits than this can be closed from its end too. */
const LONG_FOLD = 10;

/**
 * The versions of a branch that a rebase or a force-push left, under the commit the new version begins with: one line
 * while closed. Open, they stand newest first, each with the commit it started from and its commits as rows.
 */
function OldBranch({ fold, row, folds, lanes, open, onToggle, of }: {
  fold: BranchFold; row: GitRow<AnchoredCommitRow>; folds: RowFolds; lanes: number; open: boolean; onToggle: (open: boolean) => void; of: RowContext;
}) {
  const t = useT();
  const { index, href } = of;
  // Open, the old commits stand on a lane of their own, and their text is in line with that of the rows their line passes.
  const width = lanesWidth(folds.place.used, lanes), inside = lanesWidth(Math.max(folds.place.used, folds.place.fold! + 1), lanes);
  const summary = useRef<HTMLElement>(null);
  const beside = (part: Parameters<typeof FoldLanesBeside>[0]['part'], room = inside) => <FoldLanesBeside row={row} lanes={lanes} width={room} folds={folds} part={part} />;
  const versions = fold.versions.length;
  const says = [
    t(fold.pushed ? 'anchored.foldPush' : 'anchored.foldRebase'),
    ...(versions > 1 ? [t('anchored.foldVersions', { count: versions })] : []),
    t('anchored.compareCount', { count: fold.shas.length }),
    ...(fold.sessions.length > 0 ? [t('anchored.throughCount', { count: fold.sessions.length })] : []),
    ...fold.closed.map(number => t('anchored.pullHead_closed', { number })),
  ];
  const holds = (shas: string[]) => fold.shas.some(sha => shas.includes(sha));
  // A marked line says why in bold words. A branch whose name is in the line already is the reason there.
  const same = holds(of.highlighted), marked = holds(of.marked);
  const reason = same ? t('anchored.sameSegment') : marked && !fold.heads.includes(of.reason) ? of.reason : '';
  const parts: ReactNode[] = [
    ...says,
    ...fold.heads.map(name => <><span className="ds-vh">{t('anchored.branchTitle')} </span><span className="anchor-old-name">{marked && !same && name === of.reason ? <b>{name}</b> : name}</span></>),
    ...(reason ? [<b>{reason}</b>] : []),
  ];
  return (
    <details className="anchor-old-branch" open={open} onToggle={event => onToggle(event.currentTarget.open)} style={{ '--lanes': `${width}px` } as CSSProperties}>
      <summary ref={summary} data-fold={fold.at} className={same ? 'hl' : marked ? 'in' : undefined}>
        {beside(open ? 'above' : 'closed', width)}
        <span className="anchor-old-says">
          <span className="ds-vh">{row.node.subject || t('anchored.noSubject')}: </span>
          {parts.map((part, at) => <Fragment key={at}>{at > 0 && ' '}<span>{part}{at < parts.length - 1 && ' ·'}</span></Fragment>)}
        </span>
      </summary>
      {/* Its rows are drawn once they are asked for. */}
      {open && fold.versions.map(({ shas, start }, at) => {
        const last = at === versions - 1;
        return (
          <section key={shas[0]} aria-label={versions > 1 ? t('anchored.versionNo', { no: versions - at }) : undefined}>
            <p className="anchor-old-start" style={{ '--lanes': `${inside}px` } as CSSProperties}>
              {beside('above')}
              {versions > 1 && <span>{t('anchored.versionNo', { no: versions - at })}{start && ' · '}</span>}
              {start && <span>{t(versions > 1 ? 'anchored.versionStart' : 'anchored.startedFrom')}{' '}
                {index.commitBySha.has(start) ? <AppLink href={href({ kind: 'commit', sha: start })}><code>{anchoredShortSha(start)}</code></AppLink> : <code>{anchoredShortSha(start)}</code>}</span>}
            </p>
            <ol>
              {shas.map((sha, place) => {
                const commit = index.commitBySha.get(sha)!;
                const goesOn = place < shas.length - 1 || (last && Boolean(folds.place.goesOn));
                return <li key={sha}><CommitRow commit={commit} width={inside} of={of} rail={beside({ commit, first: place === 0, goesOn })} /></li>;
              })}
            </ol>
          </section>
        );
      })}
      {open && fold.shas.length > LONG_FOLD && (
        <p className="anchor-old-end" style={{ '--lanes': `${inside}px` } as CSSProperties}>
          {beside('end')}
          <button type="button" className="ds-quiet" onClick={() => { summary.current?.focus(); onToggle(false); }}>{t('anchored.foldHide', { count: fold.shas.length })}</button>
        </p>
      )}
    </details>
  );
}

const NO_FOLDS: ReadonlySet<string> = new Set();

export function AnchoredCommits({ index, layout, openFolds = NO_FOLDS, onFold, origins, selected, base, highlighted, marked, pill, shape, read = false, readNote, onRefresh, refreshing = false, more, moreLabel, href, sessionsRead = true, sessionsPending = false, loading = false, counted = true }: {
  index: AnchoredIndex; layout: AnchoredGraphLayout; selected: string; highlighted: string[]; marked: string[]; href: AnchoredHref;
  /** The folds that are open, by the commit they stand under, and what opens and closes one. */
  openFolds?: ReadonlySet<string>; onFold?: (fold: BranchFold, open: boolean) => void;
  /** Shows more commits: those not drawn yet, or the next page of the remote's. */
  more?: () => void; moreLabel?: string; loading?: boolean;
  /** The branch, worktree or pull request whose commits are marked, and the address without it. */
  pill?: { label: string; clear: string };
  /** What stands in the place of the commits while they are read for the first time, and whether they have been read at all. */
  shape?: ReactNode; read?: boolean;
  /** When the commit list was read from the provider, or why it was not. */
  readNote?: ReactNode;
  onRefresh?: () => void; refreshing?: boolean;
  /** False when the sessions could not be read: a commit is then not said to have none. */
  sessionsRead?: boolean;
  /** The sessions are still read: a row holds the place of what they say about it. */
  sessionsPending?: boolean;
  /** False while more commits are being read: the list is then not counted. */
  counted?: boolean;
  /** Where each push came from, by its newest commit. */
  origins: Map<string, CommitOrigin>;
  /** The commit chosen to compare with: every commit opened from the list is compared with it. */
  base?: string;
}) {
  const t = useT();
  const { rows } = layout;
  const placed = useMemo(() => foldLanes(rows, index.folds, openFolds), [rows, index.folds, openFolds]);
  const old = useMemo(() => oldLanes(rows), [rows]);
  // A fold says what left it, and the count of the list says it in the same words.
  const foldedBy = (pushed: boolean) => [...index.folds.values()].reduce((count, fold) => count + (fold.pushed === pushed ? fold.shas.length : 0), 0);
  const before = [foldedBy(false), foldedBy(true)].flatMap((count, pushed) => (counted && count > 0 ? [t(pushed ? 'anchored.beforePush' : 'anchored.beforeRebase', { count })] : []));
  const of: RowContext = { index, origins, selected, base, highlighted, marked, href, sessionsRead, sessionsPending, reason: pill?.label ?? t('anchored.inComparison') };
  // The newest commits no push took to the remote yet stand together at the top.
  const pending = index.remoteRead ? rows.findIndex(row => row.node.remote) : 0;
  const pendingCount = pending < 0 ? rows.length : pending;
  // The first row a press of the button added takes the focus the button loses, unless the reader went on elsewhere. What
  // was read can also take the last row that was drawn into a fold, or bring rows in above; and nothing may come at all.
  // A commit only a session names stands under all that were read: what comes next stands between the two.
  const list = useRef<HTMLOListElement>(null);
  const drawn = useRef<ReadonlyMap<string, boolean>>();
  useEffect(() => {
    if (!drawn.current) return;
    const was = drawn.current, read = [...was.values()].includes(true);
    const last = rows.length - 1 - [...rows].reverse().findIndex(({ node }) => (read ? was.get(node.sha) : was.has(node.sha)));
    const added = rows.findIndex(({ node }, at) => at > last && !was.has(node.sha));
    const free = document.activeElement === document.body || document.activeElement?.closest('.anchor-commits-more');
    if (added >= 0 && free) list.current?.children[added].querySelector('a')?.focus();
    if (added >= 0 || !loading) drawn.current = undefined;
  }, [rows, loading]);
  return (
    <section className="anchor-commits" aria-labelledby="anchor-commits-title">
      <header className="anchor-commits-head">
        <h2 id="anchor-commits-title" className="ds-lbl">{t('anchored.commits')} <Count of={counted ? index.listed.length : undefined} />
          {before.length > 0 && <span className="anchor-old-count"> · {before.join(' · ')}</span>}</h2>
        {pill && <span className="anchor-pill">{pill.label}<AppLink href={pill.clear} aria-label={t('anchored.clearFilter', { name: pill.label })}>×</AppLink></span>}
        {readNote && <span className="ds-meta">{readNote}</span>}
        {onRefresh && <button type="button" className="ds-btn ds-btn-s" onClick={onRefresh} disabled={refreshing}>{t(refreshing ? 'anchored.refreshing' : 'anchored.refresh')}</button>}
      </header>
      {index.commits.length === 0 && (shape ?? <p className="anchor-empty">{t(read ? 'anchored.noCommits' : 'anchored.commitsNotRead')}</p>)}
      {pendingCount > 0 && <p className="anchor-unpushed">{t('anchored.unpushedBand')}{onlyOwnCommits(rows.slice(0, pendingCount).map(({ node }) => node), index.sessions) && <> <span className="ds-b">{t('anchored.heldOnlyYou')}</span></>}</p>}
      <ol className="anchor-commit-list" ref={list}>
        {rows.map((row, at) => {
          const { sha } = row.node, fold = index.folds.get(sha), folds: RowFolds = { place: placed.rows[at], old: old[at] };
          // The text starts beside the lanes this row draws, so a busy stretch of the history does not push every other row away.
          const width = lanesWidth(folds.place.used, placed.lanes);
          return (
            <li key={sha}>
              <CommitRow commit={row.node} lane={row.lane} width={width} of={of} pending={at >= pendingCount ? undefined : at === pendingCount - 1 ? 'last' : 'more'}
                rail={<Lanes row={row} lanes={placed.lanes} width={width} missing={index.remoteRead && !row.node.remote} folds={folds} />} />
              {fold && <OldBranch fold={fold} row={row} folds={folds} lanes={placed.lanes} open={openFolds.has(sha)} onToggle={open => onFold?.(fold, open)} of={of} />}
            </li>
          );
        })}
      </ol>
      {more && <p className="anchor-commits-more"><button type="button" className="ds-btn ds-btn-s" disabled={loading} onClick={() => { drawn.current = new Map(rows.map(({ node }) => [node.sha, node.remote])); more(); }}>{moreLabel}</button></p>}
    </section>
  );
}
