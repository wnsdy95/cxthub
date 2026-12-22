// A page that is one card asking one question: signing in, approving a computer, an invitation. The top bar is above it.
import type { ReactNode } from 'react';
import { useMe } from '../hooks';
import { useLocale } from '../i18n';
import { AppBar } from './AppBar';
import { HeaderActions } from './HeaderActions';

export function EntryCard({ title, children, badge }: {
  title: ReactNode;
  children: ReactNode;
  /** A word about the page, over the title. */
  badge?: string;
}) {
  const locale = useLocale();
  const me = useMe().data;
  return (
    <div className="app ds entry-page" lang={locale}>
      <AppBar word home={me ? `/${encodeURIComponent(me.username)}` : '/'}>{me && <HeaderActions user={me} />}</AppBar>
      <main className="entry-main">
        <div className="ds-entry">
          <p className="ds-entry-logo"><span className="entry-mark" aria-hidden="true" />CXTHub</p>
          {badge && <p className="ds-row"><span className="ds-b">{badge}</span></p>}
          <h1 className="ds-h2">{title}</h1>
          {children}
        </div>
      </main>
    </div>
  );
}
