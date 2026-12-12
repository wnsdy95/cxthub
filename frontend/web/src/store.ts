// State — Only holds the client UI state.
//
// Authentication state is no longer stored in JS (localStorage/memory token).
// Session tokens exist only as HttpOnly cookies (JS inaccessible), and "logged in" status is determined by the success of the React Query `me` query (cookie as the single source of truth). → The store only holds the screen selection state.
import { create } from 'zustand';
import type { EnterpriseAccessRefusal } from './api';

interface UiState {
  selectedRepositoryId: string | null;
  selectRepository: (id: string | null) => void;
  repositoryDetailsOpen: boolean;
  setRepositoryDetailsOpen: (open: boolean) => void;
  /** The last repository request an Enterprise's Require SSO policy refused, until the person dismisses it. */
  enterpriseAccess: EnterpriseAccessRefusal | null;
  setEnterpriseAccess: (refusal: EnterpriseAccessRefusal | null) => void;
}

/** The width under which the details panel would stand in the way of the repository's content. */
export const NARROW_REPOSITORY = '(max-width: 1000px)';

/**
 * Whether the repository details panel is open: as the person last left it, otherwise open on a wide screen and
 * closed on a narrow one, where it would come before the sessions.
 */
export function repositoryDetailsOpenByDefault(stored: string | null, narrow: boolean): boolean {
  if (stored === 'hidden') return false;
  if (stored === 'visible') return true;
  return !narrow;
}

function readRepositoryDetailsOpen(): boolean {
  let stored: string | null = null;
  try { stored = localStorage.getItem('cxt:repository-details'); } catch {}
  let narrow = false;
  try { narrow = window.matchMedia(NARROW_REPOSITORY).matches; } catch {}
  return repositoryDetailsOpenByDefault(stored, narrow);
}

export const useUiStore = create<UiState>((set) => ({
  selectedRepositoryId: null,
  enterpriseAccess: null,
  setEnterpriseAccess: (refusal) => set({ enterpriseAccess: refusal }),
  selectRepository: (id) => set({ selectedRepositoryId: id }),
  repositoryDetailsOpen: readRepositoryDetailsOpen(),
  setRepositoryDetailsOpen: (open) => {
    try { localStorage.setItem('cxt:repository-details', open ? 'visible' : 'hidden'); } catch {}
    set({ repositoryDetailsOpen: open });
  },
}));
