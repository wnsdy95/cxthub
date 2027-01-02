// AnchoredSessionView — one session: who spawned it, the parts it is cut into,
// the sessions spawned inside each part, the agents it exchanged calls with,
// and the whole conversation with a divider where each part begins.
import { useContext, useEffect, useId, useMemo, useState } from 'react';
import { showsPage } from '../onDemand';
import { replacePath, type AnchoredSelection } from '../route';
import type { AnchoredProvider, Repo } from '../types';
import { ApiError } from '../api';
import { useAnchoredSession, useAnchoredSessionCalls, useRestShare, useSetAnchoredSessionArchived } from '../hooks';
import {
  anchoredKey, anchoredMainPlace, anchoredPartIndex, anchoredPartners, anchoredParts, anchoredShortId, anchoredShortSha,
  anchoredStart, type AnchoredIndex, type AnchoredPart, type AnchoredPartner,
} from '../anchoredSessions';
import { lastCommit, restNotice } from '../restNotice';
import { commandsCounted, partMark, saidBefore, SHARE_MARKS, stillClosed, type RestShareOffer } from '../restShare';
import { when } from '../timeFormat';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { WorkedIn } from './WorkedIn';
import { Member, partialTitle, Reading, restTitle, SessionAbout, sessionTitle, sharedText } from './AnchoredParts';
import { AnchoredEvents } from './AnchoredEvents';
import { Failure } from './Failure';
import { ProviderMark } from './ProviderMark';
import { ShareBadge } from './RestShare';
import { Part, SessionShape } from './RepositoryShapes';
import { Word } from './Skeleton';
import { DEFAULT_CONVERSATION_MODE, viewOf, type ConversationMode } from '../conversationView';
import { ConversationModes } from './ConversationModes';
import { copiedCommand } from '../telemetry/events';
import { computerText } from '../computerName';

type Href = (selection?: AnchoredSelection) => string;

export function AnchoredSessionView({ repo, provider, sessionId, segment, rest, event, view, index, href, manage = false, writes = false, onlyReader = false, offer }: {
  repo: Repo; provider: AnchoredProvider; sessionId: string; segment?: number; rest?: boolean; index: AnchoredIndex; href: Href;
  /** The event a link points to, as a search hit: the conversation is read and scrolled to it. */
  event?: number;
  /** How the conversation is shown, when the address says it. */
  view?: 'prompts' | 'all';
  /** True for a reader who manages the repository and so archives and restores any member's session. */
  manage?: boolean;
  /** True for a reader who may write notes in the repository. */
  writes?: boolean;
  /** True once nobody else is known to have access to the repository. */
  onlyReader?: boolean;
  /** Set where the reader may show teammates what is not pushed. */
  offer?: RestShareOffer;
}) {
  const t = useT();
  // An archived session is in no list of the index but the one of archived sessions.
  const listed = index.sessions.get(anchoredKey(provider, sessionId)) ?? index.archived.get(anchoredKey(provider, sessionId));
  const archive = useSetAnchoredSessionArchived();
  const [confirming, setConfirming] = useState(false);
  // The conversation opens with only what was said; the work behind an answer opens on demand. The address keeps another choice.
  const mode: ConversationMode = view ?? DEFAULT_CONVERSATION_MODE;
  // The session's first prompt, once the conversation is read from its beginning: what the session is about. Null while it is read.
  const [lead, setLead] = useState<string | null | undefined>(null);
  const [allParts, setAllParts] = useState(false);
  const heading = useId();
  const sessionQ = useAnchoredSession(repo.id, provider, sessionId, listed, onlyReader);
  const body = sessionQ.data?.body;
  const parts = useMemo(() => (body ? anchoredParts(body) : []), [body]);
  // The calls a session received sit in other sessions' reports; the server gathers both directions.
  // Until that answer arrives, the calls this session made are shown from its own report.
  const reports = useMemo(() => [...index.sessions.values()].reduce((sum, summary) => sum + summary.revision, index.sessions.size), [index.sessions]);
  // Whose session it is comes with the list: until then the calls are not asked for.
  const { sessions: unlisted } = useContext(Reading);
  const member = useContext(Member);
  // Another member's session is read as far as it is open; its agent calls stay with its uploader. One the list does not
  // name, or that came without a list, can be a teammate's too: only to a teammate a report says where its last turn begins.
  const shared = listed ? Boolean(listed.shared) : !unlisted && body?.shown?.last_turn_event !== undefined;
  const own = !shared && !unlisted;
  // Of the reader's own session: what others do not read of it, where there are others, and what teammates read already.
  const shown = listed && own && !onlyReader ? body?.shown : undefined;
  const notice = own && !onlyReader ? restNotice(index.held, anchoredKey(provider, sessionId), body?.uncommitted) : undefined;
  const noticed = !shown && Boolean(notice?.held || notice?.partial);
  const share = useRestShare(repo.id, noticed && offer === 'private');
  const callsQ = useAnchoredSessionCalls(repo.id, own ? provider : null, own ? sessionId : null, String(reports));
  const partners = useMemo(() => anchoredPartners(sessionId, callsQ.data ?? body?.agent_calls ?? []), [sessionId, callsQ.data, body]);
  const shows = Boolean(body);
  useEffect(() => (shows ? showsPage() : undefined), [shows]);
  if (sessionQ.isLoading) return <Part shape={<SessionShape provider={provider} id={sessionId} />} />;
  if (sessionQ.error || !body) {
    // A session the server does not have cannot come back by reading it again; a failed read can.
    const missing = !sessionQ.error || (sessionQ.error instanceof ApiError && sessionQ.error.status === 404);
    return missing ? (
      <p role="alert" className="ds-err anchor-session-missing" title={sessionQ.error?.message}>
        {t('anchored.sessionMissing')} <AppLink href={href({ kind: 'all' })}>{t('anchored.allSessions')}</AppLink>
      </p>
    ) : (
      <p role="alert" className="ds-err" title={sessionQ.error?.message}>
        {t('anchored.sessionReadFailed')} <button type="button" className="ds-btn ds-btn-s" onClick={() => void sessionQ.refetch()}>{t('context.retryRead')}</button>
      </p>
    );
  }
  const key = anchoredKey(provider, sessionId);
  const summary = listed;
  // The page is headed by the name the lists give the session; its first prompt, when read, says what it began with. Its
  // own report has its title before the lists are read.
  const title = sessionTitle(index, summary, t) ?? body.title?.text;
  const name = title ?? lead ?? undefined;
  // All parts are of this one session: where it was worked is said once, and again only for a part worked elsewhere.
  const place = anchoredMainPlace(parts);
  const archivedAt = sessionQ.data?.archived_at ?? listed?.archived_at;
  // Its uploader archives and restores a session, and so does whoever manages the repository.
  const mayArchive = Boolean(listed) && (!shared || manage);
  const setArchived = (archived: boolean) => archive.mutate({ repoId: repo.id, provider, sessionId, archived }, { onSuccess: () => setConfirming(false) });
  const children = index.children.get(key) ?? [];
  // The parent at the part it spawned this session in, when the reader may open it.
  const parentHref = body.parent && index.sessions.has(anchoredKey(provider, body.parent)) ? href({ kind: 'session', provider, id: body.parent,
    ...(summary?.spawned_in?.segment_no ? { segment: summary.spawned_in.segment_no } : summary?.spawned_in?.uncommitted ? { rest: true as const } : {}) }) : undefined;
  const first = anchoredPartIndex(parts, segment, rest);
  // There is a conversation to show from the first part on.
  const readable = Boolean(body.content) && anchoredStart(parts, first) !== undefined;
  const leadUnread = lead === null && readable && first === 0;
  const session = (part?: AnchoredPart): Extract<AnchoredSelection, { kind: 'session' }> => ({
    kind: 'session', provider, id: sessionId,
    ...(part?.kind === 'segment' ? { segment: part.no } : part?.kind === 'uncommitted' ? { rest: true as const } : {}),
    ...(view ? { view } : {}),
  });
  const setMode = (next: ConversationMode) => {
    replacePath(href({ kind: 'session', provider, id: sessionId, ...(segment ? { segment } : rest ? { rest: true as const } : {}),
      ...(event !== undefined ? { event } : {}), ...viewOf(next) }));
  };
  // A session that made no commit has only the part a commit would have closed.
  const restLabel = restTitle(index, summary, body.segments.length > 0, t);
  const restPart = parts.find(part => part.kind === 'uncommitted');
  // Who reads a part that not everybody does.
  const markOf = (part: AnchoredPart) => partMark(part, shown, summary);
  const onlyYou = (part: AnchoredPart) => (Boolean(notice?.onlyYou) && part === restPart && !markOf(part)) || stillClosed(part, shown, summary);
  const says = (part: AnchoredPart) => { const mark = markOf(part); return mark ? t(SHARE_MARKS[mark]) : onlyYou(part) ? t('anchored.heldOnlyYou') : undefined; };
  const noteAt = writes && notice ? lastCommit(body.segments, summary) : undefined;
  // A long list of segments shows the open one and those next to it until all are asked for.
  const shownParts = allParts || parts.length <= 5 ? parts.map((part, position) => ({ part, position }))
    : parts.map((part, position) => ({ part, position })).filter(({ position }) => Math.abs(position - first) <= 1);
  return (
    <article className="anchor-session">
      <header className="anchor-session-head">
        <p className="anchor-crumb ds-small">
          <AppLink href={href({ kind: 'all' })}>{t('anchored.allSessions')}</AppLink> /{' '}
          <ProviderMark provider={provider} />{' '}
          <code title={sessionId}>{name ? anchoredShortId(sessionId) : sessionId}</code>
        </p>
        {name ? <h2 className="ds-h1">{name}</h2> : (leadUnread || unlisted) && <h2 className="ds-h1"><span className="ds-vh">{anchoredShortId(sessionId)}</span><Word>Make retries safe to repeat</Word></h2>}
        <SessionAbout index={index} summary={summary} />
        {lead && lead !== name && <p className="anchor-card-meta anchor-session-lead">{t('anchored.firstPrompt', { text: lead })}</p>}
        {leadUnread && title && <p className="anchor-card-meta anchor-session-lead"><Word>{t('anchored.firstPrompt', { text: 'Make retries safe to repeat' })}</Word></p>}
        {shared && (
          <p className="anchor-card-meta anchor-shared">
            {sharedText(listed?.uploader_name, body.shown, t)}
          </p>
        )}
        {shown && (
          <p className="anchor-card-meta anchor-shown">
            {t('anchored.teamReadsSession', { time: when(shown.since) })}
            {offer && <> <AppLink href={href({ kind: 'held' })}>{t('anchored.shareChange')}</AppLink></>}
          </p>
        )}
        {noticed && (
          <p className="anchor-card-meta anchor-rest-notice">
            <AppLink href={href(session(restPart))}>{restLabel}</AppLink>: {notice!.partial ? partialTitle(notice!.partial, t) : t('anchored.restHeld')}
            {notice!.partial && (noteAt || share) && '.'}
            {saidBefore(share, restPart?.range.ended_at) && <> <AppLink href={href({ kind: 'held' })}>{t('anchored.saidBefore')}</AppLink></>}
            {noteAt && <> <AppLink href={href({ kind: 'commit', sha: noteAt })}>{t('anchored.restNote')}</AppLink></>}
            {share && !share.on && <> <AppLink href={href({ kind: 'held' })}>{t('anchored.shareLink')}</AppLink></>}
          </p>
        )}
        <p className="anchor-card-meta">
          {body.machine && !unlisted && <><em>{computerText(body.machine, listed?.uploader_display_name || listed?.uploader_name, t('anchored.aMember'), t)}</em> · </>}
          {body.started_at && <time dateTime={body.started_at}>{when(body.started_at)}</time>}
          {body.ended_at && <> – <time dateTime={body.ended_at}>{when(body.ended_at)}</time></>}
          {(body.started_at || body.ended_at) && ' · '}
          <span title={t('anchored.sessionCountsHint', { records: body.records })}>
            {commandsCounted({ shared, shown: body.shown }) && <>{t('anchored.commandCount', { count: body.commands })} · </>}{t('anchored.segmentCount', { count: body.segments.length })}
          </span>
        </p>
        {body.parent && (
          <p className="anchor-card-meta anchor-spawned-by">
            {t('anchored.spawnedBy')}{' '}
            {parentHref ? (
              <AppLink href={parentHref}>
                <code>{anchoredShortId(body.parent)}</code>
              </AppLink>
            ) : (
              <code title={unlisted ? undefined : t('anchored.parentNotReported')}>{anchoredShortId(body.parent)}</code>
            )}
            {/* Where in the parent it started; how that was found is said on demand. */}
            {summary?.spawned_in && (
              <>{' '}<span title={t(`anchored.spawn_${summary.spawned_in.rule}`)}>
                {summary.spawned_in.segment_no ? t('anchored.spawnedInSegment', { no: summary.spawned_in.segment_no }) : t('anchored.spawnedAfterLastCommit')}
              </span></>
            )}
          </p>
        )}
        {body.copied_records > 0 && <p className="anchor-card-meta">{t('anchored.copiedRecords', { count: body.copied_records })}</p>}
        {archivedAt && (
          <p className="anchor-card-meta anchor-archived-note">
            <span className="ds-b ds-b-dash">{t('anchored.archivedBadge')}</span>{' '}
            {t('anchored.archivedNote')} <time dateTime={archivedAt}>{when(archivedAt)}</time>
          </p>
        )}
        {/* Most sessions a member opens can be archived; whose this one is comes with the list. */}
        {unlisted && member && <p className="anchor-archive-ask"><span className="ds-sk ds-sk-box ds-btn" aria-hidden="true">{t('anchored.archiveSession')}</span></p>}
        {mayArchive && (confirming ? (
          <p className="anchor-archive-confirm" role="group" aria-label={t(archivedAt ? 'anchored.restoreSession' : 'anchored.archiveSession')}>
            {t(archivedAt ? 'anchored.restoreWarning' : 'anchored.archiveWarning')}{' '}
            {!archivedAt && <span className="anchor-archive-remove">{t('anchored.archiveNotRemove')} <CopyCommand text={`cxt remove ${provider} ${sessionId} --yes`}  onCopy={copiedCommand('segments_remove')} /></span>}{' '}
            <button type="button" className="ds-btn ds-btn-1" disabled={archive.isPending} onClick={() => setArchived(!archivedAt)}>
              {archive.isPending ? t('anchored.archiveSaving') : t(archivedAt ? 'anchored.restoreSession' : 'anchored.archiveSession')}
            </button>{' '}
            <button type="button" className="ds-btn" disabled={archive.isPending} onClick={() => setConfirming(false)}>{t('common.cancel')}</button>
          </p>
        ) : (
          <p className="anchor-archive-ask">
            <button type="button" className="ds-btn" onClick={() => { archive.reset(); setConfirming(true); }}>
              {t(archivedAt ? 'anchored.restoreSession' : 'anchored.archiveSession')}
            </button>
          </p>
        ))}
        {archive.error && <Failure message={t('anchored.archiveFailed')} error={archive.error} />}
      </header>

      <section className="anchor-parts" aria-label={t('anchored.parts')}>
        <h3 className="ds-lbl">{t('anchored.parts')}</h3>
        <p className="anchor-lead">{t('anchored.partsLead')}</p>
        {place.origin && place.origin.kind !== 'unknown' && <p className="anchor-card-meta anchor-parts-place">{t('anchored.workedWhere')}: <WorkedIn origin={place.origin} title={title} /></p>}
        <ol>
          {shownParts.map(({ part, position }) => {
            const spawned = children.filter(child => (part.kind === 'segment' ? child.spawned_in?.segment_no === part.no : child.spawned_in?.uncommitted));
            return (
              <li key={part.kind + part.no} className={position === first ? 'on' : part.hidden ? 'hidden' : undefined}>
                {part.hidden ? (
                  <>
                    <span>{t('anchored.segmentNo', { no: part.no })}</span>
                    <span className="ds-b ds-b-info">{t('anchored.notOpen')}</span>
                  </>
                ) : (
                  <>
                    <AppLink href={href(session(part))}>{part.kind === 'segment' ? t('anchored.segmentNo', { no: part.no }) : restLabel}</AppLink>
                    {!part.partial && <span className="anchor-card-meta">{part.beforeHidden ? t('anchored.beforeHidden') : t('anchored.commandCount', { count: part.range.commands })}</span>}
                    <ShareBadge mark={markOf(part)} />
                    {onlyYou(part) && <span className="ds-b">{t('anchored.heldOnlyYou')}</span>}
                    {part.partial && <span className="ds-b ds-b-info">{t('anchored.partlyOpen')}</span>}
                    {place.elsewhere(part) && <span className="anchor-card-meta"><WorkedIn origin={part.origin ?? { kind: 'unknown' }} title={title} /></span>}
                  </>
                )}
                {part.commits.map(commit => (
                  <AppLink key={commit.sha} className="anchor-part-commit" href={href({ kind: 'commit', sha: commit.sha })}>
                    <code>{anchoredShortSha(commit.sha)}</code> {commit.subject}
                  </AppLink>
                ))}
                {part.places.map(place => (
                  <span key={place.worktree + '\n' + (place.branch ?? '')} className="anchor-part-place">
                    <AppLink href={href({ kind: 'worktree', name: place.worktree, ...(body.machine ? { machine: body.machine } : {}) })}>{place.worktree}</AppLink>
                    {place.branch && <AppLink className="ds-tag" href={href({ kind: 'branch', name: place.branch })}>{place.branch}</AppLink>}
                    {place.removed && <span className="ds-b ds-b-dash">{t('anchored.removedWorktree')}</span>}
                  </span>
                ))}
                {part.unplaced && <span className="ds-b ds-b-info">{t('anchored.unplaced')}</span>}
                {spawned.length > 0 && (
                  <details className="anchor-part-spawned">
                    <summary>{t('anchored.spawnedCount', { count: spawned.length })}</summary>
                    {t('anchored.spawnedHere')}{' '}
                    {spawned.map(child => (
                      <AppLink key={child.session_id} href={href({ kind: 'session', provider: child.provider, id: child.session_id })} title={child.session_id}>
                        <code>{anchoredShortId(child.session_id)}</code>
                      </AppLink>
                    ))}
                  </details>
                )}
              </li>
            );
          })}
        </ol>
        {shownParts.length < parts.length && (
          <button type="button" className="ds-btn anchor-parts-more" onClick={() => setAllParts(true)}>{t('anchored.showAllParts', { count: parts.length })}</button>
        )}
        {children.some(child => !child.spawned_in) && (
          <p className="anchor-card-meta">
            {t('anchored.spawnedUnplaced')}{' '}
            {children.filter(child => !child.spawned_in).map(child => (
              <AppLink key={child.session_id} href={href({ kind: 'session', provider: child.provider, id: child.session_id })} title={child.session_id}>
                <code>{anchoredShortId(child.session_id)}</code>
              </AppLink>
            ))}
          </p>
        )}
      </section>

      {partners.length > 0 && <AgentCalls partners={partners} provider={provider} index={index} href={href} />}

      <section className="anchor-conversation" aria-labelledby={heading}>
        <header className="anchor-conversation-head">
          <h3 id={heading} className="ds-h3">{t('anchored.conversation')}</h3>
          {readable && <ConversationModes mode={mode} setMode={setMode} />}
        </header>
        {first > 0 && <p className="anchor-card-meta anchor-from-start"><AppLink href={href(session())}>{t('anchored.fromStart')}</AppLink></p>}
        {readable && body.content ? (
          <AnchoredEvents key={first} repoId={repo.id} provider={provider} sessionId={sessionId} revision={sessionQ.data?.revision ?? 0}
            total={body.content.events} parts={parts} first={first} mode={mode} target={event} onLead={setLead} restLabel={restLabel}
            shown={body.shown} teamFrom={shown?.first_event} says={says}
            exchanges={{ sub: body.sub, parent: body.parent, parentHref, children, index, href }} />
        ) : (
          <p className="ds-soft anchor-empty">{t('anchored.noContent')}</p>
        )}
      </section>
    </article>
  );
}

/** Recorded calls between agents: first the other party, then the calls exchanged with it. */
function AgentCalls({ partners, provider, index, href }: { partners: AnchoredPartner[]; provider: AnchoredProvider; index: AnchoredIndex; href: Href }) {
  const t = useT();
  const [selected, setSelected] = useState('');
  const { sessions: unlisted } = useContext(Reading);
  const partner = partners.find(entry => entry.id === selected);
  return (
    <section className="anchor-calls" aria-label={t('anchored.agentCalls')}>
      <h3 className="ds-lbl">{t('anchored.agentCalls')}</h3>
      <ul className="anchor-partners">
        {partners.map(entry => (
          <li key={entry.id}>
            <button type="button" className={`ds-btn ds-btn-s${entry.id === selected ? ' ds-btn-1' : ''}`} aria-pressed={entry.id === selected} onClick={() => setSelected(entry.id === selected ? '' : entry.id)} title={entry.id}>
              {anchoredShortId(entry.id)} · {t('anchored.callCounts', { sent: entry.sent, received: entry.received })}
            </button>
          </li>
        ))}
      </ul>
      {partner && (
        <>
          <p className="anchor-card-meta">
            {index.sessions.has(anchoredKey(provider, partner.id))
              ? <AppLink href={href({ kind: 'session', provider, id: partner.id })}>{t('anchored.openPartner')} <code>{anchoredShortId(partner.id)}</code></AppLink>
              : !unlisted && t('anchored.partnerNotReported')}
          </p>
          <ol className="anchor-call-list">
            {partner.calls.map((call, position) => (
              <li key={position}>
                <span className="ds-b">{call.from === partner.id ? t('anchored.callReceived') : t('anchored.callSent')}</span>
                <code>{call.tool}</code>
                {call.status && <em>{call.status}</em>}
                {call.at && <time dateTime={call.at}>{when(call.at, true)}</time>}
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  );
}
