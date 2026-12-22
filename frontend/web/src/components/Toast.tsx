import { useEffect, useRef } from 'react';
import { useT } from '../i18n';

/** A short message at the bottom left that stays until it is closed. It never takes focus by itself. */
export function Toast({ message, status = false, onClose }: { message: string; /** News, not a problem: said when the reader is idle. */ status?: boolean; onClose: () => void }) {
  const t = useT();
  const before = useRef<HTMLElement | null>(null);
  // Closed from the keyboard: focus goes back to where it was before it came into the message.
  const close = () => { const back = before.current; onClose(); if (back?.isConnected) back.focus(); };
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const note = (event: FocusEvent) => { if (event.target instanceof HTMLElement && !box.current?.contains(event.target)) before.current = event.target; };
    if (document.activeElement instanceof HTMLElement && document.activeElement !== document.body) before.current = document.activeElement;
    document.addEventListener('focusin', note);
    return () => document.removeEventListener('focusin', note);
  }, []);
  return (
    <div ref={box} className="ds app-toast" role={status ? 'status' : 'alert'} onKeyDown={(event) => { if (event.key === 'Escape') { event.stopPropagation(); close(); } }}>
      <div className="ds-toast"><p>{message}</p><button type="button" onClick={close}>{t('common.close')}</button></div>
    </div>
  );
}
