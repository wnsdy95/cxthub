// Deleted repositories, organizations and enterprises that wait: what GET /deletions lists, and what a person can do
// with one now. The server decides again; this says why a button cannot be used before it is pressed.
import { ApiError } from './api';
import type { MsgKey } from './i18n';

export type DeletedKind = 'repository' | 'organization' | 'enterprise';
export interface DeletionName { id: string; kind: DeletedKind; name: string; /** Another took it: a restore needs a new one. */ taken: boolean }
export interface DeletionPerson { user_id: string; username: string; name: string; role: string }
/** A plan that comes back with a restore before `until`; null is a grant without an end. */
export interface DeletionPlan {
  kind: DeletedKind;
  name: string;
  tier: 'basic' | 'pro' | 'enterprise';
  until: string | null;
  /** The automatic payment goes on when everybody comes back, the next one at `until`. */
  renews: boolean;
  /** The account that pays, when leaving it out ends the renewal. */
  renews_with?: string;
  /** It is not renewed because the account that pays has no access any more. */
  payer_gone?: boolean;
}
export interface Deletion {
  id: string;
  kind: DeletedKind;
  subject_id: string;
  /** What is typed to delete it for good. */
  name: string;
  deleted_by: string;
  deleted_at: string;
  state: 'waiting' | 'finalizing';
  /** Deleted before members and settings were kept: only the content comes back. */
  bare: boolean;
  parent_deleted: boolean;
  names: DeletionName[];
  people: DeletionPerson[];
  holds: { repository_id: string; enterprise_id: string }[];
  final_from: string;
  final_by: string;
  storage_counted: boolean;
  can_delete_for_good: boolean;
  access_refused: boolean;
  can_release_holds: boolean;
  email_refused: boolean;
  plans: DeletionPlan[];
}
export interface DeletionRestored { kind: DeletedKind; subject_id: string; left_out: Record<string, number> }

/** Why it cannot be restored now, or undefined when it can. */
export type RestoreBlock = 'finalizing' | 'access' | 'parent';
export function restoreBlock(deletion: Deletion): RestoreBlock | undefined {
  if (deletion.state === 'finalizing') return 'finalizing';
  if (deletion.access_refused) return 'access';
  return deletion.parent_deleted ? 'parent' : undefined;
}

/** Why it cannot be deleted for good now, or undefined when it can. The reason that lasts longest comes first. */
export type FinalBlock = RestoreBlock | 'right' | 'held' | 'early';
export function finalBlock(deletion: Deletion, now: number): FinalBlock | undefined {
  const blocked = restoreBlock(deletion);
  if (blocked) return blocked;
  if (!deletion.can_delete_for_good) return 'right';
  if (deletion.holds.length > 0) return 'held';
  // A time that cannot be read is not a time that has passed.
  return now >= Date.parse(deletion.final_from) ? undefined : 'early';
}

/**
 * An organization or enterprise comes back with an owner. A repository may have its owners in the space it belongs to,
 * which the list does not name, so there the server decides.
 */
export function ownerStays(deletion: Deletion, without: ReadonlySet<string>): boolean {
  return deletion.kind === 'repository' || deletion.people.length === 0
    || deletion.people.some((person) => person.role === 'owner' && !without.has(person.user_id));
}

/** What becomes of a plan's automatic payment when these people are left out. */
export type PlanPayment = 'renews' | 'ends' | 'payerGone' | 'payerLeftOut';
export function planPayment(plan: DeletionPlan, without: ReadonlySet<string>): PlanPayment {
  if (!plan.renews) return plan.payer_gone ? 'payerGone' : 'ends';
  return plan.renews_with && without.has(plan.renews_with) ? 'payerLeftOut' : 'renews';
}

/** Until when every plan still comes back, or undefined when none of them ends. */
export const plansUntil = (deletion: Deletion): string | undefined =>
  deletion.plans.flatMap((plan) => plan.until ?? []).sort((a, b) => Date.parse(a) - Date.parse(b))[0];

/** Whether a plan is of what was deleted itself, not of something inside it. */
export const ownPlan = (deletion: Pick<Deletion, 'kind'>, plan: Pick<DeletionPlan, 'kind'>): boolean => plan.kind === deletion.kind;

/** Every name that another took needs a new one. */
export const namesReady = (deletion: Deletion, names: Readonly<Record<string, string>>): boolean =>
  deletion.names.every((name) => !name.taken || Boolean(names[name.id]?.trim()));

/** The new names to send: only of what is still taken. */
export const chosenNames = (deletion: Deletion, names: Readonly<Record<string, string>>): Record<string, string> =>
  Object.fromEntries(deletion.names.filter((name) => name.taken).map((name) => [name.id, (names[name.id] ?? '').trim()]));

/**
 * Which new names a refusal for a taken name is about, after the list was read again: one that nobody was asked about
 * yet, or the only one that was sent. The server does not say which of several it is; then this is empty.
 */
export function refusedNames(deletion: Deletion, sent: Readonly<Record<string, string>>): string[] {
  const unasked = deletion.names.filter((name) => name.taken && !Object.hasOwn(sent, name.id)).map((name) => name.id);
  if (unasked.length > 0) return unasked;
  const asked = Object.keys(sent);
  return asked.length === 1 ? asked : [];
}

/**
 * Whether a restore left out something the person did not ask for. The counts do not say whose rows they are, so once
 * people were taken out only the GitHub connections, which belong to nobody, tell it.
 */
export const leftOutUnasked = (restored: DeletionRestored, takenOut: number): boolean =>
  Object.entries(restored.left_out ?? {}).some(([table, count]) => count > 0 && (takenOut === 0 || table === 'github_binding'));

const ERRORS: Record<string, MsgKey> = {
  deletion_too_early: 'deletions.errorEarly',
  deletion_held: 'deletions.errorHeld',
  deletion_parent: 'deletions.errorParent',
  deletion_decided: 'deletions.errorDecided',
  deletion_name_taken: 'deletions.errorNameTaken',
  deletion_no_owner: 'deletions.errorNoOwner',
  validation: 'deletions.errorName',
};
/** The sentence for a refusal of these requests, or undefined for an error any page can have. */
export const deletionErrorKey = (error: unknown): MsgKey | undefined => error instanceof ApiError && Object.hasOwn(ERRORS, error.code) ? ERRORS[error.code] : undefined;
