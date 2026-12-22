/** Grey lines in the place of rows that are being read. The label is said to a screen reader. */
export function Skeleton({ label, rows = 3 }: { label: string; rows?: number }) {
  return <div className="ds-sk" role="status" aria-label={label}>{Array.from({ length: rows * 2 }, (_, at) => <i key={at} />)}</div>;
}
