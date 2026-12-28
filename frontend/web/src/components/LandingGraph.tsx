// A few commits as the Sessions tab draws them, with one commit opened to the conversation that produced it. The lanes are
// laid out and drawn by the same code as the real list; the commits, the people and the words are invented.
import type { CSSProperties } from 'react';
import type { AnchoredCommitRow } from '../anchoredSessions';
import { layoutGitGraph, type GitRow } from '../anchoredGraph';
import { laneColor, laneX, lanesWidth } from '../anchoredGraphStyle';
import { useLocale, useT } from '../i18n';
import { Glyph, Lanes } from './CommitLanes';
import { ProviderMark } from './ProviderMark';

interface SampleCommit extends AnchoredCommitRow { day: string; held: 'claude' | 'codex'; through?: number }

const sample = (sha: string, parents: string[], at: string, day: string, author: string, subject: string, more: Partial<SampleCommit> = {}): SampleCommit =>
  ({ sha, parents, at, day, author, subject, links: [], remote: true, heads: [], pulls: [], held: 'claude', ...more });

const COMMITS: SampleCommit[] = [
  sample('2c90e7d51a', ['6f3a9c2e17'], '2026-12-18T10:14:00Z', '12-18 10:14', 'mina', 'Update the README with the retry flow', { heads: ['main'] }),
  sample('b7d20f6e91', ['93ab5c1f7e'], '2026-12-17T14:41:00Z', '12-17 14:41', 'alex', 'Skip duplicate events in the retry queue', { heads: ['retry-queue'] }),
  sample('93ab5c1f7e', ['6f3a9c2e17'], '2026-12-17T13:58:00Z', '12-17 13:58', 'alex', 'Log each retry with its event id'),
  sample('6f3a9c2e17', ['0b1e44c6d2'], '2026-12-16T18:22:00Z', '12-16 18:22', 'sam', 'Add a retry queue for failed deliveries (#40)', { merged: 40, mergeKind: 'squash', mergedCommits: 2, mergedFrom: ['d41c7b9e02'], held: 'codex', through: 2 }),
  sample('d41c7b9e02', ['e05a7719bc'], '2026-12-16T17:45:00Z', '12-16 17:45', 'sam', 'Back off between retries', { heads: ['retry-backoff'], partOf: 40, held: 'codex' }),
];
/** The commit shown with its conversation. */
const OPEN = 'b7d20f6e91';
const { rows: ROWS, laneCount } = layoutGitGraph(COMMITS, '2c90e7d51a');
const WIDTH = lanesWidth(laneCount, laneCount);

const Comma = () => <span className="ds-vh">, </span>;

function Row({ row, open }: { row: GitRow<SampleCommit>; open: boolean }) {
  const t = useT();
  // Korean names the pull request before the count, as the list of commits does.
  const korean = useLocale() === 'ko';
  const through = (pull: string, sessions: string) => (korean ? `${pull} ${sessions}` : `${sessions} ${pull}`);
  const commit = row.node;
  return (
    <div className={`anchor-commit-row${open ? ' on' : ''}${commit.partOf === undefined ? '' : ' part'}`}>
      <Lanes row={row} lanes={laneCount} width={WIDTH} missing={false} />
      <div className="anchor-commit">
        <span className="anchor-commit-top"><span className="anchor-commit-subject">{commit.subject}</span><Comma /><code>{commit.sha}</code><Comma /></span>
        {(commit.heads.length > 0 || commit.merged !== undefined) && (
          <span className="anchor-commit-tags">
            {commit.heads.map((name) => <span key={name} className="ds-cg-branch" style={{ '--c': laneColor(row.lane) } as CSSProperties}><span className="ds-vh">{t('anchored.branchTitle')} </span>{name}<Comma /></span>)}
            {commit.merged !== undefined && <span className="ds-cg-rel"><Glyph of="merged" />{t('anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}</span>}
          </span>
        )}
        <span className="anchor-commit-meta">
          <span>{commit.author} · {commit.day}{commit.partOf !== undefined && ` · ${t('anchored.partOfPull', { number: commit.partOf })}`}</span><Comma />
          <span className="anchor-commit-held">
            <ProviderMark provider={commit.held} />
            <span>{commit.through ? through(t('anchored.throughPull', { number: commit.merged ?? 0 }), t('anchored.throughCount', { count: commit.through })) : t('anchored.segmentCount', { count: 1 })}</span>
          </span>
        </span>
      </div>
    </div>
  );
}

const TURNS = [['user', 'graphAsk'], ['agent', 'graphFinding'], ['user', 'graphChoice'], ['agent', 'graphAnswer'], ['agent', 'graphDone']] as const;

function Conversation({ row }: { row: GitRow<SampleCommit> }) {
  const t = useT();
  return (
    <div className="pub-talk" role="group" aria-label={t('landing.graphConversation', { sha: row.node.sha })}>
      {/* The lanes go on beside the conversation to the next commit. */}
      <svg className="anchor-lanes" width={WIDTH} aria-hidden="true">
        {row.outgoing.map((next, lane) => next !== null && <line key={lane} className="ds-cg-line" style={{ '--c': laneColor(lane) } as CSSProperties} x1={laneX(lane, laneCount)} y1={0} x2={laneX(lane, laneCount)} y2="100%" />)}
      </svg>
      {TURNS.map(([who, text]) => (
        <div key={text} className="pub-turn">
          <p>{who === 'user' ? <span className="pub-you">{t('landing.graphUser')}</span> : <ProviderMark provider="claude" />}</p>
          <p>{t(`landing.${text}`)}</p>
        </div>
      ))}
      <p className="pub-cut"><b>{row.node.subject}</b><span>{t('landing.graphCommit', { sha: row.node.sha })}</span></p>
    </div>
  );
}

export function LandingGraph() {
  const t = useT();
  return (
    <figure className="pub-graph" aria-labelledby="landing-graph-title">
      <figcaption>
        <h2 id="landing-graph-title" className="pub-h">{t('landing.graphTitle')}</h2>
        <p className="ds-mono">acme-labs/checkout-service</p>
        <p className="pub-soft">{t('landing.graphLead')}</p>
        <p className="pub-soft">{t('landing.graphSample')}</p>
      </figcaption>
      <ol style={{ '--lanes': `${WIDTH}px` } as CSSProperties}>
        {ROWS.map((row) => (
          <li key={row.node.sha}>
            <Row row={row} open={row.node.sha === OPEN} />
            {row.node.sha === OPEN && <Conversation row={row} />}
          </li>
        ))}
      </ol>
    </figure>
  );
}
