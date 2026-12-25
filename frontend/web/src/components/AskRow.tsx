// A row of a list whose action asks first, in place (SPEC.md section 45): what it is for, and the box that names it
// and says what stops. When the row is gone, focus goes to the row after it.
import { useEffect, useRef, type ReactNode } from 'react';
import { useFold } from './fold';
import { splitQuestion } from './Sheet';

export function AskRow({ children, action, name, question, keep, busy, onDo, before }: {
  children: ReactNode;
  action: string;
  /** Whose row it is, for whoever hears the button and not the row. */
  name: string;
  /** What is asked: the question, and what follows from it. */
  question: string;
  /** The answer that changes nothing names what stays (SPEC.md section 27). */
  keep: string;
  busy?: boolean;
  onDo: () => void;
  /** Other actions of the row, before this one. */
  before?: ReactNode;
}) {
  const row = useRef<HTMLLIElement>(null);
  const first = useRef<HTMLButtonElement>(null);
  const after = useRef<Element | null>(null);
  const fold = useFold({ onClose: () => { after.current = null; } });
  useEffect(() => { if (fold.open) first.current?.focus(); }, [fold.open]);
  useEffect(() => () => {
    const next = after.current;
    if (next?.isConnected && (document.activeElement === document.body || !document.activeElement)) next.querySelector<HTMLElement>('button, a')?.focus();
  }, []);
  const { title, body } = splitQuestion(question);
  return (
    <li ref={row} {...fold.row}>
      {children}
      <div className="ds-acts">{before}<button type="button" className="ds-btn ds-btn-s" disabled={busy} {...fold.button}>{action}<span className="ds-vh"> {name}</span></button></div>
      {fold.open && <div {...fold.box} className="ds-full ds-box" role="group" aria-labelledby={`${fold.id}-ask`}>
        <h4 className="ds-h3" id={`${fold.id}-ask`}>{title}</h4>
        {body && <p className="ds-small ds-read">{body}</p>}
        <div className="ds-row">
          <button type="button" className="ds-btn" disabled={busy} aria-busy={busy || undefined} onClick={() => {
            after.current = row.current?.nextElementSibling ?? row.current?.previousElementSibling ?? null;
            onDo();
          }}>{action}</button>
          <button ref={first} type="button" className="ds-btn ds-btn-1" onClick={fold.close}>{keep}</button>
        </div>
      </div>}
    </li>
  );
}
