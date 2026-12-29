// A few commits as the Sessions tab draws them, with one commit opened to the conversation that produced it. The lanes are
// laid out and drawn by the same code as the real list; the commits, the people and the words are invented.
import type { CSSProperties } from 'react';
import type { GitRow } from '../anchoredGraph';
import { laneColor, laneX } from '../anchoredGraphStyle';
import { useT } from '../i18n';
import { ProviderMark } from './ProviderMark';
import { sample, sampleGraph, SampleRow, useHeldCount, type SampleCommit } from './SampleCommits';

type LandingCommit = SampleCommit & { held: 'claude' | 'codex' };

const COMMITS: LandingCommit[] = [
  sample('2c90e7d51a', ['6f3a9c2e17'], '2026-12-18T10:14:00Z', 'mina', 'Update the README with the retry flow', { held: 'claude', heads: ['main'] }),
  sample('b7d20f6e91', ['93ab5c1f7e'], '2026-12-17T14:41:00Z', 'alex', 'Skip duplicate events in the retry queue', { held: 'claude', heads: ['retry-queue'] }),
  sample('93ab5c1f7e', ['6f3a9c2e17'], '2026-12-17T13:58:00Z', 'alex', 'Log each retry with its event id', { held: 'claude' }),
  sample('6f3a9c2e17', ['0b1e44c6d2'], '2026-12-16T18:22:00Z', 'sam', 'Add a retry queue for failed deliveries (#40)', { held: 'codex', merged: 40, mergeKind: 'squash', mergedCommits: 2, mergedFrom: ['d41c7b9e02'], through: 2 }),
  sample('d41c7b9e02', ['e05a7719bc'], '2026-12-16T17:45:00Z', 'sam', 'Back off between retries', { held: 'codex', heads: ['retry-backoff'], partOf: 40 }),
];
/** The commit shown with its conversation. */
const OPEN = 'b7d20f6e91';
const GRAPH = sampleGraph(COMMITS, '2c90e7d51a');

const TURNS = [['user', 'graphAsk'], ['agent', 'graphFinding'], ['user', 'graphChoice'], ['agent', 'graphAnswer'], ['agent', 'graphDone']] as const;

function Conversation({ row }: { row: GitRow<LandingCommit> }) {
  const t = useT();
  return (
    <div className="pub-talk" role="group" aria-label={t('landing.graphConversation', { sha: row.node.sha })}>
      {/* The lanes go on beside the conversation to the next commit. */}
      <svg className="anchor-lanes" width={GRAPH.width} aria-hidden="true">
        {row.outgoing.map((next, lane) => next !== null && <line key={lane} className="ds-cg-line" style={{ '--c': laneColor(lane) } as CSSProperties} x1={laneX(lane, GRAPH.lanes)} y1={0} x2={laneX(lane, GRAPH.lanes)} y2="100%" />)}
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
  const count = useHeldCount();
  return (
    <figure className="pub-graph" aria-labelledby="landing-graph-title">
      <figcaption>
        <h2 id="landing-graph-title" className="pub-h">{t('landing.graphTitle')}</h2>
        <p className="ds-mono">acme-labs/checkout-service</p>
        <p className="pub-soft">{t('landing.graphLead')}</p>
        <p className="pub-soft">{t('landing.graphSample')}</p>
      </figcaption>
      <ol style={{ '--lanes': `${GRAPH.width}px` } as CSSProperties}>
        {GRAPH.rows.map((row) => (
          <li key={row.node.sha}>
            <SampleRow graph={GRAPH} row={row} open={row.node.sha === OPEN}><ProviderMark provider={row.node.held} /><span>{count(row.node)}</span></SampleRow>
            {row.node.sha === OPEN && <Conversation row={row} />}
          </li>
        ))}
      </ol>
    </figure>
  );
}
