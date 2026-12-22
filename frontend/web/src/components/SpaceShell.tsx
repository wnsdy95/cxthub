// The page of an organization or an enterprise: who it is at the left; its tabs, as links, and the open one at the right.
import { leave } from '../leaving';
import type { ReactNode } from 'react';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { AvatarSpace } from './Avatar';

export interface SpaceTab<T extends string> { id: T; label: string; href: string }

export function SpaceShell<T extends string>({ space, kind, facts, role, tabs, tabsLabel, tab, onTab, children }: {
  space: { name: string; slug: string; logo?: string };
  kind: string;
  /** What is said under the name. */
  facts?: ReactNode;
  /** The role of the person looking, for the short head. */
  role?: string;
  tabs: SpaceTab<T>[];
  tabsLabel: string;
  tab: T;
  onTab: (tab: T) => void;
  children: ReactNode;
}) {
  // Above the page and not beside it, the whole head stands on the first tab only; on the others it is one line.
  const short = tabs.length > 1 && tab !== tabs[0]!.id;
  return (
    <div className="ds-wrap acct-cols">
      <aside className={`ds-stack${short ? ' is-short' : ''}`} aria-label={space.name}>
        <AvatarSpace size="l" name={space.name || space.slug} logo={space.logo} />
        <div className="ds-stack ds-stack-s">
          <h1 className="ds-any">{space.name}</h1>
          <p className="ds-mono ds-soft ds-any">{space.slug}</p>
        </div>
        <p><span className="ds-b">{kind}</span></p>
        {facts}
        {short && role && <p className="acct-role"><span className="ds-b">{role}</span></p>}
      </aside>
      <main className="ds-stack ds-stack-l">
        {tabs.length > 1 && <nav className="ds-wide" aria-label={tabsLabel}><ul className="ds-page-tabs">
          {tabs.map((item) => <li key={item.id}><AppLink href={item.href} aria-current={tab === item.id ? 'page' : undefined} onClick={(event) => {
            if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault(); // The tab changes in place: the address is replaced, and Back leaves the page.
            leave(() => onTab(item.id));
          }}>{item.label}</AppLink></li>)}
        </ul></nav>}
        {children}
      </main>
    </div>
  );
}

/** What cannot be undone, or takes the address away, last on the settings tab. */
export function DangerSection({ children }: { children: ReactNode }) {
  const t = useT();
  return <section className="ds-sec ds-sec-2" id="danger" aria-labelledby="space-danger"><header><h2 id="space-danger">{t('settings.dangerZone')}</h2><p className="ds-meta">{t('settings.dangerZoneHint')}</p></header><ul className="ds-rows">{children}</ul></section>;
}
