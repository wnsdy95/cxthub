// That the reader closed the notice of a planned maintenance. It counts for that one: another start is another notice.
import type { PlannedWindow } from './maintenance';

const KEY = 'cxt.maintenanceNotice';
const named = ({ start }: PlannedWindow) => new Date(start).toISOString();

export function maintenanceNoticeClosed(window: PlannedWindow): boolean {
  try { return localStorage.getItem(KEY) === named(window); } catch { return false; }
}

export function closeMaintenanceNotice(window: PlannedWindow): void {
  try { localStorage.setItem(KEY, named(window)); } catch { /* it comes back with the next page load */ }
}
