// The geometry of the commit graph of the Sessions tab. The numbers are the design system's --graph-* tokens written
// out, because SVG geometry cannot read a custom property everywhere; tests/graph-style.test.ts holds them to the tokens.
// Colors, widths and dashes are in the style sheet. The lines carry no meaning of their own: each relation they draw is
// also said in the row's text.

export const GRAPH_STYLE = {
  /** The width of one lane, and how far down its row a commit's node stands, in pixels. */
  lane: 20,
  nodeY: 25,
  /** The radius of a line's corner, and the height at which a line that joins a commit crosses to it. */
  corner: 10,
  joinY: 12,
  node: {
    /** A commit, and one the remote lacks. */
    radius: 4.5,
    /** A commit with two parents: a ring around a dot. */
    mergeRadius: 6.5,
    mergeRing: 2,
    mergeDot: 2.5,
    /** A commit a pull request was squashed into: a large dot, with the number of commits in it. */
    squashRadius: 9,
    /** A commit of an old version of a branch: a small gray dot. */
    oldRadius: 3,
    /** Where a pull request ends that is open, a ring, or that was closed without a merge, a cross: how far it reaches from its middle. */
    openRadius: 5.5,
    crossReach: 4,
    /** From a node's edge to the ring that marks it. */
    ringOffset: 4,
  },
  /** The arrowhead of a line that ends at a commit: its length, half its width, and the space between it and the node. */
  arrow: { length: 5, half: 3.5, gap: 1.5 },
  /** How far down the line that says what is folded the gray dot beside it stands: the middle of its first line. */
  foldY: 12,
  /** The width the lanes have at most; more lanes than fit stand closer together. */
  maxWidth: 200,
  /** However many there are, the first lanes stay this far apart: nearly every row uses only those. The rest share what is left. */
  near: { lanes: 8, pitch: 12 },
} as const;

/** The color of a lane, as a token: the default branch's own, then the others in turn. */
export function laneColor(lane: number): string {
  return lane === 0 ? 'var(--lane-main)' : `var(--lane-${((lane - 1) % 7) + 1})`;
}

/** Where a lane stands, from the left edge to its middle, in a graph of this many lanes. One past the last is an open fold's: the others keep their place. */
export function laneX(lane: number, lanes: number): number {
  const { near, maxWidth } = GRAPH_STYLE;
  if (lane >= lanes && lanes > 0) return laneX(lanes - 1, lanes) + (lane - lanes + 1) * near.pitch;
  const even = Math.min(GRAPH_STYLE.lane, maxWidth / Math.max(lanes, 1));
  if (even >= near.pitch) return (lane + 1) * even;
  const left = Math.min(lane + 1, near.lanes), beyond = lane + 1 - left;
  return left * near.pitch + beyond * ((maxWidth - near.lanes * near.pitch) / (lanes - near.lanes));
}

/** The width a row takes that draws the first `used` lanes of the graph: up to the last of them, and room for its node. */
export function lanesWidth(used: number, lanes: number): number {
  return Math.round(laneX(Math.max(used, 1) - 1, lanes) + Math.max(laneX(0, lanes), GRAPH_STYLE.near.pitch));
}
