// The shapes that a repository's page waits in (SPEC.md section 28), each in the markup of what comes.
import { useContext, type CSSProperties, type ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import { GRAPH_STYLE, laneX, lanesWidth } from '../anchoredGraphStyle';
import { DEFAULT_CONVERSATION_MODE } from '../conversationView';
import { useT } from '../i18n';
import { Member } from './AnchoredParts';
import { ConversationModes } from './ConversationModes';
import { ProviderMark } from './ProviderMark';
import { Line, Read, Word } from './Skeleton';

const times = (count: number, each: (at: number) => ReactNode) => Array.from({ length: count }, (_, at) => each(at));
const SHA = '0000000000';
const TIME = '2026-12-20 12:30';

/** A part of the page that is still read. It goes on with the wait of the one before it. */
export const Part = ({ shape }: { shape: ReactNode }) => <Read page pending className="" shape={shape} />;

/** The commits: one straight lane with a node on every row. The first has a label. */
export function CommitsShape() {
  const t = useT();
  const { nodeY, node } = GRAPH_STYLE;
  const x = laneX(0, 1), width = lanesWidth(1, 1);
  return <ol className="anchor-commit-list">{times(8, (at) => (
    <li key={at}><div className="anchor-commit-row" style={{ '--lanes': `${width}px` } as CSSProperties}>
      <svg className="anchor-lanes" width={width} style={{ '--c': 'var(--color-hairline)' } as CSSProperties}>
        <line className="ds-cg-line" x1={x} x2={x} y1={at ? 0 : nodeY} y2="100%" />
        <circle className="ds-cg-node" cx={x} cy={nodeY} r={node.radius} />
      </svg>
      <span className="anchor-commit">
        <span className="anchor-commit-top"><span className="anchor-commit-subject"><Line w={['70%', '85%', '60%'][at % 3]} /></span><code><Line>{SHA}</Line></code></span>
        {at === 0 && <span className="anchor-commit-tags"><span className="ds-cg-branch ds-sk-box">main</span></span>}
        <span className="anchor-commit-meta"><span><Line>{`Alex · ${TIME}`}</Line></span><span className="anchor-commit-held"><Line>{t('anchored.segmentCount', { count: 1 })}</Line></span></span>
      </span>
    </div></li>
  ))}</ol>;
}

/** What was said: a person's message of two lines and an answer of three, then once more with one and four. */
export function ConversationShape() {
  const t = useT();
  return <>{([['user', '90%', '40%'], ['assistant', '100%', '95%', '60%'], ['user', '70%'], ['assistant', '100%', '90%', '95%', '35%']] as const).map(([role, ...lines], at) => (
    <div key={at} className={`msg ${role}`}>
      {role === 'user' ? <span className="msg-role ds-sk-box ds-sk-full">{t('anchored.roleUser')}</span> : <span className="msg-role"><Line>Claude Code</Line></span>}
      <div className="msg-body"><p className="ds-sk-text msg-block">{lines.map((w, line) => <Line key={line} w={w} />)}</p></div>
    </div>
  ))}</>;
}

/** What explains a commit: the segment that ends at it, and its conversation. */
export function SegmentShape() {
  const t = useT();
  return <>
    <section className="anchor-block anchor-segments">
      <div className="ds-segsw-row ds-segsw-solo">
        <span className="ds-segsw-head"><span className="ds-segsw-mark"><Line>Claude Code</Line></span><span className="ds-segsw-name"><Line>Make retries safe to repeat</Line></span></span>
        <span className="ds-segsw-meta"><span><Line>{t('anchored.segmentOf', { no: 1, total: 1 })}</Line></span><span><Line>{t('anchored.commandCount', { count: 41 })}</Line></span></span>
      </div>
    </section>
    <div className="anchor-block anchor-folds"><details className="anchor-fold"><summary>{t('anchored.aboutSegment')}</summary></details></div>
    <section className="anchor-conversation">
      <header className="anchor-conversation-bar"><h3 className="ds-lbl">{t('anchored.conversation')}</h3><ConversationModes mode={DEFAULT_CONVERSATION_MODE} setMode={() => {}} /></header>
      <div className="anchor-stream"><ConversationShape /></div>
    </section>
  </>;
}

/** The open commit, while it is not known which it is. */
export function CommitShape() {
  const t = useT();
  return <article className="anchor-commit-pane">
    <header className="anchor-block">
      <h2 className="ds-h2 ds-any anchor-commit-title"><Line w="65%" /></h2>
      <p className="anchor-meta-row"><code><Line>{SHA}</Line></code><span><Line>{`Alex · ${TIME}`}</Line></span></p>
      <div className="anchor-actions"><span className="ds-btn">{t('anchored.fork')}</span><span className="ds-btn">{t('anchored.compareSet')}</span></div>
    </header>
    <SegmentShape />
  </article>;
}

/** Commits, or what else is named by a code, with a line each. */
export function RefsShape({ rows = 3 }: { rows?: number }) {
  const t = useT();
  return <ul className="anchor-refs">{times(rows, (at) => <li key={at}><code><Line>{SHA}</Line></code> <span><Line>Make retries safe to repeat</Line></span> <span className="ds-b">{t('anchored.segmentCount', { count: 1 })}</span></li>)}</ul>;
}

/** Sessions, each in a card of two lines. */
export function SessionsShape({ rows = 8 }: { rows?: number }) {
  const t = useT();
  return <ul className="anchor-cards">{times(rows, (at) => (
    <li key={at} className="anchor-card">
      <div className="anchor-card-head"><span className="ds-mono"><Line>Claude Code</Line></span><span><Line>Make retries safe to repeat</Line></span><span><Line>{TIME}</Line></span></div>
      <p className="anchor-card-meta"><Line>{[t('anchored.recordCount', { count: 120 }), t('anchored.commandCount', { count: 41 }), t('anchored.segmentCount', { count: 1 })].join(' · ')}</Line></p>
    </li>
  ))}</ul>;
}

/** A session's own page. The tool and the session's id are in its address. */
export function SessionShape({ provider, id }: { provider: string; id: string }) {
  const t = useT();
  return <article className="anchor-session">
    <header className="anchor-session-head">
      <p className="anchor-crumb ds-small">{t('anchored.allSessions')} / <ProviderMark provider={provider} /> <code>{id}</code></p>
      <h2 className="ds-h1"><Line>Make retries safe to repeat</Line></h2>
      <p className="anchor-card-meta anchor-session-lead"><Line>{t('anchored.firstPrompt', { text: 'Make retries safe to repeat' })}</Line></p>
      <p className="anchor-card-meta"><Line>{`${TIME} – ${TIME} · ${t('anchored.commandCount', { count: 41 })} · ${t('anchored.segmentCount', { count: 1 })}`}</Line></p>
      {useContext(Member) && <p className="anchor-archive-ask"><span className="ds-btn">{t('anchored.archiveSession')}</span></p>}
    </header>
    <section className="anchor-parts">
      <h3 className="ds-lbl">{t('anchored.parts')}</h3>
      <p className="anchor-lead">{t('anchored.partsLead')}</p>
      <ol><li><span><Line>{t('anchored.segmentNo', { no: 1 })}</Line></span><span className="anchor-part-commit"><Line>{`${SHA} Make retries safe to repeat`}</Line></span></li></ol>
    </section>
    <section className="anchor-conversation">
      <header className="anchor-conversation-head"><h3 className="ds-h3">{t('anchored.conversation')}</h3><ConversationModes mode={DEFAULT_CONVERSATION_MODE} setMode={() => {}} /></header>
      <ConversationShape />
    </section>
  </article>;
}

/** A page of the tab that stands in the place of the commits; nothing where the commits stand beside what is open. */
export function PageShape({ selection }: { selection: AnchoredSelection }) {
  const t = useT();
  const member = useContext(Member);
  const lead = selection.kind === 'held' ? <p className="anchor-card-meta"><Line>{t('anchored.heldLead')}</Line></p>
    : selection.kind === 'archived' ? <p className="anchor-card-meta">{t('anchored.archivedLead')}</p>
    : <p className="ds-small ds-read">{t('anchored.lead')} {t(member ? 'anchored.ownOnly' : 'anchored.openOnly')} {t('anchored.allLead')}</p>;
  if (selection.kind === 'session') return <SessionShape provider={selection.provider} id={selection.id} />;
  return <section className="ds-stack"><h2 className="ds-h1">{t(selection.kind === 'held' ? 'anchored.held' : selection.kind === 'archived' ? 'anchored.archivedSessions' : 'anchored.allSessions')}</h2>{lead}<SessionsShape /></section>;
}

/** When the commits were read, while they are. */
export function ReadNoteShape() {
  const t = useT();
  return <Word>{`${t('anchored.remoteReadAt')} ${TIME}`}</Word>;
}
