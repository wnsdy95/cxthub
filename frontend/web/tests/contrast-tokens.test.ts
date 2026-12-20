// The colors of text and of control borders meet WCAG 2.2 AA on every background they are drawn on: 4.5:1 for text
// (1.4.3) and 3:1 for the border that shows where a control is and for the focus ring (1.4.11). The colors are read
// from the stylesheets, so a change to a token is measured here. `node scripts/run-unit-tests.mjs` prints the table.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const styles = readFileSync(resolve(process.cwd(), 'src/styles.css'), 'utf8');
const account = readFileSync(resolve(process.cwd(), 'src/account.css'), 'utf8');
const root = styles.match(/:root\s*\{([^}]*)\}/)?.[1] ?? '';
const tokens = new Map([...root.matchAll(/--([a-z-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));

function token(name: string): string {
  let value = tokens.get(name);
  assert.ok(value, `--${name} is defined`);
  while (value.startsWith('var(--')) value = token(value.slice(6, -1));
  return value;
}

type RGB = [number, number, number];
function rgb(hex: string): RGB {
  assert.match(hex, /^#[0-9a-f]{6}$/i, `${hex} is a six-digit color`);
  return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as RGB;
}
/** A translucent color over an opaque one, rounded to whole channels as a browser paints it. */
function over([r, g, b]: RGB, alpha: number, below: RGB): RGB {
  return [r, g, b].map((c, i) => Math.round(c * alpha + below[i] * (1 - alpha))) as RGB;
}
function luminance(color: RGB): number {
  const [r, g, b] = color.map((c) => { const s = c / 255; return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a: RGB, b: RGB): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const white = rgb('#ffffff');
const backgrounds: Array<[string, RGB]> = [['white', white], ['--bg', rgb(token('bg'))], ['--hover', rgb(token('hover'))]];
const purpleTint = over([130, 80, 223], 0.08, rgb(token('bg')));
assert.match(styles, /color: var\(--purple\); border: 1px solid rgba\(130, 80, 223, 0\.35\); background: rgba\(130, 80, 223, 0\.08\)/,
  'the purple badge keeps the tint measured below');

const pairs: Array<{ what: string; color: string; on: Array<[string, RGB]>; minimum: number }> = [
  { what: '--faint text', color: token('faint'), on: backgrounds, minimum: 4.5 },
  { what: '--text-muted text', color: token('text-muted'), on: backgrounds, minimum: 4.5 },
  { what: '--warning-text text', color: token('warning-text'), on: backgrounds, minimum: 4.5 },
  { what: '--purple text', color: token('purple'), on: [...backgrounds, ['purple badge tint', purpleTint]], minimum: 4.5 },
  { what: '--control-line control border', color: token('control-line'), on: backgrounds, minimum: 3 },
  { what: '--focus-ring', color: token('focus-ring'), on: backgrounds, minimum: 3 },
];
const table: string[] = [];
for (const { what, color, on, minimum } of pairs) {
  for (const [name, background] of on) {
    const ratio = contrast(rgb(color), background);
    table.push(`${what} ${color} on ${name}: ${ratio.toFixed(2)}:1 (needs ${minimum}:1)`);
    assert.ok(ratio >= minimum, `${what} ${color} on ${name} is ${ratio.toFixed(2)}:1, below ${minimum}:1`);
  }
}
if (process.env.CXT_PRINT_CONTRAST) console.log(table.join('\n'));

// The borders of inputs, selects and textareas use the control token, never the light divider line.
for (const [name, css] of [['styles.css', styles], ['account.css', account]] as const) {
  for (const rule of css.matchAll(/([^{}]*\b(?:input|select|textarea)\b[^{}]*|[^{}]*(?:-area|-search|-select)\b[^{}]*)\{([^}]*)\}/g)) {
    if (/::placeholder|\+ span|\[type="(?:checkbox|radio)"\]/.test(rule[1])) continue;
    assert.doesNotMatch(rule[2], /border(?:-color)?:[^;]*var\(--line\)/, `${name}: ${rule[1].trim()} draws a control border with --line`);
  }
  // Nothing takes the focus ring away from a form control without drawing another.
  for (const rule of css.matchAll(/([^{}]*(?:input|select|textarea|search|-area)[^{}]*:focus\b[^{}]*)\{([^}]*)\}/g)) {
    if (/outline:\s*(?:none|0)\b/.test(rule[2])) {
      assert.match(css, new RegExp(`${rule[1].trim().split(':focus')[0].replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}:focus-visible\\s*\\{[^}]*outline:\\s*2px`),
        `${name}: ${rule[1].trim()} removes the outline without a :focus-visible ring`);
    }
  }
}
assert.match(styles, /input:focus-visible, select:focus-visible, textarea:focus-visible \{ outline: 2px solid var\(--focus-ring\)/);
