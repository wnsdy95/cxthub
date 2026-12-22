import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { clampSplit, SPLIT_DEFAULT, splitAfterKey, splitLimits } from '../panes';
import { useUiStore } from '../store';
import { useT } from '../i18n';

/**
 * A list and what is open from it, side by side, with a divider that is moved with the pointer or the arrow keys. On a
 * narrow screen the style sheet shows one of them: the list, or, when something is open, that alone.
 */
export function SplitPanes({ list, detail, detailKey, open, label }: {
  list: ReactNode; detail: ReactNode;
  /** Names what is open: another one starts at its top. */
  detailKey: string;
  /** Whether the reader opened something from the list. */
  open: boolean; label: string;
}) {
  const t = useT();
  const { split, setSplit } = useUiStore();
  const panes = useRef<HTMLDivElement>(null);
  const pane = useRef<HTMLElement>(null);
  const [width, setWidth] = useState(0);
  const [dragged, setDragged] = useState<number>();
  useLayoutEffect(() => {
    const node = panes.current;
    if (!node) return;
    setWidth(node.clientWidth);
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => setWidth(node.clientWidth));
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  const shownFor = useRef(detailKey);
  useLayoutEffect(() => {
    if (shownFor.current === detailKey) return;
    shownFor.current = detailKey;
    if (pane.current) pane.current.scrollTop = 0;
    // On a narrow screen the page scrolls, not the pane.
    if (open && window.scrollY > 0) window.scrollTo(0, 0);
  }, [detailKey, open]);
  const { min, max } = splitLimits(width);
  const now = clampSplit(dragged ?? split, width);
  const place = (x: number) => clampSplit(((x - (panes.current?.getBoundingClientRect().left ?? 0)) / width) * 100, width);
  return (
    <div className="app-panes" ref={panes} data-open={open} style={{ '--split': dragged ?? split } as CSSProperties}>
      <div className="app-pane app-pane-list">{list}</div>
      <div className={`app-split${dragged === undefined ? '' : ' is-dragging'}`} role="separator" tabIndex={0} aria-orientation="vertical" aria-label={t('anchored.divider')}
        aria-valuemin={min} aria-valuemax={max} aria-valuenow={now}
        onKeyDown={event => {
          const next = splitAfterKey(event.key, event.shiftKey, now, width);
          if (next === undefined) return;
          event.preventDefault();
          setSplit(next);
        }}
        onDoubleClick={() => setSplit(SPLIT_DEFAULT)}
        onPointerDown={event => {
          if (event.button !== 0) return;
          event.preventDefault();
          event.currentTarget.focus();
          event.currentTarget.setPointerCapture(event.pointerId);
          setDragged(now);
        }}
        onPointerMove={event => { if (dragged !== undefined) setDragged(place(event.clientX)); }}
        onPointerUp={() => { if (dragged !== undefined) setSplit(clampSplit(dragged, width)); setDragged(undefined); }}
        onPointerCancel={() => setDragged(undefined)} />
      <section className="app-pane app-pane-detail" ref={pane} aria-label={label}>{detail}</section>
    </div>
  );
}
