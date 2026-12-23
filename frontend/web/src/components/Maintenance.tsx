// What is shown while the server is down: a page of its own where nothing could be opened, and a band above a page that
// was open already, which stays as it is. Both say the same and go by themselves when the server is back.
import { useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import mark from '../assets/cxt-mark-dark-theme.svg';
import { useLocale, useT } from '../i18n';
import { countdown, nextSecond, outageAt, type Outage } from '../maintenance';
import { useHeightVar } from '../heightVar';
import { onServerStatus, serverStatus, serverTime, type ServerStatus } from '../serverStatus';
import { AppLink } from './AppLink';

export function useServerStatus(): ServerStatus {
  return useSyncExternalStore(onServerStatus, serverStatus, serverStatus);
}

function useOutage(): Outage {
  const { windows } = useServerStatus();
  const [, tick] = useState(0);
  useEffect(() => {
    let timer = 0;
    const wait = () => {
      const outage = outageAt(windows, serverTime());
      timer = window.setTimeout(() => { tick((n) => n + 1); wait(); }, outage.kind === 'planned' ? nextSecond(outage.left) : 1000);
    };
    wait();
    return () => window.clearTimeout(timer);
  }, [windows]);
  return outageAt(windows, serverTime());
}

/** The planned end in the reader's own time zone, which is named. */
export function endText(end: number, locale: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short', timeZone }).format(end);
}

function Words({ outage }: { outage: Outage }) {
  const t = useT();
  const locale = useLocale();
  if (outage.kind !== 'planned') return <>{t(outage.kind === 'late' ? 'maintenance.late' : 'maintenance.unplanned')}</>;
  return <>{t('maintenance.planned', { end: endText(outage.end, locale) })}</>;
}

/** What a status says. A screen reader reads a change of a status that is there already, so its words come a moment after it. */
function Said({ children }: { children: ReactNode }) {
  const [there, setThere] = useState(false);
  useEffect(() => { setThere(true); }, []);
  return <span className={there ? undefined : 'maintenance-unsaid'}>{children}</span>;
}

const two = (value: number) => String(value).padStart(2, '0');

/**
 * How long it still takes, large on a page or small in a band. The seconds are for the eye: a screen reader reads the
 * planned end, and the time left, with its units, only when it is asked for. The small one keeps the room of the longest
 * time it has shown, so that nothing beside it moves.
 */
function Countdown({ left, small = false }: { left: number; small?: boolean }) {
  const t = useT();
  const { hours, minutes, seconds } = countdown(left);
  const parts = [
    ...(hours ? [{ value: String(hours), unit: t('maintenance.hours') }] : []),
    { value: hours ? two(minutes) : String(minutes), unit: t('maintenance.minutes') },
    { value: two(seconds), unit: t('maintenance.seconds') },
  ];
  const zeros = parts.map((part) => part.value).join(':').replace(/\d/g, '0');
  const [room, setRoom] = useState(zeros);
  if (zeros.length > room.length) setRoom(zeros);
  return (
    <p className={small ? 'ds-countdown ds-countdown-s' : 'ds-countdown'} data-room={small ? room : undefined}>
      <span className="ds-cd-label">{t('maintenance.left')}</span>{' '}
      <time className="ds-cd-time" role="timer" aria-live="off" dateTime={`PT${hours ? `${hours}H` : ''}${minutes}M${seconds}S`}>
        {parts.map(({ value, unit }, at) => (
          <span className="ds-cd-part" key={unit}>
            <span>{value}</span>{at < parts.length - 1 && <span aria-hidden="true">:</span>}<span className="ds-cd-unit"> {unit} </span>
          </span>
        ))}
      </time>
    </p>
  );
}

/** The browser's tab says the title too (App.tsx leaves it to this page while it is shown). */
export function MaintenancePage() {
  const t = useT();
  const outage = useOutage();
  const title = t(outage.kind === 'unplanned' ? 'maintenance.unplannedTitle' : 'maintenance.title');
  useEffect(() => { document.title = title; }, [title]);
  return (
    <div className="ds doc-page">
      <header className="app-bar"><div className="app-bar-row"><AppLink className="app-bar-logo" href="/" aria-label={`CXTHub, ${t('common.home')}`}><img src={mark} alt="" /><span>CXTHub</span></AppLink></div></header>
      <main className="not-found">
        <h1>{title}</h1>
        <p role="status" className="ds-read"><Said><Words outage={outage} /></Said></p>
        {outage.kind === 'planned' && <Countdown left={outage.left} />}
        <p className="ds-read">{t('maintenance.returns')}</p>
        <p className="ds-soft ds-read">{t('maintenance.recorded')} {t('maintenance.cloud')}</p>
      </main>
    </div>
  );
}

/** `own`: above a page the web holds itself, which is complete without the server. */
export function MaintenanceBand({ own }: { own: boolean }) {
  const t = useT();
  const outage = useOutage();
  // It stays in sight, and what else sticks to the top of the window sticks below it.
  const band = useHeightVar<HTMLDivElement>('--band-height', true);
  return (
    <div ref={band} className="ds maintenance-band">
      <p role="status"><Said><b>{t(outage.kind === 'unplanned' ? 'maintenance.unplannedTitle' : 'maintenance.title')}.</b> <Words outage={outage} /> {t(own ? 'maintenance.readable' : 'maintenance.stays')}</Said></p>
      {outage.kind === 'planned' && <Countdown small left={outage.left} />}
    </div>
  );
}

/** How long the words stay for a screen reader that is busy. */
const SAID_FOR = 10_000;

/**
 * Tells a screen reader once that the server is back, which everybody else sees. The status is in the page from the
 * moment the page or the band is shown, and never at an ordinary start.
 */
export function ServerBack() {
  const t = useT();
  const [said, setSaid] = useState<'nothing' | 'waiting' | 'back'>('nothing');
  useEffect(() => {
    let timer = 0;
    let down = false;
    const read = () => {
      const { phase } = serverStatus();
      if (phase === 'down' && !down) {
        down = true;
        window.clearTimeout(timer);
        setSaid('waiting');
      } else if (phase === 'up' && down) {
        down = false;
        setSaid('back');
        timer = window.setTimeout(() => setSaid('nothing'), SAID_FOR);
      }
    };
    read();
    const forget = onServerStatus(read);
    return () => { forget(); window.clearTimeout(timer); };
  }, []);
  return said === 'nothing' ? null : <div className="ds-vh" role="status">{said === 'back' && t('maintenance.back')}</div>;
}
