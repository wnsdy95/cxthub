// The retention period of replaced session reports, as a manager types it in the repository settings: an empty field
// keeps them with no time limit (0 to the server), otherwise a whole number of days from 1 to MAX_RETENTION_DAYS.

export const MAX_RETENTION_DAYS = 3650;

/** The days the field holds, 0 for an empty field, or null when it holds no valid period. */
export function parseRetentionDays(text: string): number | null {
  const value = text.trim();
  if (value === '') return 0;
  if (!/^[0-9]+$/.test(value)) return null;
  const days = Number(value);
  return days >= 1 && days <= MAX_RETENTION_DAYS ? days : null;
}

/** The field's text for a stored period: empty for none. */
export function retentionDaysText(days: number | undefined): string {
  return days && days > 0 ? String(days) : '';
}
