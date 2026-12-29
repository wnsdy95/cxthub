// The screens of the app in the guide, drawn as text: a search engine reads them, they are as sharp as the window, and one
// drawing serves both languages, both themes and every width. The words are the app's own (i18n) and the styles are those of
// the screens they show, so a changed button changes here too. What only a page that works has, a link or a button, is a word
// here: nothing in a figure can be pressed. The people and what is said are invented (`story` in guide.en.ts and guide.ko.ts).
import type { CSSProperties, ReactNode } from 'react';
import type { FigureName, GuideFigure, GuideStory } from '../guide';
import { Rich, useT } from '../i18n';
import { ProviderMark } from './ProviderMark';
import { sample, sampleGraph, SampleRow, useHeldCount, type SampleCommit } from './SampleCommits';
import { CXT_INSTALL, CXT_INSTALL_WINDOWS } from './SetupSteps';

/** A number in a figure. The list below it says what it points at. */
const Point = ({ no }: { no: number }) => <b className="doc-point">{no}</b>;
/** The same before something that takes the whole line. */
const Pointed = ({ no, children }: { no: number; children: ReactNode }) => <div className="doc-pointed"><Point no={no} />{children}</div>;
const Button = ({ main, small, children }: { main?: boolean; small?: boolean; children: ReactNode }) => <span className={`ds-btn${main ? ' ds-btn-1' : ''}${small ? ' ds-btn-s' : ''}`}>{children}</span>;
const Typed = ({ text }: { text: string }) => <div className="ds-cmd"><code>{text}</code></div>;
/** Where the app has a link. */
const Link = ({ children }: { children: ReactNode }) => <span className="doc-link">{children}</span>;

const SESSION = '4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34';
const LIMIT = 'Limit sign-in attempts';
const LIMIT_SHA = '3f2a9c1d41d8cd98f00b204e9800998ecf8427e9';
const short = (id: string) => id.slice(0, id.includes('-') ? 8 : 10);

type Commit = SampleCommit & { by: 'local' | 'codex'; point?: number };
const at = (day: number, time: string) => `2027-03-${String(day).padStart(2, '0')}T${time}:00Z`;
const limit: Commit = sample('3f2a9c1d41', ['8e4f1d6d41'], at(4, '10:21'), 'alex', LIMIT, { by: 'local' });
const wait: Commit = sample('b70d3e8d41', [limit.sha], at(5, '09:24'), 'sam', 'Say how long to wait', { by: 'codex', partOf: 12 });
const waitMerged: Commit = sample('c94e2f7d41', [limit.sha], at(8, '17:05'), 'sam', 'Say how long to wait (#12)', { by: 'codex', merged: 12, mergeKind: 'squash', mergedCommits: 1, mergedFrom: [wait.sha], through: 1 });
const email: Commit = sample('6a1d5b0d41', [limit.sha], at(9, '09:41'), 'mina', 'Compare the email address without case', { by: 'local', partOf: 13 });
const merge: Commit = sample('e2b8c43d41', [email.sha, waitMerged.sha], at(9, '13:52'), 'mina', "Merge branch 'main' into sign-in-email", { by: 'local', partOf: 13 });
const emailMerged: Commit = sample('07c3e9dd41', [waitMerged.sha], at(9, '16:15'), 'mina', 'Compare the email address without case (#13)', { by: 'local', merged: 13, mergeKind: 'squash', mergedCommits: 2, mergedFrom: [merge.sha], through: 2 });
const office: Commit = sample('9d07f5ad41', [emailMerged.sha], at(12, '10:48'), 'sam', 'Count the pair of address and account', { by: 'codex', heads: ['main'] });

const SQUASHED = sampleGraph<Commit>([{ ...waitMerged, heads: ['main'], point: 1 }, { ...wait, point: 2 }, limit], waitMerged.sha);
const WEEK = sampleGraph<Commit>([{ ...office, point: 4 }, emailMerged, { ...merge, point: 3 }, email, waitMerged, { ...wait, point: 2 }, { ...limit, point: 1 }], office.sha);

function Commits({ of: graph }: { of: typeof WEEK }) {
  const t = useT();
  const count = useHeldCount();
  return (
    <ol className="doc-commits" style={{ '--lanes': `${graph.width}px` } as CSSProperties}>
      {graph.rows.map((row) => <li key={row.node.sha}>
        <SampleRow graph={graph} row={row} mark={row.node.point && <Point no={row.node.point} />}>
          <span>{count(row.node)}</span>{row.node.through === undefined && <span className="anchor-origin">{t(`anchored.workedIn_${row.node.by}`)}</span>}
        </SampleRow>
      </li>)}
    </ol>
  );
}

function Message({ by, target, point, children }: { by: 'user' | 'claude'; target?: boolean; point?: number; children: string }) {
  const t = useT();
  return (
    <div className={target ? 'target' : undefined}>
      <div className={by === 'user' ? 'msg user' : 'msg assistant'}>
        <span className="msg-role">{by === 'user' ? t('anchored.roleUser') : 'Claude'}</span>
        <div className="msg-body">{children.split('\n\n').map((text, at) => <p key={text}>{text}{at === 0 && point && <> <Point no={point} /></>}</p>)}</div>
      </div>
    </div>
  );
}

/** The head of a commit's page. `after` stands behind its first button. */
function CommitHead({ point, after, children }: { point?: ReactNode; after?: ReactNode; children?: ReactNode }) {
  const t = useT();
  return (
    <div className="anchor-block">
      <p className="ds-h2 anchor-commit-title">{LIMIT}{point && <> {point}</>}</p>
      <p className="anchor-meta-row"><code>{limit.sha}</code><span>alex · 2027-03-04 10:21</span><span className="ds-cg-branch" style={{ '--c': 'var(--lane-main)' } as CSSProperties}>main</span></p>
      <div className="anchor-actions"><Button main>{t('anchored.fork')}</Button>{after}<Button>{t('anchored.compareSet')}</Button>{children}</div>
    </div>
  );
}

/** What of a conversation is shown: one of three. */
function Modes({ chosen, point }: { chosen: 'chat' | 'prompts'; point?: ReactNode }) {
  const t = useT();
  return (
    <div className="anchor-conversation-bar">
      <p className="ds-lbl">{t('anchored.conversation')}</p>
      <p className="doc-modes">{point}<span className="doc-choice">{(['chat', 'prompts', 'all'] as const).map((mode) => (mode === chosen ? <b key={mode}>{t(`anchored.viewMode_${mode}`)}</b> : <span key={mode}>{t(`anchored.viewMode_${mode}`)}</span>))}</span></p>
    </div>
  );
}
const Folded = ({ children }: { children: string }) => <p className="turn-lead"><span aria-hidden="true">▸ </span>{children}</p>;

type Drawing = (t: ReturnType<typeof useT>, story: GuideStory) => ReactNode;
const DRAWN: Record<FigureName, Drawing> = {
  start: (t) => (
    <div className="doc-pad">
      <p><b>{t('dashboard.sessionsEmptyLead')}</b></p>
      <ol className="ds-steps">
        <li><p>{t('anchored.emptySetupInstall')}</p><Pointed no={1}><Typed text={CXT_INSTALL} /></Pointed><p>{t('anchored.emptySetupInstallWindows')}</p><Typed text={CXT_INSTALL_WINDOWS} /></li>
        <li><p>{t('anchored.emptySetupRun')}</p><Pointed no={2}><Typed text="cxt setup https://cxthub.io/acme-labs/shop" /></Pointed></li>
      </ol>
    </div>
  ),
  github: (t) => (
    <div className="doc-pad">
      <p className="ds-h3">{t('github.suggestedTitle')}</p>
      <p className="ds-meta">{t('github.suggestedHint')}</p>
      <div className="doc-row"><p><code>acme-labs/shop → acme-labs/shop</code> <Point no={1} /></p><p className="doc-do"><Button small>{t('github.pair')}</Button><Point no={2} /></p></div>
    </div>
  ),
  invite: (t) => {
    const field = (no: number, label: string, value: ReactNode, hint?: string) => (
      <div className="ds-field"><p className="ds-lab">{label}</p><Pointed no={no}><p className="ds-input doc-input">{value}</p></Pointed>{hint && <p className="ds-hint">{hint}</p>}</div>
    );
    return (
      <div className="doc-pad">
        {field(1, t('dashboard.inviteRoleAria'), t('roles.member'))}
        {field(2, t('dashboard.inviteExpiryAria'), t('dashboard.expInDays', { count: 7 }))}
        {field(3, t('common.optional', { label: t('dashboard.inviteEmailAria') }), <>&nbsp;</>, t('dashboard.inviteEmailHint'))}
        <p className="doc-do"><Button main>{t('dashboard.createInvite')}</Button><Point no={4} /></p>
      </div>
    );
  },
  held: (t) => (
    <div className="doc-pad">
      <p className="ds-h1">{t('anchored.held')}</p>
      <p className="anchor-card-meta">{t('anchored.heldLead')}</p>
      <p className="ds-h3">{t('anchored.heldCommits')} <span className="ds-count">1</span> <Point no={1} /></p>
      <p className="doc-row"><span><Link><code>{limit.sha}</code></Link> {LIMIT}</span> <span className="ds-b">Claude {short(SESSION)} · {t('anchored.segmentNo', { no: 1 })}</span></p>
    </div>
  ),
  commit: (t, story) => {
    const line = (text: string) => <li key={text}>{text.replace('\n\n', ' ')}</li>;
    return <>
      <CommitHead point={<Point no={1} />} />
      <div className="anchor-block doc-segment">
        <p><ProviderMark provider="claude" /> <b>{LIMIT}</b></p>
        <p className="ds-meta">{t('anchored.segmentOf', { no: 1, total: 1 })} · {t('anchored.commandCount', { count: 5 })} · 03-04 10:02 – 10:21 · alex</p>
      </div>
      <div className="anchor-block doc-summary">
        <p><b><span aria-hidden="true">▾ </span>{t('anchored.summary')}</b> <Point no={2} /></p>
        <p className="ds-lbl">{t('anchored.summary_asked')}</p>
        <ul>{[story.limit, story.commit].map(line)}</ul>
        <p className="ds-lbl">{t('anchored.summary_answered')}</p>
        <ul>{[story.limitPlan, story.limitTest, story.limitDone].map(line)}</ul>
      </div>
      <Modes chosen="chat" />
      <div className="anchor-stream">
        <Message by="user" point={3}>{story.limit}</Message>
        <Message by="claude">{story.limitPlan}</Message>
      </div>
    </>;
  },
  prompts: (t, story) => <>
    <Modes chosen="prompts" point={<Point no={1} />} />
    <div className="anchor-stream">
      <Message by="user" point={2}>{story.limit}</Message>
      <Folded>{t('anchored.turnEvents', { count: 11 })}</Folded>
      <Message by="user">{story.commit}</Message>
      <Folded>{t('anchored.turnEvents', { count: 2 })}</Folded>
    </div>
  </>,
  search: (t, story) => {
    const query = story.searchDay;
    const hits = ([['user', story.limit], ['Claude', story.limitPlan], ['Claude', story.limitTest], ['Claude', story.limitDone.split('\n\n')[0]!]] as const).filter(([, text]) => text.includes(query));
    return (
      <div className="doc-pad">
        <p className="ds-h1">{t('anchored.searchResults', { query })}</p>
        <ul className="anchor-refs">
          {hits.map(([who, text], hit) => <li key={text}>
            <p><span className="ds-b">{t('anchored.hit_segment')}</span> <Link><b>{LIMIT} · {t('anchored.segmentNo', { no: 1 })}</b> {who === 'user' ? t('anchored.roleUser') : who}</Link><span className="anchor-hit-time"> · 03-04 10:21</span>{hit === 0 && <> <Point no={1} /></>}</p>
            <p className="anchor-card-meta">{text.split(query).map((part, nth) => <span key={nth}>{nth > 0 && <mark>{query}</mark>}{part}</span>)}</p>
          </li>)}
        </ul>
      </div>
    );
  },
  fork: (t) => (
    <CommitHead after={<Point no={1} />}>
      <div className="anchor-fork">
        <p className="ds-small">{t('anchored.forkLead')}</p>
        <p className="ds-small">{t('anchored.forkBranch')}</p>
        <Pointed no={2}><Typed text={`cxt fork --at ${LIMIT_SHA} --branch <name>`} /></Pointed>
        <p className="ds-small">{t('anchored.forkConversation')}</p>
        <Pointed no={3}><Typed text={`cxt fork claude ${SESSION} --at ${LIMIT_SHA}`} /></Pointed>
      </div>
    </CommitHead>
  ),
  graph: () => <Commits of={SQUASHED} />,
  week: () => <Commits of={WEEK} />,
  pull: (t) => {
    const made = [[merge, 'd5207b9e'], [email, 'a83f0d6c']] as const;
    return (
      <div className="doc-pad">
        <p className="ds-h1">{t('anchored.pullTitle', { number: 13 })} <span className="ds-b">{t('anchored.pullState_open')}</span></p>
        <p className="anchor-card-meta">{email.subject} · <span className="ds-tag">sign-in-email</span> → <span className="ds-tag">main</span> · <Link>{t('anchored.openOnGitHub')}</Link> <Point no={1} /></p>
        <p className="ds-h3">{t('anchored.pullCommits', { number: 13 })} <Point no={2} /></p>
        <ul className="anchor-refs">
          {made.map(([{ sha, subject }, session]) => <li key={sha}><Link><code>{sha}</code></Link> {subject} <span className="ds-b">Claude {session} · {t('anchored.segmentNo', { no: 1 })}</span></li>)}
        </ul>
      </div>
    );
  },
  archive: (t, story) => (
    <div className="doc-pad">
      <p className="ds-small"><Link>{t('anchored.allSessions')}</Link> / <ProviderMark provider="claude" /> <code>{short(SESSION)}</code></p>
      <p className="ds-h1">{LIMIT}</p>
      <p className="anchor-card-meta">{t('anchored.firstPrompt', { text: `${story.limit.slice(0, 80).trimEnd()}…` })}</p>
      <div className="anchor-archive-confirm">
        <p>{t('anchored.archiveWarning')}</p>
        <p>{t('anchored.archiveNotRemove')}</p>
        <Pointed no={1}><Typed text={`cxt remove claude ${SESSION} --yes`} /></Pointed>
        <p className="doc-do"><Button main>{t('anchored.archiveSession')}</Button><Point no={2} /><Button>{t('common.cancel')}</Button></p>
      </div>
    </div>
  ),
  reason: (_t, story) => <div className="anchor-stream">
    <Message by="user" target point={1}>{story.limit}</Message>
    <Message by="claude">{story.limitPlan}</Message>
  </div>,
};

export function Figure({ figure, alt, points, story }: GuideFigure & { story: GuideStory }) {
  const t = useT();
  return (
    <figure className="doc-shot" aria-label={alt}>
      <div className="doc-figure">{DRAWN[figure](t, story)}</div>
      {points && <figcaption><ol>{points.map((point, at) => <li key={point}><Point no={at + 1} /><span><Rich>{point}</Rich></span></li>)}</ol></figcaption>}
    </figure>
  );
}
