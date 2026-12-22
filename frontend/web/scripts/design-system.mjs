// The copies of the CXTHub design system in design-system/.
//
//   npm run design:update -- <commit>   copy the files from that commit and write design-system/pin.json
//   npm run check:design                fail when a copy is not the file that was copied (reads no network)
//
// The files are changed in their own repository, never here: https://github.com/wnsdy95/cxthub-design-system
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

export const REPOSITORY = 'https://github.com/wnsdy95/cxthub-design-system';
/** The copy's name here, and the file it is copied from. */
export const FILES = { 'tokens.css': 'tokens/tokens.css', 'SPEC.md': 'components/SPEC.md', LICENSE: 'LICENSE' };
const PIN = 'pin.json';
const COMMIT = /^[0-9a-f]{40}$/;

const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex');

/** What is wrong with the copies in dir, one line each; nothing when they are what the pin says was copied. */
export function problems(dir) {
  let pin;
  try {
    pin = JSON.parse(readFileSync(path.join(dir, PIN), 'utf8'));
  } catch (error) {
    return [`${PIN} cannot be read: ${error.message}`];
  }
  const found = [];
  if (pin.repository !== REPOSITORY) found.push(`${PIN} names another repository: ${pin.repository}`);
  if (!COMMIT.test(pin.commit ?? '')) found.push(`${PIN} names no full commit: ${pin.commit}`);
  for (const [name, source] of Object.entries(FILES)) {
    const recorded = pin.files?.[name];
    if (recorded?.source !== source || !recorded.sha256) {
      found.push(`${PIN} has no record of ${name}`);
      continue;
    }
    let actual;
    try {
      actual = sha256(readFileSync(path.join(dir, name)));
    } catch {
      found.push(`${name} is missing`);
      continue;
    }
    if (actual !== recorded.sha256) found.push(`${name} differs from ${source} at ${pin.commit}`);
  }
  for (const name of readdirSync(dir)) {
    if (name !== PIN && !(name in FILES)) found.push(`${name} is not a file of the design system's copy`);
  }
  return found;
}

/** Writes the copies and their pin; read(source) gives the bytes of a file at the commit. */
export function writeCopies(dir, commit, read) {
  const contents = Object.entries(FILES).map(([name, source]) => [name, source, read(source)]);
  mkdirSync(dir, { recursive: true });
  const files = {};
  for (const [name, source, bytes] of contents) {
    writeFileSync(path.join(dir, name), bytes);
    files[name] = { source, sha256: sha256(bytes) };
  }
  writeFileSync(path.join(dir, PIN), `${JSON.stringify({ repository: REPOSITORY, commit, files }, null, 2)}\n`);
}

function update(dir, commit) {
  const clone = mkdtempSync(path.join(tmpdir(), 'cxt-design-system-'));
  const git = (...args) => execFileSync('git', ['-C', clone, ...args], { maxBuffer: 64 * 1024 * 1024, stdio: ['ignore', 'pipe', 'inherit'] });
  try {
    git('init', '--quiet');
    git('fetch', '--quiet', '--depth', '1', REPOSITORY, commit);
    writeCopies(dir, commit, (source) => git('show', `${commit}:${source}`));
  } finally {
    rmSync(clone, { recursive: true, force: true });
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const dir = fileURLToPath(new URL('../design-system', import.meta.url));
  const [command, commit] = process.argv.slice(2);
  if (command === 'update' && COMMIT.test(commit ?? '')) {
    update(dir, commit);
    console.log(`design-system/ is now ${commit}`);
  } else if (command === 'check') {
    const found = problems(dir);
    if (found.length) {
      for (const line of found) console.error(`design-system: ${line}`);
      console.error('These files are copies. Change them in the design system repository, then run: npm run design:update -- <commit>');
      process.exitCode = 1;
    } else console.log('design system copies match their pin');
  } else {
    console.error('Usage: design-system.mjs check | update <full commit>');
    process.exitCode = 2;
  }
}
