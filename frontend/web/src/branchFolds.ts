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
  /**
   * While the server reads a push: what was folded before, and the newest time of a commit that a branch may hold beyond
   * those read so far. Nothing up to that time is newly said to be held by nobody.
   */
  settled?: ReadonlySet<string>;
  unknownFrom?: number;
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
export function foldOldVersions(commits: AnchoredCommitRow[], commitBySha: Map<string, AnchoredCommitRow>, pulls: RemotePull[], { main, left, settled, unknownFrom = -Infinity }: Known): FoldedCommits {
  const folds = new Map<string, BranchFold>(), foldOf = new Map<string, string>();
  if (!main || !commitBySha.has(main) || !commits.some(isOldVersion)) return { folds, foldOf };
  const below = (commit?: AnchoredCommitRow) => commitBySha.get(commit?.parents[0] ?? '');
  const byMerges = orderGitNodes(commits, 'merges');
  const ordered = byMerges.length === commits.length ? byMerges : orderGitNodes(commits);
  const rank = new Map(ordered.map((commit, at) => [commit.sha, at]));
  const newestFirst = (a: string, b: string) => (Date.parse(commitBySha.get(b)!.at) || 0) - (Date.parse(commitBySha.get(a)!.at) || 0) || rank.get(a)! - rank.get(b)!;
  const onMain = new Set<string>(), mainLine = new Map<string, number>();
  for (let commit = commitBySha.get(main); commit && !mainLine.has(commit.sha); commit = below(commit)) mainLine.set(commit.sha, mainLine.size);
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
  const mergedInto = new Map<string, string[]>();
  for (const pull of pulls) if (pull.state === 'merged') for (const sha of pull.commits) mergedInto.set(sha, [...(mergedInto.get(sha) ?? []), pull.merge_sha ?? '']);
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
      if (isOldVersion(commit) ? !copiedIn.has(sha) && mergedInto.get(sha)?.some(merge => !folded.has(merge))
        : held.length === 0 || live(commit) || commit.pickedAs?.length || (settled && !settled.has(sha) && !(Date.parse(commit.at) > unknownFrom))) continue;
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
      if (!work || folded.has(parent) || onMain.has(parent) || mergedInto.has(parent) || work.heads.length > 0 || work.pullHead || above.get(parent)!.some(child => !folded.has(child))) continue;
      stays.add(sha);
      again = true;
    }
  }

  // The commit that stands for an old one now, the end of its chain of versions. It can itself be in a fold.
  const nows = new Map<string, string>();
  const nowOf = (sha: string) => {
    const chain = new Set<string>();
    let now = sha;
    while (folded.has(now) && !nows.has(now) && !chain.has(now)) {
      chain.add(now);
      const { rebasedAs, replacedBy } = commitBySha.get(now)!, next = rebasedAs ?? replacedBy ?? now;
      if (commitBySha.has(next)) now = next;
    }
    now = nows.get(now) ?? now;
    for (const each of chain) nows.set(each, now);
    return now;
  };
  // The commits of a new version, from one of them down: the copies one pull request was merged as, or a branch down to
  // where it left the default branch or another branch ends. A commit that came to the default branch in no pull request
  // is loose: nothing tells where what it came with begins.
  const ends = new Set(pulls.filter(pull => pull.state !== 'closed').map(pull => pull.head_sha));
  const pullsOf = new Map<string, number[]>();
  for (const pull of pulls) if (pull.state !== 'closed') for (const sha of pull.commits) pullsOf.set(sha, [...(pullsOf.get(sha) ?? []), pull.number]);
  const mergedAs = (sha: string) => commitBySha.get(sha)?.partOf ?? commitBySha.get(sha)?.merged;
  const loose = (sha: string) => mainLine.has(sha) && mergedAs(sha) === undefined;
  const lines = new Map<string, Set<string>>();
  const lineOf = (sha: string) => {
    let line = lines.get(sha);
    if (line) return line;
    lines.set(sha, line = new Set([sha]));
    if (loose(sha)) return line;
    for (let commit = below(commitBySha.get(sha)); commit && !line.has(commit.sha); commit = below(commit)) {
      if (mainLine.has(sha) ? mergedAs(commit.sha) !== mergedAs(sha) : mainLine.has(commit.sha) || ends.has(commit.sha) || live(commit)) break;
      line.add(commit.sha);
    }
    return line;
  };
  /** Whether the second commit is the first one or lies under it in the same new version. */
  const leads = (sha: string, other: string) => (loose(sha) && loose(other) ? mainLine.get(other)! >= mainLine.get(sha)! : lineOf(sha).has(other));

  // The old versions, oldest first: a commit two of them have is the older one's, and the newer one starts from it. What
  // was merged into one comes after them all. Where the commits below went on in another branch, or are those of a pull
  // request merged by rebase, another version ends. One that is loose on the default branch only landed there early.
  interface Part extends OldVersion { at?: string; top?: string }
  const partOf = new Map<string, Part>();
  let parts: Part[] = [];
  const tips = ordered.map(commit => commit.sha).filter(sha => folded.has(sha)
    && !above.get(sha)?.some(child => folded.has(child) && commitBySha.get(child)!.parents[0] === sha && copiedIn.get(child) === copiedIn.get(sha)));
  const joined = (tip: string) => Boolean(above.get(tip)?.some(child => commitBySha.get(child)!.parents[0] !== tip));
  const turn = (tip: string) => (joined(tip) ? 2 : copiedIn.has(tip) ? 1 : 0);
  for (const tip of tips.sort((a, b) => turn(a) - turn(b) || newestFirst(b, a))) {
    let part: Part | undefined;
    for (let commit = commitBySha.get(tip); commit && folded.has(commit.sha) && !partOf.has(commit.sha); commit = below(commit)) {
      const now = nowOf(commit.sha), stands = folded.has(now) ? undefined : now;
      if (!part || copiedIn.get(commit.sha) !== copiedIn.get(part.shas[0])
        || (stands && part.top && !loose(stands) && !loose(part.top) && !leads(part.top, stands) && !leads(stands, part.top))) parts.push(part = { shas: [], pushed: false });
      if (stands && (!part.at || !part.top || (loose(part.at) && !loose(stands)))) part.at = part.top = stands;
      else if (stands && !(loose(stands) && !loose(part.at!))) {
        if (leads(stands, part.top!)) part.top = stands;
        if (leads(part.at!, stands)) part.at = stands;
      }
      part.shas.push(commit.sha);
      part.start = commit.parents[0];
      partOf.set(commit.sha, part);
    }
  }
  // What was merged into a version goes with it, unless it went on in another branch. A version whose own commits became
  // nothing goes where the version it became went.
  for (let count = -1, open = parts; open.length !== count; open = open.filter(part => !part.at && part.shas.length > 0)) {
    count = open.length;
    for (const part of open) {
      const merged = joined(part.shas[0]), over = above.get(part.shas[0])?.map(child => partOf.get(child)).filter(other => other && other !== part) ?? [];
      const became = part.at || (merged && over.length > 0) ? undefined : part.shas.map(sha => partOf.get(nowOf(sha))).find(other => other !== part && other?.at);
      const into = became ? undefined : over.find(other => (part.at ? merged && other!.at && (leads(other!.at, part.at) || leads(part.at, other!.at)) : merged || other!.at));
      if (became) part.at = became.at;
      if (!into) continue;
      if (part.at && leads(into.at!, part.at)) into.at = part.at;
      if (part.shas.includes(into.start ?? '')) into.start = part.start;
      into.shas.push(...part.shas);
      for (const sha of part.shas) partOf.set(sha, into);
      part.shas = [];
    }
  }
  parts = parts.filter(part => part.at && part.shas.length > 0);
  for (const part of parts) {
    part.shas.sort((a, b) => rank.get(a)! - rank.get(b)!);
    // Only a force-push: the branch still stands on the commit the old version was made on.
    let start = part.start ?? '';
    while (folded.has(start)) start = commitBySha.get(start)!.parents[0] ?? '';
    part.pushed = start !== '' && (loose(part.at!) || !mainLine.has(part.at!)) && [...lineOf(part.at!)].some(sha => commitBySha.get(sha)!.parents[0] === start);
  }

  // A branch has one fold, under the oldest commit that came of any of its versions. Two folds are of one branch when a
  // pull request has the commits of both, when a version of one went on in the other, or when it starts from it. A line
  // without a pull request can be months of work: a fold stays where its new version begins, and so does one that is
  // loose on the default branch, where one branch was made on another.
  const hosts = new Map<string, Part[]>(), wentTo = new Map<string, Set<string>>();
  for (const part of parts) hosts.set(part.at!, [...(hosts.get(part.at!) ?? []), part]);
  const went = (group: Part[]) => group.flatMap(part => part.shas.flatMap(sha => [sha, nowOf(sha), commitBySha.get(sha)!.rebasedAs ?? commitBySha.get(sha)!.replacedBy ?? sha]));
  for (const [at, group] of hosts) for (const sha of went(group)) wentTo.set(sha, (wentTo.get(sha) ?? new Set()).add(at));
  for (const at of [...hosts.keys()].sort((a, b) => rank.get(a)! - rank.get(b)!)) {
    const group = hosts.get(at)!;
    const starts = group.map(part => part.start ?? '').filter(sha => folded.has(sha) || !loose(at));
    const near = [...lineOf(at)].filter(sha => mainLine.has(sha) || pullsOf.get(at)?.some(number => pullsOf.get(sha)?.includes(number)));
    const lower = [...near, ...[...went(group), ...starts].flatMap(sha => [...(wentTo.get(sha) ?? [])])].find(sha => sha !== at && hosts.has(sha) && leads(at, sha));
    if (!lower) continue;
    hosts.set(lower, [...hosts.get(lower)!, ...group]);
    hosts.delete(at);
    for (const sha of went(group)) wentTo.get(sha)!.add(lower);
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
