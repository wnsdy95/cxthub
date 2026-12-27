// Stars in a message that are no Markdown mark. It is a file of its own, so that a search result, which is drawn before
// any conversation is, does not load the reader of whole messages.
const FACTOR_END_RE = /[A-Za-z0-9)\]]/;
const FACTOR_START_RE = /[A-Za-z0-9_([-]/;
const WORD_RE = /[\p{L}\p{N}_]/u;
const SPACE_RE = /\s/;

/**
 * Whether the one or two stars at `open` and those at `close` are typed as such and are no pair of marks: products and
 * powers, as in 4*k*(k+1) and 2**3 + x**2, or file patterns, as in src/*.ts, a-*, b-* and src/**\/x. A letter of another script
 * before a star says nothing: Chinese and Japanese put no space before a mark.
 */
export function literalStars(text: string, open: number, close: number, width: 1 | 2): boolean {
  const before = text[text[open - 1] === '*' ? open - 2 : open - 1] ?? '';
  const after = text[open + width] ?? '';
  const last = text[close - 1] ?? '';
  const next = text[close + width] ?? '';
  if (FACTOR_END_RE.test(before) && FACTOR_START_RE.test(after)) {
    return SPACE_RE.test(last) || (FACTOR_END_RE.test(last) && FACTOR_START_RE.test(next));
  }
  if (width === 2) return before === '/' && after === '/';
  if (after === ',' || after === ';' || (before === '/' && !WORD_RE.test(after))) return true;
  // *.ts and */users/*, but not a path in italics.
  return (after === '.' || after === '/') && (!WORD_RE.test(last) || WORD_RE.test(next) || next === '.' || next === '/' || SPACE_RE.test(text.slice(open, close)));
}
