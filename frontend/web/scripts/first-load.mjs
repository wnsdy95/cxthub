// The files the landing page needs. The build names the app's files in index.html, so that the browser reads them beside
// the start script that asks for them, and writes down what they hold for check-first-load.mjs.
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { brotliCompressSync } from 'node:zlib';

export const RECORD = path.join('node_modules', '.cache', 'cxt', 'first-load.json');

/** A chunk and all it imports, without what it asks for later. */
function closure(chunks, first) {
  const found = new Map();
  const add = (chunk) => {
    if (!chunk || found.has(chunk.fileName)) return;
    found.set(chunk.fileName, chunk);
    for (const name of chunk.imports) add(chunks.find((each) => each.fileName === name));
  };
  add(first);
  return [...found.values()];
}

function holding(chunks, file) {
  const chunk = chunks.find((each) => each.moduleIds.some((id) => id.endsWith(file)));
  if (!chunk) throw new Error(`no built file holds ${file}`);
  return chunk;
}

/** Our own files by their path, a library by its name: its files change with every version. */
function moduleName(id, root) {
  const library = /.*\/node_modules\/((?:@[^/]+\/)?[^/]+)/.exec(id);
  return library ? library[1] : path.relative(root, id.replace(/^\0/, '').split('?')[0]);
}

export function firstLoad() {
  let root = process.cwd();
  let app = new Set();
  const chunksOf = (bundle) => Object.values(bundle ?? {}).filter((file) => file.type === 'chunk');
  return {
    name: 'cxt-first-load',
    // One file for the app: left alone, the build cuts it into one file for each set of pages that share something.
    config: () => ({ build: { rolldownOptions: { output: { codeSplitting: { includeDependenciesRecursively: false, groups: [{ name: (id) => (app.has(id) ? 'app' : null) }] } } } } }),
    configResolved(config) { root = config.root; },
    buildEnd() {
      const reach = (first) => {
        const found = new Set();
        const add = (id) => {
          if (!id || found.has(id)) return;
          found.add(id);
          this.getModuleInfo(id)?.importedIds.forEach(add);
        };
        add([...this.getModuleIds()].find((id) => id.endsWith(first)));
        return found;
      };
      const start = reach('/src/start.ts');
      app = new Set([...reach('/src/main.tsx')].filter((id) => !start.has(id)));
    },
    transformIndexHtml: {
      order: 'post',
      handler(_html, { bundle }) {
        const chunks = chunksOf(bundle);
        if (!chunks.length) return []; // The development server has no files.
        return closure(chunks, holding(chunks, '/src/main.tsx')).filter((chunk) => !chunk.isEntry)
          .map((chunk) => ({ tag: 'link', attrs: { rel: 'modulepreload', crossorigin: true, href: `/${chunk.fileName}` }, injectTo: 'head' }));
      },
    },
    writeBundle(_options, bundle) {
      const chunks = chunksOf(bundle);
      const size = (chunk) => brotliCompressSync(chunk.code).length;
      const first = new Set([chunks.find((chunk) => chunk.isEntry), holding(chunks, '/src/main.tsx')].flatMap((chunk) => closure(chunks, chunk)));
      const modules = {};
      for (const chunk of first) {
        for (const [id, { renderedLength }] of Object.entries(chunk.modules)) {
          if (renderedLength) modules[moduleName(id, root)] = (modules[moduleName(id, root)] ?? 0) + renderedLength;
        }
      }
      const texts = Object.fromEntries(['en', 'ko'].map((locale) => [locale, size(holding(chunks, `/locales/${locale}.ts`))]));
      mkdirSync(path.join(root, path.dirname(RECORD)), { recursive: true });
      writeFileSync(path.join(root, RECORD), JSON.stringify({ app: [...first].reduce((sum, chunk) => sum + size(chunk), 0), texts, modules }));
    },
  };
}

/** What is wrong with a build, in lines, or nothing. `known` are the modules that were in the first files before. */
export function firstLoadFaults({ app, texts, modules }, { ceiling, modules: known }) {
  const over = Object.entries(texts).filter(([, size]) => app + size > ceiling);
  if (!over.length) return [];
  const kB = (bytes) => `${(bytes / 1000).toFixed(1)} kB`;
  const before = new Set(known);
  const came = Object.entries(modules).filter(([name]) => !before.has(name)).sort((a, b) => b[1] - a[1]);
  return [
    ...over.map(([locale, size]) => `The landing page (${locale}) needs ${kB(app + size)} of JavaScript, compressed; the ceiling is ${kB(ceiling)}: ${kB(app)} of code, ${kB(size)} of texts.`),
    came.length ? 'Modules that came into the first files (size before compression):' : 'No module came into the first files: what is in them grew.',
    ...came.map(([name, size]) => `  ${kB(size)} ${name}`),
    'Read them when they are needed (src/parts.ts). If the landing page does need them, raise the ceiling in scripts/first-load.json and say why.',
  ];
}
