/**
 * Grey lines in the place of rows that are being read. The label is said to a screen reader; a part of a page that
 * says itself that it is being read goes without one.
 */
export function Skeleton({ label, rows = 3 }: { label?: string; rows?: number }) {
  return (
    <div className="ds-sk" {...(label ? { role: 'status', 'aria-label': label } : { 'aria-hidden': true })}>
      {Array.from({ length: rows * 2 }, (_, at) => <i key={at} />)}
    </div>
  );
}
