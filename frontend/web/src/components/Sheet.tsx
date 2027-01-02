// A sheet: a modal box over the page (SPEC.md section 27). It is the browser's own <dialog>, which keeps Tab inside
// it, makes the page behind it inert and stands over everything, wherever in the page it was opened from.
import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useT } from '../i18n';
import { focusOpener, openerNow } from '../opener';

const FIELD = 'input:not([type="hidden"]):not(:disabled), textarea:not(:disabled), select:not(:disabled)';

/** Focus goes to what is marked `data-first`, else the first field, else the box; closing gives it back to what opened the sheet.
 *  One that is longer than the window has Close beside its title too, so that nobody scrolls through a form to leave it. */
export function Sheet({ title, onClose, children }: { title: ReactNode; onClose: () => void; children: ReactNode }) {
  const t = useT();
  const box = useRef<HTMLDialogElement>(null);
  const id = useId();
  const [long, setLong] = useState(false);
  useEffect(() => {
    const dialog = box.current!;
    const opener = openerNow();
    // The page behind stops scrolling (pages.css). Its scrollbar goes with that, but the space it took must stay,
    // or the page would move sideways.
    const root = document.documentElement;
    const gutter = root.style.scrollbarGutter;
    if (window.innerWidth > root.clientWidth) root.style.scrollbarGutter = 'stable';
    dialog.showModal();
    const first = dialog.querySelector<HTMLElement>('[data-first]');
    (first ?? dialog.querySelector<HTMLElement>(FIELD) ?? dialog).focus({ preventScroll: Boolean(first) });
    // `data-first` is a way out under what is asked: on a small screen the question is read first. showModal scrolls too.
    if (first) dialog.scrollTop = 0;
    // A question has its way out in sight. Once it is there, Close stays: a part that folds away does not take it along.
    const size = new ResizeObserver(() => { if (!first && dialog.scrollHeight > dialog.clientHeight) setLong(true); });
    size.observe(dialog);
    size.observe(dialog.firstElementChild!);
    return () => { size.disconnect(); dialog.close(); root.style.scrollbarGutter = gutter; focusOpener(opener); };
  }, []);
  // React sends events of a portal on to the parts around it: a form sent in here is not the form behind it.
  return createPortal(
    <dialog ref={box} className="ds ds-sheet" aria-labelledby={id} tabIndex={-1}
      onCancel={(event) => { event.preventDefault(); onClose(); }}
      onKeyDown={(event) => { event.stopPropagation(); if (event.key === 'Escape') { event.preventDefault(); onClose(); } }}
      onSubmit={(event) => event.stopPropagation()}
      onClick={(event) => { event.stopPropagation(); if (event.target === box.current) onClose(); }}>
      <div className="ds-sheet-body">
        <div className="ds-sheet-head">
          <h2 id={id} className="ds-h1">{title}</h2>
          {long && <button type="button" className="ds-btn ds-btn-s" onClick={onClose}>{t('common.close')}</button>}
        </div>
        {children}
      </div>
    </dialog>, document.body);
}

export interface Question {
  /** What is asked. Without `body`, the first question is the title and the sentences after it are the body. */
  text: string;
  /** What tells this one from the others in its list, right under the title. */
  about?: string;
  /** The words of the button that does it. */
  action: string;
  /** The words of the way out: what stays ("Keep the link"), or "Cancel" where the action gives or adds something. */
  keep: string;
  run: () => void;
}

/** "Remove it? It cannot be undone." becomes the question and what follows from it. */
export function splitQuestion(text: string): { title: string; body: string } {
  const at = text.search(/[?\uff1f](\s|$)/);
  return at < 0 ? { title: text, body: '' } : { title: text.slice(0, at + 1), body: text.slice(at + 1).trim() };
}

/** Asks before something is done, in a sheet. Returns the function that asks and the sheet to draw. */
export function useAsk(): [(question: Question) => void, ReactNode] {
  const [question, setQuestion] = useState<Question | null>(null);
  const ask = useCallback((next: Question) => setQuestion(next), []);
  const close = () => setQuestion(null);
  if (!question) return [ask, null];
  const { title, body } = splitQuestion(question.text);
  return [ask, <Sheet key="ask" title={title} onClose={close}>
    {question.about && <p className="ds-small ds-soft ds-any">{question.about}</p>}
    {body && <p className="ds-read">{body}</p>}
    <div className="ds-row">
      <button type="button" className="ds-btn ds-btn-l" onClick={() => { close(); question.run(); }}>{question.action}</button>
      <button type="button" className="ds-btn ds-btn-1 ds-btn-l" data-first onClick={close}>{question.keep}</button>
    </div>
  </Sheet>];
}
