// A file of the app that cannot be read: whether loading the page again by itself is the answer.
import { unsaved } from './leaving';

/** What the decision to load the page again rests on. The browser's own, except in a test. */
export interface Deployed {
  /** The file this page began with. Its name follows its content, so each build has its own. */
  build: string;
  /** The page the web host serves now. */
  page: () => Promise<string>;
  /** Which of these files the web host does not have; without names, which of all that this page asked for. */
  away: (files?: string[]) => Promise<string[]>;
  /** A second. */
  wait: () => Promise<void>;
  store: () => Pick<Storage, 'getItem' | 'setItem'>;
  unsaved: () => boolean;
}

const RELOADED = 'cxt:reloaded';

/** Ends a request after five seconds. AbortSignal.timeout is not in Safari 15. */
function soon(): AbortSignal {
  const end = new AbortController();
  setTimeout(() => end.abort(), 5_000);
  return end.signal;
}

/**
 * Loads the page again with the files that were just read. After location.reload() Safari asks for every file again, and
 * may get a new one from a server that does not have it yet. An address with a hash is loaded by nothing else.
 */
function loadAgain(): void {
  if (location.href.includes('#')) location.reload();
  else location.replace(location.href);
}

const browser: Deployed = {
  get build() { return new URL(document.querySelector<HTMLScriptElement>('script[type="module"][src]')!.src).pathname; },
  page: async () => (await fetch('/', { cache: 'no-store', signal: soon() })).text(),
  away: async (files) => {
    const signal = soon();
    // The second time past the browser's cache, which may hold for a year that a file is missing.
    const answers = await Promise.all((files ?? asked().filter((name) => /\.(?:js|css)$/.test(name))).map(async (file) => {
      const answer = await fetch(file, { cache: files ? 'reload' : 'default', signal });
      await answer.arrayBuffer(); // Read to the end: only then does the browser keep it.
      return answer.ok ? [] : [file];
    }));
    return answers.flat();
  },
  wait: () => new Promise((resolve) => { setTimeout(resolve, 1_000); }),
  store: () => sessionStorage,
  unsaved,
};

/** The files of the build that this page asked for. */
const asked = (): string[] =>
  [...new Set(performance.getEntriesByType('resource').map((entry) => entry.name))].filter((name) => name.startsWith(`${location.origin}/assets/`));

/**
 * Whether the page may be loaded again by itself after a file could not be read. Mostly CXTHub was deployed. Either
 * another build is served by now, and the file is gone. Or the file is on its way: for some seconds one server of the
 * web host has the new page and another not yet its files. So they are asked for, each second for five, and when all are
 * there the page is loaded again. At most twice for each build, the second time after a second at least, and never over
 * changes that are not saved. While the network fails it is not: the browser's own error would take the place of the
 * page. public/start-watch.js has the same rule.
 */
export async function mayReload(from: Deployed = browser): Promise<boolean> {
  try {
    const { build, page, away, wait, store, unsaved: changes } = from;
    const builds = store().getItem(RELOADED)?.split(' ') ?? []; // One for each time: two builds that take turns end it too.
    const before = builds.filter((each) => each === build).length;
    if (before > 1) return false;
    let gone: string[] | undefined;
    for (let second = 0; second <= 5; second++) {
      if (second) await wait();
      const served = await page();
      if (!served.includes('id="root"')) return false;
      const another = !served.includes(build);
      if (!another) {
        gone = await away(gone);
        if (gone.length) continue;
      }
      if (before && !second) continue;
      if (changes()) return false;
      store().setItem(RELOADED, [...builds, build].join(' '));
      return true;
    }
    return false;
  } catch {
    return false; // No answer, or a browser that keeps nothing: then it could not be known that this was done before.
  }
}

/**
 * Loads the page again when the reader asks for it. First the files this page asked for are read past the browser's cache,
 * which may hold for a year that one of them is missing. Whatever comes of that, it takes 5 seconds at most.
 */
export async function reloadAfresh(here: () => boolean): Promise<void> {
  const signal = soon();
  // Read to the end: only then does the browser keep it.
  await Promise.allSettled(asked().map(async (file) => (await fetch(file, { cache: 'reload', signal })).arrayBuffer()));
  if (here()) loadAgain();
}

/** After a file could not be read: loads the page again, or answers that the reader has to be told, if still `here`. */
export async function stayWithout(here: () => boolean): Promise<boolean> {
  const reload = here() && await mayReload();
  if (!here()) return false;
  if (reload) loadAgain();
  return !reload;
}
