// A page that is one card asking one question: signing in, approving a computer, an invitation. The top bar is above it.
import { useEffect, useId, useRef, type ReactNode } from 'react';
import { useMe } from '../hooks';
import { useLocale } from '../i18n';
import { AppBar } from './AppBar';
import { HeaderActions } from './HeaderActions';

export function EntryCard({ title, children, badge, outcome }: {
  title: ReactNode;
  children: ReactNode;
  /** A word about the page, over the title. */
  badge?: string;
  /**
   * How it ended, where the card takes the place of what was pressed or waited for. The focus went with that, so it goes
   * to the title, and a screen reader reads this after it.
   */
  outcome?: ReactNode;
}) {
  const locale = useLocale();
  const me = useMe().data;
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const ended = Boolean(outcome);
  useEffect(() => { if (ended) heading.current?.focus(); }, [ended]);
  return (
    <div className="app ds entry-page" lang={locale}>
      <AppBar word home={me ? `/${encodeURIComponent(me.username)}` : '/'}>{me && <HeaderActions user={me} />}</AppBar>
      <main className="entry-main">
        <div className="ds-entry">
          <p className="ds-entry-logo"><span className="entry-mark" aria-hidden="true" />CXTHub</p>
          {badge && <p className="ds-row"><span className="ds-b">{badge}</span></p>}
          <h1 ref={heading} className="ds-h2 ds-focus-quiet" tabIndex={ended ? -1 : undefined} aria-describedby={ended ? id : undefined}>{title}</h1>
          {ended && <div id={id} className="ds-stack ds-stack-s">{outcome}</div>}
          {children}
        </div>
      </main>
    </div>
  );
}
