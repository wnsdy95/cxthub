// The commits of a repository with the graph beside them: one row and one link for each commit, its branches, how it
// was merged and what a rebase or a cherry-pick made of it in words, and what explains it.
import { useEffect, useRef, type CSSProperties, type ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import { anchoredCommitWorkedIn, anchoredKey, anchoredShortSha, type AnchoredCommitRow, type AnchoredIndex } from '../anchoredSessions';
import { layoutGitGraph, rowLanes, type GitRow } from '../anchoredGraph';
import { GRAPH_STYLE, laneColor, laneX, lanesWidth } from '../anchoredGraphStyle';
import { commitOrigin, originNoteState, type CommitOrigin } from '../pushOrigins';
import { when } from '../timeFormat';
import { useLocale, useT } from '../i18n';
import { AppLink } from './AppLink';
import { Count, Word } from './Skeleton';
import { sessionTitle } from './AnchoredParts';
import { ProviderMark } from './ProviderMark';
import { WorkedIn } from './WorkedIn';

type AnchoredHref = (selection?: AnchoredSelection) => string;
export type AnchoredGraphLayout = ReturnType<typeof layoutGitGraph<AnchoredCommitRow>>;

/** The node of a commit: a dot; a ring around a dot where lines merge, with a small mark for a squash or rebase merge; hollow where the remote lacks it. */
function CommitNode({ x, missing, merge, squash }: { x: number; missing: boolean; merge: boolean; squash: boolean }) {
  const { nodeY: y, node, squashMark } = GRAPH_STYLE;
  const ring = (radius: number) => <circle className="ds-cg-ring" cx={x} cy={y} r={radius + node.ringOffset} />;
  if (missing) return <g><circle className="ds-cg-pending" cx={x} cy={y} r={node.radius} />{ring(node.radius)}</g>;
  if (!merge) return <g><circle className="ds-cg-node" cx={x} cy={y} r={node.radius} />{ring(node.radius)}</g>;
  const mx = x + squashMark.offset, my = y - squashMark.offset, size = squashMark.size;
  return (
    <g data-node={squash ? 'squash' : 'merge'}>
      <circle className="ds-cg-merge" cx={x} cy={y} r={node.mergeRadius - node.mergeRing / 2} />
      <circle className="ds-cg-dot" cx={x} cy={y} r={node.mergeDot} />
      {squash && <path className="ds-cg-squash" d={`M ${mx} ${my - size} L ${mx + size} ${my} L ${mx} ${my + size} L ${mx - size} ${my} Z`} />}
      {ring(node.mergeRadius)}
    </g>
  );
}

/**
 * The lanes of one row: the lines passing by, those meeting at the commit, and those leaving it. They are as tall as the
 * row, whatever its text takes. A pull request merged by squash or rebase leaves on a solid line, as a merged branch
 * does. A dotted line is no Git parent: it leads from a commit to an earlier version of it, which a rebase or a
 * force-push left, or to the commit it was cherry-picked from. The row's text says each of these.
 */
export function Lanes({ row, lanes, width, missing }: { row: GitRow<AnchoredCommitRow>; lanes: number; width: number; missing: boolean }) {
  const { nodeY, corner, joinY } = GRAPH_STYLE;
  const at = (lane: number) => laneX(lane, lanes);
  const color = (lane: number) => ({ '--c': laneColor(lane) }) as CSSProperties;
  const kind = (soft: boolean | undefined) => (soft ? 'ds-cg-line ds-cg-link' : 'ds-cg-line');
  const x = at(row.lane);
  const bend = (other: number) => ({ side: Math.sign(x - other), turn: Math.min(corner, Math.abs(x - other) / 2) });
  const lines: ReactNode[] = [];
  const line = (key: string, lane: number, from: number, to: number | '100%', soft: boolean | undefined) =>
    <line key={key} className={kind(soft)} style={color(lane)} x1={at(lane)} y1={from} x2={at(lane)} y2={to} />;
  row.incoming.forEach((waiting, lane) => {
    if (waiting === null) return;
    const top = row.incomingSoft[lane];
    if (waiting !== row.node.sha) {
      // A line passing by can turn solid here, where a commit of this row reaches the same commit by a parent of its own.
      const bottom = row.outgoingSoft[lane] ?? top;
      if (top === bottom) lines.push(line(`pass${lane}`, lane, 0, '100%', top));
      else lines.push(line(`pass${lane}`, lane, 0, nodeY, top), line(`pass${lane}b`, lane, nodeY, '100%', bottom));
    } else if (lane === row.lane) lines.push(line('in', lane, 0, nodeY, top));
    else {
      const from = at(lane), { side, turn } = bend(from);
      lines.push(<path key={`join${lane}`} className={kind(top)} style={color(lane)}
        d={`M ${from} 0 V ${joinY - turn} Q ${from} ${joinY} ${from + side * turn} ${joinY} H ${x - side * turn} Q ${x} ${joinY} ${x} ${joinY + turn}`} />);
    }
  });
  if (row.outgoing[row.lane] != null) lines.push(line('out', row.lane, nodeY, '100%', row.outgoingSoft[row.lane]));
  else if (row.cut) lines.push(<line key="cut" className="ds-cg-line ds-cg-cut" style={color(row.lane)} x1={x} y1={nodeY} x2={x} y2="100%" />);
  for (const lane of row.branchesOut) {
    const soft = row.softOut.includes(lane);
    const to = at(lane), { side, turn } = bend(to);
    lines.push(<path key={`fork${lane}`} className={kind(soft)} style={color(lane)} d={`M ${x} ${nodeY} H ${to + side * turn} Q ${to} ${nodeY} ${to} ${nodeY + turn}`}
      data-joined={soft || undefined} data-merged={(!soft && row.mergedOut.includes(lane)) || undefined} />, line(`fork${lane}b`, lane, nodeY + turn, '100%', soft));
  }
  const commit = row.node;
  const squash = Boolean(commit.mergedFrom?.length);
  return (
    <svg className="anchor-lanes" width={width} aria-hidden="true" style={color(row.lane)}>
      {lines}
      <CommitNode x={x} missing={missing} merge={squash || commit.parents.length > 1} squash={squash} />
    </svg>
  );
}

/** What a rebase, a force-push or a cherry-pick made of a commit, in words, each other commit linked. */
export function CopyRelations({ commit, href, detail = false }: { commit: AnchoredCommitRow; href: AnchoredHref; detail?: boolean }) {
  const t = useT();
  const link = (sha: string) => <AppLink href={href({ kind: 'commit', sha })} data-relation-to={sha}><code>{anchoredShortSha(sha)}</code></AppLink>;
  const parts: [string, string, string[]][] = [];
  if (commit.rebasedAs) parts.push(['rebased', t('anchored.rebasedAs'), [commit.rebasedAs]]);
  if (commit.replacedBy) parts.push(['replaced', t('anchored.replacedBy'), [commit.replacedBy]]);
  if (commit.pickedAs?.length) parts.push(['picked-as', t('anchored.pickedAs'), commit.pickedAs]);
  if (commit.pickedFrom) parts.push(['picked-from', t('anchored.pickedFrom'), [commit.pickedFrom]]);
  // The commit that stands for earlier versions says so where it is opened.
  if (detail && commit.earlier?.length) parts.push(['earlier', t('anchored.earlierVersion'), commit.earlier]);
  return (
    <>
      {parts.map(([kind, label, shas]) => (
        <span key={kind} className="ds-cg-rel ds-cg-rel-link anchor-relation" data-relation={kind}>
          {/* The box goes on in a new line where it is wider than the page. A comma stays with the commit before it. */}
          <span>{label}</span>{' '}{shas.map((sha, index) => <span key={sha}>{link(sha)}{index < shas.length - 1 && ', '}</span>)}
        </span>
      ))}
    </>
  );
}

/** A comma no one sees, so that a screen reader pauses between the parts of a row. */
const Comma = () => <span className="ds-vh">, </span>;

function CommitRow({ row, index, origins, selected, base, highlighted, marked, href, lanes, sessionsRead, sessionsPending, pending }: {
  /** One of the commits at the top that are not pushed yet, and whether it is the last of them. */
  pending?: 'more' | 'last';
  row: GitRow<AnchoredCommitRow>; index: AnchoredIndex; origins: Map<string, CommitOrigin>; selected: boolean; base?: string; highlighted: boolean; marked: boolean;
  href: AnchoredHref; lanes: number; sessionsRead: boolean; sessionsPending: boolean;
}) {
  const t = useT();
  const locale = useLocale();
  const commit = row.node;
  // The text starts beside the lanes this row draws, so a busy stretch of the history does not push every other row away.
  const width = lanesWidth(rowLanes(row), lanes);
  // Only once the remote was read can a commit be said to be missing there.
  const missing = index.remoteRead && !commit.remote;
  // A commit a pull request was merged as is named with the other sessions of that pull request's commits, after its own.
  const through = commit.mergedSessions?.length ?? 0;
  const none = commit.links.length === 0 && through === 0;
  const pull = <span className="anchor-through-pull">{t('anchored.throughPull', { number: commit.merged ?? 0 })}</span>;
  // A commit without a session says where it was pushed from, when that is known.
  const origin = none && sessionsRead ? commitOrigin(origins, commit.pushHead) : undefined;
  // Where its segments were worked, kind by kind; the row is a link, so the session's address is on the commit's page.
  const worked = anchoredCommitWorkedIn(commit.links);
  // A cloud session goes by its name when it is the only session here: several names do not fit in the row. A session is
  // often named after its newest commit, and at that commit the row says those words already.
  const [only, ...others] = [...new Set(commit.links.map(link => anchoredKey(link.provider, link.session_id)))];
  const named = only && others.length === 0 && worked.kinds.includes('cloud') ? sessionTitle(index, index.sessions.get(only), t) : undefined;
  const cloudTitle = named === commit.subject ? undefined : named;
  const providers = worked.kinds.length ? [] : [...new Set(commit.links.map(link => link.provider))];
  const related = Boolean(commit.rebasedAs || commit.replacedBy || commit.pickedAs?.length || commit.pickedFrom);
  const tags = commit.heads.length > 0 || commit.merged !== undefined || commit.pullHead !== undefined || commit.sha === base || missing || highlighted;
  return (
    <li className={`anchor-commit-row${selected ? ' on' : ''}${highlighted ? ' hl' : ''}${marked ? ' in' : ''}${pending ? ' pending' : ''}${pending === 'last' ? ' last-pending' : ''}`} style={{ '--lanes': `${width}px` } as CSSProperties}>
      <Lanes row={row} lanes={lanes} width={width} missing={missing} />
      <AppLink className={`anchor-commit${selected ? ' on' : ''}${highlighted ? ' hl' : ''}${marked ? ' in' : ''}`}
        href={href({ kind: 'commit', sha: commit.sha, ...(base ? { base } : {}) })} aria-current={selected ? 'true' : undefined} data-commit={commit.sha} data-lane={row.lane}>
        <span className="anchor-commit-top">
          <span className="anchor-commit-subject">{commit.subject || t('anchored.noSubject')}</span><Comma />
          <code>{anchoredShortSha(commit.sha)}</code><Comma />
        </span>
        {tags && (
          <span className="anchor-commit-tags">
            {commit.heads.map(name => <span key={name} className="ds-cg-branch" style={{ '--c': laneColor(row.lane) } as CSSProperties}><span className="ds-vh">{t('anchored.branchTitle')} </span>{name}<Comma /></span>)}
            {/* A pull request merged by squash or rebase says so in words where the graph draws it merged. */}
            {commit.merged !== undefined && (commit.mergeKind
              ? <span className="ds-cg-rel" data-merge={commit.mergeKind}>{t(commit.mergeKind === 'rebase' ? 'anchored.mergedRebase' : 'anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}</span>
              : <span className="ds-cg-rel">#{commit.merged}</span>)}
            {commit.merged !== undefined && <Comma />}
            {/* A branch that is not merged says why: its pull request is open, or was closed. */}
            {commit.pullHead && <span className="ds-cg-rel" data-pull={commit.pullHead.state}>{t(`anchored.pullHead_${commit.pullHead.state}`, { number: commit.pullHead.number })}<Comma /></span>}
            {missing && <span className="ds-b ds-b-warn ds-b-dash anchor-none">{t('anchored.notPushed')}<Comma /></span>}
            {commit.sha === base && <span className="ds-b ds-b-mark">{t('anchored.compareBase')}</span>}{commit.sha === base && <Comma />}
            {highlighted && <span className="ds-b">{t('anchored.sameSegment')}<Comma /></span>}
          </span>
        )}
        <span className="anchor-commit-meta">
          <span>
            {commit.author}{commit.author && commit.at && ' · '}
            {commit.at && <time dateTime={commit.at}>{when(commit.at, true)}</time>}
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
            {none && sessionsPending && <Word>{t('anchored.segmentCount', { count: 1 })}</Word>}
            {none && sessionsRead && <span className="anchor-none">{t('anchored.noContext')}</span>}
            {origin && <span className="anchor-none" data-origin={originNoteState(origin)}>{t(`anchored.origin_${originNoteState(origin)}`)}</span>}
          </span>
        </span>
      </AppLink>
      {/* Below the row's text, but beside the row's own link in the markup: a link holds no other link. */}
      {related && <p className="anchor-commit-rel"><CopyRelations commit={commit} href={href} /></p>}
    </li>
  );
}

export function AnchoredCommits({ index, layout, origins, selected, base, highlighted, marked, pill, shape, read = false, readNote, onRefresh, refreshing = false, more, moreLabel, href, sessionsRead = true, sessionsPending = false, loading = false, counted = true }: {
  index: AnchoredIndex; layout: AnchoredGraphLayout; selected: string; highlighted: string[]; marked: string[]; href: AnchoredHref;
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
  const { rows, laneCount } = layout;
  // The newest commits no push took to the remote yet stand together at the top.
  const pending = index.remoteRead ? rows.findIndex(row => row.node.remote) : 0;
  const pendingCount = pending < 0 ? rows.length : pending;
  // The first row a press of the button added takes the focus the button may lose.
  const list = useRef<HTMLOListElement>(null);
  const from = useRef<number>();
  useEffect(() => {
    const row = from.current === undefined ? undefined : list.current?.children[from.current];
    if (!row) return;
    row.querySelector('a')?.focus();
    from.current = undefined;
  }, [rows.length]);
  return (
    <section className="anchor-commits" aria-labelledby="anchor-commits-title">
      <header className="anchor-commits-head">
        <h2 id="anchor-commits-title" className="ds-lbl">{t('anchored.commits')} <Count of={counted ? index.commits.length : undefined} /></h2>
        {pill && <span className="anchor-pill">{pill.label}<AppLink href={pill.clear} aria-label={t('anchored.clearFilter', { name: pill.label })}>×</AppLink></span>}
        {readNote && <span className="ds-meta">{readNote}</span>}
        {onRefresh && <button type="button" className="ds-btn ds-btn-s" onClick={onRefresh} disabled={refreshing}>{t(refreshing ? 'anchored.refreshing' : 'anchored.refresh')}</button>}
      </header>
      {index.commits.length === 0 && (shape ?? <p className="anchor-empty">{t(read ? 'anchored.noCommits' : 'anchored.commitsNotRead')}</p>)}
      {pendingCount > 0 && <p className="anchor-unpushed">{t('anchored.unpushedBand')} <span className="ds-b">{t('anchored.heldOnlyYou')}</span></p>}
      <ol className="anchor-commit-list" ref={list}>
        {rows.map((row, at) => (
          <CommitRow pending={at >= pendingCount ? undefined : at === pendingCount - 1 ? 'last' : 'more'} key={row.node.sha} row={row} index={index} origins={origins} selected={row.node.sha === selected} base={base} highlighted={highlighted.includes(row.node.sha)}
            marked={marked.includes(row.node.sha)} href={href} lanes={laneCount} sessionsRead={sessionsRead} sessionsPending={sessionsPending} />
        ))}
      </ol>
      {more && <p className="anchor-commits-more"><button type="button" className="ds-btn ds-btn-s" disabled={loading} onClick={() => { from.current = rows.length; more(); }}>{moreLabel}</button></p>}
    </section>
  );
}
