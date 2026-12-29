// The Markdown a conversation is drawn with: the part of GitHub's Markdown that
// agents write in their answers. Headings, paragraphs, fenced code, bullet and
// numbered lists (with indented lines and nested lists inside an item), tables,
// quotes and rules; inline bold, italics, code and http(s) links. Raw HTML,
// images and anything else stay literal text. Every scan moves forward, so the
// time it takes grows with the length of the text, however it is written.
import { literalStars } from './literalStars';

export type MarkdownInline =
  | { type: 'text'; text: string }
  | { type: 'strong'; children: MarkdownInline[] }
  | { type: 'em'; children: MarkdownInline[] }
  | { type: 'code'; text: string }
  | { type: 'link'; children: MarkdownInline[]; href: string };

export type MarkdownAlign = 'left' | 'center' | 'right' | null;

/** A list item: its first line and the lines that continue it, then the blocks indented under it. */
export interface MarkdownListItem { children: MarkdownInline[]; blocks?: MarkdownBlock[] }

export type MarkdownBlock =
  | { type: 'paragraph'; children: MarkdownInline[] }
  | { type: 'pre'; text: string; /** What the fence says it holds, as in ```bash. */ language?: string }
  | { type: 'heading'; level: 1 | 2 | 3 | 4 | 5 | 6; children: MarkdownInline[] }
  | { type: 'list'; ordered: boolean; /** The number of the first item, when it is not 1. */ start?: number; items: MarkdownListItem[] }
  | { type: 'table'; align: MarkdownAlign[]; head: MarkdownInline[][]; rows: MarkdownInline[][][] }
  | { type: 'quote'; blocks: MarkdownBlock[] }
  | { type: 'rule' };

type MarkdownPresentation = MarkdownBlock[];

const URL_TERMINATOR_RE = /[)\s]/;
const HEADING_RE = /^(#{1,6})\s+(.*)$/;
const UNORDERED_LIST_RE = /^\s*[-*]\s+/;
const ORDERED_LIST_RE = /^\s*(\d{1,9})[.)]\s+/;
const QUOTE_RE = /^ {0,3}> ?/;
const RULE_RE = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
const LEADING_SPACE_RE = /^\s*/;
const FENCE_LANGUAGE_RE = /^\s*```([\w+-]+)\s*$/;
const WORD_RE = /[\p{L}\p{N}_]/u;
const SPACE_RE = /\s/;
const ASCII_WORD_RE = /[A-Za-z0-9]/;
// How deep inline marks nest (bold in a link label, code in bold), and how deep quotes and lists nest.
const INLINE_DEPTH = 2;
const BLOCK_DEPTH = 6;

function inner(text: string, depth: number): MarkdownInline[] {
  return depth < INLINE_DEPTH ? parseInline(text, depth + 1) : [{ type: 'text', text }];
}

function parseInline(text: string, depth = 0): MarkdownInline[] {
  const parts: MarkdownInline[] = [];
  let lastIndex = 0;
  let cursor = 0;
  // The first of each delimiter at or after the place it was last looked for from.
  let nextStar = -1;
  let nextUnderscore = -1;
  let nextBacktick = -1;
  let nextBracket = -1;
  let nextUrlTerminator = -1;
  // A single star inside a word or a product, as in n*n, closes nothing.
  const star = (from: number) => {
    if (nextStar < from) {
      nextStar = text.indexOf('*', from);
      while (nextStar > 0 && ASCII_WORD_RE.test(text[nextStar - 1]) && ASCII_WORD_RE.test(text[nextStar + 1] ?? '')) nextStar = text.indexOf('*', nextStar + 1);
      if (nextStar < 0) nextStar = text.length;
    }
    return nextStar;
  };
  // Italics may not start or end with a space, so that "a * b * c" stays as it is.
  const emphasis = (start: number, end: number) => end > start && end < text.length && !SPACE_RE.test(text[start]) && !SPACE_RE.test(text[end - 1]);
  while (cursor < text.length) {
    const marker = text[cursor];
    let token: MarkdownInline | undefined;
    let tokenEnd = cursor;
    if (marker === '*' && text[cursor + 1] === '*') {
      const contentStart = cursor + 2;
      const close = star(contentStart);
      if (close > contentStart && text[close + 1] === '*' && !literalStars(text, cursor, close, 2)) {
        token = { type: 'strong', children: inner(text.slice(contentStart, close), depth) };
        tokenEnd = close + 2;
      }
    } else if (marker === '*') {
      const contentStart = cursor + 1;
      const close = star(contentStart);
      if (emphasis(contentStart, close) && text[close + 1] !== '*' && !literalStars(text, cursor, close, 1)) {
        token = { type: 'em', children: inner(text.slice(contentStart, close), depth) };
        tokenEnd = close + 1;
      }
    } else if (marker === '_') {
      // An underscore inside a word, as in snake_case_names, is no mark.
      const contentStart = cursor + 1;
      if (cursor === 0 || !WORD_RE.test(text[cursor - 1])) {
        if (nextUnderscore < contentStart) {
          nextUnderscore = text.indexOf('_', contentStart);
          if (nextUnderscore < 0) nextUnderscore = text.length;
        }
        const close = nextUnderscore;
        if (emphasis(contentStart, close) && (close + 1 === text.length || !WORD_RE.test(text[close + 1]))) {
          token = { type: 'em', children: inner(text.slice(contentStart, close), depth) };
          tokenEnd = close + 1;
        }
      }
    } else if (marker === '`') {
      const contentStart = cursor + 1;
      if (nextBacktick < contentStart) {
        nextBacktick = text.indexOf('`', contentStart);
        if (nextBacktick < 0) nextBacktick = text.length;
      }
      if (nextBacktick > contentStart && nextBacktick < text.length) {
        token = { type: 'code', text: text.slice(contentStart, nextBacktick) };
        tokenEnd = nextBacktick + 1;
      }
    } else if (marker === '[') {
      const labelStart = cursor + 1;
      if (nextBracket < labelStart) {
        nextBracket = text.indexOf(']', labelStart);
        if (nextBracket < 0) nextBracket = text.length;
      }
      if (nextBracket > labelStart && text[nextBracket + 1] === '(') {
        const hrefStart = nextBracket + 2;
        const contentStart = text.startsWith('https://', hrefStart) ? hrefStart + 8
          : text.startsWith('http://', hrefStart) ? hrefStart + 7 : -1;
        if (contentStart >= 0) {
          if (nextUrlTerminator < contentStart) {
            nextUrlTerminator = contentStart;
            while (nextUrlTerminator < text.length && !URL_TERMINATOR_RE.test(text[nextUrlTerminator])) nextUrlTerminator++;
          }
          if (nextUrlTerminator > contentStart && text[nextUrlTerminator] === ')') {
            token = { type: 'link', children: inner(text.slice(labelStart, nextBracket), depth), href: text.slice(hrefStart, nextUrlTerminator) };
            tokenEnd = nextUrlTerminator + 1;
          }
        }
      }
    }
    if (token) {
      if (cursor > lastIndex) parts.push({ type: 'text', text: text.slice(lastIndex, cursor) });
      parts.push(token);
      cursor = tokenEnd;
      lastIndex = tokenEnd;
    } else {
      cursor++;
    }
  }
  if (lastIndex < text.length) parts.push({ type: 'text', text: text.slice(lastIndex) });
  return parts;
}

interface ListMarker { ordered: boolean; indent: number; prefix: number; number: number }

function listMarker(line: string): ListMarker | undefined {
  if (RULE_RE.test(line)) return undefined;
  const unordered = line.match(UNORDERED_LIST_RE);
  if (unordered) return { ordered: false, indent: indentOf(line), prefix: unordered[0].length, number: 1 };
  const ordered = line.match(ORDERED_LIST_RE);
  if (ordered) return { ordered: true, indent: indentOf(line), prefix: ordered[0].length, number: Number(ordered[1]) };
  return undefined;
}

function indentOf(line: string): number {
  return line.match(LEADING_SPACE_RE)![0].length;
}

function fence(line: string): boolean {
  return line.trimStart().startsWith('```');
}

/** The cells of a table row: split at each | that no backslash escapes, without the outer ones. */
function tableCells(line: string): string[] {
  const cells: string[] = [];
  let cell = '';
  for (let at = 0; at < line.length; at++) {
    const char = line[at];
    if (char === '\\' && line[at + 1] === '|') {
      cell += '|';
      at++;
    } else if (char === '|') {
      cells.push(cell);
      cell = '';
    } else cell += char;
  }
  cells.push(cell);
  if (cells.length > 1 && cells[0].trim() === '') cells.shift();
  if (cells.length > 1 && cells[cells.length - 1].trim() === '') cells.pop();
  return cells.map(value => value.trim());
}

const DELIMITER_CELL_RE = /^:?-+:?$/;

/** The alignment of each column when the line below a header row is its delimiter row, as |---|:---:|. */
function tableDelimiter(header: string, line: string | undefined): MarkdownAlign[] | undefined {
  if (line === undefined || !header.includes('|') || !line.includes('-')) return undefined;
  const cells = tableCells(line);
  if (!cells.every(cell => DELIMITER_CELL_RE.test(cell)) || cells.length !== tableCells(header).length) return undefined;
  return cells.map(cell => (cell.startsWith(':') && cell.endsWith(':') ? 'center' : cell.endsWith(':') ? 'right' : cell.startsWith(':') ? 'left' : null));
}

function startsBlock(lines: readonly string[], at: number): boolean {
  const line = lines[at];
  return fence(line) || HEADING_RE.test(line) || RULE_RE.test(line) || listMarker(line) !== undefined || QUOTE_RE.test(line)
    || tableDelimiter(line, lines[at + 1]) !== undefined;
}

function dedent(line: string, width: number): string {
  return line.slice(Math.min(width, indentOf(line)));
}

function parseBlocks(lines: readonly string[], depth: number): MarkdownPresentation {
  const blocks: MarkdownPresentation = [];
  let lineIndex = 0;
  while (lineIndex < lines.length) {
    const line = lines[lineIndex];
    if (fence(line)) {
      const content: string[] = [];
      const language = FENCE_LANGUAGE_RE.exec(line)?.[1];
      lineIndex++;
      while (lineIndex < lines.length && !fence(lines[lineIndex])) content.push(lines[lineIndex++]);
      if (lineIndex < lines.length) lineIndex++;
      blocks.push({ type: 'pre', text: content.join('\n'), ...(language ? { language } : {}) });
      continue;
    }
    const heading = line.match(HEADING_RE);
    if (heading) {
      blocks.push({ type: 'heading', level: heading[1].length as 1 | 2 | 3 | 4 | 5 | 6, children: parseInline(heading[2]) });
      lineIndex++;
      continue;
    }
    if (RULE_RE.test(line)) {
      blocks.push({ type: 'rule' });
      lineIndex++;
      continue;
    }
    const align = tableDelimiter(line, lines[lineIndex + 1]);
    if (align) {
      const row = (source: string) => align.map((_, column) => parseInline(tableCells(source)[column] ?? ''));
      const head = row(line);
      const rows: MarkdownInline[][][] = [];
      lineIndex += 2;
      while (lineIndex < lines.length && lines[lineIndex].trim() !== '' && lines[lineIndex].includes('|')) rows.push(row(lines[lineIndex++]));
      blocks.push({ type: 'table', align, head, rows });
      continue;
    }
    if (QUOTE_RE.test(line)) {
      const content: string[] = [];
      while (lineIndex < lines.length && QUOTE_RE.test(lines[lineIndex])) content.push(lines[lineIndex++].replace(QUOTE_RE, ''));
      blocks.push({ type: 'quote', blocks: depth < BLOCK_DEPTH ? parseBlocks(content, depth + 1) : [{ type: 'paragraph', children: parseInline(content.join('\n')) }] });
      continue;
    }
    const marker = listMarker(line);
    if (marker) {
      lineIndex = parseList(lines, lineIndex, marker, depth, blocks);
      continue;
    }
    if (line.trim() === '') {
      lineIndex++;
      continue;
    }
    const content = [line];
    lineIndex++;
    while (lineIndex < lines.length && lines[lineIndex].trim() !== '' && !startsBlock(lines, lineIndex)) content.push(lines[lineIndex++]);
    blocks.push({ type: 'paragraph', children: parseInline(content.join('\n')) });
  }
  return blocks;
}

/**
 * A list from the line at `start`, pushed to `blocks`; gives the line after it. An item takes the lines indented under
 * it: those right after its first line continue its text, and from the first block or blank line on they are blocks
 * of their own, as a nested list. A blank line between items keeps the list going.
 */
function parseList(lines: readonly string[], start: number, first: ListMarker, depth: number, blocks: MarkdownPresentation): number {
  const { ordered, indent: base } = first;
  const items: MarkdownListItem[] = [];
  const sibling = (marker: ListMarker | undefined) => marker !== undefined && marker.ordered === ordered && marker.indent <= base + 1;
  let lineIndex = start;
  while (lineIndex < lines.length) {
    const marker = listMarker(lines[lineIndex]);
    if (!marker || (items.length > 0 && !sibling(marker))) break;
    const text = [lines[lineIndex].slice(marker.prefix)];
    const child: string[] = [];
    lineIndex++;
    while (lineIndex < lines.length) {
      const line = lines[lineIndex];
      if (line.trim() === '') {
        let next = lineIndex;
        while (next < lines.length && lines[next].trim() === '') next++;
        if (next < lines.length && indentOf(lines[next]) > base && !sibling(listMarker(lines[next]))) {
          for (; lineIndex < next; lineIndex++) child.push('');
          continue;
        }
        break;
      }
      if (indentOf(line) <= base || sibling(listMarker(line))) break;
      const dedented = dedent(line, marker.prefix);
      if (child.length === 0 && !startsBlock([dedented, dedent(lines[lineIndex + 1] ?? '', marker.prefix)], 0)) text.push(line.trim());
      else child.push(dedented);
      lineIndex++;
    }
    const nested = child.length === 0 ? undefined
      : depth < BLOCK_DEPTH ? parseBlocks(child, depth + 1) : [{ type: 'paragraph' as const, children: parseInline(child.join('\n')) }];
    items.push({ children: parseInline(text.join('\n')), ...(nested?.length ? { blocks: nested } : {}) });
    if (lineIndex < lines.length && lines[lineIndex].trim() === '') {
      let next = lineIndex;
      while (next < lines.length && lines[next].trim() === '') next++;
      if (next < lines.length && sibling(listMarker(lines[next]))) {
        lineIndex = next;
        continue;
      }
      break;
    }
  }
  blocks.push({ type: 'list', ordered, ...(ordered && first.number !== 1 ? { start: first.number } : {}), items });
  return lineIndex;
}

export function parseMarkdownPresentation(text: string): MarkdownPresentation {
  return parseBlocks(text.split('\n'), 0);
}
