#!/usr/bin/env node
// Checks that the app's styles are made of the design system's tokens, so that a raw color, size, duration, easing,
// weight or stacking number, a breakpoint of its own or a primitive (--ref-*) cannot come back. No dependencies.
//
//   npm run check:styles
//
// Read: every sheet in src/ui, and the inline styles and drawings in the components. It follows scripts/layers.mjs of
// the design system. Not raw: 0, percentages, fr, viewport units, unitless numbers, a query at a breakpoint of
// design-system/tokens.css, and a container query at one of its layout widths. A drawing's geometry (SVG attributes other than its colors) is not a style.
//
// Nor may a grid's column grow with its content: without minmax(0, ...) one long word (a path, a name, an address) makes
// the column, and with it the whole page, wider than a phone.
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const COLOR_WORDS = 'white|black|red|green|blue|yellow|orange|purple|pink|gray|grey|brown|cyan|magenta|silver|gold|navy|teal|maroon|lime|aqua|olive';
const RAW = [
  [/#[0-9a-f]{3,8}\b/i, 'color'],
  [/\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix)\(/i, 'color'],
  [new RegExp(`(?<![\\w-])(?:${COLOR_WORDS})(?![\\w-])`, 'i'), 'color'],
  [/(?<![\w.#-])-?(?!0(?:\.0+)?(?:px|m?s)\b)\d*\.?\d+(?:px|pt|em|rem|ch|ex|lh|rlh|cm|mm|in)\b/i, 'size'],
  [/(?<![\w.#-])(?!0m?s\b)\d*\.?\d+m?s\b/i, 'duration'],
  [/\bcubic-bezier\(|\bsteps\(|(?<![\w-])(?:ease|ease-in|ease-out|ease-in-out|linear)(?![\w-])/i, 'easing'],
];

function rawIn(value) {
  // Strings, urls and token names are not values.
  const bare = value.replace(/var\(--[\w-]+/g, 'x').replace(/"[^"]*"|'[^']*'/g, 'x').replace(/url\([^)]*\)/g, 'x');
  for (const [pattern, kind] of RAW) { const hit = bare.match(pattern); if (hit) return [kind, hit[0]]; }
  return null;
}
const blank = (text) => text.replace(/[^\n]/g, ' ');
const lineOf = (text, index) => text.slice(0, index).split('\n').length;

/** The names tokens.css defines, the widths it lists as breakpoints, and those a part of the page may have. */
export function readTokens(css) {
  const names = new Set([...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/(?<=[{;]\s*)--([\w-]+)\s*:/g)].map((match) => match[1]));
  const widths = new Set([...css.matchAll(/--(?:layout-)?breakpoint[\w-]*:\s*(\d+px)|\(max-width:\s*(\d+px)\)/g)].map((match) => match[1] ?? match[2]));
  const boxes = new Set([...css.matchAll(/--layout-width-\d+:\s*var\(--ref-size-(\d+)\)/g)].map((match) => `${match[1]}px`));
  return { names, widths, boxes };
}

/** What is wrong with one sheet, one line each. `locals` are the properties the app sets for itself. */
export function sheetProblems(text, { names, widths, boxes }, locals = new Set()) {
  const found = [];
  const clean = text.replace(/\/\*[\s\S]*?\*\//g, blank);
  for (const match of clean.matchAll(/(?<=[{;]\s*)display\s*:\s*(?:inline-)?grid\b/g)) {
    const rule = clean.slice(clean.lastIndexOf('{', match.index) + 1, clean.indexOf('}', match.index));
    if (!/grid-template(?:-columns|-areas)?\s*:|grid-auto-flow\s*:|place-(?:items|content)\s*:/.test(rule)) found.push([lineOf(text, match.index), 'a grid without columns grows with its longest word: add grid-template-columns: minmax(0, 1fr)']);
  }
  for (const match of clean.matchAll(/(?<=[{;]\s*)grid-template(?:-columns)?\s*:\s*([^;{}]+)/g)) {
    const track = match[1].replace(/minmax\((?:[^()]|\((?:[^()]|\([^()]*\))*\))*\)/g, '').match(/\d*\.?\d+fr\b/);
    if (track) found.push([lineOf(text, match.index), `a column of ${track[0]} grows with its longest word: write minmax(0, ${track[0]})`]);
  }
  for (const match of clean.matchAll(/--ref-[\w-]+/g)) found.push([lineOf(text, match.index), `names the primitive ${match[0]}`]);
  for (const match of clean.matchAll(/@(media|container)([^{]*)\{/g)) {
    for (const [width] of match[2].matchAll(/\d+(?:\.\d+)?(?:px|em|rem)/g)) {
      if (!widths.has(width) && !(match[1] === 'container' && boxes.has(width))) found.push([lineOf(text, match.index), `a query at ${width}, which is no breakpoint of tokens.css`]);
    }
  }
  for (const match of clean.matchAll(/(?<=[{;]\s*)([\w-]+)\s*:\s*([^;{}]+)(?=[;}])/g)) {
    const [property, value] = [match[1], match[2].trim()]; const line = lineOf(text, match.index);
    if (property === 'unicode-range') continue;
    const raw = rawIn(value);
    if (raw) found.push([line, `raw ${raw[0]} ${raw[1]} in ${property}: ${value}`]);
    if (/^(?:font-weight|z-index)$/.test(property) && /^-?[1-9]/.test(value)) found.push([line, `raw number in ${property}: ${value}`]);
    if (property === 'line-height' && /^\d/.test(value) && value !== '0' && value !== '1') found.push([line, `raw number in line-height: ${value}`]);
    if (property.startsWith('--') && names.has(property.slice(2)) && !(property.startsWith('--lane-') && value === `var(${property}-on-ink)`)) found.push([line, `redefines the token ${property}`]);
    for (const [, name] of value.matchAll(/var\(--([\w-]+)/g)) if (!name.startsWith('ref-') && !names.has(name) && !locals.has(name)) found.push([line, `--${name} is not a token`]);
  }
  return found;
}

/** What is wrong with the inline styles and the drawings of one component. */
export function componentProblems(text, { names }, locals = new Set()) {
  const found = [];
  const clean = text.replace(/\/\*[\s\S]*?\*\//g, blank).replace(/(^|\s)\/\/[^\n]*/g, blank);
  for (const match of clean.matchAll(/--ref-[\w-]+/g)) found.push([lineOf(text, match.index), `names the primitive ${match[0]}`]);
  for (const match of clean.matchAll(/\sstyle=\{\{([^{}]*)\}\}/g)) {
    for (const [, value] of match[1].matchAll(/:\s*(?:'([^']*)'|"[^"]*")/g)) {
      const raw = value && rawIn(value);
      if (raw) found.push([lineOf(text, match.index), `raw ${raw[0]} ${raw[1]} in an inline style`]);
    }
    if (/\b(?:fontSize|lineHeight|fontWeight|padding\w*|margin\w*|gap|zIndex|borderRadius)\s*:\s*-?[1-9.]/.test(match[1])) found.push([lineOf(text, match.index), `raw number in an inline style: ${match[1].trim()}`]);
  }
  for (const match of clean.matchAll(/\s(fill|stroke|stopColor|floodColor|color)=(?:"([^"]*)"|\{'([^']*)'\})/g)) {
    const value = match[2] ?? match[3];
    if (!/^(?:none|currentColor|transparent|inherit|url\(#[\w-]+\)|var\(--[\w-]+\))$/.test(value)) found.push([lineOf(text, match.index), `raw color in ${match[1]}="${value}"`]);
  }
  for (const [, name] of clean.matchAll(/var\(--([\w-]+)\)/g)) if (!name.startsWith('ref-') && !names.has(name) && !locals.has(name)) found.push([0, `--${name} is not a token`]);
  return found;
}

function files(dir, wanted) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const at = path.join(dir, entry.name);
    return entry.isDirectory() ? files(at, wanted) : wanted.test(entry.name) ? [at] : [];
  });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const root = fileURLToPath(new URL('..', import.meta.url));
  const tokens = readTokens(readFileSync(path.join(root, 'design-system/tokens.css'), 'utf8'));
  // The typefaces' own sheets hold their weights and ranges; nothing else is left out.
  const sheets = files(path.join(root, 'src'), /\.css$/).filter((file) => !/^fonts(?:\.css$|[\\/])/.test(path.relative(path.join(root, 'src'), file)));
  const components = files(path.join(root, 'src'), /\.tsx?$/);
  const locals = new Set();
  for (const file of [...sheets, ...components]) for (const [, name] of readFileSync(file, 'utf8').matchAll(/(?<!var\()--([\w-]+)['"]?\s*[:,\]]/g)) locals.add(name);
  const lines = [];
  for (const file of sheets) for (const [line, message] of sheetProblems(readFileSync(file, 'utf8'), tokens, locals)) lines.push(`${path.relative(root, file)}:${line}  ${message}`);
  for (const file of components) for (const [line, message] of componentProblems(readFileSync(file, 'utf8'), tokens, locals)) lines.push(`${path.relative(root, file)}${line ? `:${line}` : ''}  ${message}`);
  for (const line of lines) console.error(line);
  console.log(`styles: ${sheets.length} sheets and ${components.length} modules, ${lines.length} problem${lines.length === 1 ? '' : 's'}`);
  process.exit(lines.length ? 1 : 0);
}
