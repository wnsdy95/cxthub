// The box of a table that can be wider than the page (SPEC.md section 41). Only while it is wider does the box fade at
// the edge that hides more, say so above its right end, and stop the keyboard, whose arrow keys scroll it.
import { useRef, type ReactNode } from 'react';
import { useEdgeFade } from '../edgeFade';
import { useT } from '../i18n';

export function WideTable({ name, className = 'ds-tbl-box', ahead = false, children }: {
  /** What the box is called for a screen reader. */
  name: string;
  /** With `is-pinned` the first column stays in sight, and only the right edge fades. */
  className?: string;
  /** The styles know by the width of the box whether the table fits (.is-ahead): the sign is there before anything is measured. */
  ahead?: boolean;
  children: ReactNode;
}) {
  const t = useT();
  const box = useRef<HTMLDivElement>(null);
  const [fade, read] = useEdgeFade(box);
  const wide = fade !== 'none';
  return <div className="ds-wide-tbl">
    {/* A sign for the eye: a screen reader reads the whole table. At the end it leaves its room, so nothing moves. */}
    {(wide || ahead) && <p className={wide ? 'ds-wide-more' : 'ds-wide-more is-ahead'} aria-hidden="true">{t('common.moreColumns')}</p>}
    <div ref={box} className={className} data-fade={wide ? fade : undefined} role={wide ? 'region' : undefined} aria-label={wide ? name : undefined} tabIndex={wide ? 0 : undefined} onScroll={read}>{children}</div>
  </div>;
}
