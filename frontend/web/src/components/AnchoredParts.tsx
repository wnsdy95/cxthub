// What the views of the sessions tab are made of: a session in a list, commits with what explains them, a note, and why
// a commit has no session.
import { leave } from '../leaving';
import { useLeaveGuard } from './Form';
import { useAsk } from './Sheet';
import { createContext, useContext, useRef, useState, type ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import type { AnchoredNote, AnchoredNoteTarget, AnchoredSessionSummary, AnchoredShown, PushCollector, RemotePull, Repo } from '../types';
import { useDeleteAnchoredNote, useMe, useSaveAnchoredNote } from '../hooks';
import { ANCHORED_PROVIDERS, anchoredByTool, anchoredCommitMakers, anchoredKey, anchoredNotesFor, anchoredParent, anchoredSessionName, anchoredShortId, anchoredShortSha, anchoredSpawnedWithin, promptLead, type AnchoredCommitRow, type AnchoredHeldEntry, type AnchoredIndex } from '../anchoredSessions';
import { computerText } from '../computerName';
import { commandsCounted, listedMark, type ShareMark } from '../restShare';
import { mayRename, namedCollectors, originNoteState, type CommitOrigin } from '../pushOrigins';
import { when } from '../timeFormat';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { ProviderMark } from './ProviderMark';
import { ShareBadge } from './RestShare';
import { CollectorName, CollectorNaming, useCollectorText } from './CollectorWaiting';
import { Failure } from './Failure';
import { Word } from './Skeleton';

export type AnchoredHref = (selection?: AnchoredSelection) => string;
/** Whether the reader is a member: one who has sessions and worktrees of their own and may write notes. */
export const Member = createContext(true);
/** Whether the sessions were read. Until then no commit, branch or worktree is said to have none. */
export const SessionsKnown = createContext(true);
/** What is being read for the first time. Until it is there, nothing is said to be missing that it could still bring. */
export interface AnchoredReading {
  sessions: boolean;
  /** The sessions, before any answer: after one that failed, reading them again takes no author away. */
  authors?: boolean;
  remote: boolean;
  lifetimes: boolean;
  worktrees: boolean;
  origins: boolean;
}
export const Reading = createContext<AnchoredReading>({ sessions: false, remote: false, lifetimes: false, worktrees: false, origins: false });

/** A session's name in a list: its title in its tool, else what it is about, as its report says, when it says anything. */
export function sessionTitle(index: AnchoredIndex, summary: AnchoredSessionSummary | undefined, t: ReturnType<typeof useT>): string | undefined {
  return anchoredSessionName(index, summary, {
    within: (no, subject) => t('anchored.withinSegment', { no, subject }), notCommitted: place => t('anchored.notCommittedYet', { place }),
  });
}

/** Whose session of another member it is, and how far it can be read. The name can be missing, as of a session no list names yet. */
export function sharedText(name: string | undefined, shown: AnchoredShown | undefined, t: ReturnType<typeof useT>): string {
  if (!shown) return t('anchored.sharedBy', { name: name || t('anchored.aMember') });
  const time = when(shown.since);
  return name ? t('anchored.sharedByShown', { name, time }) : t('anchored.sharedByShownUnnamed', { time });
}

/** What a session with a title would be called without it, on a line of its own: its newest commit's subject, or where it worked. */
export function SessionAbout({ index, summary }: { index: AnchoredIndex; summary: AnchoredSessionSummary | undefined }) {
  const t = useT();
  if (!summary?.title) return null;
  const about = sessionTitle(index, { ...summary, title: undefined }, t);
  if (!about || about === summary.title.text) return null;
  const committed = summary.commits.some(commit => commit.subject?.trim());
  return <p className="anchor-card-meta anchor-session-about">{committed ? t('anchored.newestCommit', { subject: about }) : about}</p>;
}

/** Who made a commit: the session that did, when it is known, or how many of them did. */
interface CommitMaker { name: string; session?: AnchoredSessionSummary; titled?: boolean }
/**
 * What stands in place of the author of a commit a coding tool made under its own name: the session that made it, by its
 * name, or how many there are. A session without a title is often named after its newest commit; at that commit its short
 * identifier says which one it is, since the commit's own title says those words already. Undefined where the author is a
 * person or no session is known: then the author stays.
 */
export function commitMaker(index: AnchoredIndex, commit: AnchoredCommitRow, t: ReturnType<typeof useT>): CommitMaker | undefined {
  const [only, ...others] = anchoredCommitMakers(commit);
  if (others.length > 0) return { name: t('anchored.throughCount', { count: others.length + 1 }) };
  const session = only ? index.sessions.get(only) : undefined;
  if (!session) return undefined;
  const name = sessionTitle(index, session, t);
  // GitHub puts the pull request's number after the title of a squash.
  const says = !name || name === commit.subject.replace(/ \(#\d+\)$/, '');
  return says ? { name: `${t('anchored.sessionLabel')} ${anchoredShortId(session.session_id)}`, session } : { name, session, titled: true };
}

/** A commit's author, or the session in place of the tool's name: a link to it where `href` is given. While the sessions are being read, the tool's name is not shown only to be replaced. */
export function CommitAuthor({ commit, maker, href }: { commit: AnchoredCommitRow; maker?: CommitMaker; href?: AnchoredHref }) {
  const t = useT();
  const { authors: reading } = useContext(Reading);
  if (!maker) return reading && anchoredByTool(commit) ? <Word>{commit.author}</Word> : commit.author;
  const { name, session, titled } = maker;
  // A session's name can be another commit's title: a screen reader hears that it is a session.
  const said = <>{titled && <span className="ds-vh">{t('anchored.sessionLabel')} </span>}{name}</>;
  return href && session ? <AppLink href={href({ kind: 'session', provider: session.provider, id: session.session_id })}>{said}</AppLink> : <span title={name}>{said}</span>;
}

/** What the part after a session's last commit is called; a session that made none has only that part. */
export function restTitle(index: AnchoredIndex, summary: AnchoredSessionSummary | undefined, committed: boolean, t: ReturnType<typeof useT>): string {
  if (committed) return t('anchored.afterLastCommit');
  return summary && anchoredSpawnedWithin(summary, anchoredParent(index, summary)) ? t('anchored.wholeSubSession') : t('anchored.noCommitYet');
}

/** How far a part after the last commit is open when only its beginning is. */
export function partialTitle(partial: NonNullable<AnchoredHeldEntry['partial']>, t: ReturnType<typeof useT>): string {
  if (partial.unstored) return partial.turns ? t('anchored.heldPartialUnstored', { count: partial.turns }) : t('anchored.heldPartialUnstoredRest');
  return partial.turns ? t('anchored.heldPartial', { count: partial.turns }) : t('anchored.heldPartialSome');
}

/** A link to a session by its name, with its short identifier beside it, as two can share a name; the identifier alone when nothing names it. */
export function SessionName({ index, summary, href }: { index: AnchoredIndex; summary: AnchoredSessionSummary; href: string }) {
  const t = useT();
  const title = sessionTitle(index, summary, t);
  const id = anchoredShortId(summary.session_id);
  return title ? (
    <>
      <AppLink className="anchor-session-link" href={href} title={title}>{title}</AppLink>{' '}
      <code className="anchor-session-id" title={summary.session_id}>{id}</code>
    </>
  ) : (
    <AppLink href={href} title={summary.session_id}><code>{id}</code></AppLink>
  );
}

/** One session in a list: who it is, how large, and where to open it. */
export function SessionCard({ summary, selection, index, href, mark, children }: {
  summary: AnchoredSessionSummary; selection: AnchoredSelection; index: AnchoredIndex; href: AnchoredHref; children?: ReactNode;
  /** Whether teammates read the reader's own session before it is pushed, in a list that says so. */ mark?: ShareMark;
}) {
  const t = useT();
  const spawned = index.children.get(anchoredKey(summary.provider, summary.session_id))?.length ?? 0;
  return (
    <>
      <div className="anchor-card-head">
        <ProviderMark provider={summary.provider} />
        <SessionName index={index} summary={summary} href={href(selection)} />
        {summary.shared && <span className="ds-b">{summary.uploader_name || t('anchored.aMember')}</span>}
        {summary.sub && <span className="ds-b">{t('anchored.subSession')}</span>}
        <ShareBadge mark={mark} />
        {/* A teammate's session says what of it is not pushed. */}
        {summary.shared && summary.commits.some(commit => commit.members_only) && <ShareBadge mark="notPushed" />}
        {summary.shared && <ShareBadge mark={listedMark(summary)} />}
        {summary.uncommitted?.unplaced && <span className="ds-b ds-b-info">{t('anchored.unplaced')}</span>}
        {!summary.content && <span className="ds-b ds-b-dash">{t('anchored.noContentBadge')}</span>}
        {summary.machine && <em>{computerText(summary.machine, summary.uploader_display_name || summary.uploader_name, t('anchored.aMember'), t)}</em>}
        {summary.started_at && <time dateTime={summary.started_at}>{when(summary.started_at, true)}</time>}
      </div>
      <SessionAbout index={index} summary={summary} />
      {/* What a record and a command are is said on hover, as on the session's own page. */}
      <p className="anchor-card-meta" title={t('anchored.sessionCountsHint', { records: summary.records })}>
        {[t('anchored.recordCount', { count: summary.records }), commandsCounted(summary) && t('anchored.commandCount', { count: summary.commands }), t('anchored.segmentCount', { count: summary.segments })].filter(Boolean).join(' · ')}
        {spawned > 0 && <> · {t('anchored.spawnedCount', { count: spawned })}</>}
      </p>
      {children}
    </>
  );
}

/** How many sub-sessions a list shows before the rest are asked for. */
const SUB_SESSIONS_SHOWN = 10;

export function SessionLinks({ sessions, index, href, markOf }: { sessions: AnchoredSessionSummary[]; index: AnchoredIndex; href: AnchoredHref; markOf?: (summary: AnchoredSessionSummary) => ShareMark | undefined }) {
  const t = useT();
  const [all, setAll] = useState(false);
  // A long list shows first the sub-sessions that made commits, then the largest.
  const ordered = sessions.length <= SUB_SESSIONS_SHOWN ? sessions
    : [...sessions].sort((a, b) => b.commits.length - a.commits.length || b.records - a.records);
  const shown = all ? ordered : ordered.slice(0, SUB_SESSIONS_SHOWN);
  return (
    <ul className="anchor-sub">
      {shown.length < ordered.length && (
        <li className="anchor-sub-more">
          {t('anchored.subSessionsShown', { shown: shown.length, count: ordered.length })}{' '}
          <button type="button" className="ds-btn ds-btn-s" onClick={() => setAll(true)}>{t('anchored.showAllCount', { count: ordered.length })}</button>
        </li>
      )}
      {shown.map(child => (
        <li key={anchoredKey(child.provider, child.session_id)}>
          <SessionCard summary={child} index={index} href={href} mark={markOf?.(child)} selection={{ kind: 'session', provider: child.provider, id: child.session_id }} />
        </li>
      ))}
    </ul>
  );
}

/**
 * The notes written about one target, and the form to write one. A member writes it where no session explains the
 * target, and at a commit also beside its sessions (`beside`): what is said after a session's last commit is not in them.
 */
export function useNotes({ repo, notes, target, canAdd: offered, beside = false }: { repo: Repo; notes: AnchoredNote[]; target: AnchoredNoteTarget; canAdd: boolean; beside?: boolean }) {
  const t = useT();
  const me = useMe().data;
  const known = useContext(SessionsKnown);
  const canAdd = useContext(Member) && known && offered;
  const save = useSaveAnchoredNote();
  const remove = useDeleteAnchoredNote();
  const [editing, setEditing] = useState<string | null>(null);
  const [text, setText] = useState('');
  const own = anchoredNotesFor(notes, target);
  const [ask, sheet] = useAsk();
  const opener = useRef<HTMLButtonElement>(null);
  const close = () => { setEditing(null); requestAnimationFrame(() => opener.current?.focus()); };
  // Only what is on the screen can ask. A note being written stays there when a session explains the target meanwhile.
  const edited = own.find(note => note.id === editing);
  const leaving = useLeaveGuard(editing === 'new' ? text !== '' : edited !== undefined && text !== edited.body);
  // Opening one drops what is typed in another, so that asks like leaving the page.
  const open = (id: string, body: string) => leave(() => { save.reset(); remove.reset(); setEditing(id); setText(body); });
  const form = (noteId?: string) => (
    <form className="anchor-note-form" onSubmit={event => {
      event.preventDefault();
      save.mutate({ repoId: repo.id, noteId, target, body: text }, { onSuccess: noteId ? () => setEditing(null) : close });
    }}>
      <label className="anchor-note-label">
        {t('anchored.noteText')}
        <textarea className="ds-input" value={text} onChange={event => setText(event.target.value)} rows={4} maxLength={16000} required autoFocus />
      </label>
      {beside && !noteId && <p className="anchor-card-meta">{t('anchored.noteBeside')}</p>}
      <p className="anchor-card-meta">{t('anchored.noteMasked')}</p>
      <div className="anchor-note-actions">
        <button type="submit" className="ds-btn ds-btn-1" disabled={save.isPending || !text.trim()}>{save.isPending ? t('common.saving') : t('common.save')}</button>
        <button type="button" className="ds-btn" disabled={save.isPending} onClick={noteId ? () => setEditing(null) : close}>{t('common.cancel')}</button>
      </div>
      {save.error && <Failure message={t('anchored.noteSaveFailed')} error={save.error} />}
    </form>
  );
  const write = canAdd && editing !== 'new' && <button ref={opener} type="button" className={beside ? 'ds-btn' : 'ds-btn ds-btn-s'} onClick={() => open('new', '')}>{t('anchored.writeNote')}</button>;
  const shown = own.length > 0 || editing === 'new' || (write && !beside);
  const section = shown ? (
    <section className="anchor-notes" aria-label={t('anchored.notes')}>
      {own.map(note => { const lead = promptLead(note.body); return (
        <article key={note.id} className="anchor-note" data-note={note.id}>
          <header className="anchor-card-head">
            <span className="ds-b">{t('anchored.manualNote')}</span>
            <em>{note.author === me?.id ? t('anchored.you') : note.author_name || t('anchored.aMember')}</em>
            <time dateTime={note.updated_at}>{when(note.updated_at)}</time>
          </header>
          {editing === note.id ? form(note.id) : (
            <>
              <p className="anchor-note-body">{note.body}</p>
              {/* Only its author changes or removes a note. */}
              {note.author === me?.id && (
                <div className="anchor-note-actions">
                  <button className="ds-btn ds-btn-s" onClick={() => open(note.id, note.body)}>{t('common.edit')}</button>
                  <button className="ds-btn ds-btn-s" disabled={remove.isPending} onClick={() => ask({ text: t('anchored.noteDeleteConfirm'), about: lead && `“${lead}”`, action: t('common.delete'), keep: t('anchored.noteKeep'), run: () => remove.mutate({ repoId: repo.id, noteId: note.id }) })}>{t('common.delete')}</button>
                </div>
              )}
            </>
          )}
        </article>
      ); })}
      {remove.error && <Failure message={t('anchored.noteDeleteFailed')} error={remove.error} />}
      {write && !beside && <p className="anchor-note-hint">{t('anchored.noteHint')} {write}</p>}
      {editing === 'new' && form()}
      {sheet}{leaving}
    </section>
  ) : null;
  return { section, write: beside ? write : null };
}

/** The notes of a branch or a worktree, and the form to write one where no session explains it. */
export function Notes(props: { repo: Repo; notes: AnchoredNote[]; target: AnchoredNoteTarget; canAdd: boolean }) {
  return useNotes(props).section;
}

/** Commits in a detail pane: each with the segments that end at it, or that it has none. */
export function CommitRefs({ shas, index, href }: { shas: string[]; index: AnchoredIndex; href: AnchoredHref }) {
  const t = useT();
  const known = useContext(SessionsKnown);
  return (
    <ul className="anchor-refs">
      {shas.map(sha => {
        const commit = index.commitBySha.get(sha);
        return (
          <li key={sha}>
            <AppLink href={href({ kind: 'commit', sha })}><code>{anchoredShortSha(sha)}</code></AppLink>{' '}
            <span>{commit?.subject}</span>{' '}
            {commit?.links.length
              ? commit.links.map(link => (
                <AppLink key={`${link.provider}:${link.session_id}#${link.segment_no}`} className="ds-b"
                  title={[sessionTitle(index, index.sessions.get(anchoredKey(link.provider, link.session_id)), t), link.session_id].filter(Boolean).join(' · ')}
                  href={href({ kind: 'session', provider: link.provider, id: link.session_id, segment: link.segment_no })}>
                  {ANCHORED_PROVIDERS[link.provider]?.name ?? link.provider} {anchoredShortId(link.session_id)} · {t('anchored.segmentNo', { no: link.segment_no })}
                </AppLink>
              ))
              : known && <span className="anchor-none">{t('anchored.noContext')}</span>}
            {commit?.links.some(link => link.membersOnly) && <>{' '}<ShareBadge mark="notPushed" /></>}
          </li>
        );
      })}
    </ul>
  );
}

export function PullLink({ pull, href }: { pull: RemotePull; href: AnchoredHref }) {
  return <AppLink className="ds-b" href={href({ kind: 'pull', number: pull.number })} title={pull.title}>#{pull.number}</AppLink>;
}

/**
 * Why a commit has no session: where it was pushed from, in a sentence. The reader's own computers it names can be
 * renamed. Of many computers the sentence names two, and a fold lists them all.
 */
export function OriginNote({ origin }: { origin: CommitOrigin }) {
  const t = useT();
  const text = useCollectorText();
  const state = originNoteState(origin);
  const { all, said } = namedCollectors(origin);
  const who = (collector: PushCollector | undefined) => [collector?.by, text(collector)].filter(Boolean).join(' · ');
  const { write } = useContext(CollectorNaming);
  const names = [...new Set(said.map(who))], more = all.length - names.length;
  // A visitor is not told whose computers they are: there is nothing to list.
  const listed = more > 0 && all.some(collector => collector.id);
  const own = listed ? [] : all.filter(collector => mayRename(collector, write));
  return (
    <div className="anchor-origin-note">
      <p className="anchor-card-meta" data-origin-note={state}>
        {t(`anchored.originDetail_${state}`, {
          who: [names.join(', ') || who(undefined), more > 0 && t('anchored.originMore', { count: more })].filter(Boolean).join(' '),
          until: when(origin.push.wait_until, true),
        })}
        {origin.push.claimed_at && <> {t('anchored.originTimes')} <time dateTime={origin.push.at}>{when(origin.push.at, true)}</time> → <time dateTime={origin.push.claimed_at}>{when(origin.push.claimed_at, true)}</time></>}
        {state === 'cxt_error' && origin.collector?.run_error ? <> {origin.collector.run_error}</> : null}
      </p>
      {own.length > 0 && (
        <ul className="anchor-origin-own">
          {own.map(collector => <li key={collector.id}><CollectorName collector={collector} /></li>)}
        </ul>
      )}
      {listed && (
        <details className="anchor-fold" data-origin-computers={all.length}>
          <summary>{t('anchored.originAll', { count: all.length })}</summary>
          <ul>
            {all.map((collector, number) => (
              <li key={collector.id ?? number}>
                <CollectorName collector={collector} />{' '}
                <span className="anchor-card-meta">
                  {collector.by && <>{t('anchored.collectorBy', { by: collector.by })} · </>}
                  {t('anchored.collectorHeard')} <time dateTime={collector.heard_at}>{when(collector.heard_at, true)}</time>
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}
