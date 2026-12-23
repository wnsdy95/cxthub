import { mkdtemp, readdir, rm } from 'node:fs/promises';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { build } from 'esbuild';

const projectRoot = fileURLToPath(new URL('..', import.meta.url));
const testsRoot = path.join(projectRoot, 'tests');

async function collectTests(dir) {
  const entries = await readdir(dir, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const target = path.join(dir, entry.name);
    if (entry.isDirectory()) files.push(...(await collectTests(target)));
    else if (entry.name.endsWith('.test.ts')) files.push(target);
  }
  return files;
}

const tests = (await collectTests(testsRoot)).sort();
if (tests.length === 0) throw new Error(`no frontend unit tests found under ${testsRoot}`);

const outputDir = await mkdtemp(path.join(tmpdir(), 'cxt-web-tests-'));
let executed = 0;
try {
  for (const [index, test] of tests.entries()) {
    const outfile = path.join(outputDir, `${index}-${path.basename(test, '.test.ts')}.cjs`);
    await build({
      absWorkingDir: projectRoot,
      entryPoints: [test],
      bundle: true,
      // The app reads one language when it starts; the tests have both from the beginning.
      inject: [path.join(testsRoot, 'both-languages.ts')],
      sourcemap: 'inline',
      format: 'cjs',
      logLevel: 'silent',
      outfile,
      platform: 'node',
      target: 'node20',
      define: { 'import.meta.env': '{}' },
      // Vite serves an imported SVG as its URL; a data URL is the same kind of string.
      loader: { '.svg': 'dataurl' },
    });
    // The app follows the browser's language: here an English one, whatever this machine's or an earlier test's is.
    Object.defineProperty(globalThis, 'navigator', { configurable: true, writable: true, value: { language: 'en-US', languages: ['en-US'] } });
    await import(pathToFileURL(outfile).href);
    executed++;
  }
} finally {
  await rm(outputDir, { force: true, recursive: true });
}

if (executed === 0) throw new Error('no frontend tests executed');
console.log(`frontend tests: ${executed} passed`);
