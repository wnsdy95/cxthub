// What a reader sees when the app cannot begin: its start script, the app or the texts were not there. This file has no
// build in its name, so it is there when the files of an older build are gone. The rule is mayReload's in src/reload.ts:
// the page is loaded again by itself if another build is served by now, or as soon as all its files are there. Otherwise
// a line says what happened, with a button. It is in both languages, since the texts may be what is missing. A page that
// lacks its stylesheet has an app that works, and is not loaded again: it gets the stylesheet when that is there. A page
// that holds its text without the app (an article) keeps it, and its reader's place in it.
// Nothing builds this file: it is kept to what browsers too old for the app can read (ES2019), so that it says so there.
(() => {
  const TEXTS = [
    ['en', 'CXTHub could not be loaded. Reload the page to try again.', 'Reload the page'],
    ['ko', 'CXTHub\uB97C \uBD88\uB7EC\uC624\uC9C0 \uBABB\uD588\uC2B5\uB2C8\uB2E4. \uD398\uC774\uC9C0\uB97C \uC0C8\uB85C\uACE0\uCE68\uD574 \uB2E4\uC2DC \uC2DC\uB3C4\uD558\uC138\uC694.', '\uD398\uC774\uC9C0 \uC0C8\uB85C\uACE0\uCE68'],
  ];

  const second = () => new Promise((resolve) => { setTimeout(resolve, 1000); });
  // Five seconds. AbortSignal.timeout is not in Safari 15.
  const soon = () => { const end = new AbortController(); setTimeout(() => end.abort(), 5000); return end.signal; };
  const served = async () => (await fetch('/', { cache: 'no-store', signal: soon() })).text();
  // As loadAgain in src/reload.ts: after a reload Safari asks for every file again, also for those just read. But only a
  // reload comes back to where the reader was.
  const loadAgain = () => { if (location.href.includes('#') || window.scrollY > 0) location.reload(); else location.replace(location.href); };

  const files = () => {
    const named = [...document.querySelectorAll('script[type="module"][src], link[rel="modulepreload"], link[rel="stylesheet"]')].map((element) => element.src || element.href);
    const read = performance.getEntriesByType('resource').map((entry) => entry.name);
    return [...new Set([...named, ...read])].filter((name) => name.startsWith(`${location.origin}/assets/`));
  };

  async function away(those) {
    const signal = soon();
    const answers = await Promise.all((those || files().filter((name) => /\.(?:js|css)$/.test(name))).map(async (file) => {
      const answer = await fetch(file, { cache: those ? 'reload' : 'default', signal });
      await answer.arrayBuffer();
      return answer.ok ? [] : [file];
    }));
    return answers.flat();
  }

  async function mayReload() {
    try {
      const build = new URL(document.querySelector('script[type="module"][src]').src).pathname;
      const builds = (sessionStorage.getItem('cxt:reloaded') || '').split(' ');
      const before = builds.filter((each) => each === build).length;
      if (before > 1) return false;
      let gone;
      for (let tried = 0; tried <= 5; tried++) {
        if (tried) await second();
        const page = await served();
        if (!page.includes('id="root"')) return false;
        if (page.includes(build)) {
          gone = await away(gone);
          if (gone.length) continue;
        }
        if (before && !tried) continue;
        sessionStorage.setItem('cxt:reloaded', [...builds, build].join(' ').trim());
        return true;
      }
      return false;
    } catch (_) {
      return false;
    }
  }

  // As reloadAfresh in src/reload.ts: the browser's cache may hold for a year that a file is missing.
  async function afresh() {
    const signal = soon();
    await Promise.allSettled(files().map(async (file) => (await fetch(file, { cache: 'reload', signal })).arrayBuffer()));
    loadAgain();
  }

  function say() {
    const root = document.getElementById('root');
    // The files of the landing page and of the prices hold theirs hidden, for those who run no scripts.
    const held = root.querySelector('main');
    const text = held !== null && held.getClientRects().length > 0;
    const main = document.createElement(text ? 'div' : 'main');
    // Below a text, which may be long, it stands at the edge of the window.
    main.className = text ? 'ds ds-consent consent-banner' : 'ds not-found';
    // Nothing answers these, and nothing draws a scrollbar in place of the browser's.
    for (const button of root.querySelectorAll('.copy-btn')) button.style.visibility = 'hidden';
    document.documentElement.classList.remove('own-bars');
    const box = document.createElement('div');
    box.className = 'ds-stack';
    box.setAttribute('role', 'alert');
    for (const [lang, text, action] of TEXTS) {
      const line = document.createElement('p');
      line.lang = lang;
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'ds-btn';
      button.textContent = action;
      button.addEventListener('click', () => { button.disabled = true; void afresh(); });
      line.append(text, ' ', button);
      box.append(line);
    }
    main.append(box);
    root.append(main);
  }

  let asked = false;
  async function failed() {
    if (asked) return;
    asked = true;
    if (await mayReload()) loadAgain();
    else say();
  }

  // Asks each second, for ten, for the stylesheet of this page, and if it is gone for the one of the page served now.
  async function dress() {
    const link = document.querySelector('link[rel="stylesheet"][href^="/assets/"]');
    if (!link) return;
    const there = async (address) => {
      const answer = await fetch(address, { cache: 'reload', signal: soon() });
      await answer.arrayBuffer();
      return answer.ok;
    };
    for (let tried = 0; tried <= 10; tried++) {
      if (tried) await second();
      try {
        let address = link.getAttribute('href');
        if (!await there(address)) {
          const other = /<link[^>]+href="(\/assets\/[^"]+\.css)"/.exec(await served());
          if (!other || other[1] === address || !await there(other[1])) continue;
          address = other[1];
        }
        const again = link.cloneNode();
        again.href = address;
        link.replaceWith(again);
        return;
      } catch (_) {
        // The network fails: the next second may do better.
      }
    }
  }

  const state = () => document.documentElement.dataset.start;
  // A value that only the stylesheet gives the page.
  const dressed = () => getComputedStyle(document.documentElement).getPropertyValue('--lane-main') !== '';
  // The window is loaded once every script and stylesheet of the page has been read or could not be.
  const look = () => {
    if (!state()) void failed();
    if (!dressed()) void dress();
  };
  window.addEventListener('cxt:start-failed', () => void failed());
  if (state() === 'failed') void failed();
  if (document.readyState === 'complete') look();
  else window.addEventListener('load', look);
})();
