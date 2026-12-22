import type { AnchoredOrigin } from '../types';
import { useT } from '../i18n';

/**
 * Where a part of a session was worked, in one short line: the kind of place, and the computer's name when its user
 * chose to send it. A cloud session is a computer that goes by its session's name: `title` is that session's name in the
 * lists, when the reader has one, and it leads to the cloud session when the report gives the address (the page opens
 * only for the session's owner). Inside another link, `link` is false, since a link cannot hold a link.
 */
export function WorkedIn({ origin, title, link = true }: { origin?: AnchoredOrigin; title?: string; link?: boolean }) {
  const t = useT();
  if (!origin) return null;
  const named = origin.kind === 'cloud' ? title : undefined;
  const place = named ?? t(`anchored.workedIn_${origin.kind}`);
  return (
    <span className="anchor-origin" data-origin={origin.kind} title={named}>
      {link && origin.session
        ? <a className="anchor-external" href={origin.session} target="_blank" rel="noopener noreferrer" title={t('anchored.workedInLinkHint')}>{place}</a>
        : place}
      {origin.computer && <> · <em>{origin.computer}</em></>}
    </span>
  );
}

/** The cloud session that made a commit, as its Claude-Session trailer names it. */
export function MadeBySession({ session }: { session?: string }) {
  const t = useT();
  if (!session) return null;
  return (
    <span className="anchor-origin">
      {t('anchored.madeBySession')}{' '}
      <a className="anchor-external" href={session} target="_blank" rel="noopener noreferrer" title={t('anchored.workedInLinkHint')}>{t('anchored.workedInLink')}</a>
    </span>
  );
}
