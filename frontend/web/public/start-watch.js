// What a reader sees when the app cannot begin: its start script, the app or the texts were not there. This file has no
// build in its name, so it is there when the files of an older build are gone. The rule is that of src/reload.ts: the
// page is loaded again by itself once, if another build is served by now. Otherwise a line says what happened, with a
// button. It is in both languages, since the texts may be what is missing.
(() => {
  const TEXTS = [
    ['en', 'CXTHub could not be loaded. Reload the page to try again.', 'Reload the page'],
    ['ko', 'CXTHub\uB97C \uBD88\uB7EC\uC624\uC9C0 \uBABB\uD588\uC2B5\uB2C8\uB2E4. \uD398\uC774\uC9C0\uB97C \uC0C8\uB85C\uACE0\uCE68\uD574 \uB2E4\uC2DC \uC2DC\uB3C4\uD558\uC138\uC694.', '\uD398\uC774\uC9C0 \uC0C8\uB85C\uACE0\uCE68'],
  ];

  async function deployed() {
    try {
      const build = new URL(document.querySelector('script[type="module"][src]').src).pathname;
      const served = await (await fetch('/', { cache: 'no-store', signal: AbortSignal.timeout(5000) })).text();
      if (!served.includes('id="root"') || served.includes(build) || sessionStorage.getItem('cxt:reloaded') === build) return false;
      sessionStorage.setItem('cxt:reloaded', build);
      return true;
    } catch {
      return false;
    }
  }

  // As reloadAfresh in src/reload.ts: the browser's cache may hold for a year that a file is missing.
  async function afresh() {
    const files = new Set(performance.getEntriesByType('resource').map((entry) => entry.name).filter((name) => name.startsWith(`${location.origin}/assets/`)));
    const signal = AbortSignal.timeout(5000);
    await Promise.allSettled([...files].map(async (file) => (await fetch(file, { cache: 'reload', signal })).arrayBuffer()));
    location.reload();
  }

  function say() {
    const main = document.createElement('main');
    main.className = 'ds not-found';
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
    document.getElementById('root').append(main);
  }

  let asked = false;
  async function failed() {
    if (asked) return;
    asked = true;
    if (await deployed()) location.reload();
    else say();
  }

  const state = () => document.documentElement.dataset.start;
  // The window is loaded once every script of the page has run or could not be read.
  const look = () => { if (!state()) void failed(); };
  window.addEventListener('cxt:start-failed', () => void failed());
  if (state() === 'failed') void failed();
  else if (document.readyState === 'complete') look();
  else window.addEventListener('load', look);
})();
