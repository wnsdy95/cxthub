// What stands beside a commit's text: the lines of the branches, the commit's node, and the line of an old version of a
// branch that a fold under the commit holds. The row's text says each relation in words, so all of it is decoration.
import type { CSSProperties, ReactNode } from 'react';
import type { AnchoredCommitRow } from '../anchoredSessions';
import type { GitRow } from '../anchoredGraph';
import { isOldVersion, type FoldLanes } from '../branchFolds';
import { GRAPH_STYLE, laneColor, laneX } from '../anchoredGraphStyle';

const { nodeY, corner, joinY, node, arrow, foldY } = GRAPH_STYLE;
const color = (lane: number) => ({ '--c': laneColor(lane) }) as CSSProperties;

/** The small drawings in the labels, each the shape its commit has in the graph, and an arrow up to the newer version. */
const GLYPHS = {
  merged: <><circle cx="5.5" cy="5.5" r="4.5" /><circle className="ds-cg-glyph-fill" cx="5.5" cy="5.5" r="2" /></>,
  open: <circle cx="5.5" cy="5.5" r="4" />,
  closed: <path d="M 2 2 l 7 7 M 9 2 l -7 7" />,
  newer: <><path className="ds-cg-glyph-thin" d="M 5.5 11 V 5" /><path className="ds-cg-glyph-fill" d="M 5.5 0 L 9 5 H 2 Z" /></>,
};
export const Glyph = ({ of }: { of: keyof typeof GLYPHS }) => <svg className="ds-cg-glyph" viewBox="0 0 11 11" aria-hidden="true">{GLYPHS[of]}</svg>;

/** What one row draws of the folds: its own and the lines of those above it, and which of its lanes belong to old versions. */
export interface RowFolds { place: FoldLanes['rows'][number]; old: { incoming: boolean[]; outgoing: boolean[] } }

/** The classes of a line. One that is no Git parent leads to the source of a cherry-pick in dots, or, dashed, from an old version up to the new one: what belongs to an old version is thin and gray. */
const kind = (soft: boolean | undefined, old = false) => `ds-cg-line${old ? ' ds-cg-old' : ''}${soft ? old ? ' ds-cg-link' : ' ds-cg-pick' : ''}`;

/** A line that comes in at the top on one lane and turns to another above the node. */
function across(from: number, to: number): string {
  const side = Math.sign(to - from), turn = Math.min(corner, Math.abs(to - from) / 2);
  return `M ${from} 0 V ${joinY - turn} Q ${from} ${joinY} ${from + side * turn} ${joinY} H ${to - side * turn} Q ${to} ${joinY} ${to} ${joinY + turn}`;
}

/** A line that leaves a node sideways and turns down, with an arrowhead at the node when `edge`, the node's own reach, is given and there is room for one. */
function leave(x: number, to: number, edge?: number): { d: string; below: number; head?: string } {
  const side = Math.sign(to - x), room = Math.abs(to - x);
  const tip = (edge ?? 0) + arrow.gap, start = tip + arrow.length - 1;
  const pointed = edge !== undefined && room - start >= arrow.half;
  const turn = Math.min(corner, pointed ? room - start : room / 2);
  return {
    d: `M ${x + side * (pointed ? start : 0)} ${nodeY} H ${to - side * turn} Q ${to} ${nodeY} ${to} ${nodeY + turn}`, below: nodeY + turn,
    ...(pointed ? { head: `M ${x + side * tip} ${nodeY} l ${side * arrow.length} ${-arrow.half} v ${2 * arrow.half} Z` } : {}),
  };
}

/** How far the node of a commit reaches from its middle. */
function reach(commit: AnchoredCommitRow): number {
  if (commit.parents.length > 1) return node.mergeRadius;
  if (commit.mergeKind === 'squash') return node.squashRadius;
  return isOldVersion(commit) ? node.oldRadius : commit.pullHead?.state === 'open' ? node.openRadius : node.radius;
}

/**
 * The node of a commit: a dot. A large one where a pull request was squashed into it, with the number of commits from
 * two up; a ring around a dot where lines merge; small and gray for an old version; a ring or a cross where a pull
 * request ends that is open or was closed; hollow and dashed where the remote lacks the commit.
 */
function CommitNode({ commit, x, missing }: { commit: AnchoredCommitRow; x: number; missing: boolean }) {
  const y = nodeY, size = reach(commit), many = commit.mergedCommits ?? 0;
  const ring = <circle className="ds-cg-ring" cx={x} cy={y} r={size + node.ringOffset} />;
  if (missing) return <g><circle className="ds-cg-pending" cx={x} cy={y} r={node.radius} />{ring}</g>;
  if (commit.parents.length > 1) {
    return <g data-node="merge"><circle className="ds-cg-merge" cx={x} cy={y} r={node.mergeRadius - node.mergeRing / 2} /><circle className="ds-cg-dot" cx={x} cy={y} r={node.mergeDot} />{ring}</g>;
  }
  if (commit.mergeKind === 'squash') {
    // Three digits do not fit; the label says the number too.
    return <g data-node="squash"><circle className="ds-cg-node ds-cg-sum" cx={x} cy={y} r={size} />{many > 1 && many < 100 && <text className="ds-cg-count" x={x} y={y}>{many}</text>}{ring}</g>;
  }
  if (isOldVersion(commit)) return <g data-node="old"><circle className="ds-cg-old-node" cx={x} cy={y} r={size} />{ring}</g>;
  if (commit.pullHead?.state === 'open') return <g data-node="open"><circle className="ds-cg-merge" cx={x} cy={y} r={node.openRadius - node.mergeRing / 2} />{ring}</g>;
  if (commit.pullHead) {
    const at = node.crossReach;
    return <g data-node="closed"><path className="ds-cg-closed" d={`M ${x - at} ${y - at} l ${2 * at} ${2 * at} M ${x + at} ${y - at} l ${-2 * at} ${2 * at}`} />{ring}</g>;
  }
  return <g><circle className="ds-cg-node" cx={x} cy={y} r={size} />{ring}</g>;
}

/** The lines of open folds that pass a row, or end at its commit. */
function FoldLines({ folds, at, x }: { folds: RowFolds | undefined; at: (lane: number) => number; x: number }) {
  return <>{folds?.place.lines.map(({ from, lane, ends }) => {
    const to = ends ? x : at(lane);
    return <g key={lane} data-old-line={ends ? 'ends' : 'passes'}>
      {from === lane && !ends ? <line className={kind(false, true)} x1={to} y1={0} x2={to} y2="100%" />
        : <><path className={kind(false, true)} d={across(at(from), to)} />{!ends && <line className={kind(false, true)} x1={to} y1={joinY + Math.min(corner, Math.abs(to - at(from)) / 2)} x2={to} y2="100%" />}</>}
    </g>;
  })}</>;
}

/**
 * The lanes of one row: the lines passing by, those meeting at the commit, and those leaving it. They are as tall as the
 * row, whatever its text takes. A pull request that was squashed is one line from its newest commit to the node it was
 * merged as, with an arrowhead there. A line of dots or dashes is no Git parent: dots lead from a commit to the one it
 * was cherry-picked from; gray dashes, with an arrowhead at the newer one, to an old version of it or of its branch.
 */
export function Lanes({ row, lanes, width, missing, folds }: { row: GitRow<AnchoredCommitRow>; lanes: number; width: number; missing: boolean; folds?: RowFolds }) {
  const at = (lane: number) => laneX(lane, lanes);
  const commit = row.node, x = at(row.lane), edge = missing ? node.radius : reach(commit);
  const lines: ReactNode[] = [];
  const line = (key: string, lane: number, from: number, to: number | '100%', soft: boolean | undefined, old: boolean | undefined) =>
    <line key={key} className={kind(soft, old)} style={color(lane)} x1={at(lane)} y1={from} x2={at(lane)} y2={to} />;
  row.incoming.forEach((waiting, lane) => {
    if (waiting === null) return;
    const top = row.incomingSoft[lane], oldTop = folds?.old.incoming[lane];
    if (waiting !== commit.sha) {
      // A line passing by can turn solid here, where a commit of this row reaches the same commit by a parent of its own.
      const bottom = row.outgoingSoft[lane] ?? top, oldBottom = folds?.old.outgoing[lane];
      if (top === bottom && oldTop === oldBottom) lines.push(line(`pass${lane}`, lane, 0, '100%', top, oldTop));
      else lines.push(line(`pass${lane}`, lane, 0, nodeY, top, oldTop), line(`pass${lane}b`, lane, nodeY, '100%', bottom, oldBottom));
    } else if (lane === row.lane) lines.push(line('in', lane, 0, nodeY, top, oldTop));
    else lines.push(<path key={`join${lane}`} className={kind(top, oldTop)} style={color(lane)} d={across(at(lane), x)} />);
  });
  if (row.outgoing[row.lane] != null) lines.push(line('out', row.lane, nodeY, '100%', row.outgoingSoft[row.lane], folds?.old.outgoing[row.lane]));
  else if (row.cut) lines.push(<line key="cut" className="ds-cg-line ds-cg-cut" style={color(row.lane)} x1={x} y1={nodeY} x2={x} y2="100%" />);
  for (const lane of row.branchesOut) {
    const soft = row.softOut.includes(lane), merged = !soft && row.mergedOut.includes(lane);
    const old = soft && row.outgoing[lane] !== commit.pickedFrom;
    const { d, below, head } = leave(x, at(lane), old || merged ? edge : undefined);
    lines.push(<path key={`fork${lane}`} className={kind(soft, old)} style={color(lane)} d={d} data-joined={soft || undefined} data-merged={merged || undefined} />, line(`fork${lane}b`, lane, below, '100%', soft, old));
    if (head) lines.push(<path key={`head${lane}`} className={`ds-cg-arrow${old ? ' ds-cg-old-node' : ''}`} style={color(lane)} d={head} />);
  }
  const stub = folds?.place.fold === undefined ? undefined : leave(x, at(folds.place.fold), edge);
  return (
    <svg className="anchor-lanes" width={width} aria-hidden="true" style={color(row.lane)}>
      <FoldLines folds={folds} at={at} x={x} />
      {stub && <g data-old-line="starts">
        <path className={kind(true, true)} d={stub.d} />
        <line className={kind(true, true)} x1={at(folds!.place.fold!)} y1={stub.below} x2={at(folds!.place.fold!)} y2="100%" />
        {stub.head && <path className="ds-cg-arrow ds-cg-old-node" d={stub.head} />}
      </g>}
      {lines}
      <CommitNode commit={commit} x={x} missing={missing} />
    </svg>
  );
}

/**
 * The lanes beside a fold, under the row of its commit: the lines that go on to the next row, and the old version's own.
 * Closed, that one ends at a small dot. Open, it leads to the version's newest commit (`first`), joins its commits, and
 * after the last one goes on where the version started from a commit further down.
 */
export function FoldLanesBeside({ row, lanes, width, folds, part }: {
  row: GitRow<AnchoredCommitRow>; lanes: number; width: number; folds: RowFolds;
  part: 'closed' | 'above' | 'end' | { commit: AnchoredCommitRow; first: boolean; goesOn: boolean };
}) {
  const at = (lane: number) => laneX(lane, lanes), x = at(folds.place.fold!);
  const own = (from: number, to: number | '100%', dashed: boolean) => <line className={kind(dashed, true)} x1={x} y1={from} x2={x} y2={to} />;
  return (
    <svg className="anchor-lanes" width={width} aria-hidden="true">
      {folds.place.lines.map(({ lane, ends }) => !ends && <line key={lane} className={kind(false, true)} x1={at(lane)} y1={0} x2={at(lane)} y2="100%" />)}
      {row.outgoing.map((next, lane) => next !== null && <line key={lane} className={kind(row.outgoingSoft[lane], folds.old.outgoing[lane])} style={color(lane)} x1={at(lane)} y1={0} x2={at(lane)} y2="100%" />)}
      {row.cut && row.outgoing[row.lane] == null && <line className="ds-cg-line ds-cg-cut" style={color(row.lane)} x1={at(row.lane)} y1={0} x2={at(row.lane)} y2="100%" />}
      {part === 'closed' ? <>{own(0, foldY, true)}<circle className="ds-cg-old-node" cx={x} cy={foldY} r={node.oldRadius} /></>
        : part === 'above' ? own(0, '100%', true)
          : part === 'end' ? folds.place.goesOn && own(0, '100%', false)
          : <>{own(0, nodeY, part.first)}{part.goesOn && own(nodeY, '100%', false)}
            <g data-node="old"><circle className="ds-cg-old-node" cx={x} cy={nodeY} r={node.oldRadius} /><circle className="ds-cg-ring" cx={x} cy={nodeY} r={node.oldRadius + node.ringOffset} /></g></>}
    </svg>
  );
}
