// The summary cxt keeps at a commit is a text for tools. Where the tool wrote no summary of its own, or the talk went on
// after one, cxt adds a digest: what was asked and what was answered, under headings of its own. Here those headings are
// taken for what they are, so that the page can say them in the reader's language. The names are written in
// cli/internal/domain/entities.go, and read again in backend/internal/domain/carried_summary.go.

/** The digest that stands for a summary the tool did not write. */
const FALLBACK = 'Conversation digest (extractive fallback; provider compaction summary unavailable):';
/** The digest that follows the summary the tool wrote. */
const AFTER = 'Conversation after the summary above:';
/** Written by cxt alone, between the two. */
const MARKER = '[cxt conversation delta v1]';
const ASKED = 'Recent user intent:', ANSWERED = 'Recent assistant outcomes:';

/** A part of a summary: a text as it was written, or one of the headings cxt sets. */
export type SummaryPart = { heading: 'after' | 'asked' | 'answered' } | { text: string };

/** The digest's own lines: each heading once, in its order, after an empty line. An entry begins with a dash, so the same words said by somebody are text. */
function digestParts(lines: string[]): SummaryPart[] {
  const parts: SummaryPart[] = [], headings: [string, 'asked' | 'answered'][] = [[ASKED, 'asked'], [ANSWERED, 'answered']];
  let text: string[] = [], next = 0;
  const close = () => {
    if (text.some((line) => line.trim())) parts.push({ text: text.join('\n').trim() });
    text = [];
  };
  lines.forEach((line, at) => {
    const found = lines[at - 1]?.trim() || at === 0 ? -1 : headings.findIndex(([name], place) => place >= next && line.trimEnd() === name);
    if (found < 0) { text.push(line); return; }
    close();
    parts.push({ heading: headings[found]![1] });
    next = found + 1;
  });
  close();
  // A heading with nothing under it says nothing.
  return parts.filter((part, at) => 'text' in part || 'text' in (parts[at + 1] ?? {}));
}

export function summaryParts(summary: string): SummaryPart[] {
  const lines = summary.trim().split(/\r?\n/);
  const digestAt = (at: number) => lines[at]?.trim() === FALLBACK || lines[at]?.trim() === AFTER;
  // An entry of the digest is one line, so the last line that is the marker is the one cxt wrote.
  const marker = lines.reduce((last, line, at) => line.trim() === MARKER && digestAt(at + 1) ? at : last, -1);
  if (marker < 0 && !digestAt(0)) return summary.trim() ? [{ text: summary.trim() }] : [];
  const before = lines.slice(0, Math.max(marker, 0)).join('\n').trim();
  const digest = digestParts(lines.slice(marker + 2));
  if (!before) return digest;
  return digest.length ? [{ text: before }, { heading: 'after' }, ...digest] : [{ text: before }];
}
