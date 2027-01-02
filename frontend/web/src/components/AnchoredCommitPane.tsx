// The commit that is open: what it is, which segments of a session end at it, and the conversation of the chosen one.
// Everything about a segment that is not needed to read it is folded away, so that the conversation starts high up.
import { useContext, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { navigate, replacePath, type AnchoredSegmentRef } from '../route';
import type { AnchoredCommitSegment, AnchoredNote, AnchoredSessionSummary, AnchoredSummary, Repo } from '../types';
import { useAnchoredCommit, useAnchoredCommitSummaries, useAnchoredSession } from '../hooks';
import { anchoredCompare, anchoredEarlier, anchoredKey, anchoredPartIndex, anchoredParts, anchoredSegmentCommits, anchoredShortId, anchoredShortSha, type AnchoredCommitRow, type AnchoredIndex, type AnchoredPart } from '../anchoredSessions';
import { laneColor } from '../anchoredGraphStyle';
import { computerText } from '../computerName';
import { commandsCounted, listedMark, readableFrom, shownCommit } from '../restShare';
import { DEFAULT_CONVERSATION_MODE, viewOf, type ConversationMode } from '../conversationView';
import { ConversationModes } from './ConversationModes';
import type { CommitOrigin } from '../pushOrigins';
import { commitReports } from '../shownAnswers';
import { when } from '../timeFormat';
import { track } from '../telemetry/events';
import { useMediaQuery } from '../mediaQuery';
import { summaryParts } from '../summaryDigest';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { CopyRelations } from './AnchoredGraph';
import { leftByPush } from '../branchFolds';
import { Glyph } from './CommitLanes';
import { ProviderMark } from './ProviderMark';
import { ShareBadge } from './RestShare';
import { AnchoredEvents } from './AnchoredEvents';
import { CommitAuthor, commitMaker, CommitRefs, OriginNote, PullLink, Reading, SessionsKnown, sessionTitle, SessionLinks, sharedText, useNotes, type AnchoredHref } from './AnchoredParts';
import { Failure } from './Failure';
import { Markdown } from './Markdown';
import { ConversationShape, Part, RefsShape, SegmentShape } from './RepositoryShapes';
import { Line, Word } from './Skeleton';
import { MadeBySession, WorkedIn } from './WorkedIn';

/** How many segments the switcher lists before the rest are asked for. */
const SEGMENTS_SHOWN = 5;

type CommitLink = AnchoredCommitRow['links'][number];
const refOf = (link: CommitLink): AnchoredSegmentRef => ({ provider: link.provider, id: link.session_id, no: link.segment_no });
const segmentKey = (link: CommitLink) => `${anchoredKey(link.provider, link.session_id)}#${link.segment_no}`;

export function AnchoredCommitPane({ repo, index, notes, sha, lane, base, segment, view, href, onHighlight, origin }: {
  repo: Repo; index: AnchoredIndex; notes: AnchoredNote[]; sha: string; href: AnchoredHref; onHighlight: (shas: string[]) => void;
  /** The lane the commit stands on in the graph, for the color of its branches. */
  lane?: number;
  /** Where the commit was pushed from, when the server knows. */
  origin?: CommitOrigin;
  /** The commit this one is compared with, when one was chosen. */
  base?: string;
  /** The segment to read, when the address names one, and how its conversation is shown. */
  segment?: AnchoredSegmentRef; view?: 'prompts' | 'all';
}) {
  const t = useT();
  const known = useContext(SessionsKnown);
  const reading = useContext(Reading);
  const commit: AnchoredCommitRow | undefined = index.commitBySha.get(sha);
  const unread = !commit && (reading.sessions || reading.remote);
  // Which commits it stands for comes with the commits: until they are read nothing is said to be missing.
  const waiting = reading.sessions || reading.remote;
  const links = (commit?.links ?? []).filter(link => index.sessions.has(anchoredKey(link.provider, link.session_id)));
  const chosen = links.find(link => segment && link.provider === segment.provider && link.session_id === segment.id && link.segment_no === segment.no) ?? links[0];
  const merged = commit?.merged !== undefined ? index.pulls.find(pull => pull.number === commit.merged) : undefined;
  // The commits a newer version stands for now, here or among those of the pull request, that a session ends at.
  const earlier = commit ? anchoredEarlier(index, commit) : [];
  const where = merged?.commits.some(part => index.commitBySha.get(part)?.links.length) ? 'anchored.mergeSessionsBelow'
    : earlier.length > 0 ? merged ? 'anchored.mergeEarlierSessionsBelow' : 'anchored.earlierSessionsBelow' : 'anchored.noContext';
  const panel = useId();
  const explained = links.length > 0 || Boolean(merged) || earlier.length > 0;
  const note = useNotes({ repo, notes, target: { kind: 'commit', commit: sha }, canAdd: !reading.remote, beside: explained });
  // Commits that share the segment under the pointer or the focus are marked together; none once the pane is left.
  useEffect(() => () => onHighlight([]), [onHighlight]);
  const select = (link: CommitLink) => navigate(href({ kind: 'commit', sha, ...(base ? { base } : {}), segment: refOf(link), ...(view ? { view } : {}) }));
  return (
    <article className="anchor-commit-pane" aria-labelledby={`${panel}-title`}>
      <header className="anchor-block">
        <h2 id={`${panel}-title`} className="ds-h2 ds-any anchor-commit-title">{commit?.subject || (unread ? <><span className="ds-vh">{anchoredShortSha(sha)}</span><Word>Make retries safe to repeat</Word></> : t('anchored.noSubject'))}</h2>
        <p className="anchor-meta-row">
          <code>{anchoredShortSha(sha)}</code>
          {unread && <Word>Alex · 2026-12-20 12:30</Word>}
          {commit && (commit.author || commit.at) && (
            <span>
              <CommitAuthor commit={commit} maker={commitMaker(index, commit, t)} href={href} />
              {commit.author && commit.at && ' · '}{commit.at && <time dateTime={commit.at}>{when(commit.at)}</time>}
            </span>
          )}
          {commit?.heads.map(name => (
            <AppLink key={name} className={`ds-cg-branch${index.before.left.has(name) ? ' left' : ''}`} style={lane === undefined ? undefined : { '--c': laneColor(lane) } as React.CSSProperties} href={href({ kind: 'branch', name })}>
              <span className="ds-vh">{t('anchored.branchTitle')} </span>{name}
            </AppLink>
          ))}
          {commit?.pulls.map(number => index.pulls.find(pull => pull.number === number)).map(pull => pull && <PullLink key={pull.number} pull={pull} href={href} />)}
          {commit?.mergeKind && commit.merged !== undefined && (
            <span className="ds-cg-rel" data-merge={commit.mergeKind}>
              <Glyph of="merged" />{t(commit.mergeKind === 'rebase' ? 'anchored.mergedRebase' : 'anchored.mergedSquash', { number: commit.merged, count: commit.mergedCommits ?? 0 })}
            </span>
          )}
          {/* A teammate's commit that its author shows is on no remote the reader could look at. */}
          {shownCommit(commit) ? <ShareBadge mark="notPushed" /> : commit && index.remoteRead && !commit.remote && <span className="ds-b ds-b-warn ds-b-dash">{t('anchored.notPushed')}</span>}
          {commit && <CopyRelations commit={commit} href={href} pushed={leftByPush(index, [sha])} leftByPush={old => leftByPush(index, [old])} />}
        </p>
        <div className="anchor-actions">
          {/* What is only shown is in nobody else's clone and is no start of new work: cxt gives out what is pushed. */}
          <ForkBox sha={sha} none={shownCommit(commit)} sessions={links.filter(link => !link.membersOnly).map(link => ({ provider: link.provider, id: link.session_id, at: link.copyOf ?? sha }))}>
            {base
              ? <AppLink className="ds-btn" href={href({ kind: 'commit', sha })}>{t('anchored.compareClear')}</AppLink>
              : <AppLink className="ds-btn" href={href({ kind: 'commit', sha, base: sha })}>{t('anchored.compareSet')}</AppLink>}
            {note.write}
          </ForkBox>
        </div>
      </header>
      {/* Beside sessions the notes stand before the conversation, which can be long. */}
      {explained && note.section}
      {base && <Compare index={index} base={base} sha={sha} href={href} />}
      {chosen ? (
        <CommitSegments repo={repo} index={index} sha={sha} links={links} chosen={chosen} href={href} onSelect={select} onHighlight={onHighlight} panel={panel}
          mode={view ?? DEFAULT_CONVERSATION_MODE} setMode={next => replacePath(href({ kind: 'commit', sha, ...(base ? { base } : {}),
            ...(segment ? { segment } : {}), ...viewOf(next) }))} />
      ) : reading.sessions && !merged ? <Part shape={<SegmentShape />} /> : (waiting || known || (!merged && origin)) && (
        <section className="anchor-block">
          {/* What explains it comes with the sessions and the commits. */}
          {waiting && <Part shape={<p className="anchor-empty"><Line>{t('anchored.mergeSessionsBelow')}</Line></p>} />}
          {known && !waiting && <p className="anchor-empty">{t(where)}</p>}
          {!waiting && !merged && earlier.length === 0 && origin && <OriginNote origin={origin} />}
        </section>
      )}
      {merged && (
        <section className="anchor-block anchor-use">
          <h3 className="ds-h3">{t('anchored.mergedPull')} <PullLink pull={merged} href={href} /> <span className="ds-small">{merged.title}</span></h3>
          <CommitRefs shas={[...merged.commits].reverse()} index={index} href={href} />
        </section>
      )}
      {/* A commit is also explained by what it was before a rebase or a force-push, and a merge by what its commits were. */}
      {earlier.length > 0 && (
        <section className="anchor-block anchor-use" data-earlier-commits>
          <h3 className="ds-h3">{t(leftByPush(index, earlier) ? 'anchored.earlierCommitsPush' : 'anchored.earlierCommits')}</h3>
          <CommitRefs shas={earlier} index={index} href={href} />
        </section>
      )}
      {!explained && note.section}
    </article>
  );
}

/** The segments that end at the commit, one of them open: what it is in a line, what can be unfolded, and its conversation. */
function CommitSegments({ repo, index, sha, links, chosen, href, onSelect, onHighlight, panel, mode, setMode }: {
  repo: Repo; index: AnchoredIndex; sha: string; links: CommitLink[]; chosen: CommitLink; href: AnchoredHref;
  onSelect: (link: CommitLink) => void; onHighlight: (shas: string[]) => void; panel: string; mode: ConversationMode; setMode: (mode: ConversationMode) => void;
}) {
  const t = useT();
  // The reports name the commit a session made; a copy on the remote leads back to it.
  const made = [...new Set(links.map(link => link.copyOf ?? sha))];
  const revisions = commitReports(links.map(link => index.sessions.get(anchoredKey(link.provider, link.session_id))!));
  const segmentsQ = useAnchoredCommit(repo.id, made[0] ?? null, revisions);
  const summariesQ = useAnchoredCommitSummaries(repo.id, made[0] ?? null, revisions);
  const entryOf = (link: CommitLink) => link.copyOf && link.copyOf !== made[0] ? undefined
    : segmentsQ.data?.find(entry => entry.provider === link.provider && entry.session_id === link.session_id && entry.segment_no === link.segment_no);
  const rangeOf = (link: CommitLink) => entryOf(link)?.segment;
  const key = anchoredKey(chosen.provider, chosen.session_id);
  const summary = index.sessions.get(key)!;
  const shared = anchoredSegmentCommits(summary, chosen.segment_no).filter(other => other !== (chosen.copyOf ?? sha));
  const spawned = (index.children.get(key) ?? []).filter(child => child.spawned_in?.segment_no === chosen.segment_no);
  const many = links.length > 1;
  return (
    <>
      <section className="anchor-block anchor-segments" aria-label={t('anchored.segmentsHere')}>
        {many ? <SegmentSwitcher index={index} links={links} chosen={chosen} rangeOf={rangeOf} onSelect={onSelect} onHighlight={onHighlight} panel={panel} />
          : <SegmentRow index={index} summary={summary} link={chosen} range={rangeOf(chosen)} reading={segmentsQ.isPending} solo onHighlight={onHighlight} />}
        {segmentsQ.error && <Failure message={t('anchored.segmentsFailed')} error={segmentsQ.error} retry={() => void segmentsQ.refetch()} />}
      </section>
      <div id={panel} role={many ? 'tabpanel' : undefined} aria-labelledby={many ? `${panel}-${links.indexOf(chosen)}` : undefined}>
        <div className="anchor-block anchor-folds">
          <SummaryBox summary={summariesQ.data?.find(entry => entry.provider === chosen.provider && entry.session_id === chosen.session_id && entry.commit === (chosen.copyOf ?? sha))} />
          <details className="anchor-fold" data-about="segment">
            <summary>{t('anchored.aboutSegment')}</summary>
            <div className="anchor-facts">
              <p>{t('anchored.segmentWhat')}</p>
              <dl>
                <dt>{t('anchored.sessionLabel')}</dt>
                <dd>
                  <AppLink href={href({ kind: 'session', provider: chosen.provider, id: chosen.session_id, segment: chosen.segment_no, ...viewOf(mode) })}>{t('anchored.openWholeSession')} <code>{anchoredShortId(chosen.session_id)}</code></AppLink>
                  {summary.started_at && <> · <time dateTime={summary.started_at}>{when(summary.started_at, true)}</time></>}
                  {' · '}<span title={t('anchored.sessionCountsHint', { records: summary.records })}>{[commandsCounted(summary) && t('anchored.commandCount', { count: summary.commands }), t('anchored.segmentCount', { count: summary.segments })].filter(Boolean).join(' · ')}</span>
                </dd>
                <dt>{t('anchored.whyItEnds')}</dt>
                <dd>{t(`anchored.rule_${chosen.rule}`)}{chosen.copyOf && <> · {t('anchored.copyOf')} <code>{anchoredShortSha(chosen.copyOf)}</code></>}</dd>
                {(chosen.origin || chosen.madeBy) && <>
                  <dt>{t('anchored.workedWhere')}</dt>
                  <dd>
                    {chosen.origin && <WorkedIn origin={chosen.origin} title={sessionTitle(index, summary, t)} />}
                    {chosen.madeBy && chosen.madeBy !== chosen.origin?.session && <> <MadeBySession session={chosen.madeBy} /></>}
                  </dd>
                </>}
                {shared.length > 0 && <>
                  <dt>{t('anchored.sharedCommits')}</dt>
                  <dd>{shared.map((other, at) => <span key={other}>{at > 0 && ', '}<AppLink href={href({ kind: 'commit', sha: other })}><code>{anchoredShortSha(other)}</code></AppLink></span>)}</dd>
                </>}
                {spawned.length > 0 && <>
                  <dt>{t('anchored.spawnedHere')}</dt>
                  <dd><SessionLinks sessions={spawned} index={index} href={href} /></dd>
                </>}
              </dl>
            </div>
          </details>
        </div>
        <SegmentConversation key={segmentKey(chosen)} repo={repo} index={index} link={chosen} summary={summary} sha={sha} href={href} mode={mode} setMode={setMode}
          goesOn={summary.shown && entryOf(chosen)?.after_last_commit} />
      </div>
    </>
  );
}

type SegmentRange = Pick<AnchoredCommitSegment['segment'], 'commands' | 'started_at' | 'ended_at' | 'before_hidden'>;
/** What names one segment: the tool, what its session is about, whose it is, and which part of the session, when. */
function SegmentRow({ index, summary, link, range, reading = false, solo = false, onHighlight }: {
  index: AnchoredIndex; summary: AnchoredSessionSummary; link: CommitLink; range?: SegmentRange; /** What it took is still read. */ reading?: boolean; solo?: boolean; onHighlight?: (shas: string[]) => void;
}) {
  const t = useT();
  const Name = solo ? 'h3' : 'span';
  const mark = listedMark(summary, link.segment_no);
  const by = summary.uploader_name || t('anchored.aMember');
  const computer = summary.machine ? computerText(summary.machine, summary.uploader_display_name || summary.uploader_name, t('anchored.aMember'), t) : '';
  const parts: ReactNode[] = [
    <span key="no" className="ds-segsw-no" title={t(`anchored.rule_${link.rule}`)}>{/* Of a teammate's session the list counts only the segments that can be read. */ summary.shared ? t('anchored.segmentNo', { no: link.segment_no }) : t('anchored.segmentOf', { no: link.segment_no, total: summary.segments })}</span>,
    !range && reading && <Word key="reading">{t('anchored.commandCount', { count: 41 })}</Word>,
    range && !range.before_hidden && <span key="commands">{t('anchored.commandCount', { count: range.commands })}</span>,
    range?.started_at && <span key="time"><time dateTime={range.started_at}>{when(range.started_at, true)}</time>{range.ended_at && <> – <time dateTime={range.ended_at}>{when(range.ended_at, true)}</time></>}</span>,
    summary.shared && <span key="by" className="ds-b" title={sharedText(summary.uploader_name, summary.shown, t)}>{by}</span>,
    mark && <ShareBadge key="mark" mark={mark} />,
    summary.sub && <span key="sub" className="ds-b">{t('anchored.subSession')}</span>,
    !summary.content && <span key="none" className="ds-b ds-b-dash">{t('anchored.noContentBadge')}</span>,
  ].filter(Boolean);
  const content = (
    <>
      <span className="ds-segsw-head">
        <span className="ds-segsw-mark"><ProviderMark provider={summary.provider} /></span><span className="ds-vh">, </span>
        <Name className="ds-segsw-name">{sessionTitle(index, summary, t) ?? anchoredShortId(summary.session_id)}</Name><span className="ds-vh">, </span>
        {computer && <span className="ds-segsw-who">{computer}</span>}
      </span>
      <span className="ds-segsw-meta">{parts}</span>
    </>
  );
  if (!solo) return content;
  const shared = anchoredSegmentCommits(summary, link.segment_no);
  return <div className="ds-segsw-row ds-segsw-solo" data-segment={segmentKey(link)} onMouseEnter={() => onHighlight?.(shared)} onMouseLeave={() => onHighlight?.([])}>{content}</div>;
}

/**
 * Which of the segments that end at the commit is read. The arrow keys, Home and End move among them without opening
 * one; Enter, Space or a press opens it. A long list shows the first few until the rest are asked for; on a phone they
 * stand in one row that scrolls sideways.
 */
function SegmentSwitcher({ index, links, chosen, rangeOf, onSelect, onHighlight, panel }: {
  index: AnchoredIndex; links: CommitLink[]; chosen: CommitLink; rangeOf: (link: CommitLink) => SegmentRange | undefined;
  onSelect: (link: CommitLink) => void; onHighlight: (shas: string[]) => void; panel: string;
}) {
  const t = useT();
  const list = useRef<HTMLDivElement>(null);
  const phone = useMediaQuery('(max-width: 600px)');
  const at = links.indexOf(chosen);
  const [all, setAll] = useState(at >= SEGMENTS_SHOWN);
  const hidden = links.length - SEGMENTS_SHOWN;
  const tabs = () => [...(list.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [])].filter(tab => tab.offsetParent !== null);
  useEffect(() => {
    // The strip on a phone starts at the segment that is open.
    const strip = list.current, tab = strip?.children[at] as HTMLElement | undefined;
    if (phone && strip && tab) strip.scrollLeft = tab.offsetLeft - strip.offsetLeft - (strip.clientWidth - tab.offsetWidth) / 2;
  }, [at, phone]);
  const onKeyDown = (event: KeyboardEvent) => {
    const all = tabs(), from = all.indexOf(document.activeElement as HTMLElement);
    const to = event.key === 'ArrowDown' || event.key === 'ArrowRight' ? (from + 1) % all.length
      : event.key === 'ArrowUp' || event.key === 'ArrowLeft' ? (from - 1 + all.length) % all.length
      : event.key === 'Home' ? 0 : event.key === 'End' ? all.length - 1 : undefined;
    if (to === undefined || from < 0) return;
    event.preventDefault();
    all[to].focus();
  };
  return (
    <>
      <div className="ds-segsw-top">
        <h3 className="ds-segsw-title" id={`${panel}-switch`}>{t('anchored.segmentsHere')} <span className="ds-count">{links.length}</span></h3>
        {hidden > 0 && !all && (
          <button type="button" className="ds-btn ds-btn-s ds-segsw-more" onClick={() => {
            setAll(true);
            requestAnimationFrame(() => (list.current?.children[SEGMENTS_SHOWN] as HTMLElement | undefined)?.focus());
          }}>{t('anchored.showMore', { count: hidden })}</button>
        )}
      </div>
      <p className="ds-small anchor-segments-what">{t('anchored.segmentWhat')}</p>
      <div ref={list} className={`ds-segsw-list${all ? ' all' : ''}`} role="tablist" aria-orientation={phone ? 'horizontal' : 'vertical'} aria-labelledby={`${panel}-switch`} onKeyDown={onKeyDown}>
        {links.map((link, position) => {
          const summary = index.sessions.get(anchoredKey(link.provider, link.session_id))!;
          const shared = anchoredSegmentCommits(summary, link.segment_no);
          return (
            <button key={segmentKey(link)} type="button" role="tab" id={`${panel}-${position}`} aria-selected={link === chosen} aria-controls={panel} tabIndex={link === chosen ? 0 : -1}
              className={`ds-segsw-row${position >= SEGMENTS_SHOWN ? ' ds-segsw-extra' : ''}`} data-segment={segmentKey(link)} onClick={() => onSelect(link)}
              onMouseEnter={() => onHighlight(shared)} onMouseLeave={() => onHighlight([])} onFocus={() => onHighlight(shared)} onBlur={() => onHighlight([])}>
              <SegmentRow index={index} summary={summary} link={link} range={rangeOf(link)} />
            </button>
          );
        })}
      </div>
    </>
  );
}

/** The conversation of one segment, from its first event to the commit, with the way to what comes before and after it. */
function SegmentConversation({ repo, index, link, summary, sha, href, mode, setMode, goesOn }: {
  repo: Repo; index: AnchoredIndex; link: CommitLink; summary: AnchoredSessionSummary; sha: string; href: AnchoredHref; mode: ConversationMode; setMode: (mode: ConversationMode) => void;
  /** Where the session of a teammate goes on after the commit in what is not pushed. */
  goesOn?: AnchoredCommitSegment['after_last_commit'];
}) {
  const t = useT();
  const title = useId();
  const { provider, session_id: id, segment_no: no } = link;
  const sessionQ = useAnchoredSession(repo.id, provider, id, summary);
  const body = sessionQ.data?.body;
  const parts = useMemo(() => (body ? anchoredParts(body) : []), [body]);
  const first = anchoredPartIndex(parts, no);
  const part = parts[first] as AnchoredPart | undefined;
  const next = parts[first + 1] as AnchoredPart | undefined;
  const readable = Boolean(body?.content && part && part.no === no && !part.hidden && part.events > 0);
  const commit = index.commitBySha.get(sha);
  const nextCommit = next?.commits[0]?.sha;
  const on = goesOn && readableFrom(parts, goesOn.from), onPart = on && parts[on.part];
  const nextRef = next?.kind === 'segment' ? { provider, id, no: next.no } : undefined;
  return (
    <section className="anchor-conversation" aria-labelledby={title}>
      <header className="anchor-conversation-bar">
        <h3 id={title} className="ds-lbl">{t('anchored.conversation')}</h3>
        {(readable || sessionQ.isLoading) && <ConversationModes mode={mode} setMode={setMode} />}
      </header>
      <div className="anchor-stream">
        {sessionQ.isLoading ? <Part shape={<ConversationShape />} />
          : sessionQ.error ? <Failure message={t('anchored.sessionReadFailed')} error={sessionQ.error} retry={() => void sessionQ.refetch()} />
          : !readable || !body?.content ? <p className="anchor-empty">{t(part?.hidden ? 'anchored.segmentNotOpen' : 'anchored.noContent')}</p> : (
            <>
              {(first > 0 || onPart) && (
                <p className="anchor-edge">
                  {first > 0 && <span><b>{t('anchored.segmentNo', { no })}</b> · <AppLink href={href({ kind: 'session', provider, id, ...viewOf(mode) })}>{t('anchored.fromStart')}</AppLink></span>}
                  {onPart && <AppLink href={href({ kind: 'session', provider, id, ...(onPart.kind === 'segment' ? { segment: onPart.no } : { rest: true as const }), event: on.event, ...viewOf(mode) })}>{t('anchored.goesOn')}</AppLink>}
                </p>
              )}
              <AnchoredEvents repoId={repo.id} provider={provider} sessionId={id} revision={summary.revision} total={body.content.events} parts={parts} first={first} alone mode={mode} shown={body.shown}
                teamFrom={!summary.shared && summary.shown ? body.shown?.first_event : undefined}
                restLabel={t('anchored.afterLastCommit')} exchanges={{ sub: body.sub, parent: body.parent, index, href,
                  parentHref: body.parent && index.sessions.has(anchoredKey(provider, body.parent)) ? href({ kind: 'session', provider, id: body.parent }) : undefined,
                  children: index.children.get(anchoredKey(provider, id)) ?? [] }}
                after={(
                  <>
                    <div className="anchor-cut">
                      <p><b>{commit?.subject || t('anchored.noSubject')}</b></p>
                      <p className="ds-meta">{t('anchored.hit_commit')} <code>{anchoredShortSha(sha)}</code>{commit?.at && <> · <time dateTime={commit.at}>{when(commit.at, true)}</time></>}</p>
                    </div>
                    {next && (
                      <p className="anchor-edge">
                        {next.hidden ? <span><b>{t('anchored.segmentNo', { no: next.no })}</b> · {t('anchored.notOpenYet')}</span>
                          : nextRef && nextCommit ? <AppLink href={href({ kind: 'commit', sha: nextCommit, segment: nextRef, ...viewOf(mode) })}>{t('anchored.nextSegment', { no: next.no })}</AppLink>
                          : <AppLink href={href({ kind: 'session', provider, id, ...(nextRef ? { segment: next.no } : { rest: true as const }), ...viewOf(mode) })}>{nextRef ? t('anchored.nextSegment', { no: next.no }) : t('anchored.afterLastCommit')}</AppLink>}
                        {nextCommit && <code>{anchoredShortSha(nextCommit)}</code>}
                      </p>
                    )}
                  </>
                )} />
            </>
          )}
      </div>
    </section>
  );
}

/** What lies between the commit chosen to compare with and the opened one: its commits, newest first, each with the segments that explain it. */
function Compare({ index, base, sha, href }: { index: AnchoredIndex; base: string; sha: string; href: AnchoredHref }) {
  const t = useT();
  const { remote } = useContext(Reading);
  if (base === sha) return <p className="ds-small anchor-block anchor-compare-pick">{t('anchored.comparePick')}</p>;
  const range = anchoredCompare(index, base, sha);
  return (
    <section className="anchor-block anchor-compare" aria-label={t('anchored.compare')}>
      <h3 className="ds-h3">
        {t('anchored.compare')}: <AppLink href={href({ kind: 'commit', sha: base, base })}><code>{anchoredShortSha(base)}</code></AppLink> → <code>{anchoredShortSha(sha)}</code>
        {range.comparable && <span className="ds-small"> · {t('anchored.compareCount', { count: range.shas.length })}</span>}
      </h3>
      {!range.comparable && remote ? <Part shape={<RefsShape />} /> : !range.comparable ? <p className="ds-small">{t('anchored.compareUnknown')}</p>
        : range.shas.length === 0 ? <p className="ds-small">{t('anchored.compareNone')}</p>
          : <CommitRefs shas={range.shas} index={index} href={href} />}
      {range.comparable && !range.complete && <p className="ds-small">{t('anchored.compareIncomplete')}</p>}
    </section>
  );
}

/** A command of the box below. Copied with its button or by hand from the text, it is counted the same way. */
function ForkCommand({ text, kind }: { text: string; kind: 'branch' | 'conversation' }) {
  const copied = () => track('fork_completed', { fork_kind: kind });
  return <div className="anchor-fork-command" onCopy={copied}><CopyCommand text={text} onCopy={(outcome) => { if (outcome === 'copied') copied(); }} /></div>;
}

/**
 * Starting new work from a commit. A browser cannot make a branch or write a session file on the reader's computer, so
 * this shows the two commands that do: a Git branch at the commit, and, for each session a segment of which ends
 * here, a new session of the tool that continues that conversation up to the commit. A session is named with the commit
 * its own report names, which for a copy on the remote is the commit it was copied from. The other actions of the commit
 * stand beside the button, and the box opens under all of them, so that none moves.
 */
function ForkBox({ sha, sessions, none, children }: { sha: string; sessions: { provider: string; id: string; at: string }[]; /** Nothing can be started here. */ none: boolean; children: ReactNode }) {
  const t = useT();
  const box = useId();
  const [open, setOpen] = useState(false);
  const seen = new Set<string>();
  const continued = sessions.filter(session => {
    const key = `${session.provider}:${session.id}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  if (none) return <>{children}</>;
  return (
    <>
      <button type="button" className="ds-btn ds-btn-1" aria-expanded={open} aria-controls={box}
        onClick={() => { if (!open) track('fork_started', { has_conversations: continued.length > 0 }); setOpen(!open); }}>{t('anchored.fork')}</button>
      {children}
      <div id={box} className="anchor-fork" data-fork={sha} hidden={!open}>
      <p className="ds-small">{t('anchored.forkLead')}</p>
      <p className="ds-small">{t('anchored.forkBranch')}</p>
      <ForkCommand text={`cxt fork --at ${sha} --branch <name>`} kind="branch" />
      {continued.length > 0 && <p className="ds-small">{t('anchored.forkConversation')}</p>}
      {continued.map(session => (
        <ForkCommand key={`${session.provider}:${session.id}`} text={`cxt fork ${session.provider} ${session.id} --at ${session.at}`} kind="conversation" />
      ))}
      </div>
    </>
  );
}

/** What the session's CLI wrote down when the commit was made: what was done, what is worth keeping, what is left. */
function SummaryBox({ summary }: { summary?: AnchoredSummary }) {
  const t = useT();
  if (!summary) return null;
  const { summary: text, key_facts: facts, open_tasks: tasks } = summary.body;
  const parts = summaryParts(text);
  return (
    <details className="anchor-fold anchor-summary" data-summary={`${summary.provider}:${summary.session_id}`}>
      <summary>{t('anchored.summary')}</summary>
      {parts.length > 0 && (
        <section className="ds-md">
          {parts.map((part, at) => 'text' in part ? <Markdown key={at} text={part.text} /> : <h4 key={at} className="ds-lbl">{t(`anchored.summary_${part.heading}`)}</h4>)}
        </section>
      )}
      {facts.length > 0 && (
        <section className="ds-md">
          <h4 className="ds-lbl">{t('anchored.summaryFacts')}</h4>
          <ul>{facts.map((fact, at) => <li key={at}>{fact}</li>)}</ul>
        </section>
      )}
      {tasks.length > 0 && (
        <section className="ds-md">
          <h4 className="ds-lbl">{t('anchored.summaryTasks')}</h4>
          <ul>{tasks.map((task, at) => <li key={at}>{task}</li>)}</ul>
        </section>
      )}
    </details>
  );
}
