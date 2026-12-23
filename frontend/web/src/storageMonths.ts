/** How far back the months go while the server does not say since when it measures. */
const UNKNOWN = 12;
/** And at most: the list stays one to scroll. */
const MOST = 60;

/** The months whose storage can be read, the newest first, as YYYY-MM in UTC, in which the server counts. `shown` is always one of them. */
export function storageMonths(since: string | null, shown: string, now = new Date()): string[] {
  const months: string[] = [];
  const first = since?.slice(0, 7);
  for (let back = 0; back < (first ? MOST : UNKNOWN); back++) {
    const month = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - back, 1)).toISOString().slice(0, 7);
    if (first && month < first) break;
    months.push(month);
  }
  return months.includes(shown) ? months : [...months, shown].sort().reverse();
}
