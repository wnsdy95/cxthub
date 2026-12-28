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
  /** The branches each commit was pushed to as their newest one. */
  pushedTo?: ReadonlyMap<string, readonly string[]>;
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
export function foldOldVersions(commits: AnchoredCommitRow[], commitBySha: Map<string, AnchoredCommitRow>, pulls: RemotePull[], { main, left, settled, unknownFrom = -Infinity, pushedTo }: Known): FoldedCommits {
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
  // The work a commit of a new version belongs to. The first is the pull request that was merged as it, or as copies it
  // is one of. A commit of none on the default branch is loose, '': nothing tells where what it came with begins. Then
  // it is the smallest pull request that has it on its own line, as those of a stack can each list what lies under them;
  // what was merged in from the side is work of its own. Any other is of a branch, down to where that left the default
  // branch, a pull request or the end of another branch.
  const works = new Map<string, string>(), merges = new Set(pulls.flatMap(pull => (pull.state === 'merged' && pull.merge_sha ? [pull.merge_sha] : [])));
  for (const pull of pulls) if (pull.state === 'merged') {
    const merge = commitBySha.get(pull.merge_sha ?? '');
    // The default branch was moved to the pull request's own commits.
    if (mainLine.has(pull.merge_sha ?? '')) for (const sha of pull.commits) if (mainLine.has(sha) && !works.has(sha)) works.set(sha, `pull ${pull.number}`);
    // A merge commit in the branch has no copy, so the copies can be fewer than the commits.
    let left = merge?.mergeKind === 'rebase' ? pull.commits.filter(sha => (commitBySha.get(sha)?.parents.length ?? 1) < 2).length : 1;
    for (let commit = merge; commit && left > 0 && (commit === merge || !merges.has(commit.sha)); left--, commit = below(commit)) if (!works.has(commit.sha)) works.set(commit.sha, `merged ${pull.number}`);
  }
  for (const sha of mainLine.keys()) if (!works.has(sha)) works.set(sha, '');
  const standing = pulls.filter(({ state }) => state !== 'closed').sort((a, b) => a.commits.length - b.commits.length);
  // The pull request a commit was left by: the commit was the newest one of its branch, and is no more in its list after
  // a force-push, but keeps its row while another branch stands on it. A name can be used again for other work: what the
  // branch of the pull request still has, what came after its merge and what was in one that was closed is not of it.
  const shut = new Set(pulls.flatMap(pull => (pull.state === 'closed' ? pull.commits : []))), reached = new Map<RemotePull, Set<string>>();
  const reach = (pull: RemotePull) => {
    let seen = reached.get(pull);
    if (!seen) {
      reached.set(pull, seen = new Set());
      for (const walk = [pull.head_sha, ...pull.commits]; walk.length > 0;) {
        const sha = walk.pop()!;
        if (seen.has(sha) || onMain.has(sha) || !commitBySha.has(sha)) continue;
        seen.add(sha);
        walk.push(...commitBySha.get(sha)!.parents);
      }
    }
    return seen;
  };
  const leftIn = (sha: string) => {
    const names = pushedTo?.get(sha), time = Date.parse(commitBySha.get(sha)?.at ?? '');
    if (!names || onMain.has(sha) || shut.has(sha)) return undefined;
    const found = standing.filter(pull => !pull.fork && names.includes(pull.head_ref) && !(time > Date.parse(commitBySha.get(pull.merge_sha ?? '')?.at ?? '')) && !reach(pull).has(sha));
    return found.length === 1 ? found[0] : undefined;
  };
  for (const pull of standing) {
    const listed = new Set(pull.commits);
    // While a push is read, a commit of the line can be missing: the one listed before it comes next.
    const down = (sha = '') => {
      let known = commitBySha.get(sha);
      for (let at = pull.commits.lastIndexOf(sha) - 1; !known && at >= 0; at--) known = commitBySha.get(pull.commits[at]);
      return known;
    };
    let owner = pull;
    for (let commit = down(pull.head_sha); commit && (listed.has(commit.sha) || (pull.truncated && !mainLine.has(commit.sha))); commit = down(commit.parents[0])) {
      owner = pushedTo?.get(commit.sha)?.includes(pull.head_ref) ? pull : leftIn(commit.sha) ?? owner;
      if (!works.has(commit.sha)) works.set(commit.sha, `pull ${owner.number}`);
    }
  }
  const workOf = (sha: string) => {
    const line = new Set<string>();
    let at = sha;
    while (!works.has(at)) {
      line.add(at);
      const owner = leftIn(at), next = below(commitBySha.get(at));
      if (!owner && next && !line.has(next.sha) && !live(next) && !leftIn(next.sha) && (works.get(next.sha)?.startsWith('branch') ?? true)) at = next.sha;
      else works.set(at, owner ? `pull ${owner.number}` : `branch ${at}`);
    }
    const work = works.get(at)!;
    for (const each of line) works.set(each, work);
    return work;
  };
  const names = (sha: string) => [...(commitBySha.get(sha)?.heads ?? []), ...(pushedTo?.get(sha) ?? [])];
  const older = (a: string, b: string) => rank.get(a)! > rank.get(b)!;

  // The old versions, oldest first: a commit two of them have is the older one's, and the newer one starts from it. What
  // was merged into one comes after them all. Where the commits below went on in another work another version ends, but
  // not where they come back to the first: one was taken out of the middle. The commits of a pull request merged by rebase
  // are the work of that pull request.
  interface Part extends OldVersion { at?: string }
  const partOf = new Map<string, Part>();
  let parts: Part[] = [];
  const tips = ordered.map(commit => commit.sha).filter(sha => folded.has(sha)
    && !above.get(sha)?.some(child => folded.has(child) && commitBySha.get(child)!.parents[0] === sha && copiedIn.get(child) === copiedIn.get(sha)));
  const joined = (tip: string) => Boolean(above.get(tip)?.some(child => commitBySha.get(child)!.parents[0] !== tip));
  const turn = (tip: string) => (joined(tip) ? 2 : copiedIn.has(tip) ? 1 : 0);
  for (const tip of tips.sort((a, b) => turn(a) - turn(b) || newestFirst(b, a))) {
    const line: { sha: string; stands?: string; work?: string }[] = [], last = new Map<string, number>();
    for (let commit = commitBySha.get(tip); commit && folded.has(commit.sha) && !partOf.has(commit.sha); commit = below(commit)) {
      const now = nowOf(commit.sha), stands = folded.has(now) ? undefined : now, copy = copiedIn.get(commit.sha), work = copy !== undefined ? `merged ${copy}` : (stands && workOf(stands)) || undefined;
      if (work) last.set(work, line.length);
      line.push({ sha: commit.sha, stands, work });
      partOf.set(commit.sha, { shas: [], pushed: false });
    }
    for (let at = 0; at < line.length;) {
      let work: string | undefined, end = at;
      for (let next = at; next < line.length && (work === undefined || line[next].work === undefined || next <= end); next++) {
        work ??= line[next].work;
        end = Math.max(end, next, last.get(line[next].work ?? '') ?? 0);
      }
      // A commit between the two that became nothing is of the second once a branch of another name ended there.
      const own = new Set(line.slice(at, (last.get(work ?? '') ?? end) + 1).flatMap(({ sha }) => names(sha)));
      const other = end + 1 < line.length && own.size > 0 ? line.findIndex(({ sha }, next) => next > last.get(work!)! && next <= end && names(sha).length > 0 && !names(sha).some(name => own.has(name))) : -1;
      if (other >= 0) end = other - 1;
      const held = line.slice(at, end + 1), stands = held.filter(each => each.stands && each.work === work).map(each => each.stands!);
      const part: Part = { shas: held.map(each => each.sha), start: commitBySha.get(line[end].sha)!.parents[0], pushed: false, ...(stands.length > 0 ? { at: stands.reduce((low, sha) => (older(sha, low) ? sha : low)) } : {}) };
      parts.push(part);
      for (const sha of part.shas) partOf.set(sha, part);
      at = end + 1;
    }
  }
  // What was merged into a version goes with it, unless it went on in another work. A version whose own commits became
  // nothing goes where the version it became went.
  for (let count = -1, open = parts; open.length !== count; open = open.filter(part => !part.at && part.shas.length > 0)) {
    count = open.length;
    for (const part of open) {
      const merged = joined(part.shas[0]), over = above.get(part.shas[0])?.map(child => partOf.get(child)).filter(other => other && other !== part) ?? [];
      const became = part.at || (merged && over.length > 0) ? undefined : part.shas.map(sha => partOf.get(nowOf(sha))).find(other => other !== part && other?.at);
      const into = became ? undefined : over.find(other => (part.at ? merged && other!.at && workOf(other!.at) === workOf(part.at) : merged || other!.at));
      if (became) part.at = became.at;
      if (!into) continue;
      if (part.at && older(part.at, into.at!)) into.at = part.at;
      if (part.shas.includes(into.start ?? '')) into.start = part.start;
      into.shas.push(...part.shas);
      for (const sha of part.shas) partOf.set(sha, into);
      part.shas = [];
    }
  }
  parts = parts.filter(part => part.at && part.shas.length > 0);

  // Only a force-push left a version when the branch still stands on the commit the version was made on: the new version
  // has a commit on it. Without a pull request the new version ends where another branch has the commits too.
  const holders = new Map<string, number>();
  for (const { sha, heads, parents: [parent] } of ordered) {
    const count = (holders.get(sha) ?? 0) + heads.filter(name => !left.has(name)).length;
    holders.set(sha, count);
    if (parent) holders.set(parent, (holders.get(parent) ?? 0) + count);
  }
  for (const part of parts) {
    part.shas.sort((a, b) => rank.get(a)! - rank.get(b)!);
    const work = workOf(part.at!);
    let start = part.start ?? '';
    // What it started from can have gone on in the new version too, also while another branch still has it.
    while (folded.has(start) || (work !== '' && commitBySha.get(start)?.pickedAs?.some(sha => commitBySha.has(sha) && !folded.has(sha) && workOf(sha) === work))) start = commitBySha.get(start)!.parents[0] ?? '';
    const own = new Set(part.shas.flatMap(names));
    if (start === '' || work.startsWith('merged')) continue;
    for (let commit = commitBySha.get(part.at!); commit && !part.pushed;) {
      part.pushed = commit.parents[0] === start || commit.parents[0] === part.start;
      const next = below(commit), others = next && work.startsWith('branch') ? names(next.sha) : [];
      if (!next || work === '' || workOf(next.sha) !== work || (work.startsWith('branch') && holders.get(next.sha)! > holders.get(commit.sha)!)
        || (own.size > 0 && others.length > 0 && !others.some(name => own.has(name)))) break;
      commit = next;
    }
  }

  // A branch has one fold, under the oldest commit that came of any of its versions. Two folds are of one branch when one
  // pull request has the commits of both, and in the same work also when a version of one went on in the other or starts
  // from it. A line without a pull request can be months of work: otherwise a fold stays where its new version begins.
  const hosts = new Map<string, Part[]>(), under = new Map<string, string>(), wentTo = new Map<string, string>();
  for (const part of parts) hosts.set(part.at!, [...(hosts.get(part.at!) ?? []), part]);
  const hostOf = (sha: string) => {
    let at = sha;
    while (under.has(at)) at = under.get(at)!;
    if (at !== sha) under.set(sha, at);
    return at;
  };
  const join = (a: string, b = a) => {
    const [low, high] = older(hostOf(a), hostOf(b)) ? [hostOf(a), hostOf(b)] : [hostOf(b), hostOf(a)];
    if (low !== high) under.set(high, low);
  };
  const place = (sha: string, work: string) => `${sha} ${work}`;
  for (const { at = '', shas } of parts) {
    const work = workOf(at);
    const went = shas.flatMap(sha => [sha, nowOf(sha), commitBySha.get(sha)!.rebasedAs ?? commitBySha.get(sha)!.replacedBy ?? sha]);
    for (const key of [...went.map(sha => place(sha, work)), ...(/^(merged|pull)/.test(work) ? [work] : [])]) {
      join(at, wentTo.get(key));
      if (!wentTo.has(key)) wentTo.set(key, at);
    }
  }
  for (const { at = '', start = '' } of parts) if (workOf(at) !== '' || folded.has(start)) join(at, wentTo.get(place(start, workOf(at))));
  for (const at of [...hosts.keys()]) {
    const low = hostOf(at);
    if (low === at) continue;
    hosts.set(low, [...hosts.get(low)!, ...hosts.get(at)!]);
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
  /** For each row the lines that pass it or end there, the lane its own fold stands on, whether a line goes on below that fold, and how many lanes the row draws. The dot of a closed fold is not one of them: it stands in the room before the words. */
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
