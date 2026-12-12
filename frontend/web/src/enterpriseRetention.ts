// An enterprise's retention period for session content, as the server answers it, and the rules the settings page
// applies before it asks the server: a whole number of days from MIN to MAX, and whether saving a period deletes more
// than the one that applies now, which needs a confirmation and waits RETENTION_GRACE_DAYS before its first deletion.

export const MIN_ENTERPRISE_RETENTION_DAYS = 30;
export const MAX_ENTERPRISE_RETENTION_DAYS = 3650;
export const RETENTION_GRACE_DAYS = 7;

export interface RetentionHold { repository_id: string; held_by: string; held_at: string }
export interface RetentionRepository { id: string; organization: string; slug: string; hold?: RetentionHold }

export interface RetentionView {
  available: boolean;
  configured: boolean;
  revision?: string;
  days?: number;
  /** The period that applies until effective_at; absent for none. */
  previous_days?: number;
  /** When days starts to delete. */
  effective_at?: string;
  set_at?: string;
  last_run_at?: string;
  last_run_sessions?: number;
  last_run_replaced_reports?: number;
  last_run_failed?: number;
  repositories: RetentionRepository[];
  more_repositories?: boolean;
}

/** What a period would delete at its first run (as_of), counts only. */
export interface RetentionPreview {
  days: number;
  as_of: string;
  cutoff: string;
  sessions: number;
  replaced_reports: number;
  repositories: number;
  held_sessions: number;
  held_repositories: number;
  deletes_more: boolean;
  first_deletion_at: string;
}

export interface RetentionInput { days: number; revision: string; confirm: boolean }

/** The days the field holds, or null when it holds no valid period. */
export function parseEnterpriseRetentionDays(text: string): number | null {
  const value = text.trim();
  if (!/^[0-9]+$/.test(value)) return null;
  const days = Number(value);
  return days >= MIN_ENTERPRISE_RETENTION_DAYS && days <= MAX_ENTERPRISE_RETENTION_DAYS ? days : null;
}

/** The period that deletes at now: days from effective_at on, the previous one before; 0 for none. */
export function retentionDaysAt(view: Pick<RetentionView, 'configured' | 'days' | 'previous_days' | 'effective_at'> | undefined, now: Date): number {
  if (!view?.configured || !view.days) return 0;
  if (!view.effective_at || new Date(view.effective_at).getTime() <= now.getTime()) return view.days;
  return view.previous_days ?? 0;
}

/**
 * Whether saving days deletes more than the period that applies now: a first period, or a shorter one. The server
 * decides again; the page uses it to ask for the confirmation the server requires.
 */
export function retentionDeletesMore(view: RetentionView | undefined, days: number, now: Date): boolean {
  const applies = retentionDaysAt(view, now);
  if (applies !== 0 && days >= applies) return false;
  // Within the grace of a period, one that deletes no more than it keeps its first deletion.
  if (view?.configured && view.days && days >= view.days && view.effective_at && new Date(view.effective_at).getTime() > now.getTime()) return false;
  return true;
}

/** The repository's name as the settings page lists it. */
export function retentionRepositoryName(repository: RetentionRepository): string {
  return `${repository.organization}/${repository.slug || repository.id}`;
}
