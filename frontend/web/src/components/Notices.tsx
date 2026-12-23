import { useEffect, useState } from 'react';
import { useLocale, useT } from '../i18n';
import { useHeightVar } from '../heightVar';
import { comingWindow, type PlannedWindow } from '../maintenance';
import { closeMaintenanceNotice, maintenanceNoticeClosed } from '../maintenanceNotice';
import { serverTime } from '../serverStatus';
import { useServerStatus } from './Maintenance';
import { TermsNotice } from './TermsNotice';

/** From when until when, in the reader's own time zone, which is named. */
export function windowText({ start, end }: PlannedWindow, locale: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(locale, { weekday: 'short', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short', timeZone }).formatRange(start, end);
}

/** `signedIn`: that a cloud session can be lost matters to who uses cxt, not to a visitor, and only beforehand. */
function MaintenanceNotice({ signedIn }: { signedIn: boolean }) {
  const t = useT();
  const locale = useLocale();
  const { windows } = useServerStatus();
  const [closed, setClosed] = useState<PlannedWindow>();
  const [, tick] = useState(0);
  useEffect(() => {
    if (!windows.length) return;
    const timer = window.setInterval(() => tick((n) => n + 1), 60_000);
    return () => window.clearInterval(timer);
  }, [windows]);
  const coming = comingWindow(windows, serverTime());
  if (!coming || closed?.start === coming.start || maintenanceNoticeClosed(coming)) return null;
  return (
    <section className="ds maintenance-notice" aria-labelledby="maintenance-notice-title">
      <p><b id="maintenance-notice-title">{t('maintenance.coming', { time: windowText(coming, locale) })}</b> {t('maintenance.comingBody')}{signedIn && <> {t('maintenance.comingCloud')}</>}</p>
      <button type="button" className="ds-btn ds-btn-s" onClick={() => { closeMaintenanceNotice(coming); setClosed(coming); }}>{t('legal.noticeClose')}</button>
    </section>
  );
}

/** What is told above every page, one notice below the other. The page fits the rest of the window. */
export function Notices({ signedIn }: { signedIn: boolean }) {
  const box = useHeightVar<HTMLDivElement>('--notice-height', true);
  return <div ref={box} className="notices"><MaintenanceNotice signedIn={signedIn} />{signedIn && <TermsNotice />}</div>;
}
