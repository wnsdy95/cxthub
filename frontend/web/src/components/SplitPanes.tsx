import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { startDivider } from '../divider';
import { clampShare, clampSplit, onPixel, SPLIT_DEFAULT, splitAfterKey, splitLimits } from '../panes';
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
  const line = useRef<HTMLDivElement>(null);
  const listPane = useRef<HTMLDivElement>(null);
  const id = useId();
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
  const latest = useRef({ width, dragged, setSplit });
  useLayoutEffect(() => { latest.current = { width, dragged, setSplit }; });
  useEffect(() => {
    if (!line.current || !listPane.current || !pane.current) return;
    return startDivider({
      line: line.current, list: listPane.current, detail: pane.current,
      drag: (left) => {
        const { width: all } = latest.current;
        const share = clampShare(((left - (panes.current?.getBoundingClientRect().left ?? 0)) / all) * 100, all);
        latest.current.dragged = share;
        setDragged(share);
      },
      drop: () => {
        if (latest.current.dragged !== undefined) latest.current.setSplit(latest.current.dragged);
        latest.current.dragged = undefined;
        setDragged(undefined);
      },
      reset: () => latest.current.setSplit(SPLIT_DEFAULT),
    });
  }, []);
  return (
    <div className="app-panes" ref={panes} data-open={open} style={{ '--split': onPixel(dragged ?? split, width) } as CSSProperties}>
      <div id={`${id}list`} className="app-pane app-pane-list" ref={listPane}>{list}</div>
      <div className="app-split" ref={line} role="separator" tabIndex={0} aria-orientation="vertical" aria-label={t('anchored.divider')} aria-controls={`${id}list ${id}detail`}
        aria-valuemin={min} aria-valuemax={max} aria-valuenow={now}
        onKeyDown={event => {
          const next = splitAfterKey(event.key, event.shiftKey, now, width);
          if (next === undefined) return;
          event.preventDefault();
          setSplit(next);
        }} />
      <section id={`${id}detail`} className="app-pane app-pane-detail" ref={pane} aria-label={label}>{detail}</section>
    </div>
  );
}
