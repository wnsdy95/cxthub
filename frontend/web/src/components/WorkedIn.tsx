import type { AnchoredOrigin } from '../types';
import { useT } from '../i18n';

/**
 * Where a part of a session was worked, in one short line: the kind of place, a link to the cloud session when the
 * report names it (the page opens only for the session's owner), and the computer's name when its user chose to send
 * it. Inside another link, `link` is false and the address is left out, since a link cannot hold a link.
 */
export function WorkedIn({ origin, link = true }: { origin?: AnchoredOrigin; link?: boolean }) {
  const t = useT();
  if (!origin) return null;
  return (
    <span className="anchor-origin" data-origin={origin.kind}>
      {t(`anchored.workedIn_${origin.kind}`)}
      {link && origin.session && (
        <> · <a className="anchor-external" href={origin.session} target="_blank" rel="noopener noreferrer" title={t('anchored.workedInLinkHint')}>{t('anchored.workedInLink')}</a></>
      )}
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
