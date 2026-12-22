// How the commit graph of the Sessions tab is drawn: lanes, lines, node shapes. Every value is here, so that the
// design system's tokens can take their place in one move. The lines carry no meaning of their own: each relation they
// draw is also said in the row's text.

export const GRAPH_STYLE = {
  /** The width of one lane, and the height of one row, in pixels. */
  lane: 14,
  row: 46,
  /** The line a row grows by to say what a rebase or a cherry-pick made of its commit. */
  relationLine: 18,
  /** The lanes take these colors in turn. */
  laneColors: ['#16181d', '#2e7d5b', '#8250df', '#b4452c', '#0969da', '#bf8700'],
  /** Every line of the graph. */
  lineWidth: 1.6,
  /** A line that is no Git parent: it joins a commit to an earlier version of it, or to the commit it was cherry-picked from. */
  joinDash: '4 3',
  /** Where a lane goes on below the commits shown. */
  cutDash: '2 3',
  node: {
    /** A commit. */
    radius: 4,
    /** A commit that merges lines: two parents, or a pull request merged as it by squash or rebase. A ring around a dot. */
    mergeRadius: 5,
    mergeRing: 1.6,
    mergeDot: 1.8,
    /** A commit the remote lacks. */
    missingRadius: 3.5,
    missingWidth: 1.5,
    missingDash: '2.5 2',
  },
  /** The mark beside a commit a pull request was merged as by squash or rebase: a small diamond above and to the right. */
  squashMark: { size: 2.4, dx: 6, dy: -6 },
} as const;
