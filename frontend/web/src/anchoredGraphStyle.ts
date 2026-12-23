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
    /** A commit that merges lines: two parents, or a pull request merged as it by squash or rebase. A ring around a dot. */
    mergeRadius: 6.5,
    mergeRing: 2,
    mergeDot: 2.5,
    /** From a node's edge to the ring that marks it. */
    ringOffset: 4,
  },
  /** The mark beside a commit a pull request was merged as by squash or rebase: a small diamond above and to the right. */
  squashMark: { size: 2.5, offset: 7 },
  /** The width the lanes have at most; more lanes than fit stand closer together. */
  maxWidth: 200,
  /** However many there are, the first lanes stay this far apart: nearly every row uses only those. The rest share what is left. */
  near: { lanes: 8, pitch: 12 },
} as const;

/** The color of a lane, as a token: the default branch's own, then the others in turn. */
export function laneColor(lane: number): string {
  return lane === 0 ? 'var(--lane-main)' : `var(--lane-${((lane - 1) % 7) + 1})`;
}

/** Where a lane stands, from the left edge to its middle, in a graph of this many lanes. */
export function laneX(lane: number, lanes: number): number {
  const { near, maxWidth } = GRAPH_STYLE;
  const even = Math.min(GRAPH_STYLE.lane, maxWidth / Math.max(lanes, 1));
  if (even >= near.pitch) return (lane + 1) * even;
  const left = Math.min(lane + 1, near.lanes), beyond = lane + 1 - left;
  return left * near.pitch + beyond * ((maxWidth - near.lanes * near.pitch) / (lanes - near.lanes));
}

/** The width a row takes that draws the first `used` lanes of the graph: up to the last of them, and room for its node. */
export function lanesWidth(used: number, lanes: number): number {
  return Math.round(laneX(Math.max(used, 1) - 1, lanes) + Math.max(laneX(0, lanes), GRAPH_STYLE.near.pitch));
}
