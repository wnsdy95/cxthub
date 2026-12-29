// Commits as the Sessions tab lists them, for the pages that show an example: the landing page and the guide. The lanes are
// laid out and drawn by the same code as the real list; the commits, the people and the words are invented.
import type { CSSProperties, ReactNode } from 'react';
import type { AnchoredCommitRow } from '../anchoredSessions';
import { layoutGitGraph, type GitRow } from '../anchoredGraph';
import { laneColor, lanesWidth } from '../anchoredGraphStyle';
import { useLocale, useT } from '../i18n';
import { Glyph, Lanes } from './CommitLanes';

/** `day` is the time as it is shown; `through`, how many sessions came with a squash merge. */
export interface SampleCommit extends AnchoredCommitRow { day: string; through?: number }

export function sample<More extends object = object>(sha: string, parents: string[], at: string, author: string, subject: string, more: Partial<SampleCommit> & More = {} as More): SampleCommit & More {
  return { sha, parents, at, day: `${at.slice(5, 10)} ${at.slice(11, 16)}`, author, subject, links: [], remote: true, heads: [], pulls: [], ...more };
}

export interface SampleGraph<Commit extends SampleCommit> { rows: GitRow<Commit>[]; lanes: number; width: number }
export function sampleGraph<Commit extends SampleCommit>(commits: Commit[], head: string): SampleGraph<Commit> {
  const { rows, laneCount } = layoutGitGraph(commits, head);
  return { rows, lanes: laneCount, width: lanesWidth(laneCount, laneCount) };
}

/** How many sessions a commit has, in the app's words. */
export function useHeldCount(): (commit: SampleCommit) => string {
  const t = useT();
  // Korean names the pull request before the count, as the list of commits does.
  const korean = useLocale() === 'ko';
  return ({ through, merged = 0 }) => {
    if (through === undefined) return t('anchored.segmentCount', { count: 1 });
    const pull = t('anchored.throughPull', { number: merged }), sessions = t('anchored.throughCount', { count: through });
    return korean ? `${pull} ${sessions}` : `${sessions} ${pull}`;
  };
}

const Comma = () => <span className="ds-vh">, </span>;

/** One commit. `mark` stands after its subject, `children` where the list says which sessions are behind it. */
export function SampleRow<Commit extends SampleCommit>({ graph, row, open = false, mark, children }: { graph: SampleGraph<Commit>; row: GitRow<Commit>; open?: boolean; mark?: ReactNode; children: ReactNode }) {
  const t = useT();
  const commit = row.node;
  return (
    <div className={`anchor-commit-row${open ? ' on' : ''}${commit.partOf === undefined ? '' : ' part'}`}>
      <Lanes row={row} lanes={graph.lanes} width={graph.width} missing={false} />
      <div className="anchor-commit">
        <span className="anchor-commit-top"><span className="anchor-commit-subject">{commit.subject}{mark && <> {mark}</>}</span><Comma /><code>{commit.sha}</code><Comma /></span>
        {(commit.heads.length > 0 || commit.merged !== undefined) && (
          <span className="anchor-commit-tags">
            {commit.heads.map((name) => <span key={name} className="ds-cg-branch" style={{ '--c': laneColor(row.lane) } as CSSProperties}><span className="ds-vh">{t('anchored.branchTitle')} </span>{name}<Comma /></span>)}
            {commit.merged !== undefined && <span className="ds-cg-rel"><Glyph of="merged" />{t('anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}</span>}
          </span>
        )}
        <span className="anchor-commit-meta">
          <span>{commit.author} · {commit.day}{commit.partOf !== undefined && ` · ${t('anchored.partOfPull', { number: commit.partOf })}`}</span><Comma />
          <span className="anchor-commit-held">{children}</span>
        </span>
      </div>
    </div>
  );
}
