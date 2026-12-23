// Keeps the first files small: reads what the last `vite build` wrote down (first-load.mjs). `--write` keeps the names of
// the modules that are in them now, so that a later failure names only what came in since.
import { readFileSync, writeFileSync } from 'node:fs';
import { firstLoadFaults, RECORD } from './first-load.mjs';

const LIMIT = new URL('./first-load.json', import.meta.url);
const limit = JSON.parse(readFileSync(LIMIT, 'utf8'));
let build;
try {
  build = JSON.parse(readFileSync(RECORD, 'utf8'));
} catch {
  console.error('No build to check: run `npx vite build` first.');
  process.exit(1);
}
if (process.argv.includes('--write')) {
  writeFileSync(LIMIT, `${JSON.stringify({ ...limit, modules: Object.keys(build.modules).sort() }, null, 2)}\n`);
}
const faults = firstLoadFaults(build, limit);
for (const line of faults) console.error(line);
if (faults.length) process.exit(1);
const sizes = Object.entries(build.texts).map(([locale, size]) => `${locale} ${((build.app + size) / 1000).toFixed(1)} kB`);
console.log(`First load: ${sizes.join(', ')} of at most ${limit.ceiling / 1000} kB`);
