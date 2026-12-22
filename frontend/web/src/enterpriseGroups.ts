import type { User } from './types';

/** What a group of the identity provider gives: membership of an organization, and of one of its teams. */
export interface GroupMapping { id: string; group_id: string; organization_id: string; team_id?: string; team_name?: string; created_at: string }

export interface IdentityGroup { id: string; display_name: string; /** A group of the identity provider, or a GitHub team. */ source: 'scim' | 'github'; mappings: GroupMapping[] }

export const GROUP_CAUSES = ['members', 'group_deleted', 'mapping_created', 'mapping_removed', 'identity', 'organization_restored', 'source_lost', 'account_unlinked'] as const;

/** A change of a group or a mapping that gave or ended access, and how far its undo came. */
export interface GroupChange {
  id: string;
  group_name: string;
  cause: (typeof GROUP_CAUSES)[number];
  created_at: string;
  given: number;
  ended: number;
  /** People still wait for it to take effect; it cannot be undone yet. */
  pending: boolean;
  undo_started_at?: string;
  undo_total: number;
  undo_left: number;
  undone_at?: string;
}

/** Someone whose role was changed by hand and who then left the last group that gave the membership. */
export interface GroupStay {
  organization_id: string; team_id?: string; team_name?: string; user_id: string; role: string; group_name: string; left_at: string;
  user?: Pick<User, 'username'>;
}

/** What the server knows of reading the mapped GitHub teams of an organization. */
export interface GitHubSource {
  organization_id: string; read_at: string; lost_at?: string; ended_at?: string;
  lost_reason?: 'disconnected' | 'suspended' | 'removed' | 'refused' | 'unreachable';
}

/** Someone who left an organization by themselves. */
export interface GroupLeaver { organization_id: string; user_id: string; left_at: string; user?: Pick<User, 'username'> }

/** Someone who has access through GitHub teams only and whom the identity provider has not named. */
export interface UnprovisionedPerson { user_id: string; organization_ids: string[]; user?: Pick<User, 'username'> }

export interface GroupsView {
  available: boolean; groups: IdentityGroup[]; changes: GroupChange[]; stays: GroupStay[];
  /** A server from before GitHub teams sends none of these. */
  sources?: GitHubSource[]; leavers?: GroupLeaver[]; unprovisioned?: UnprovisionedPerson[]; unprovisioned_total?: number;
}

/** When the access of GitHub teams that cannot be read ends: seven days after they were lost. Null while they are read. */
export function githubAccessEnds(source: GitHubSource): string | null {
  return source.lost_at ? new Date(Date.parse(source.lost_at) + 7 * 86_400_000).toISOString() : null;
}

/** What a mapping would change, in people. */
export interface GroupPreview { joining: number; members: number; waiting: number; losing: number; losing_team: number; teams_by_hand: number }

/** What one request of an undo did. `total` and `left` are of the whole undo. */
export interface GroupRestored { organizations: number; teams: number; already: number; deactivated: number; gone: number; not_owned: number; total: number; left: number; more: boolean }

/** What the undo of a change offers now. */
export type UndoState = 'none' | 'waiting' | 'ready' | 'started' | 'done';

export function undoState(change: GroupChange): UndoState {
  if (change.undone_at) return 'done';
  if (change.undo_started_at) return 'started';
  if (change.ended === 0) return 'none';
  return change.pending ? 'waiting' : 'ready';
}

/** An undo's answers so far, as one: counts add up, and what is left is what the last answer said. */
export function addRestored(sum: GroupRestored | null, next: GroupRestored): GroupRestored {
  if (!sum) return next;
  return {
    ...next, organizations: sum.organizations + next.organizations, teams: sum.teams + next.teams,
    already: sum.already + next.already, deactivated: sum.deactivated + next.deactivated, gone: sum.gone + next.gone,
  };
}

/**
 * Restores what a change ended. A large undo takes many requests: each does a part and says whether there is more.
 * The server keeps how far it came, so after a reload the same call goes on.
 */
export async function restoreAll(request: () => Promise<GroupRestored>, onStep: (sum: GroupRestored) => void): Promise<GroupRestored> {
  let sum: GroupRestored | null = null;
  do {
    sum = addRestored(sum, await request());
    onStep(sum);
  } while (sum.more);
  return sum;
}
