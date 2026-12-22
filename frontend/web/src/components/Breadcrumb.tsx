// Where the page is, on the app bar: {owner} / {repository} and whether the repository is private or public. With
// repositories and onSelect the name is a button that opens the repository switcher: a search field over a list, moved
// through with the arrow keys, Enter and Escape.
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import type { Repository } from '../types';
import { AppLink } from './AppLink';
import { useT } from '../i18n';

export function LockIcon({ className }: { className?: string }) {
  // octicon lock — currentColor inherits theme color.
  return (
    <svg viewBox="0 0 16 16" width="13" height="13" fill="currentColor" aria-hidden="true" className={className}>
      <path d="M4 4a4 4 0 0 1 8 0v2h.25c.966 0 1.75.784 1.75 1.75v5.5A1.75 1.75 0 0 1 12.25 15h-8.5A1.75 1.75 0 0 1 2 13.25v-5.5C2 6.784 2.784 6 3.75 6H4Zm8.25 3.5h-8.5a.25.25 0 0 0-.25.25v5.5c0 .138.112.25.25.25h8.5a.25.25 0 0 0 .25-.25v-5.5a.25.25 0 0 0-.25-.25ZM10.5 6V4a2.5 2.5 0 1 0-5 0v2Z" />
    </svg>
  );
}

function priv(w: Repository): boolean {
  return w.visibility !== 'public';
}

export function Breadcrumb({
  owner,
  name,
  isPrivate,
  badge,
  repositories,
  currentId,
  onSelect,
}: {
  owner: string;
  /** Without a name the crumb is the owner's own page. */
  name?: string;
  /** Said as a badge beside the name; nothing is said when it is not given. */
  isPrivate?: boolean; /** Said in place of Private or Public. */ badge?: string;
  repositories?: Repository[]; // If provided, opens a repository switch dropdown (omits login public read).
  currentId?: string;
  onSelect?: (repositoryMetadata: Repository) => void;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const hasSwitch = Boolean(repositories && onSelect);
  const menuId = useId();
  const container = useRef<HTMLElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLUListElement>(null);

  const filtered = useMemo(() => {
    const search = query.trim().toLowerCase();
    const entries = repositories ?? [];
    if (!search) return entries;
    return entries.filter((entry) => `${entry.owner_username}/${entry.name} ${entry.slug}`.toLowerCase().includes(search));
  }, [repositories, query]);
  const activeIndex = Math.min(active, Math.max(0, filtered.length - 1));

  useEffect(() => {
    if (!open) return;
    const onOutside = (event: PointerEvent) => {
      if (!container.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener('pointerdown', onOutside);
    return () => document.removeEventListener('pointerdown', onOutside);
  }, [open]);

  useEffect(() => {
    if (open) list.current?.children[activeIndex]?.scrollIntoView({ block: 'nearest' });
  }, [open, activeIndex, query]);

  function close() {
    setOpen(false);
    trigger.current?.focus();
  }

  function choose(entry: Repository | undefined) {
    if (!entry) return;
    close();
    onSelect?.(entry);
  }

  function onSearchKey(e: React.KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActive(Math.min(activeIndex + 1, Math.max(0, filtered.length - 1)));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActive(Math.max(activeIndex - 1, 0));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      choose(filtered[activeIndex]);
    }
  }

  const visibility = isPrivate === undefined ? null : <span className="app-crumb-vis">{badge ?? t(isPrivate ? 'common.private' : 'common.public')}</span>;
  return (
    <nav ref={container} className="app-crumb" aria-label={t('common.currentLocation')} onKeyDown={(event) => {
      if (open && event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        close();
      }
    }} onBlur={(event) => {
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget as Node)) setOpen(false);
    }}>
      <AppLink className="app-crumb-owner" href={`/${owner}`} title={t('common.profileOf', { name: owner })}>{owner}</AppLink>
      {name !== undefined && <span className="app-crumb-sep" aria-hidden="true">/</span>}
      {name !== undefined && !hasSwitch && <span className="app-crumb-name" title={`${owner}/${name}`}>{name}</span>}
      {name !== undefined && hasSwitch && (
        <button
          type="button"
          ref={trigger}
          className="app-crumb-btn"
          title={`${owner}/${name}`}
          onClick={() => {
            if (!open) {
              setQuery('');
              setActive(Math.max(0, repositories!.findIndex((entry) => entry.id === currentId)));
            }
            setOpen(!open);
          }}
          aria-label={`${name}, ${t('common.switchRepository')}`}
          aria-expanded={open}
          aria-haspopup="dialog"
          aria-controls={open ? menuId : undefined}
        >
          <span className="app-crumb-name">{name}</span>
          <svg className="ds-icon ds-icon-s" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 6l5 5 5-5" /></svg>
        </button>
      )}
      {open && (
        <div id={menuId} className="app-switch" role="dialog" aria-label={t('common.switchRepository')}>
          <div className="app-switch-find">
            <input
              className="ds-input"
              placeholder={t('common.searchRepository')}
              value={query}
              onChange={(event) => { setQuery(event.target.value); setActive(0); }}
              onKeyDown={onSearchKey}
              autoFocus
              spellCheck={false}
              aria-label={t('common.searchRepository')}
              role="combobox"
              aria-expanded="true"
              aria-controls={`${menuId}-list`}
              aria-autocomplete="list"
              aria-activedescendant={filtered.length ? `${menuId}-option-${activeIndex}` : undefined}
            />
          </div>
          <ul ref={list} id={`${menuId}-list`} className="app-switch-list" role="listbox" aria-label={t('common.repositories')}>
            {filtered.map((entry, index) => (
              <li key={entry.id} role="none">
                <button
                  type="button"
                  id={`${menuId}-option-${index}`}
                  role="option"
                  aria-selected={entry.id === currentId}
                  tabIndex={-1}
                  title={`${entry.owner_username}/${entry.name} · ${t(priv(entry) ? 'common.private' : 'common.public')}`}
                  className={index === activeIndex ? 'is-active' : undefined}
                  onMouseEnter={() => setActive(index)}
                  onClick={() => choose(entry)}
                >
                  <span aria-hidden="true">{entry.id === currentId ? '✓' : ''}</span>
                  <span className="app-switch-name">{entry.name}</span>
                  <span className="ds-meta">{entry.owner_username} · {t(priv(entry) ? 'common.private' : 'common.public')}</span>
                </button>
              </li>
            ))}
          </ul>
          {filtered.length === 0 && <p className="app-switch-none" role="status">{t('common.noRepositoryMatch')}</p>}
        </div>
      )}
      {visibility}
    </nav>
  );
}
