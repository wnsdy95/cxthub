// A box that a button opens in place, to ask or to take a change (SPEC.md sections 45, 52 and 56). Escape is its way
// out, as Cancel is, and closing gives the focus back to the button.
import { useId, useRef, useState, type KeyboardEvent } from 'react';

/** Runs `close` on Escape, unless something inside used the key: an open list, or a word still being composed. */
export function onEscape(close: () => void) {
  return (event: KeyboardEvent) => {
    if (event.key !== 'Escape' || event.defaultPrevented || event.nativeEvent.isComposing) return;
    event.preventDefault();
    event.stopPropagation();
    close();
  };
}

export function useFold({ startOpen = false, onClose }: { startOpen?: boolean; /** Forgets what was begun in the box. */ onClose?: () => void } = {}) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(startOpen);
  const close = () => { setOpen(false); onClose?.(); button.current?.focus(); };
  return {
    id, open, close,
    /** For the row around the button and the box: Escape works from both. */
    row: { onKeyDown: open ? onEscape(close) : undefined },
    /** Safari does not focus a clicked button by itself, and Escape is heard only where the focus is. */
    button: { ref: button, 'aria-expanded': open, 'aria-controls': open ? id : undefined, onClick: () => { button.current?.focus(); setOpen(!open); } },
    /** A click on the box itself keeps the focus in it. */
    box: { id, tabIndex: -1 },
  };
}
