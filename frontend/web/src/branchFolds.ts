// The versions of a branch that a rebase or a force-push left. A rebase moves a whole branch, so its old commits are taken
// out of the list together and folded under the commit the new version begins with. Nothing of them is lost: the fold
// says how many commits and sessions it holds and where the old branch started, and each commit keeps its row in it.
import { orderGitNodes, rowLanes, type GitRow } from './anchoredGraph';
import type { AnchoredCommitRow } from './anchoredSessions';
import type { RemotePull } from './types';

/** One old version of a branch. */
interface OldVersion {
  /** Its commits and what was merged into it, newest first. */
  shas: string[];
  /** The commit it started from, listed or not. */
  start?: string;
  /** The new version starts from the same commit: a force-push changed the branch and moved it nowhere. A rebase otherwise. */
  pushed: boolean;
}
export interface BranchFold {
  /** The oldest commit that came of the old ones: the fold stands under it. */
  at: string;
  /** Newest first. */
  versions: OldVersion[];
  shas: string[];
  /** No rebase left any of the versions, only force-pushes. */
  pushed: boolean;
  /** Those of `shas` that no commit with a row was made from, such as the middle one of three commits squashed by hand. */
  rest: string[];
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
/** What is known beside the commits. */
interface Known {
  /** The newest commit of the default branch. Without it nothing can be told and nothing is folded. */
  main?: string;
  /** The branches whose work all went on elsewhere: they hold nothing. */
  left: ReadonlyMap<string, string>;
  /** While a branch is at a commit that is not listed yet: what was folded before. Nothing else is then said to be held by nobody. */
  settled?: ReadonlySet<string>;
}

/** Whether a rebase or a force-push left the commit behind. */
export const isOldVersion = (commit?: AnchoredCommitRow): boolean => Boolean(commit?.rebasedAs || commit?.replacedBy);

/** Whether only force-pushes left the commits, and no rebase. */
export const leftByPush = ({ folds, foldOf, commitBySha }: FoldedCommits & { commitBySha: Map<string, AnchoredCommitRow> }, shas: string[]): boolean => shas.length > 0
  && shas.every(sha => folds.get(foldOf.get(sha) ?? '')?.versions.find(version => version.shas.includes(sha))?.pushed ?? Boolean(commitBySha.get(sha)?.replacedBy));

/**
 * Folds the old versions among `commits`, one fold for each branch. A commit is folded when a rebase or a force-push left
 * it, or when only folded commits lead to it and nothing else holds it: the middle one of three commits squashed by
 * hand, or what had been merged into the old version. It keeps its row when a commit that stays leads to it, when an
 * open pull request has it, and when it is a merge of work that would then have nothing above it. The commits of a pull
 * request merged by rebase are folded all together or not at all: their copies on the default branch stand for them.
 */
export function foldOldVersions(commits: AnchoredCommitRow[], commitBySha: Map<string, AnchoredCommitRow>, pulls: RemotePull[], { main, left, settled }: Known): FoldedCommits {
  const folds = new Map<string, BranchFold>(), foldOf = new Map<string, string>();
  if (!main || !commitBySha.has(main) || !commits.some(isOldVersion)) return { folds, foldOf };
  const below = (commit?: AnchoredCommitRow) => commitBySha.get(commit?.parents[0] ?? '');
  const byMerges = orderGitNodes(commits, 'merges');
  const ordered = byMerges.length === commits.length ? byMerges : orderGitNodes(commits);
  const rank = new Map(ordered.map((commit, at) => [commit.sha, at]));
  const newestFirst = (a: string, b: string) => (Date.parse(commitBySha.get(b)!.at) || 0) - (Date.parse(commitBySha.get(a)!.at) || 0) || rank.get(a)! - rank.get(b)!;
  const onMain = new Set<string>(), mainLine = new Set<string>();
  for (let commit = commitBySha.get(main); commit && !mainLine.has(commit.sha); commit = below(commit)) mainLine.add(commit.sha);
  for (const walk = [main]; walk.length > 0;) {
    const sha = walk.pop()!;
    if (onMain.has(sha) || !commitBySha.has(sha)) continue;
    onMain.add(sha);
    walk.push(...commitBySha.get(sha)!.parents);
  }
  const above = new Map<string, string[]>();
  for (const commit of commits) {
    // A squash holds the commits it was made from. The copies of a merge by rebase hold none: they stand for them.
    for (const sha of [...commit.parents, ...(commit.mergeKind === 'rebase' ? [] : commit.mergedFrom ?? [])]) above.set(sha, [...(above.get(sha) ?? []), commit.sha]);
  }
  const open = new Set(pulls.filter(pull => pull.state === 'open').flatMap(pull => [pull.head_sha, ...pull.commits]));
  const merged = new Set(pulls.filter(pull => pull.state === 'merged').flatMap(pull => pull.commits));
  const live = (commit: AnchoredCommitRow) => commit.heads.some(name => !left.has(name));

  // The pull requests merged by rebase whose commits each have their copy.
  const copied = pulls.filter(pull => pull.state === 'merged' && commitBySha.get(pull.merge_sha ?? '')?.mergeKind === 'rebase'
    && pull.commits.every(sha => commitBySha.get(sha)?.rebasedAs));
  const stays = new Set<string>();
  let folded = new Set<string>(), copiedIn = new Map<string, number>();
  for (let again = true; again;) {
    again = false;
    folded = new Set();
    copiedIn = new Map(copied.flatMap(pull => pull.commits.map(sha => [sha, pull.number])));
    for (const commit of ordered) {
      const { sha } = commit, held = above.get(sha) ?? [];
      if (!commit.remote || onMain.has(sha) || open.has(sha) || stays.has(sha) || !held.every(child => folded.has(child))) continue;
      if (isOldVersion(commit) ? merged.has(sha) && !copiedIn.has(sha)
        : held.length === 0 || live(commit) || commit.pickedAs?.length || (settled && !settled.has(sha))) continue;
      folded.add(sha);
    }
    const cut = copied.findIndex(pull => !pull.commits.every(sha => folded.has(sha)));
    if (cut >= 0) {
      copied.splice(cut, 1);
      again = true;
      continue;
    }
    for (const sha of folded) for (const parent of settled?.has(sha) ? [] : commitBySha.get(sha)!.parents.slice(1)) {
      const work = commitBySha.get(parent);
      if (!work || folded.has(parent) || onMain.has(parent) || merged.has(parent) || work.heads.length > 0 || work.pullHead || above.get(parent)!.some(child => !folded.has(child))) continue;
      stays.add(sha);
      again = true;
    }
  }

  // The commit that stands for an old one now, the end of its chain of versions. It can itself be in a fold.
  const nowOf = (sha: string) => {
    let commit = commitBySha.get(sha)!;
    for (const seen = new Set<string>(); folded.has(commit.sha) && !seen.has(commit.sha);) {
      seen.add(commit.sha);
      commit = commitBySha.get(commit.rebasedAs ?? commit.replacedBy ?? '') ?? commit;
    }
    return commit.sha;
  };
  // The commits of a new version, from one of them down: the copies one pull request was merged as, or a branch down to
  // where it left the default branch or another branch ends.
  const pullsOf = new Map<string, number[]>();
  for (const pull of pulls) if (pull.state !== 'closed') for (const sha of pull.commits) pullsOf.set(sha, [...(pullsOf.get(sha) ?? []), pull.number]);
  const ends = new Set(pulls.filter(pull => pull.state !== 'closed').map(pull => pull.head_sha));
  const mergedAs = (commit?: AnchoredCommitRow) => commit?.partOf ?? commit?.merged;
  const lines = new Map<string, Set<string>>();
  const lineOf = (sha: string) => {
    let line = lines.get(sha);
    if (line) return line;
    lines.set(sha, line = new Set([sha]));
    const top = commitBySha.get(sha);
    for (let commit = below(top); commit && !line.has(commit.sha); commit = below(commit)) {
      if (mainLine.has(sha) ? mergedAs(commit) !== mergedAs(top) : mainLine.has(commit.sha) || ends.has(commit.sha) || live(commit)) break;
      line.add(commit.sha);
    }
    return line;
  };

  // The old versions, oldest first: a commit two of them have is the older one's, and the newer one starts from it. What
  // was merged into one comes after them all. Where the commits below went on in another branch, or are those of a pull
  // request merged by rebase, another version ends.
  interface Part extends OldVersion { at?: string; top?: string }
  const partOf = new Map<string, Part>();
  let parts: Part[] = [];
  const tips = ordered.map(commit => commit.sha).filter(sha => folded.has(sha)
    && !above.get(sha)?.some(child => folded.has(child) && commitBySha.get(child)!.parents[0] === sha && copiedIn.get(child) === copiedIn.get(sha)));
  const joined = (tip: string) => Boolean(above.get(tip)?.some(child => commitBySha.get(child)!.parents[0] !== tip));
  for (const tip of tips.sort((a, b) => Number(joined(a)) - Number(joined(b)) || newestFirst(b, a))) {
    let part: Part | undefined;
    for (let commit = commitBySha.get(tip); commit && folded.has(commit.sha) && !partOf.has(commit.sha); commit = below(commit)) {
      const now = nowOf(commit.sha), stands = folded.has(now) ? undefined : now;
      if (!part || copiedIn.get(commit.sha) !== copiedIn.get(part.shas[0]) || (stands && part.top && !lineOf(part.top).has(stands) && !lineOf(stands).has(part.top))) parts.push(part = { shas: [], pushed: false });
      if (stands) {
        if (!part.top || lineOf(stands).has(part.top)) part.top = stands;
        if (!part.at || lineOf(part.at).has(stands)) part.at = stands;
      }
      part.shas.push(commit.sha);
      part.start = commit.parents[0];
      partOf.set(commit.sha, part);
    }
  }
  // A version whose own commits became nothing goes where the version it became went. What was merged into a version
  // goes with it, unless it went on in another branch.
  for (let count = -1, open = parts; open.length !== count; open = open.filter(part => !part.at && part.shas.length > 0)) {
    count = open.length;
    for (const part of open) {
      const became = part.at ? undefined : part.shas.map(sha => partOf.get(nowOf(sha))).find(other => other !== part && other?.at);
      const into = became ? undefined : above.get(part.shas[0])?.map(child => partOf.get(child)).find(other => other !== part && other?.at
        && (!part.at || (joined(part.shas[0]) && (lineOf(other.at).has(part.at) || lineOf(part.at).has(other.at)))));
      if (became) part.at = became.at;
      if (!into) continue;
      if (part.at && lineOf(into.at!).has(part.at)) into.at = part.at;
      if (part.shas.includes(into.start ?? '')) into.start = part.start;
      into.shas.push(...part.shas);
      for (const sha of part.shas) partOf.set(sha, into);
      part.shas = [];
    }
  }
  parts = parts.filter(part => part.at && part.shas.length > 0);
  for (const part of parts) {
    part.shas.sort((a, b) => rank.get(a)! - rank.get(b)!);
    // Only a force-push: as many commits down as the old version had, or fewer, the new one starts from the same commit.
    const host = commitBySha.get(part.at!)!;
    if (mainLine.has(host.sha) && mergedAs(host)) continue;
    let start = commitBySha.get(part.shas.filter(sha => nowOf(sha) === part.at).at(-1) ?? part.shas[0])!.parents[0], room = 0;
    for (; folded.has(start); start = commitBySha.get(start)!.parents[0]) room++;
    for (let commit: AnchoredCommitRow | undefined = host; commit && room >= 0 && !part.pushed; commit = below(commit), room--) part.pushed = commit.parents[0] === start;
  }

  // A branch has one fold, under the oldest commit that came of any of its versions. Two folds are of one branch when a
  // pull request has the commits of both, or when a version of one went on in the other.
  const hosts = new Map<string, Part[]>();
  for (const part of parts) hosts.set(part.at!, [...(hosts.get(part.at!) ?? []), part]);
  const went = (group: Part[]) => new Set(group.flatMap(part => part.shas.flatMap(sha => [sha, nowOf(sha), commitBySha.get(sha)!.rebasedAs ?? commitBySha.get(sha)!.replacedBy ?? sha])));
  for (const at of [...hosts.keys()].sort((a, b) => rank.get(a)! - rank.get(b)!)) {
    const group = hosts.get(at)!, here = went(group);
    const lower = [...lineOf(at)].find(sha => sha !== at && hosts.has(sha) && (mainLine.has(at) || pullsOf.get(at)?.some(number => pullsOf.get(sha)?.includes(number))
      || group.some(part => partOf.get(part.start ?? '')?.at === sha) || [...went(hosts.get(sha)!)].some(each => here.has(each))));
    if (!lower) continue;
    hosts.set(lower, [...hosts.get(lower)!, ...group]);
    hosts.delete(at);
  }
  for (const [at, group] of hosts) {
    const versions = group.sort((a, b) => newestFirst(a.shas[0], b.shas[0])).map(({ shas, start, pushed }) => ({ shas, ...(start ? { start } : {}), pushed }));
    const shas = versions.flatMap(version => version.shas), held = shas.map(sha => commitBySha.get(sha)!);
    for (const sha of shas) foldOf.set(sha, at);
    folds.set(at, { at, versions, shas, pushed: versions.every(version => version.pushed), rest: shas.filter(sha => folded.has(nowOf(sha))),
      sessions: [...new Set(held.flatMap(commit => commit.links.map(link => `${link.provider}:${link.session_id}`)))],
      heads: held.flatMap(commit => commit.heads), closed: held.flatMap(commit => (commit.pullHead?.state === 'closed' ? [commit.pullHead.number] : [])) });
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
