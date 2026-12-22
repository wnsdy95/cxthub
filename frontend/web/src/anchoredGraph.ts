// Lane layout and reachability for a window of Git commits, as the provider
// lists them. The window is the newest commits by time; a parent outside it is
// not drawn, and the row says that history goes on below what is shown.

export interface GitNode {
  sha: string; parents: string[]; at: string;
  /**
   * The newest commit of each pull request merged as this commit by squash or
   * by rebase. Git does not list it as a parent, but the graph draws it as one:
   * a solid line, where the branch's lane meets this commit and ends.
   * Reachability (commitsNotOn) ignores it.
   */
  mergedFrom?: string[];
  /**
   * Commits drawn joining this one with a dotted line though they are not
   * its parents: an earlier version of this commit, which a rebase or a
   * force-push left, or the commit it was cherry-picked from. Reachability
   * ignores them.
   */
  joined?: string[];
}

/** Which edges besides the parents are laid out: none, the merges only, or the merges and the dotted joins. */
type Extra = 'none' | 'merges' | 'all';

/**
 * The commits a node is drawn from: its parents, then the pull request heads it
 * was merged from, then the commits it joined. Each commit once.
 */
function edgesOf(node: GitNode, extra: Extra): { sha: string; soft: boolean }[] {
  const parents = [...new Set(node.parents)];
  const seen = new Set([node.sha, ...parents]);
  const edges = parents.map(sha => ({ sha, soft: false }));
  const add = (shas: string[] | undefined, soft: boolean) => {
    for (const sha of shas ?? []) {
      if (seen.has(sha)) continue;
      seen.add(sha);
      edges.push({ sha, soft });
    }
  };
  if (extra !== 'none') add(node.mergedFrom, false);
  if (extra === 'all') add(node.joined, true);
  return edges;
}

function time(value: string): number {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : -Infinity;
}

/**
 * Children before their parents; among the commits that are ready, the newest
 * first. With `extra`, a commit also comes before the pull request heads it was
 * merged from ('merges'), and before the commits it joined ('all').
 */
export function orderGitNodes<Node extends GitNode>(nodes: Node[], extra: Extra = 'none'): Node[] {
  const byId = new Map(nodes.map(node => [node.sha, node]));
  const waiting = new Map<string, number>(nodes.map(node => [node.sha, 0]));
  for (const node of nodes) {
    for (const { sha: parent } of edgesOf(node, extra)) {
      if (byId.has(parent)) waiting.set(parent, waiting.get(parent)! + 1);
    }
  }
  const newest = (a: Node, b: Node) => time(b.at) - time(a.at) || a.sha.localeCompare(b.sha);
  const ready = nodes.filter(node => waiting.get(node.sha) === 0).sort(newest);
  const ordered: Node[] = [];
  while (ready.length > 0) {
    const node = ready.shift()!;
    ordered.push(node);
    let added = false;
    for (const { sha: parent } of edgesOf(node, extra)) {
      if (!byId.has(parent)) continue;
      const left = waiting.get(parent)! - 1;
      waiting.set(parent, left);
      if (left === 0) {
        ready.push(byId.get(parent)!);
        added = true;
      }
    }
    if (added) ready.sort(newest);
  }
  return ordered;
}

export interface GitRow<Node> {
  node: Node;
  lane: number;
  /** The commit each lane is waiting for above this row, and below it. */
  incoming: (string | null)[];
  outgoing: (string | null)[];
  /** Other lanes that were waiting for this commit; they end here. */
  mergesIn: number[];
  /** Lanes the second and later parents continue on, and the lanes of the pull requests merged as this commit. */
  branchesOut: number[];
  /** Those of `branchesOut` that lead to a pull request's newest commit this commit was merged as by squash or rebase. */
  mergedOut: number[];
  /** Lanes in `incoming` and `outgoing` that carry only a dotted line: the way to a commit this one or one above joined. */
  incomingSoft: boolean[];
  outgoingSoft: boolean[];
  /** Those of `branchesOut` that leave for a commit this one joined, drawn dotted. */
  softOut: number[];
  /** A parent is outside the window: the history goes on below what is shown. */
  cut: boolean;
}

/** How many lanes a row draws, counted from the first: up to the last one that comes in, goes out or holds its commit. */
export function rowLanes(row: GitRow<unknown>): number {
  return Math.max(row.incoming.length, row.outgoing.length, row.lane + 1);
}

/**
 * Lays commits out in lanes the way `git log --graph` does. `pin` keeps one
 * line, usually the default branch, on the first lane. The pull request heads a
 * commit was merged from are laid out like further parents, so the branch's
 * lane ends where it was merged; the commits it joined are laid out the same
 * way on lanes marked soft. Should the joins close a loop they are left out,
 * and should the merges close one too, the graph is the plain one.
 */
export function layoutGitGraph<Node extends GitNode>(nodes: Node[], pin?: string): { rows: GitRow<Node>[]; laneCount: number } {
  const available = new Set(nodes.map(node => node.sha));
  let extra: Extra = 'none';
  let ordered = orderGitNodes(nodes);
  for (const tried of ['all', 'merges'] as const) {
    if (tried === 'all' && !nodes.some(node => node.joined?.length)) continue;
    if (tried === 'merges' && !nodes.some(node => node.mergedFrom?.length)) continue;
    const attempt = orderGitNodes(nodes, tried);
    if (attempt.length === nodes.length) {
      extra = tried;
      ordered = attempt;
      break;
    }
  }
  const lanes: (string | null)[] = [];
  const soft: boolean[] = [];
  const open = (lane: number, sha: string | null, dotted: boolean) => {
    while (lanes.length < lane) { lanes.push(null); soft.push(false); }
    lanes[lane] = sha; soft[lane] = sha !== null && dotted;
  };
  const pinned = Boolean(pin && available.has(pin));
  if (pinned) open(0, pin!, false);
  // Once the pinned line goes on below the window, its lane stays its own: no other commit is drawn there as if it
  // were that line's history.
  let kept = -1;
  let pinLine = pinned;
  const free = (except = -1) => {
    for (let index = 0; ; index++) if ((index >= lanes.length || lanes[index] === null) && index !== kept && index !== except) return index;
  };
  const rows: GitRow<Node>[] = [];
  let laneCount = 0;
  for (const node of ordered) {
    const incoming = [...lanes];
    const incomingSoft = lanes.map((_, lane) => soft[lane] ?? false);
    // The commit sits on a lane that reaches it by a line of its own when there is one.
    let lane = lanes.findIndex((waiting, index) => waiting === node.sha && !soft[index]);
    if (lane === -1) lane = lanes.indexOf(node.sha);
    if (lane === -1) {
      lane = free();
      open(lane, node.sha, false);
    }
    const mergesIn: number[] = [];
    for (let other = 0; other < lanes.length; other++) {
      if (other !== lane && lanes[other] === node.sha) {
        mergesIn.push(other);
        open(other, null, false);
      }
    }
    const shown = edgesOf(node, extra).filter(edge => available.has(edge.sha));
    const real = shown.filter(edge => !edge.soft);
    const branchesOut: number[] = [];
    const softOut: number[] = [];
    const mergedOut: number[] = [];
    const mergedFrom = new Set(extra === 'none' ? [] : node.mergedFrom ?? []);
    // The commit's own lane goes on only to its first parent. Neither a joined
    // commit nor a later parent takes it: where the first parent is not shown
    // the lane ends, the row says that history goes on below, and the parents
    // that are shown branch out on lanes of their own.
    const first = real[0]?.sha === node.parents[0] ? real[0] : undefined;
    open(lane, first?.sha ?? null, false);
    if (pinLine && lane === 0 && !first) {
      pinLine = false;
      if (node.parents.length > 0) kept = 0;
    }
    for (const parent of [...(first ? real.slice(1) : real), ...shown.filter(edge => edge.soft)]) {
      let target = lanes.indexOf(parent.sha);
      if (target === -1) {
        target = free(lane);
        open(target, parent.sha, parent.soft);
      } else if (!parent.soft) soft[target] = false;
      branchesOut.push(target);
      if (parent.soft) softOut.push(target);
      else if (mergedFrom.has(parent.sha) && !node.parents.includes(parent.sha)) mergedOut.push(target);
    }
    while (lanes.length > 0 && lanes[lanes.length - 1] === null) {
      lanes.pop();
      soft.length = lanes.length;
    }
    const realParents = new Set(node.parents);
    const cut = [...realParents].some(parent => !available.has(parent));
    rows.push({ node, lane, incoming, outgoing: [...lanes], mergesIn, branchesOut, mergedOut, incomingSoft, outgoingSoft: lanes.map((_, index) => soft[index] ?? false), softOut, cut });
    laneCount = Math.max(laneCount, incoming.length, lanes.length, lane + 1);
  }
  return { rows, laneCount };
}

/**
 * The commits reachable from `head` that are not reachable from `base`: what a
 * branch holds that its base branch does not yet. `complete` is false when the
 * window ends before that can be told.
 */
export function commitsNotOn<Node extends GitNode>(byId: Map<string, Node>, head: string, base: string): { shas: string[]; complete: boolean } {
  if (!byId.has(head) || !byId.has(base)) return { shas: [], complete: false };
  const onBase = new Set<string>();
  const queue = [base];
  while (queue.length > 0) {
    const sha = queue.pop()!;
    if (onBase.has(sha)) continue;
    onBase.add(sha);
    for (const parent of byId.get(sha)?.parents ?? []) if (byId.has(parent)) queue.push(parent);
  }
  const own = new Set<string>();
  let complete = true;
  const walk = [head];
  while (walk.length > 0) {
    const sha = walk.pop()!;
    if (onBase.has(sha) || own.has(sha)) continue;
    const node = byId.get(sha);
    if (!node) {
      complete = false;
      continue;
    }
    own.add(sha);
    walk.push(...node.parents);
  }
  const shas = orderGitNodes([...own].map(sha => byId.get(sha)!)).map(node => node.sha);
  return { shas, complete };
}
