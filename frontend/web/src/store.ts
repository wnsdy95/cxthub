// State — Only holds the client UI state.
//
// Authentication state is no longer stored in JS (localStorage/memory token).
// Session tokens exist only as HttpOnly cookies (JS inaccessible), and "logged in" status is determined by the success of the React Query `me` query (cookie as the single source of truth). → The store only holds the screen selection state.
import { useEffect } from 'react';
import { create } from 'zustand';
import type { EnterpriseAccessRefusal } from './api';
import { splitFromStored } from './panes';

/** The groups of the side menu that open and close by their headings. */
export type MenuGroup = 'worktrees' | 'branches' | 'pulls' | 'setup';

interface UiState {
  selectedRepositoryId: string | null;
  selectRepository: (id: string | null) => void;
  /** The side menu of the sessions tab beside the content, as the person left it; open until they close it. */
  menuOpen: boolean;
  setMenuOpen: (open: boolean) => void;
  /** The groups of that menu the person closed, in every repository; the others are open. */
  closedGroups: ReadonlySet<string>;
  setGroupOpen: (group: MenuGroup, open: boolean) => void;
  /** The same menu over the page on a narrow screen. It is closed at first, and that is not kept. */
  drawerOpen: boolean;
  setDrawerOpen: (open: boolean) => void;
  /** Where the divider between the commits and what is open stands, in percent of the width. */
  split: number;
  setSplit: (split: number) => void;
  /** The last repository request an Enterprise's Require SSO policy refused, until the person dismisses it. */
  enterpriseAccess: EnterpriseAccessRefusal | null;
  setEnterpriseAccess: (refusal: EnterpriseAccessRefusal | null) => void;
  /** The name of what was deleted just now, until the page Deleted has said so. */
  justDeleted: string | null;
  setJustDeleted: (name: string | null) => void;
  /** Whether the page says that the server knows nothing at its address (useNothingHere). */
  nothingHere: boolean;
  setNothingHere: (nothing: boolean) => void;
}

/** For a page whose address names something on the server: `nothing` once it has answered that nothing is there. */
export function useNothingHere(nothing: boolean): void {
  const set = useUiStore((state) => state.setNothingHere);
  useEffect(() => {
    if (!nothing) return;
    set(true);
    return () => set(false);
  }, [nothing, set]);
}

function read(key: string): string | null {
  try { return localStorage.getItem(key); } catch { return null; }
}
function write(key: string, value: string): void {
  try { localStorage.setItem(key, value); } catch {}
}

const storedGroups = (): ReadonlySet<string> => new Set(read('cxt:menu-closed')?.split(' ').filter(Boolean));
function withGroup(closed: ReadonlySet<string>, group: MenuGroup, open: boolean): ReadonlySet<string> {
  const next = new Set(closed);
  if (open) next.delete(group); else next.add(group);
  return next;
}

export const useUiStore = create<UiState>((set, get) => ({
  selectedRepositoryId: null,
  enterpriseAccess: null,
  setEnterpriseAccess: (refusal) => set({ enterpriseAccess: refusal }),
  justDeleted: null,
  setJustDeleted: (name) => set({ justDeleted: name }),
  nothingHere: false,
  setNothingHere: (nothing) => set({ nothingHere: nothing }),
  selectRepository: (id) => set({ selectedRepositoryId: id }),
  menuOpen: read('cxt:menu') !== 'closed',
  setMenuOpen: (open) => { write('cxt:menu', open ? 'open' : 'closed'); set({ menuOpen: open }); },
  closedGroups: storedGroups(),
  setGroupOpen: (group, open) => {
    // What another tab stored since this one was opened is kept: only this group changes.
    write('cxt:menu-closed', [...withGroup(storedGroups(), group, open)].join(' '));
    set({ closedGroups: withGroup(get().closedGroups, group, open) });
  },
  drawerOpen: false,
  setDrawerOpen: (open) => set({ drawerOpen: open }),
  split: splitFromStored(read('cxt:split')),
  setSplit: (split) => { write('cxt:split', String(split)); set({ split }); },
}));
