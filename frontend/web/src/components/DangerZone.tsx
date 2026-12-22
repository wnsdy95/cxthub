// The rows at the end of a settings page: each says what it does and opens its own box to ask before doing it
// (SPEC.md sections 52 and 56). Nothing in them is red, and the way out is the primary button.
import { createContext, useContext, type ReactNode } from 'react';
import { useT } from '../i18n';
import { useFold } from './fold';

/** Whether the rows under it start open: static markup, as the unit tests read it, cannot press a button. */
export const RowsStartOpen = createContext(false);

export function DangerRow({ name, text, action, startOpen, onClose, children }: {
  name: string;
  /** What it does, under the name. */
  text?: ReactNode;
  action: string;
  /** Open from the start, for what is already on its way when the page is drawn. */
  startOpen?: boolean;
  /** Forgets what was begun in the box, however it is closed. */
  onClose?: () => void;
  /** The box that asks; `close` folds it and puts focus back on the button that opened it. */
  children: (close: () => void) => ReactNode;
}) {
  const rowsOpen = useContext(RowsStartOpen);
  const fold = useFold({ startOpen: rowsOpen || startOpen, onClose });
  return (
    <li {...fold.row}>
      <div>
        <p className="ds-name">{name}</p>
        {text && <div className="ds-meta ds-read">{text}</div>}
      </div>
      <div className="ds-acts"><button type="button" className="ds-btn" {...fold.button}>{action}</button></div>
      {fold.open && <div {...fold.box} className="ds-full ds-box" role="group" aria-label={name}>{children(fold.close)}</div>}
    </li>
  );
}

/** The two buttons under such a box: the action as a line button, the way out as the primary one. */
export function DangerButtons({ action, busy, disabled, onDo, onClose }: { action: string; busy?: boolean; disabled?: boolean; onDo: () => void; onClose: () => void }) {
  const t = useT();
  return (
    <div className="ds-row">
      <button type="button" className="ds-btn" disabled={disabled} aria-busy={busy || undefined} onClick={onDo}>{action}</button>
      <button type="button" className="ds-btn ds-btn-1" onClick={onClose}>{t('common.cancel')}</button>
    </div>
  );
}
