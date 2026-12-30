import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';

// What the app draws comes out of the files it serves: a character that is in none of them would come from the system's
// own typefaces, and look different on every device.
const read = (file: string) => readFileSync(path.resolve(process.cwd(), file), 'utf8');

function rangesOf(css: string): [number, number][] {
  return [...css.matchAll(/unicode-range:\s*([^;]+);/g)].flatMap(([, list]) => list.split(',').map((part): [number, number] => {
    const [low, high] = part.trim().slice(2).split('-');
    return [Number.parseInt(low, 16), Number.parseInt(high ?? low, 16)];
  }));
}
const within = (ranges: [number, number][]) => (code: number) => ranges.some(([low, high]) => low <= code && code <= high);
const hangul = read('src/fonts/hangul.css'), signs = read('src/fonts/signs.css');
const served = within(rangesOf(read('src/fonts.css') + signs + hangul));
const isHangul = (code: number) => code >= 0xac00 && code <= 0xd7a3;

// Every syllable there is, for what people write themselves.
for (let code = 0xac00; code <= 0xd7a3; code++) assert.ok(served(code), `U+${code.toString(16)} is in a file`);

// Every character in the app's own texts and components.
const VARIATION_SELECTOR = 0xfe0e; // It asks for the plain form of the sign before it, and is not drawn.
const sources = readdirSync('src', { recursive: true, withFileTypes: true }).filter((entry) => entry.isFile() && /\.tsx?$/.test(entry.name)).map((entry) => path.join(entry.parentPath, entry.name));
const missing = new Map<string, string>();
for (const file of sources) {
  const text = read(file).replace(/\/\*[\s\S]*?\*\/|(^|\s)\/\/[^\n]*/g, ' ').replace(/\\u([0-9a-f]{4})/gi, (_, hex: string) => String.fromCharCode(Number.parseInt(hex, 16)));
  for (const sign of text) {
    const code = sign.codePointAt(0)!;
    if (code > 0x9f && code !== VARIATION_SELECTOR && !served(code)) missing.set(`${sign} U+${code.toString(16).toUpperCase()}`, file);
  }
}
assert.deepEqual([...missing], [], 'signs no served typeface has: add them to SIGNS in scripts/hangul-fonts.py and run it');

// The app's own Korean texts are in the first of the files. New syllables are drawn out of one more file each; when there
// are many, a page reads several files where one would do.
const own = within(rangesOf(hangul.split('\n').filter((line) => line.includes('hangul-app-400')).join('\n')));
const later = [...new Set(read('src/i18n/locales/ko.ts') + read('src/i18n/locales/ko.legal.ts') + read('src/i18n/locales/ko.privacy-2027-01-01.ts') + read('src/i18n/locales/ko.trial.ts') + read('src/i18n/locales/guide.ko.ts') + read('src/i18n/locales/guideList.ko.ts'))].filter((sign) => isHangul(sign.codePointAt(0)!) && !own(sign.codePointAt(0)!));
assert.ok(later.length <= 30, `${later.length} syllables of the Korean texts are not in hangul-app: run scripts/hangul-fonts.py again (${later.join('')})`);

// The sheets and the folder name the same files, and a cut of Pretendard does not carry its name.
const named = new Set([...(hangul + signs).matchAll(/url\('\.\/([\w-]+\.woff2)/g)].map((match) => match[1]));
assert.deepEqual([...named].sort(), readdirSync('src/fonts').filter((name) => name.endsWith('.woff2')).sort());
assert.doesNotMatch(hangul + signs, /pretendard/i);

// The license of the cut typefaces goes with them, and says that they are cut.
const licenses = read('public/font-licenses.txt');
for (const holder of ['Kil Hyung-jin', 'Google LLC', 'Noto Project Authors', 'Arimo Project Authors', 'Roboto Mono Project Authors']) assert.ok(licenses.includes(holder), holder);
assert.match(licenses, /Modified\s+Versions/);
