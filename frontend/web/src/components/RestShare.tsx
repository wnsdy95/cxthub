// The switch at the top of On Hold with which a person shows teammates what is not pushed yet, and what the tab writes
// beside a part that is not pushed and that not only its author reads.
import type { PushCollector, RestShareState } from '../types';
import { useSetRestShare } from '../hooks';
import { olderComputers, REST_SHARE_CXT, restShareSwitch, SHARE_MARKS, type RestShareOffer, type ShareMark } from '../restShare';
import { when } from '../timeFormat';
import { useT } from '../i18n';
import { useCollectorText } from './CollectorWaiting';
import { Switch } from './Form';

const SAYS = { on: 'anchored.shareOn', off: 'anchored.shareOff', ended: 'anchored.shareEnded', public: 'anchored.sharePublic' } as const;

export function RestShare({ repoId, offer, state, onlyReader, collectors }: {
  repoId: string; offer?: RestShareOffer; onlyReader: boolean;
  /** Not given until the server answered, and by a server that cannot show it: then nothing is there. */
  state?: RestShareState;
  /** The computers that report pushes: the reader's own whose cxt is too old are named while it is on. */
  collectors?: PushCollector[];
}) {
  const t = useT();
  const collectorText = useCollectorText();
  const save = useSetRestShare(repoId);
  const stands = restShareSwitch(offer, state, onlyReader);
  if (!stands) return null;
  const { says } = stands;
  const turnedOff = says === 'off' && save.data?.on === false;
  const older = says === 'on' ? [...new Set(olderComputers(collectors, stands.time).map(collectorText))] : [];
  return (
    <div className="anchor-share" data-share={says}>
      <Switch label={t('anchored.shareLabel')} hint={t(SAYS[says], says === 'public' ? undefined : { time: when(stands.time) })} error={save.isError && t('anchored.shareFailed')}
        checked={save.isPending ? save.variables : says === 'on'} busy={save.isPending} disabled={says === 'public'} onChange={save.mutate} />
      {says !== 'public' && <p className={turnedOff ? 'anchor-card-meta' : 'ds-vh'} role="status">{turnedOff && t('anchored.shareTurnedOff')}</p>}
      {older.length > 0 && <p className="anchor-card-meta" data-share-older>{t('anchored.shareOlder', { who: older.join(', '), version: REST_SHARE_CXT })}</p>}
      {says !== 'public' && (
        <details className="anchor-fold">
          <summary>{t('anchored.shareWhat')}</summary>
          <ul className="anchor-card-meta">
            <li>{t('anchored.shareWho')}</li>
            <li>{t('anchored.shareStays')}</li>
            <li>{t('anchored.shareRepeats')}</li>
            <li>{t('anchored.shareCopied')}</li>
            <li>{t('anchored.shareVersion', { version: REST_SHARE_CXT })}</li>
          </ul>
        </details>
      )}
    </div>
  );
}

/** Beside a part or a commit that is not pushed: that teammates can read it, or, of a teammate's, what it waits for. */
export function ShareBadge({ mark }: { mark?: ShareMark }) {
  const t = useT();
  return mark ? <span className="ds-b" data-share-mark={mark}>{t(SHARE_MARKS[mark])}</span> : null;
}
