// What is shown while the server is down: a page of its own where nothing could be opened, and a band above a page that
// was open already, which stays as it is. Both say the same and go by themselves when the server is back.
import { useEffect, useState, useSyncExternalStore } from 'react';
import mark from '../assets/cxt-mark-dark-theme.svg';
import { useLocale, useT } from '../i18n';
import { countdown, outageAt, type Outage } from '../maintenance';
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
    const timer = window.setInterval(() => tick((n) => n + 1), 1000);
    return () => window.clearInterval(timer);
  }, []);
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

/** The seconds are for the eye: a screen reader reads the planned end, and the time left only when it is asked for. */
function TimeLeft({ outage }: { outage: Outage }) {
  const t = useT();
  if (outage.kind !== 'planned') return null;
  return <span className="maintenance-left">{t('maintenance.left')} <time role="timer" aria-live="off">{countdown(outage.left)}</time></span>;
}

export function MaintenancePage() {
  const t = useT();
  const outage = useOutage();
  return (
    <div className="ds doc-page">
      <header className="app-bar"><div className="app-bar-row"><AppLink className="app-bar-logo" href="/" aria-label={`CXTHub, ${t('common.home')}`}><img src={mark} alt="" /><span>CXTHub</span></AppLink></div></header>
      <main className="not-found">
        <h1>{t(outage.kind === 'unplanned' ? 'maintenance.unplannedTitle' : 'maintenance.title')}</h1>
        <p role="status" className="ds-read"><Words outage={outage} /></p>
        <TimeLeft outage={outage} />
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
      <p role="status"><b>{t(outage.kind === 'unplanned' ? 'maintenance.unplannedTitle' : 'maintenance.title')}.</b> <Words outage={outage} /> {t(own ? 'maintenance.readable' : 'maintenance.stays')}</p>
      <TimeLeft outage={outage} />
    </div>
  );
}
