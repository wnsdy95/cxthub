import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';

/**
 * A button on the app bar that opens a list of links under it. It is a disclosure, not an application menu: Tab moves
 * through the links as through any others. The arrow keys, Home and End move among them too, and Escape closes the list
 * and returns to the button. A pointer elsewhere, focus elsewhere and a change of page close it.
 */
export function BarMenu({ label, name, icon = false, account = false, trigger, children }: { /** The account's menu, which holds the theme on a phone. */ account?: boolean; label: string; /** What the button shows, said before what it opens. */ name?: string; icon?: boolean; trigger: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const container = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const panelId = useId();
  // Which end of the list takes the focus when an arrow key opened it.
  const enter = useRef<'first' | 'last' | null>(null);
  const items = () => [...(container.current?.querySelectorAll<HTMLElement>('.app-menu-panel :is(a, button):not(:disabled)') ?? [])];

  useEffect(() => {
    if (!open) return;
    if (enter.current) items().at(enter.current === 'first' ? 0 : -1)?.focus();
    enter.current = null;
    const close = () => setOpen(false);
    const outside = (event: PointerEvent) => { if (!container.current?.contains(event.target as Node)) close(); };
    document.addEventListener('pointerdown', outside);
    window.addEventListener('popstate', close);
    return () => {
      document.removeEventListener('pointerdown', outside);
      window.removeEventListener('popstate', close);
    };
  }, [open]);

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Escape' && open) {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      button.current?.focus();
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    // The arrow keys belong to a row of choices that has the focus.
    if (event.target instanceof HTMLInputElement) return;
    const onButton = event.target === button.current;
    if (onButton && !event.key.startsWith('Arrow')) return;
    event.preventDefault();
    const last = onButton ? event.key === 'ArrowUp' : event.key === 'End';
    if (!open) {
      enter.current = last ? 'last' : 'first';
      setOpen(true);
      return;
    }
    const list = items();
    const at = list.indexOf(document.activeElement as HTMLElement);
    const next = onButton ? (last ? list.length - 1 : 0) : event.key === 'Home' ? 0 : event.key === 'End' ? list.length - 1
      : (at + (event.key === 'ArrowDown' ? 1 : list.length - 1)) % list.length;
    list[next]?.focus();
  };

  return (
    <div className={`app-menu${account ? ' app-account' : ''}`} ref={container} onKeyDown={onKeyDown} onBlur={(event) => {
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setOpen(false);
    }}>
      <button type="button" ref={button} className={`app-menu-btn${icon ? ' is-icon' : ''}`} aria-label={name ? undefined : label} title={icon ? label : undefined} aria-expanded={open}
        aria-controls={open ? panelId : undefined} onClick={() => { button.current?.focus(); setOpen(!open); }}>{trigger}{name && <><span className="app-menu-name">{name}</span><span className="ds-vh">, {label}</span></>}</button>
      {open && <nav className="app-menu-panel" id={panelId} aria-label={label}>{children}</nav>}
    </div>
  );
}
