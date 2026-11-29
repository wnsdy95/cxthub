import { useEffect, useRef, type KeyboardEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

// Portals the modal/overlay to document.body.
// Ancestors' transform·filter·backdrop-filter (e.g., .landing-header's blur) create a containing block for position:fixed, ensuring the modal is based on the ancestor rather than the viewport (overflowing or clipping).
// Portaling to body avoids this influence, always centering the modal on the screen.
export function Portal({ children }: { children: ReactNode }) {
  return createPortal(children, document.body);
}

const FIELDS = 'input:not([type="hidden"]), textarea, select';
const FOCUSABLE = `${FIELDS}, button, [href], [tabindex]:not([tabindex="-1"])`;

/** What can take focus in a dialog, in order: enabled and shown. */
function focusable(root: HTMLElement, selector = FOCUSABLE): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(selector)].filter(element => !element.hasAttribute('disabled') && element.getClientRects().length > 0);
}

/**
 * A modal dialog over the page: it takes focus on its first field when it opens, keeps Tab inside it, closes on
 * Escape or a click outside it, and gives focus back to what opened it.
 */
export function Modal({ label, onClose, children }: { label: string; onClose: () => void; children: ReactNode }) {
  const dialog = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const root = dialog.current;
    if (root) (focusable(root, FIELDS)[0] ?? focusable(root)[0] ?? root).focus();
    return () => { if (opener?.isConnected) opener.focus(); };
  }, []);
  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'Escape') {
      // The panel the dialog was opened from would otherwise close as well.
      event.stopPropagation();
      onClose();
      return;
    }
    if (event.key !== 'Tab' || !dialog.current) return;
    const items = focusable(dialog.current);
    if (items.length === 0) { event.preventDefault(); return; }
    const first = items[0], last = items[items.length - 1];
    if (event.shiftKey && (document.activeElement === first || document.activeElement === dialog.current)) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  }
  return (
    <Portal>
      <div className="modal-back" onClick={onClose}>
        <div ref={dialog} className="modal" role="dialog" aria-modal="true" aria-label={label} tabIndex={-1} onClick={event => event.stopPropagation()} onKeyDown={onKeyDown}>
          {children}
        </div>
      </div>
    </Portal>
  );
}
