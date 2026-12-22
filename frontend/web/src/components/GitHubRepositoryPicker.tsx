// The GitHub repository of a pairing, chosen from a menu rather than a native select: its last item opens the
// installation's settings on GitHub in a new tab, which an <option> cannot hold, and a tab opened from a link the
// person activates is not blocked as a popup. The menu follows the WAI-ARIA menu button pattern: arrow keys, Home and
// End move, Enter or Space choose, Escape and Tab close it, and choosing the link or closing keeps the value.
import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';

export interface PickerOption { value: string; label: string }

export function GitHubRepositoryPicker({ label, value, placeholder, options, empty, add, onChange }: {
 label: string; value: string; placeholder: string; options: PickerOption[];
 /** Said in the menu when there is no repository to choose. */
 empty: string;
 /** The last item: a link opened in a new tab. It is there with or without options. */
 add: { label: string; href: string; onOpen?: () => void } | null;
 onChange: (value: string) => void;
}) {
 const id = useId(), labelId = `${id}-label`, valueId = `${id}-value`, menuId = `${id}-menu`;
 const [open, setOpen] = useState(false), [active, setActive] = useState(0);
 const root = useRef<HTMLDivElement>(null), button = useRef<HTMLButtonElement>(null), items = useRef<(HTMLElement | null)[]>([]);
 const count = options.length + (add ? 1 : 0);
 const current = options.find(o => o.value === value);
 const close = (focusButton: boolean) => { setOpen(false); if (focusButton) button.current?.focus(); };
 const openAt = (index: number) => { if (count === 0) return; setActive(Math.min(Math.max(index, 0), count - 1)); setOpen(true); };
 useEffect(() => { if (open) items.current[active]?.focus(); }, [open, active]);
 useEffect(() => {
  if (!open) return;
  const outside = (event: PointerEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false); };
  document.addEventListener('pointerdown', outside);
  return () => document.removeEventListener('pointerdown', outside);
 }, [open]);
 const selectedIndex = Math.max(0, options.findIndex(o => o.value === value));
 const onButtonKey = (event: KeyboardEvent) => {
  if (event.key === 'ArrowDown' || event.key === 'Enter' || event.key === ' ') { event.preventDefault(); openAt(selectedIndex); }
  else if (event.key === 'ArrowUp') { event.preventDefault(); openAt(count - 1); }
 };
 // Typing jumps to the next item that starts with what was typed: one letter again and again, or a name typed quickly.
 const typed = useRef({ text: '', at: 0 });
 const jump = (key: string) => {
  const now = Date.now(), before = typed.current;
  const text = (now - before.at < 700 ? before.text : '') + key.toLowerCase();
  typed.current = { text, at: now };
  const words = [...text].every(letter => letter === text[0]) ? text[0] : text;
  const labels = options.map(option => option.label.toLowerCase());
  const from = words.length === 1 ? active + 1 : active;
  // A repository is typed by its owner or by its own name.
  const starts = (label: string) => label.startsWith(words) || label.slice(label.indexOf('/') + 1).startsWith(words);
  for (let step = 0; step < labels.length; step++) { const index = (from + step) % labels.length; if (starts(labels[index])) { setActive(index); return; } }
 };
 const onMenuKey = (event: KeyboardEvent) => {
  const move = (index: number) => { event.preventDefault(); setActive((index + count) % count); };
  if (event.key === 'ArrowDown') move(active + 1);
  else if (event.key === 'ArrowUp') move(active - 1);
  else if (event.key === 'Home') move(0);
  else if (event.key === 'End') move(count - 1);
  else if (event.key === 'Escape') { event.preventDefault(); close(true); }
  else if (event.key === 'Tab') setOpen(false);
  else if (event.key === ' ' && add && active === options.length) { event.preventDefault(); items.current[active]?.click(); }
  else if (event.key.length === 1 && event.key !== ' ' && !event.ctrlKey && !event.metaKey && !event.altKey) { event.preventDefault(); jump(event.key); }
 };
 return <div className="ds-field ds-picker" ref={root}>
  <span id={labelId} className="ds-lab">{label}</span>
  <button type="button" ref={button} className="ds-input ds-picker-btn" aria-haspopup="menu" aria-expanded={open} aria-controls={open ? menuId : undefined} aria-labelledby={`${labelId} ${valueId}`}
   onClick={() => open ? close(false) : openAt(selectedIndex)} onKeyDown={onButtonKey}>
   <span id={valueId}>{current?.label ?? placeholder}</span><svg className="ds-icon ds-icon-s" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 6l5 5 5-5" /></svg>
  </button>
  {open && <ul role="menu" id={menuId} aria-labelledby={labelId} className="ds-picker-menu" onKeyDown={onMenuKey}>
   {options.map((option, index) => <li role="none" key={option.value}>
    <button type="button" role="menuitemradio" aria-checked={option.value === value} tabIndex={-1} ref={el => { items.current[index] = el; }}
     onClick={() => { onChange(option.value); close(true); }}><span aria-hidden="true">{option.value === value ? '\u2713' : ''}</span><span>{option.label}</span></button>
   </li>)}
   {options.length === 0 && <li role="none" className="ds-picker-none">{empty}</li>}
   {add && <li role="none" className="ds-picker-add">
    <a role="menuitem" tabIndex={-1} href={add.href} target="_blank" rel="noreferrer" ref={el => { items.current[options.length] = el; }}
     onClick={() => { add.onOpen?.(); close(true); }}>{add.label}</a>
   </li>}
  </ul>}
 </div>;
}
