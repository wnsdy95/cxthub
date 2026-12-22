// The colors of text and of control borders meet WCAG 2.2 AA on every ground they are drawn on, in light and in dark:
// 4.5:1 for text (1.4.3) and 3:1 for the border that shows where a control is and for the focus ring (1.4.11). The
// colors are read from the design system's tokens, so an update of them is measured here.
// `CXT_PRINT_CONTRAST=1 node scripts/run-unit-tests.mjs` prints the table.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const css = readFileSync(resolve(process.cwd(), 'design-system/tokens.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
const root = css.slice(css.indexOf(':root'), css.indexOf('@media') < 0 ? undefined : css.indexOf('@media'));
const tokens = new Map([...root.matchAll(/--([\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));

function color(name: string, dark: boolean): string {
  let value = tokens.get(name);
  assert.ok(value, `--${name} is defined`);
  const themes = value.match(/^light-dark\(\s*(var\([^)]*\)|[^,()]+),\s*(var\([^)]*\)|[^,()]+)\)$/);
  if (themes) value = themes[dark ? 2 : 1].trim();
  const named = value.match(/^var\(--([\w-]+)\)$/);
  if (named) return color(named[1], dark);
  assert.match(value, /^#[0-9a-f]{6}$/i, `--${name} ends in a six-digit color, not ${value}`);
  return value;
}
function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => { const s = parseInt(hex.slice(i, i + 2), 16) / 255; return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const grounds = ['color-paper', 'color-panel'];
const pairs: Array<{ what: string; on: string[]; minimum: number }> = [
  { what: 'color-ink', on: grounds, minimum: 4.5 },
  { what: 'color-ink-soft', on: grounds, minimum: 4.5 },
  { what: 'color-on-mark', on: ['color-mark'], minimum: 4.5 },
  { what: 'color-on-slab', on: ['color-slab'], minimum: 4.5 },
  { what: 'color-on-slab-muted', on: ['color-slab'], minimum: 4.5 },
  ...['info', 'ok', 'warn', 'bad'].map((level) => ({ what: `status-${level}-text`, on: [`status-${level}-bg`, 'color-paper'], minimum: 4.5 })),
  // A control's edge is ink, the focus ring its own color.
  { what: 'color-focus', on: grounds, minimum: 3 },
  { what: 'color-focus-on-slab', on: ['color-slab'], minimum: 3 },
];
const table: string[] = [];
for (const dark of [false, true]) {
  for (const { what, on, minimum } of pairs) {
    for (const ground of on) {
      const ratio = contrast(color(what, dark), color(ground, dark));
      const line = `${dark ? 'dark' : 'light'}: --${what} on --${ground} is ${ratio.toFixed(2)}:1 (needs ${minimum}:1)`;
      table.push(line);
      assert.ok(ratio >= minimum, line);
    }
  }
}
if (process.env.CXT_PRINT_CONTRAST) console.log(table.join('\n'));

// The border of a field is ink, never the light divider line, and nothing takes the focus ring away without drawing another.
const components = readFileSync(resolve(process.cwd(), 'src/ui/components.css'), 'utf8');
assert.match(components, /\.ds-input \{[^}]*border: var\(--border-width-hairline\) solid var\(--color-ink\)/);
assert.match(components, /:where\(\.ds\) :focus-visible \{ outline: var\(--focus-width\) solid var\(--color-focus\)/);
