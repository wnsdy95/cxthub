// What is shown once and never again: a token, a signing key, a recovery code (SPEC.md section 45). The box takes the
// focus when it appears; Done puts it away for good.
import { useEffect, useId, useRef, type ReactNode } from 'react';
import { useT } from '../i18n';
import { Note } from './Form';

export function ShownOnce({ title, note, done, onDone, children }: { title: string; note: string; done?: string; onDone?: () => void; children: ReactNode }) {
  const t = useT();
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { heading.current?.focus(); }, []);
  return (
    <div className="ds-box" role="group" aria-labelledby={id}>
      <h4 className="ds-h3 ds-focus-quiet" id={id} ref={heading} tabIndex={-1}>{title}</h4>
      <Note level="warn" word={t('accountUI.copyNow')} role="status"><p>{note}</p></Note>
      {children}
      {onDone && <p><button type="button" className="ds-btn" onClick={onDone}>{done ?? t('uploadTokens.done')}</button></p>}
    </div>
  );
}
