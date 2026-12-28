// The versions of a branch that a rebase or a force-push left. A rebase moves a whole branch, so its old commits are taken
// out of the list together and folded under the commit the new version begins with. Nothing of them is lost: the fold
// says how many commits and sessions it holds and where the old branch started, and each commit keeps its row in it.
import { orderGitNodes, rowLanes, type GitRow } from './anchoredGraph';
import type { AnchoredCommitRow } from './anchoredSessions';
import type { RemotePull } from './types';

/** The commits of one old version of a branch, newest first, and the commit it started from, listed or not. */
interface OldVersion { shas: string[]; start?: string }
export interface BranchFold {
  /** The oldest commit that came of the old ones: the fold stands under it. */
  at: string;
  /** Newest first. */
  versions: OldVersion[];
  shas: string[];
  /** Only force-pushes that changed the commits left these versions; a rebase otherwise. */
  pushed: boolean;
  /** The sessions with a segment that ends at one of the commits, each once. */
  sessions: string[];
  /** Branch names still at one of the commits, and pull requests that were closed there without a merge. */
  heads: string[];
  closed: number[];
}
export interface FoldedCommits {
  /** By the commit a fold stands under, and for each commit in a fold that commit. */
  folds: Map<string, BranchFold>;
  foldOf: Map<string, string>;
}

/** Whether a rebase or a force-push left the commit behind. */
export const isOldVersion = (commit?: AnchoredCommitRow): boolean => Boolean(commit?.rebasedAs || commit?.replacedBy);

/**
 * Folds the old versions among `commits`. A commit is folded when a rebase or a force-push left it, or when only folded
 * commits lead to it and nothing else holds it, such as the middle one of three commits squashed by hand. It keeps its
 * row when a commit that stays leads to it, when an open pull request has it, and when it is a merge of work that would
 * then have nothing above it. The commits of a pull request merged by rebase are folded all together or not at all: their
 * copies on the default branch stand for them. `main` is the newest commit of the default branch; without it nothing can
 * be told and nothing is folded.
 */
export function foldOldVersions(commits: AnchoredCommitRow[], commitBySha: Map<string, AnchoredCommitRow>, pulls: RemotePull[], main?: string): FoldedCommits {
  const none: FoldedCommits = { folds: new Map(), foldOf: new Map() };
  if (!main || !commitBySha.has(main) || !commits.some(isOldVersion)) return none;
  const ordered = orderGitNodes(commits);
  const onMain = new Set<string>();
  for (const walk = [main]; walk.length > 0;) {
    const sha = walk.pop()!;
    if (onMain.has(sha) || !commitBySha.has(sha)) continue;
    onMain.add(sha);
    walk.push(...commitBySha.get(sha)!.parents);
  }
  const above = new Map<string, string[]>();
  for (const commit of commits) for (const parent of commit.parents) above.set(parent, [...(above.get(parent) ?? []), commit.sha]);
  const open = new Set(pulls.filter(pull => pull.state === 'open').flatMap(pull => [pull.head_sha, ...pull.commits]));
  const merged = new Set(pulls.filter(pull => pull.state === 'merged').flatMap(pull => pull.commits));
  // The pull requests merged by rebase whose commits each have their copy.
  const copied = pulls.filter(pull => pull.state === 'merged' && commitBySha.get(pull.merge_sha ?? '')?.mergeKind === 'rebase'
    && pull.commits.every(sha => commitBySha.get(sha)?.rebasedAs));
  let folded = new Set<string>();
  for (let whole = false; !whole;) {
    folded = new Set();
    const moved = new Set(copied.flatMap(pull => pull.commits));
    for (const commit of ordered) {
      const { sha } = commit;
      if (!commit.remote || onMain.has(sha) || open.has(sha) || (merged.has(sha) && !moved.has(sha))) continue;
      const children = above.get(sha) ?? [];
      if (!children.every(child => folded.has(child))) continue;
      if (!isOldVersion(commit) && (children.length === 0 || commit.heads.length > 0 || commit.earlier?.length || commit.pickedAs?.length)) continue;
      if (!commit.parents.slice(1).every(parent => onMain.has(parent) || !commitBySha.has(parent))) continue;
      folded.add(sha);
    }
    const stays = copied.findIndex(pull => !pull.commits.every(sha => folded.has(sha)));
    if (stays === -1) whole = true;
    else copied.splice(stays, 1);
  }
  // The commit with a row that stands for an old one now: the end of its chain of versions.
  const standsFor = (sha: string) => {
    let commit = commitBySha.get(sha);
    for (const seen = new Set<string>(); commit && folded.has(commit.sha) && !seen.has(commit.sha);) {
      seen.add(commit.sha);
      commit = commitBySha.get(commit.rebasedAs ?? commit.replacedBy ?? '');
    }
    return commit && !folded.has(commit.sha) ? commit : undefined;
  };
  const folds = new Map<string, BranchFold>();
  const foldOf = new Map<string, string>();
  for (const tip of ordered) {
    if (!folded.has(tip.sha) || foldOf.has(tip.sha)) continue;
    const version: AnchoredCommitRow[] = [];
    let next: AnchoredCommitRow | undefined = tip;
    while (next && folded.has(next.sha) && !foldOf.has(next.sha)) {
      version.push(next);
      next = commitBySha.get(next.parents[0] ?? '');
    }
    const came = new Set(version.map(commit => standsFor(commit.sha)?.sha).filter(sha => sha !== undefined));
    // A merged line has no newer version of its own: it goes where the commit that merged it went.
    const newest = standsFor(tip.sha) ?? commitBySha.get([...came][0] ?? foldOf.get(above.get(tip.sha)?.[0] ?? '') ?? '');
    if (!newest) {
      for (const commit of version) folded.delete(commit.sha);
      continue;
    }
    let at = newest;
    came.delete(at.sha);
    const landed = onMain.has(at.sha);
    for (let below = commitBySha.get(at.parents[0] ?? ''); below && came.size > 0 && (landed ? came.has(below.sha) : !onMain.has(below.sha)); below = commitBySha.get(below.parents[0] ?? '')) {
      if (came.delete(below.sha)) at = below;
    }
    const start = version[version.length - 1].parents[0];
    let fold = folds.get(at.sha);
    if (!fold) folds.set(at.sha, fold = { at: at.sha, versions: [], shas: [], pushed: true, sessions: [], heads: [], closed: [] });
    fold.versions.push({ shas: version.map(commit => commit.sha), ...(start ? { start } : {}) });
    for (const commit of version) {
      foldOf.set(commit.sha, at.sha);
      if (commit.rebasedAs) fold.pushed = false;
    }
  }
  for (const fold of folds.values()) {
    // The commits come children first, not strictly by time: the version whose newest commit is the later one is first.
    const newest = (version: OldVersion) => Date.parse(commitBySha.get(version.shas[0])!.at) || 0;
    fold.versions.sort((a, b) => newest(b) - newest(a) || b.shas[0].localeCompare(a.shas[0]));
    fold.shas = fold.versions.flatMap(version => version.shas);
    const held = fold.shas.map(sha => commitBySha.get(sha)!);
    fold.sessions = [...new Set(held.flatMap(commit => commit.links.map(link => `${link.provider}:${link.session_id}`)))];
    fold.heads = held.flatMap(commit => commit.heads);
    fold.closed = held.flatMap(commit => (commit.pullHead?.state === 'closed' ? [commit.pullHead.number] : []));
  }
  return { folds, foldOf };
}

/** The commits that keep a row of their own. No line leads to one that has none: what joined an old version, or was merged from it, is drawn without it. */
export function withoutFolded(commits: AnchoredCommitRow[], foldOf: ReadonlyMap<string, string>): AnchoredCommitRow[] {
  if (foldOf.size === 0) return commits;
  const rows = (shas?: string[]) => shas?.filter(sha => !foldOf.has(sha));
  return commits.filter(commit => !foldOf.has(commit.sha)).map(commit =>
    ([...(commit.joined ?? []), ...(commit.mergedFrom ?? [])].some(sha => foldOf.has(sha)) ? { ...commit, joined: rows(commit.joined), mergedFrom: rows(commit.mergedFrom) } : commit));
}

/** A thin line down from an open fold, in one row under it: the lane it comes in on, the lane it goes on in, and whether it ends at the row's commit. */
export interface FoldLine { from: number; lane: number; ends: boolean }
export interface FoldLanes {
  /** For each row the lines that pass it or end there, the lane its own fold stands on, whether a line goes on below that fold, and how many lanes the row draws in all. */
  rows: { lines: FoldLine[]; fold?: number; goesOn?: boolean; used: number }[];
  /** How many lanes the whole graph has room for. */
  lanes: number;
}

/**
 * Where the folds are drawn beside the laid out commits. A fold stands right of the lanes of its commit. When it is open,
 * the line of its oldest version goes on to the commit that version started from, right of everything it passes: opening
 * a fold moves no other line. It is left out when that commit has no row further down; the fold says it in words.
 */
export function foldLanes(rows: GitRow<AnchoredCommitRow>[], folds: Map<string, BranchFold>, open: ReadonlySet<string>): FoldLanes {
  const place = new Map(rows.map((row, at) => [row.node.sha, at]));
  const placed: FoldLanes['rows'] = rows.map(row => ({ lines: [], used: rowLanes(row), ...(folds.has(row.node.sha) ? { fold: rowLanes(row) } : {}) }));
  rows.forEach((row, at) => {
    const here = placed[at];
    if (here.fold === undefined) return;
    here.used = Math.max(here.used, here.fold + 1);
    const start = open.has(row.node.sha) ? place.get(folds.get(row.node.sha)!.versions.at(-1)!.start ?? '') : undefined;
    if (start === undefined || start <= at) return;
    here.goesOn = true;
    const passed = placed.slice(at + 1, start + 1);
    let lane = here.fold;
    if (passed.length > 1) {
      lane = Math.max(...passed.map((next, index) => rowLanes(rows[at + 1 + index]) + Number(next.fold !== undefined)));
      while (passed.some(next => next.lines.some(line => line.lane === lane || line.from === lane))) lane++;
    }
    passed.forEach((next, index) => {
      const from = index === 0 ? here.fold! : lane;
      next.lines.push({ from, lane, ends: index === passed.length - 1 });
      next.used = Math.max(next.used, from + 1, lane + 1);
    });
  });
  // How close the lanes stand is decided without the lines of open folds: they stand past the last lane where they must.
  return { rows: placed, lanes: placed.reduce((most, row, at) => Math.max(most, rowLanes(rows[at]) + Number(row.fold !== undefined)), 0) };
}

/** For each row, which lanes come in and go out as the line of an old version that keeps its row: drawn thin, as in a fold. */
export function oldLanes(rows: GitRow<AnchoredCommitRow>[]): { incoming: boolean[]; outgoing: boolean[] }[] {
  let above: boolean[] = [];
  const old = new Set(rows.filter(row => isOldVersion(row.node)).map(row => row.node.sha));
  return rows.map(row => {
    const incoming = above;
    // A line another commit also uses is not only the old version's.
    const outgoing = row.outgoing.map((next, lane) => next !== null && (row.softOut.includes(lane) ? old.has(next) && (row.incoming[lane] !== next || Boolean(incoming[lane]))
      : lane === row.lane || row.branchesOut.includes(lane) ? old.has(row.node.sha) && (lane === row.lane || row.incoming[lane] !== next || Boolean(incoming[lane])) : Boolean(incoming[lane])));
    above = outgoing;
    return { incoming, outgoing };
  });
}
